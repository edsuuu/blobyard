# blobyard: arquitetura

Leia antes `docs/objetivo.md`. Este documento diz como o binário é dividido, o que vai para o disco, em que ordem, e por quê.

## Visão

Um processo, um disco, dois listeners: a API S3 e o console. O núcleo é feito de regras puras; em volta dele ficam o índice (bbolt), os segmentos (arquivos imutáveis com hash por bloco) e as bordas HTTP.

```
cliente S3 ──► s3api ──► sigv4 / auth ──► store ──► index (bbolt)
                                             │
navegador ──► console (API JSON + estático) ─┤──► blob ──► disk.FS ──► disco
                                             │
                                  scrub ─────┘
                       core (regras puras, sem E/S) é usado por store e s3api
```

## Módulos

| Pacote | Responsabilidade | Depende de |
|---|---|---|
| `cmd/blobyard` | Flags, variáveis de ambiente, montagem, sinais, encerramento | todos |
| `internal/core` | Regras sem E/S: validação de nome de bucket e de chave, algoritmo de listagem (prefixo, delimitador, paginação) sobre um iterador, decisões de versionamento, ETag de multipart, cálculo de Range, avaliação de condicionais, combinação de CRC | nada |
| `internal/sigv4` | Puro: requisição canônica, verificação de cabeçalho e de URL assinada, cadeia de assinatura de pedaços, decodificador `aws-chunked`, geração de URL assinada | nada |
| `internal/auth` | Chave raiz, chaves extras, autorização por bucket e modo, inclusive o bucket de origem de uma cópia | `index` |
| `internal/disk` | Costura de sistema de arquivos: `FS` (com espaço livre) e `File`. Implementação real (`os`) e simulador de queda (`crashfs`, só em teste) | nada |
| `internal/blob` | Formato de segmento, escrita em `tmp/` com fsync e rename, leitura verificada bloco a bloco | `disk` |
| `internal/index` | bbolt: buckets, versões, uploads, chaves, estado da verificação. CRC por registro | `core`, bbolt |
| `internal/store` | Motor: transações que combinam `blob` e `index` (put, get, delete, copy, multipart, versionamento), recuperação ao iniciar | `core`, `blob`, `index` |
| `internal/scrub` | Verificação em segundo plano, coleta de órfãos, expiração de uploads | `store` |
| `internal/s3api` | Roteador próprio sobre `r.URL.EscapedPath()` (caminho e host virtual, sem `http.ServeMux`), XML, mapa de erros, handlers | `store`, `sigv4`, `auth`, `core` |
| `internal/console` | API JSON, sessão, arquivos estáticos embutidos (`web/`) | `store`, `auth`, `sigv4` |
| `compat/` | Módulo Go à parte e scripts: clientes oficiais contra o binário, caixa-preta | binário |

Interface só em `disk.FS`: é fronteira externa e tem duas implementações reais (disco e simulador de queda). `store` usa `index` e `blob` concretos; os testes do motor rodam em diretório temporário.

## O que vai para o disco

```
<data>/
  FORMAT        "blobyard 1\n". Gravado por último na inicialização: se existe, a pasta está completa.
                Versão desconhecida: o servidor recusa abrir.
  index.db      bbolt, aberto com Timeout de 1 s: um segundo processo na mesma pasta sai com
                "pasta de dados em uso". Nunca é criado em pasta que já tem FORMAT.
  tmp/          escritas em andamento. Apagada ao iniciar, só depois de FORMAT conferido.
  seg/00..ff/   256 pastas criadas e sincronizadas na inicialização da pasta de dados.
     <id>       segmento imutável; id = 32 hex aleatórios; a pasta é o primeiro byte do id.
```

A chave do objeto nunca vira caminho. Isso elimina travessia de diretório, conflito entre `a` e `a/b`, limite de 255 bytes por componente e colisão de maiúsculas no APFS.

### Segmento (formato 1)

```
"BLOBYARDSEG1\n"
{"bucket":"…","key":"…","kind":"object|part","block":1048576}\n
[ bloco de até 1 MiB ][ SHA-256 do bloco, 32 bytes ]   repetido
```

O tamanho dos dados vem do índice e o início deles é o fim do cabeçalho. Assim um arquivo cortado ainda entrega os blocos que sobraram inteiros. Com o cabeçalho danificado, o início é contado a partir do fim do arquivo, o que só acerta quando nada foi cortado. Arquivo maior que o esperado é recusado ao abrir. O conteúdo do cabeçalho identifica o segmento para uma futura reconstrução do índice. Sobrecarga: 32 bytes por MiB.

### Índice

| Bucket bbolt | Chave | Valor |
|---|---|---|
| `b` | nome do bucket | criação, estado de versionamento, contadores de objetos e bytes |
| `o/<bucket>` | `chave 0x00 ^seq` (8 bytes, sequência invertida) | versão: `versionId`, marcador ou não, tamanho, ETag, data, cabeçalhos, metadados, checksums, lista de segmentos `segs: [{id, tamanho}]`, `corrupt` (informativo) |
| `u/<bucket>` | `chave 0x00 uploadId` e `chave 0x00 uploadId 0x00 nº da parte` (2 bytes) | upload: cabeçalhos, metadados, algoritmo e tipo do checksum. Parte: `segs` com o segmento dela, tamanho, ETag, checksum |
| `k` | chave de acesso | segredo, buckets permitidos, modo |
| `s` | fixo e `bucket 0x00 chave 0x00 ^seq` | estado da última verificação e versões corrompidas |

- A sequência vem de `NextSequence` do bbolt, gravada na mesma transação. A ordem das versões não depende do relógio.
- Invertida, a versão mais nova de uma chave é a primeira no cursor. Listar objetos é: ler a primeira versão da chave e saltar para a chave seguinte com `Seek`.
- `uploadId` é a sequência de `u/<bucket>` seguida de 16 bytes sorteados, em hex. A listagem de uploads sai em ordem de chave e, na chave, de criação.
- `versionId` é a sequência em hex; `null` para a versão sem versionamento. Chave com byte `0x00` é recusada.
- Todo objeto é uma lista de segmentos. PUT simples gera um; multipart gera um por parte.
- Cada valor é JSON seguido de CRC-32C. O bbolt não tem checksum nas páginas de dados; o CRC detecta registro estragado.
- Versão e parte guardam seus segmentos no mesmo campo, `segs`, lido por uma função só (`index.Refs`). A coleta de órfãos cobre `o/` e `u/` por ela, sem conhecer cada tipo de registro.

## Fluxos

### PUT

1. `s3api` roteia, `sigv4` confere a assinatura dos cabeçalhos, `auth` autoriza. Reserva: o tamanho declarado é `x-amz-decoded-content-length` ou, sem ele, `Content-Length` (sem nenhum: 411 `MissingContentLength`). Se o espaço livre menos o tamanho declarado ficar abaixo de `--reserve`, devolve 507 sem ler o corpo.
2. O corpo passa pelo decodificador `aws-chunked` quando for o caso, e `aws-chunked` sai do valor de `Content-Encoding` antes de guardar (o resto, como `gzip`, fica). Um leitor em cascata calcula MD5 (ETag), SHA-256 se o cliente declarou, e o checksum pedido.
3. `blob` grava em `tmp/<id>`: cabeçalho, blocos e hash de cada bloco. Memória por escrita: um bloco.
4. No fim do corpo, antes de qualquer efeito visível, confere: tamanho declarado, `Content-MD5`, SHA-256, checksum de cabeçalho ou de trailer, assinatura do último pedaço e do trailer. Falhou: apaga o temporário e devolve 4xx.
5. `fsync` do arquivo. O id entra no conjunto de segmentos em trânsito, que fica em memória. `rename` para `seg/ab/<id>`, `fsync` da pasta `seg/ab/`.
6. Transação no índice: lê o estado da chave, aplica versionamento e `If-None-Match`, grava a versão, ajusta contadores, anota os segmentos que deixam de ser referenciados. O commit do bbolt faz `fsync`.
7. Commit com sucesso: o id sai do conjunto em trânsito, o servidor responde 200 e só depois apaga os segmentos anotados.

O ponto de commit é o passo 6. Queda antes dele deixa no máximo um arquivo em `tmp/` (apagado ao iniciar) ou um segmento órfão (coletado pela verificação). Queda depois dele não perde nada.

As transações usam `db.Batch`: escritas concorrentes dividem o mesmo `fsync`. A espera do lote é de 1 ms, não os 10 ms padrão do bbolt (medida em `docs/decisoes.md`). A função passada tem de ser idempotente, porque o bbolt pode repeti-la.

Recusa da própria transação (412 do `If-None-Match`, bucket apagado) não é erro de commit: nada foi gravado e o motor apaga o segmento novo.

Erro no commit é ambíguo. No bbolt v1.5.1, `writeMeta` (`tx.go`) grava a página meta e só depois sincroniza; se a sincronização falha, o erro volta com a meta nova já visível. Por isso, em erro de commit o motor não apaga segmento nenhum, nem o novo nem o antigo (o que sobrar vira órfão e a coleta resolve), devolve 500 e passa a recusar escritas com 503 até reiniciar. Leituras seguem. A suspensão fica em `index.Batch`, por onde passa toda escrita: PUT, DELETE, UploadPart, Complete, cópia, buckets e chaves de acesso.

### GET

1. Autentica, autoriza, busca a versão no índice em transação de leitura curta.
2. Calcula a faixa de blocos de cada segmento coberta pelo Range.
3. Abre o primeiro segmento, lê e confere o primeiro bloco antes de escrever o status.
4. Para cada bloco seguinte: lê, confere, escreve. Arquivo aberto continua legível mesmo se for removido: objeto de um segmento só nunca é cortado por sobrescrita.
5. Em qualquer falha de leitura (segmento ausente, arquivo curto, hash errado), relê a chave no índice antes de concluir:
   - A versão mudou ou sumiu (sobrescrita ou DELETE no meio): não é corrupção e nada é marcado. Se nada foi enviado, o GET recomeça do passo 1 com o estado atual, até 8 vezes; depois disso devolve 503 `SlowDown`. Se já enviou parte, corta a conexão (`http.ErrAbortHandler`).
   - A versão ainda existe e ainda referencia o segmento: é dano. `store.MarkCorrupt` confirma isso de novo dentro de uma transação de escrita e marca; o servidor registra em log e devolve 500 antes do status ou corta a conexão depois dele. O cliente vê erro ou corpo curto, nunca conteúdo adulterado completo. Com a escrita suspensa por erro de commit, a marca fica só no log.

A marca é informativa: aparece no log e na tela de saúde e não muda a leitura. Todo GET lê e confere os blocos pedidos, com ou sem marca; Range fora do bloco ruim funciona, com byte trocado ou arquivo cortado, e um segmento restaurado do backup volta a ser lido na hora.

`// ponytail:` um GET longo de objeto multipart sobrescrito ou apagado no meio da leitura pode ser cortado (sem marca), porque os segmentos seguintes já foram removidos. Saída: remoção adiada com contagem de leitores.

### DELETE

Transação no índice (remove a versão ou grava marcador, ajusta contadores) e, só depois de commit com sucesso, remoção dos segmentos. Remoção perdida em uma queda vira órfão.

### Multipart

- UploadPart segue o PUT até o passo 5 e grava a parte em `u/<bucket>`. Regravar a mesma parte libera o segmento anterior.
- Complete é uma transação: valida lista, ordem, ETags e tamanho mínimo; monta a versão referenciando os segmentos das partes, sem copiar dados; apaga o upload e as partes não usadas. É atômico e custa o mesmo para 10 MiB ou 1 TiB.
- ETag: MD5 dos MD5 das partes, com sufixo `-N`.
- Checksum composto (padrão dos SDKs): hash dos checksums das partes com sufixo `-N`. Tipo `FULL_OBJECT` para CRC32, CRC32C e CRC64NVME: combinação de CRC das partes em `core`, função pura testada contra o cálculo direto.
- UploadPart devolve o checksum da parte no cabeçalho da resposta: os SDKs só o repetem no Complete se o receberem. Se o Create escolheu um algoritmo e a parte veio sem ele, o servidor calcula.
- CopyObject e UploadPartCopy leem pela leitura verificada e gravam pelo caminho do PUT. A origem sobrescrita no meio recomeça a cópia, como no GET.

### Verificação (scrub)

Uma goroutine. Roda quando a última verificação concluída, guardada em `s`, tem mais de `--scrub-interval`; isso é conferido ao iniciar e depois a cada minuto. Faz três coisas, nesta ordem:

**Blocos.** Percorre `o/*` em transações curtas retomadas pela última chave e lê cada segmento conferindo os hashes, fora da transação. Falhou: `store.MarkCorrupt`, a mesma regra do GET (só marca se a versão ainda existe e ainda referencia o segmento). Todos os segmentos de uma versão marcada conferem: limpa a marca. Em disco único, o blobyard detecta e não conserta: o objeto corrompido precisa vir de backup.

**Órfãos.** Um segmento só é removido se passar pelos quatro passos, nesta ordem:

1. Está em `seg/` e a data de modificação tem mais de 24 horas.
2. Não está no conjunto em trânsito, lido depois da listagem. Cobre o processo que ficou parado (máquina suspensa) entre o `rename` e o commit.
3. Em uma única transação de leitura do bbolt, aberta depois do passo 2 e cobrindo todo `o/*` e todo `u/*`, nenhum registro o referencia. Ela espera o commit em curso (`index.DurableView`): o bbolt mostra a transação nova antes de sincronizar a meta. A transação é um retrato consistente: a referência que o Complete move de `u/` para `o/` aparece em um dos dois lados.
4. Nessa mesma varredura nenhum registro estava ilegível (CRC errado ou JSON inválido). Se algum estava, a coleta não remove nada nesta rodada e registra em log: os segmentos dele pareceriam órfãos.

Nenhum caminho do motor cria referência para segmento antigo que não esteja em trânsito, então o que sobra dos quatro passos pode ser removido depois de fechar a transação.

`// ponytail:` a transação de leitura longa segura as páginas livres do bbolt enquanto dura, e o índice pode crescer durante a coleta. Se o bbolt precisar aumentar o mapa do arquivo nesse intervalo, as requisições esperam a leitura acabar. Saída: contagem de referências no índice.

**Uploads.** Aborta upload que não recebe parte há mais de `--upload-expiry`, pelo mesmo caminho do AbortMultipartUpload: transação no índice, que confere a idade de novo, e, depois do commit, remoção dos segmentos das partes. Roda junto da verificação: com os padrões, um upload parado sai entre 7 e 14 dias, e `--scrub-interval 0` desliga também a expiração.

### Início

1. `--data` não existe: cria com modo `0700` e inicializa.
2. Existe e não tem `FORMAT`: só inicializa se estiver vazia (tolera `lost+found` e `.DS_Store`). Com qualquer outro conteúdo, sai com erro que lista o que achou, sem criar, alterar nem apagar nada.
3. Tem `FORMAT`: versão desconhecida, recusa. `index.db` ausente, recusa: o blobyard nunca cria índice novo sobre dados existentes, porque a primeira coleta apagaria `seg/` inteira.
4. Abre o índice com `bbolt.Options{Timeout: 1s}`. Sem isso o bbolt espera o flock para sempre (`DefaultOptions` tem `Timeout: 0`). Estourou: sai com "pasta de dados em uso".
5. Apaga o conteúdo de `tmp/` e sobe os listeners. Não varre os dados.

Inicializar é: criar `tmp/` e `seg/00..ff/`, criar `index.db`, gravar `FORMAT` por último (temporário, fsync, rename) e sincronizar a pasta de dados, o que o bbolt não faz. Inicialização interrompida deixa pasta não vazia sem `FORMAT`, que cai na regra 2; a mensagem diz para apagar a pasta e rodar de novo.

## Decisões

| # | Decisão | Alternativas | Motivo |
|---|---|---|---|
| 1 | Go 1.27.5, biblioteca padrão e bbolt v1.5.1 | Rust; mais dependências (roteador, XML, SDK no servidor) | SigV4, XML, CRC32, CRC32C, CRC64NVME, TLS e HTTP estão na biblioteca padrão. O protótipo confirmou SigV4 e CRC64NVME só com ela |
| 2 | Índice em bbolt | Pebble; SQLite; metadado em arquivo ao lado do objeto; log próprio com índice em memória | B+tree com cursor ordenado é exatamente a listagem S3. Um arquivo, transação com fsync, `Batch` para agrupar commits. Pebble traz muito mais código; SQLite pede cgo ou uma dependência grande; arquivo ao lado obriga a varrer e ordenar diretório; índice em memória limita o número de objetos pela RAM |
| 3 | Chave do objeto não vira caminho | Espelhar a chave em diretórios, como um gateway POSIX | Ver "O que vai para o disco". Custo: os arquivos não são legíveis sem o blobyard. O formato é documentado e o cabeçalho do segmento permite reconstrução |
| 4 | SHA-256 por bloco de 1 MiB, dentro do segmento | Hash do objeto inteiro; arquivo de hashes ao lado; CRC | Hash do objeto inteiro não verifica Range e só detecta depois de enviar tudo. Arquivo ao lado dobra os fsync. CRC serviria para bitrot, mas SHA-256 tem aceleração por hardware onde há extensão SHA (Apple Silicon, x86-64 recentes) e custa pouco perto do fsync |
| 5 | `tmp/` → fsync → rename → fsync da pasta → commit no índice | Gravar direto no destino; não sincronizar | Tudo em `seg/` é completo e sincronizado; limpar `tmp/` no início é barato. Sem fsync, 200 não significaria dado no disco |
| 6 | Complete de multipart por referência | Concatenar as partes em um arquivo | Atômico, sem regravar dados, sem dobrar o uso de disco durante o Complete |
| 7 | Ordem das versões por sequência persistida | Data e hora | Relógio que recua não reordena versões |
| 8 | Console em listener próprio, API JSON com cookie | SigV4 no navegador; mesmo listener da API S3 | Origem separada: conteúdo enviado por usuário nunca é servido na origem que tem o cookie. O console pode ficar só em `127.0.0.1`. Assinar SigV4 no navegador é mais código e expõe o segredo ao JavaScript |
| 9 | Chave raiz mais chaves extras limitadas a buckets, leitura ou leitura e escrita | Linguagem de políticas IAM | Menor privilégio por aplicação com uma checagem simples. Política IAM é uma linguagem inteira para manter |
| 10 | Testes de compatibilidade em módulo separado, contra o binário | Testes dentro do módulo do produto | O `go.mod` do produto fica com uma dependência. O teste enxerga o que o cliente enxerga |
| 11 | Costura `disk.FS` com simulador de queda | Só registrar a ordem das chamadas; não testar | O simulador perde os dados não sincronizados e derruba em cada passo, em duas variantes: operações de diretório não sincronizadas (criar, renomear, apagar) perdidas e persistidas. Em disco real as duas acontecem; só a segunda pega um unlink feito antes do commit. Registrar ordem só prova os caminhos que alguém lembrou de listar |
| 12 | Sem erasure coding nem réplica na v1 | Vários discos desde o começo | O público é de um servidor. Redundância muda o formato de dados e a operação inteira; entra quando houver pedido real |
| 13 | Checksum `FULL_OBJECT` em multipart por combinação de CRC | Devolver 501; reler o objeto inteiro no Complete | O AWS CLI v2 não roda nesta máquina e pode pedir esse tipo. A função é pura e curta |
| 14 | Sem SigV2 | Implementar | Está obsoleto. Efeito conhecido: `aws s3 presign` do CLI v1 gera SigV2 por padrão em endpoint próprio; o README manda configurar `signature_version = s3v4` |
| 15 | `x-amz-acl` aceito e ignorado; leitura de ACL devolve privado fixo | Recusar com 501 | O Flysystem do Laravel envia ACL em todo upload. Ignorar mantém tudo privado, que é o lado seguro |
| 16 | Metadados em JSON com CRC | Codificação binária | `// ponytail:` JSON custa CPU e espaço com dezenas de milhões de objetos. Saída: codificação binária versionada pelo `FORMAT` |
| 17 | Roteador próprio na API S3, sobre `EscapedPath()` | `http.ServeMux` | O ServeMux do Go 1.27.5 responde 307 de `/b/a//b` para `/b/a/b` e de `/b/a/../c` para `/b/c` (medido). Essas chaves ficariam inacessíveis ou cairiam em outro objeto |
| 18 | Marca de corrompido é informativa | Versão marcada devolve 500 sem ler o disco | Um bloco ruim de 1 MiB não pode tornar ilegível o resto do objeto, disco montado errado não pode condenar objeto bom, e a marca precisa sair quando o segmento volta do backup. Toda leitura já confere os blocos pedidos |
| 19 | Coleta de órfãos decide em uma transação de leitura única, depois de descontar os segmentos em trânsito, e para se houver registro ilegível | Varrer em transações curtas; contagem de referências | Transações curtas perdem a referência que muda de `u/` para `o/`. Contagem de referências é mais estado para manter certo; fica como saída |
| 20 | `FORMAT` gravado por último. Pasta não vazia sem `FORMAT` e `FORMAT` sem `index.db` não iniciam | Inicializar qualquer pasta; recriar índice ausente | Nunca apagar arquivo alheio e nunca tratar dados existentes como órfãos |
| 21 | Erro de commit: nenhum segmento removido, escrita suspensa até reiniciar | Tratar como "nada confirmado" e apagar o segmento novo | O resultado é desconhecido (ver PUT). Depois do erro o estado do bbolt em memória não é confiável para novas escritas |
| 22 | Reserva conta o tamanho declarado do envio | Olhar só o espaço livre antes do corpo | Um PUT de 5 GiB com 1,1 GiB livres encheria o disco e travaria até o DELETE |

## Segurança

- **Assinatura:** comparação em tempo constante; janela de 15 minutos; `host` e todo `x-amz-*` presente têm de estar assinados; `x-amz-content-sha256` obrigatório em autenticação por cabeçalho; região e serviço do escopo conferidos; URL assinada com validade máxima de 7 dias. Parâmetro `x-amz-*` na query de URL assinada entra só no cálculo da assinatura: nunca é tratado como cabeçalho, e checksum vindo dali não é conferido contra o corpo (o SDK JS põe `x-amz-checksum-crc32=AAAAAA==`, o CRC de corpo vazio, em toda URL de PUT). Os que mudariam o objeto (`x-amz-copy-source`, `x-amz-meta-*`, `x-amz-tagging` e os demais que o blobyard não oferece) recebem 501, para não serem ignorados com 200.
- **Credenciais:** sem padrão. A chave raiz vem do ambiente e não é gravada. Segredos das chaves extras ficam em claro no índice, porque o SigV4 exige o segredo para calcular o HMAC; a pasta de dados é criada com modo `0700` e o README diz isso.
- **Autorização:** toda rota passa por `auth` antes do motor. Chave extra só enxerga seus buckets; ListBuckets devolve só os permitidos. Leitura é GET e HEAD; o resto é escrita. CopyObject e UploadPartCopy exigem leitura no bucket de `x-amz-copy-source` e escrita no de destino.
- **Entrada:** o caminho vem de `r.URL.EscapedPath()` e nunca é normalizado nem redirecionado (`a//b`, `a/./b` e `a/../b` são chaves literais); nome de bucket e chave validados em `core`; XML com limite de 4 MiB; DeleteObjects até 1000 chaves; até 10000 partes; PUT simples até 5 GiB; cabeçalhos até 64 KiB; `ReadHeaderTimeout` de 10 s.
- **Disco:** nenhum caminho deriva de entrada do cliente.
- **Console:** cookie `HttpOnly`, `SameSite=Strict` e `Secure` sob TLS; cabeçalho `X-Blobyard-CSRF` exigido em toda alteração; limite de tentativas de login por endereço; `Content-Security-Policy: default-src 'self'`; nenhum recurso externo; nomes de objeto inseridos com `textContent`; download com `attachment` e `nosniff`. Padrão de escuta: `127.0.0.1`.
- **Log:** `slog` em JSON. Nunca registra `Authorization`, segredo nem a query de URL assinada.
- **TLS:** `--tls-cert` e `--tls-key`. Atrás de proxy reverso, o proxy tem de preservar `Host`; cabeçalhos `X-Forwarded-*` não são usados para nada.

## Falhas

| Falha | O que acontece |
|---|---|
| Queda antes do commit no índice | Objeto não existe. Resto em `tmp/` some ao iniciar; segmento órfão some na verificação |
| Queda depois do commit | Objeto íntegro. Segmento antigo não removido vira órfão |
| Envio que deixaria o livre abaixo de `--reserve` | 507 antes de ler o corpo; nada fica em disco. DELETE segue funcionando. `// ponytail:` a conta é por requisição: vários envios grandes ao mesmo tempo ainda podem encher o disco, e aí vale a linha de baixo. Saída: descontar o que falta dos envios em curso |
| Erro de escrita ou de fsync de segmento | A requisição falha, o temporário é apagado, nada é confirmado. Erro de fsync nunca é ignorado nem repetido às cegas |
| Erro no commit do índice | Resultado desconhecido: nenhum segmento é apagado, a requisição recebe 500 e o servidor recusa escritas com 503 até reiniciar. Leituras seguem. A tela de saúde e o `/healthz` mostram o estado |
| Bloco com hash errado, segmento curto ou ausente | A leitura daquele trecho falha sem entregar o conteúdo. A versão é marcada só depois de confirmar, na mesma transação, que ainda existe e ainda referencia o segmento. O resto do objeto segue legível. Segmento restaurado: a leitura volta na hora e a marca sai na verificação seguinte |
| Leitura simultânea a sobrescrita ou DELETE | O segmento some entre a consulta e a abertura: o GET relê o índice e repete com o estado atual; se já enviou parte, corta a conexão. Nunca marca nem devolve 500 |
| Registro do índice com CRC errado | Erro 500 naquela chave, log, entrada na tela de saúde. As outras chaves seguem. A coleta de órfãos não remove nada enquanto houver registro ilegível |
| `FORMAT` presente e `index.db` ausente | Não inicia. `seg/` fica intacta |
| `index.db` antigo restaurado de backup | Os objetos gravados depois do backup não existem no índice e seus segmentos viram órfãos, coletados após 24 horas. Restaure `index.db` e `seg/` do mesmo momento; o README avisa |
| Pasta de dados não vazia e sem `FORMAT` | Não inicia e não toca em nada |
| Relógio recua | Nada muda na ordem das versões. URLs assinadas e a janela de 15 minutos seguem o relógio |
| Dois processos na mesma pasta | O segundo espera 1 s pelo flock e sai com "pasta de dados em uso" |
| Cliente some no meio do upload | Temporário apagado; parte ou objeto não é criado |
| Mesma chave escrita ao mesmo tempo | Vale a ordem de commit no índice. Com versionamento, as duas viram versões |
| SIGTERM | Para de aceitar, espera as requisições em curso por até 30 s, fecha o índice |

Custo medido nesta máquina (`docs/prototipo/fsync`): criar, sincronizar, renomear e sincronizar a pasta leva 6,2 ms por objeto de 64 KiB, contra 0,2 ms sem fsync. No macOS, `os.File.Sync` usa `F_FULLFSYNC` (conferido em `internal/poll/fd_fsync_darwin.go` do Go 1.27.5), e o bbolt chama `Sync` no commit. No Linux o bbolt usa `fdatasync`.

## Configuração

| Flag ou variável | Padrão | Efeito |
|---|---|---|
| `BLOBYARD_ROOT_ACCESS_KEY`, `BLOBYARD_ROOT_SECRET_KEY` | obrigatórias | Chave raiz. Segredo com 16 caracteres ou mais |
| `--data` | obrigatória | Pasta de dados |
| `--listen` | `:9000` | API S3 |
| `--console` | `127.0.0.1:9001` | Console. Vazio desliga |
| `--region` | `us-east-1` | Região aceita na assinatura |
| `--domain` | vazio | Liga o estilo de host virtual: `bucket.<domain>`. Com endpoint por nome (`http://localhost:9000`), os SDKs usam host virtual por padrão: ou se liga `--domain`, ou o cliente força o estilo de caminho |
| `--tls-cert`, `--tls-key` | vazio | HTTPS nos dois listeners |
| `--scrub-interval` | `168h` | Intervalo da verificação. `0` desliga |
| `--reserve` | `1GiB` | Espaço livre que tem de sobrar depois do envio declarado |
| `--upload-expiry` | `168h` | Tempo sem receber parte para abortar um upload multipart, conferido a cada verificação. `0` desliga |

## Console: direção visual e tokens

**Ideia:** pátio de contêineres visto de cima. Aço nos neutros, asfalto nas ruas e cobre só no contêiner escolhido, na ação principal e no foco. Canto vivo em tudo. Deitado é um objeto, com o comprimento pelo tamanho; em pé, uma parte de um envio; empilhado, um andar por versão; com hachura, um objeto com dano.

**Estrutura do console:** sem barra lateral. O caminho (Pátio / bucket / pasta) fica no alto e é o título; ao lado, Chaves e Saúde, com a contagem de alertas. A tabela ocupa a largura toda, com linhas de 36 px. Na borda direita, o pátio em pé (96 px; 44 no celular) é a lista em miniatura: um contêiner por linha, uma moldura no trecho que está na tela, toque para ir até a linha, e o espaço livre no pé. O objeto abre numa gaveta pela direita, com link assinado, versões e integridade. Estados vazios dizem o próximo passo e mostram o comando equivalente do AWS CLI.

**Estrutura da página:** a primeira dobra é o pátio. Três quadras (A, como guarda; B, console; C, link assinado) separadas por duas ruas em pé, e a rua do título cruza a tela. No celular vem uma quadra por vez, com a linha de leitura presa ao pé. Os contêineres são objetos, partes e versões lidos de um blobyard de verdade por `qa/record.mjs`.

**Tecnologia:** HTML, CSS e JavaScript em módulos ES, sem build e sem framework, embutidos com `go:embed`. A letra National Park vai junto no binário; nenhuma requisição externa.

| Arquivo | O que tem |
|---|---|
| `internal/console/web/yard.css` | tokens, letra, controles, contêiner e rua; `site/yard.css` é cópia byte a byte, conferida por `qa/site.mjs` |
| `internal/console/web/app.css` | casca, tabela, pátio em pé, gaveta, saúde e estados do console |
| `site/site.css` | composição da página |
| `docs/design-system.html` | tudo isso funcionando, carregado dos mesmos arquivos |

Os valores ficam só no `yard.css`. Os papéis:

| Token | Claro | Escuro | Uso |
|---|---|---|---|
| `--ground`, `--surface` | `#DCE1E5`, `#F3F5F7` | `#111417`, `#1A1F24` | chão e folha |
| `--text`, `--text-soft` | `#1B1F23`, `#47525C` | `#E6E9EC`, `#A3ADB7` | texto; o suave também contorna campo e botão |
| `--accent`, `--on-accent` | `#A8400C`, `#FFFFFF` | `#F08A4B`, `#111417` | cobre e o texto sobre ele |
| `--steel`, `--rib` | `#47525C`, `#596571` | `#A3ADB7`, `#8B96A1` | teto e nervura do contêiner |
| `--road`, `--paint` | `#1B1F23`, `#FFFFFF` | `#2C333B`, `#E6E9EC` | rua e tinta |
| `--line`, `--mark` | `#596571`, `#FFFFFF` | `#2C333B`, `#2C333B` | sombra, divisa e vaga pintada; nunca texto |
| `--drop` | 220 ms | 220 ms | chegada do contêiner; some com `prefers-reduced-motion` |

`node qa/contrast.mjs` lê os tokens do `yard.css` e confere 44 pares em AA nos dois temas.

**Teclado:** ordem de tabulação segue a leitura; `Enter` abre; `Delete` pede confirmação em diálogo com foco preso e `Esc` para sair; foco sempre visível; alvo mínimo de 32 px, e de 44 no celular; regiões com rótulo e avisos em `aria-live`.

O pátio em pé do console repete a tabela e por isso fica fora da leitura de tela e do Tab. Na página, cada quadra é uma parada do Tab e as setas andam entre os contêineres.

## O que o protótipo mostrou

`docs/prototipo/clientes` é descartável e não entra no produto. Rodado em 2026-12-22 com aws-sdk-go-v2 v1.51.2 (s3 v1.119.3) e aws-cli 1.46.3 (botocore 1.43.62), servidor só com a biblioteca padrão:

- Assinatura de cabeçalho e de URL assinada conferidas para os dois clientes, em HTTP e HTTPS; URL adulterada recusada.
- Em HTTP os dois clientes mandam SHA-256 literal e checksum em cabeçalho (`x-amz-checksum-crc32`). Em HTTPS mandam `STREAMING-UNSIGNED-PAYLOAD-TRAILER` com o checksum em trailer; o CLI ainda usa `Transfer-Encoding: chunked`. Quem testa só em HTTP não exercita o caminho usado com TLS.
- CRC64NVME sai de `crc64.MakeTable(0x9a6c9329ac4bc9b5)`: valor de referência `ae8b14860a799888` confere, e os dois clientes aceitaram.
- Multipart: os dois mandam `x-amz-checksum-algorithm: CRC32` no Create, sem tipo, e checksum por parte. O Complete só traz `ChecksumCRC32` quando o UploadPart devolve o checksum.
- O SDK Go só calcula checksum por padrão quando a configuração vem de `config.LoadDefaultConfig`. Os testes têm de montar o cliente assim, como um usuário faria.
- `aws s3 presign` do CLI v1 em endpoint HTTP gerou URL SigV2. Com `signature_version = s3v4` gerou SigV4 e funcionou.
- O SDK Go recusa, no cliente, corpo não rebobinável em HTTP sem TLS. É limite do SDK, não do servidor.
- O SDK avisa "Response has no supported checksum" no GET quando o servidor não devolve checksum: daí o critério 20.

Não exercitado no protótipo: assinatura de pedaços (`STREAMING-AWS4-HMAC-SHA256-PAYLOAD`), SDK JS, SDK PHP, AWS CLI v2.

## O que a revisão do plano mediu

Em 2026-12-22, nesta máquina, em pasta temporária (comandos em `docs/decisoes.md`):

- `http.ServeMux` do Go 1.27.5: `/b/a//b`, `/b/a/./b` e `/b/a/../c` recebem 307 para o caminho limpo. `/b/a%2F..%2Fc` passa.
- `@aws-sdk/s3-request-presigner` 3.1196.0: a URL de PUT traz `x-amz-checksum-crc32=AAAAAA==`, `x-amz-sdk-checksum-algorithm=CRC32`, `X-Amz-Content-Sha256` e `x-id` na query, com `X-Amz-SignedHeaders=host`. A de GET traz `x-amz-checksum-mode`.
- `@aws-sdk/client-s3` 3.1196.0 envia a chave `a/../k//x/./y` sem normalizar. Com endpoint `http://localhost:PORTA` e bucket de nome válido usa host virtual (`<bucket>.localhost`); com endpoint por IP usa estilo de caminho.
- `<bucket>.localhost` resolve para `::1` e `127.0.0.1`, nessa ordem. Com o servidor escutando só em `127.0.0.1`, Python (`urllib`), `curl`, Node (`fetch`) e PHP (`file_get_contents`) caem para `127.0.0.1` e conectam. Não é preciso escutar em `::1`.
- bbolt v1.5.1: `DefaultOptions.Timeout` é 0 e o laço de `flock` só desiste com `Timeout` diferente de zero (`bolt_unix.go`); `writeMeta` grava a meta e depois chama `fdatasync` (`tx.go`).
- `zsh`: `VEZ="echo oi"; $VEZ x` falha com "command not found" e saída 127.
