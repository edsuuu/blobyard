# blobyard: decisões

Decisões tomadas sem aprovação humana, com o motivo. As de arquitetura estão em `docs/arquitetura.md`, seção "Decisões"; aqui ficam as de produto, de processo e as evidências.

## 2026-12-22, planejamento

1. **Público da v1 é o servidor único.** Sem redundância, cluster ou IAM. O objetivo do programa fala em "quem hospeda os próprios arquivos"; o que diferencia o blobyard tem de ser provado por critério, não por lista de recursos.
2. **Posicionamento só com o que cada projeto publica.** Estado do MinIO e das alternativas conferido nas páginas dos projetos em 2026-12-22 (`docs/objetivo.md`). Nenhuma alternativa foi executada; nenhuma frase compara desempenho, segurança ou maturidade. Comentários de leitores e blogs de terceiros ficaram de fora.
3. **Quatro clientes oficiais:** SDK Go v2, AWS CLI, SDK JavaScript v3 e SDK PHP v3. Go e CLI porque são os que rodam em todo teste; JS porque assina e envia de outro jeito; PHP porque é o caminho do Laravel. Java, .NET e Rust ficam para a comunidade.
4. **AWS CLI v1 nesta máquina, v2 no CI.** O v2 não vem de registro de pacotes e instalar programa no sistema está fora das regras. O v1 (`awscli` 1.46.3 no PyPI) é cliente oficial e roda em venv dentro do projeto. `AWS_BIN` troca o binário.
5. **Chaves extras com escopo entram na v1**, mesmo sem estar na linha do programa: uma chave raiz compartilhada por todas as aplicações é um risco que o público-alvo não deveria ter de aceitar. Sem linguagem de política.
6. **ListObjects (V1) e ACL fixa entram**, porque clientes comuns dependem deles (s3cmd lista em V1; o Flysystem manda ACL). Custo pequeno sobre o que já existe.
7. **`FULL_OBJECT` em multipart entra**, por risco: o AWS CLI v2 não roda aqui e pode pedir esse tipo. Ver decisão 13 da arquitetura.
8. **CORS, bucket público e métricas ficam fora**, mesmo sendo pedidos comuns. São os três primeiros itens das próximas versões.
9. **Protótipo guardado em `docs/prototipo/`** como evidência reproduzível, em módulos Go próprios para não entrar na build do produto.
10. **Mídia gravada com Chrome sem interface** pelo protocolo de depuração, com Node 24 e `ffmpeg`, sem dependência nova e sem abrir janela na tela do dono.
11. **Console e página sem fonte da web.** O binário não faz requisição externa.

## 2026-12-22, revisão do plano reprovado

A primeira versão do plano foi reprovada com 16 pontos. Cada um foi conferido contra os documentos e, onde dava, medido nesta máquina. Quinze procedem inteiros e um procede em parte. As correções estão em `docs/objetivo.md`, `docs/arquitetura.md` e `docs/plano.md`.

| # | Ponto | Resultado | Onde ficou |
|---|---|---|---|
| 1 | Coleta de órfãos apaga dado confirmado (Complete durante a coleta, índice ausente, registro ilegível) | Procede | Arquitetura, "Verificação" e "Início", decisões 19 e 20; critério 24; T1, T3, T5 |
| 2 | Primeiro início apaga `tmp/` alheio | Procede | Arquitetura, "Início"; critério 1; T1 |
| 3 | Cópia fura o isolamento da chave restrita | Procede | Arquitetura, "Segurança"; critério 7; T5 e T6 |
| 4 | Marca de corrompido permanente e contraditória com o teste | Procede | Arquitetura, GET e decisão 18; critério 23; T3 |
| 5 | Leitura simultânea a sobrescrita vira falsa corrupção | Procede | Arquitetura, GET passo 5; critério 23; T3 |
| 6 | Simulador de queda aprova ordem errada | Procede | Arquitetura, decisão 11; critério 21; T3 e T5 |
| 7 | Erro no commit do índice é ambíguo | Procede (conferido em `tx.go` do bbolt v1.5.1) | Arquitetura, PUT e decisão 21; T3 |
| 8 | Segundo processo fica parado no flock; pasta de dados não é sincronizada depois de criar `FORMAT` e `index.db` | Procede (conferido em `db.go` e `bolt_unix.go`) | Arquitetura, "Início"; critério 1; T1 |
| 9 | T6 e T7 colidem na porta do console | Procede | Plano, regras globais, T1 e T6 |
| 10 | T2 e T3 precisam de arquivos sem dono | Procede | Plano, tabela de pares, T1, T2 e T3 |
| 11 | URL assinada de PUT do SDK JS traz checksum de corpo vazio | Procede (reproduzido) | Arquitetura, "Segurança"; critério 6; T2 |
| 12 | Chaves com `//`, `/./` e `/../` | Procede (reproduzido) | Arquitetura, decisão 17; critério 10; T1, T4 e T7 |
| 13 | `aws-chunked` gravado em `Content-Encoding` | Procede | Arquitetura, PUT passo 2; critério 9; T2 |
| 14 | Host virtual sem prova para CLI, JS e PHP | Procede em parte | Critério 3; T7. Ver rejeição 1 |
| 15 | Provas não rodam no zsh | Procede (reproduzido) | Plano, regras globais e todas as provas |
| 16 | Reserva só olha o espaço livre antes do corpo | Procede | Arquitetura, PUT passo 1 e decisão 22; critério 24; T3 e T5 |

### Rejeitado

1. **Servidor de teste escutando em `::1` (ponto 14).** A revisão dizia que `b.localhost` resolve para `::1` e que por isso o servidor teria de escutar ali. Medido: o nome resolve para `::1` e `127.0.0.1`, e com o servidor só em `127.0.0.1` Python, `curl`, Node e PHP conectam, porque tentam o endereço seguinte. Escutar em `::1` sairia da regra de portas (`127.0.0.1`, 4160 a 4169) sem ganho. A cobertura pedida entrou em T7; onde o nome não resolver, a matriz diz "não executado".

### Aceito com outra forma

2. **Ponto 15:** das duas saídas oferecidas, ficou o caminho completo em cada prova, não a função `vez()`. A prova roda como está escrita, sem depender de algo definido antes no shell.
3. **Ponto 5:** a nova tentativa do GET tem limite de 8 e depois devolve 503 `SlowDown`, em vez de repetir sem limite. Cada volta exige outra sobrescrita confirmada no intervalo de microssegundos entre consultar e abrir, então o limite não deve ser atingido; se for, o cliente recebe erro que os SDKs repetem sozinhos, e não 500.
4. **Ponto 3:** o teste de caixa-preta da cópia com chave restrita fica em `TestChaves` (T6), não em `TestCopia` (T5). Antes do console não há como criar chave extra por fora; T5 testa a mesma regra por dentro, em `internal/s3api/copy_test.go`, com a chave gravada direto no índice.
5. **Pontos 10 e 13:** `internal/s3api/object.go` ficou com T3. Para T2 não precisar dele, a retirada de `aws-chunked` e a leitura de trailers acontecem em `internal/s3api/auth.go`, antes de o handler ver a requisição. `bucket.go` (ListBuckets filtrado) ficou com T2.
6. **Ponto 4:** quem limpa a marca é só a verificação. O GET não limpa: uma leitura com Range não prova que a versão inteira está boa.

### Além do pedido

7. **Segmentos em trânsito (ponto 1).** Releitura em transação única não cobre o processo que fica parado mais de 24 horas entre o `rename` e o commit (máquina suspensa). O motor mantém em memória os segmentos renomeados e ainda não confirmados, e a coleta os descarta antes de abrir a transação.
8. **`FORMAT` gravado por último (pontos 1 e 2).** Assim `FORMAT` presente quer dizer pasta completa, e `FORMAT` sem `index.db` só pode ser índice perdido. Inicialização interrompida cai em "pasta não vazia sem `FORMAT`", com mensagem que manda apagar e repetir.
9. **`.DS_Store` tolerado junto com `lost+found` (ponto 2).** No macOS o Finder cria o arquivo ao abrir a pasta, e o passo a passo do README falharia em pasta recém-criada.
10. **Momento da verificação.** O plano dizia "a cada `--scrub-interval`" sem dizer a partir de quando. Com o padrão de 168 horas, um servidor reiniciado toda semana nunca verificaria. Agora vale a data da última verificação concluída, guardada no índice.
11. **Teto da reserva (ponto 16).** A conta é por requisição. Envios grandes simultâneos ainda podem encher o disco; fica marcado com `ponytail:` e listado nos limites do README.
12. **Esforço e modelo.** T3 passou a `xhigh` (recebeu coleta, marca, leitura concorrente, erro de commit e as duas variantes do simulador). T5 passou de sonnet a opus: o Complete é o cenário de perda de dados do ponto 1 e a cópia é o furo de autorização do ponto 3.

### Evidência da revisão

Comandos executados em 2026-12-22, macOS ARM64, em `mktemp -d /private/tmp/blobyard-XXXXXX`:

- `go run` de um programa de 20 linhas com `http.NewServeMux` e `httptest`: `/b/a//b`, `/b/a/./b` e `/b/a/../c` devolvem 307; `/b/a%2F..%2Fc` devolve 200.
- `npm install --save-exact @aws-sdk/client-s3@3.1196.0 @aws-sdk/s3-request-presigner@3.1196.0` e `getSignedUrl` de PutObject: query com `x-amz-checksum-crc32=AAAAAA==` e `x-amz-sdk-checksum-algorithm`. O mesmo script, com um servidor `node:http` em `127.0.0.1:4160`: o SDK envia `a/../k//x/./y` sem normalizar e, com endpoint `http://localhost:4160`, usa `blobyard-teste.localhost:4160` e conecta.
- Servidor Python em `127.0.0.1:4160` e requisição a `http://b.localhost:4160/` por `urllib`, `curl`, `node -e fetch` e `php -r file_get_contents`: os quatro receberam 200. `getaddrinfo("b.localhost")` devolveu `::1` e `127.0.0.1`.
- Leitura de `go.etcd.io/bbolt@v1.5.1` no cache de módulos: `db.go` (`Timeout: 0` em `DefaultOptions`), `bolt_unix.go` (laço de `flock`), `tx.go` (`writeMeta`).
- `zsh -c 'VEZ="echo oi"; $VEZ pesado 3 x'`: "command not found: echo oi", saída 127.

Não foi testado na revisão: SDK PHP em host virtual, AWS CLI em host virtual, o comportamento de cada cliente com chaves `a/../b` além do SDK JS. T7 mede e registra.

## 2026-12-22, T1 (fio de ponta a ponta)

1. **O que ainda não existe devolve 501, nunca 200.** O roteador recusa parâmetro de query que a rota não conhece, e `internal/s3api/object.go` lista os cabeçalhos que mudam o resultado (`If-None-Match`, `Range`, `x-amz-copy-source` e outros). Ignorá-los sobrescreveria objeto que o cliente quis preservar ou gravaria objeto vazio no lugar de uma cópia. Quem implementar cada um tira da lista. `x-id` e `x-amz-*` na query passam, porque os SDKs os põem sozinhos.
2. **`Range` faz falta antes de T4.** `TestCorrupcao`, de T3, pede Range por HTTP, mas o plano só o cria em T4. T3 precisa tirar `Range` de `unsupportedHeaders` e ligar a faixa em `getObject`; `blob.Reader.Block` já lê qualquer bloco sem passar pelos anteriores.
3. **ListObjectsV2 sem paginação devolve tudo.** `max-keys`, `start-after` e `continuation-token` dão 501 até T4. Cortar em 1000 sem token esconderia objetos.
4. **`index.db` vazio conta como ausente.** O bbolt cria um índice novo sobre arquivo de zero byte, e a coleta de órfãos apagaria `seg/` depois.
5. **`tmp/` ausente com `FORMAT` presente é recriada.** Ferramenta de backup que pula pasta vazia não pode impedir a restauração.
6. **Leitura do corpo não usa `io.ReadFull`.** Ele devolve `io.ErrUnexpectedEOF` tanto no fim normal do corpo quanto quando o cliente some no meio, e o segmento cortado passaria por inteiro. O teste `TestFailedWriteLeavesNothing` reprovou a primeira versão.
7. **Início dos dados do segmento contado pelo fim do arquivo.** O índice sabe o tamanho; o cabeçalho não precisa ser lido e arquivo de tamanho errado tira os blocos do lugar, o que o hash reprova.
8. **Espera do lote do bbolt em 1 ms.** Medido em `store.Put` de 64 KiB, 300 repetições, duas rodadas, `GOMAXPROCS=2`, com outros times usando a máquina: um escritor, 13,5 ms com 1 ms de espera e de 24 a 26 ms com o padrão de 10 ms; oito escritores, 8,2 a 8,5 ms nos dois casos.
9. **`URI-encode` fica em `sigv4.Encode`**, e a listagem com `encoding-type=url` usa a mesma função. O plano punha `encoding-type` em `core/list.go`; seria a mesma função escrita duas vezes.
10. **A pasta de dados abre antes da porta.** Um segundo `blobyard serve` igual ao primeiro recebe "pasta de dados em uso", e não "porta em uso".
11. **`x-amz-content-sha256` ausente e assinatura SigV2 devolvem `AuthorizationHeaderMalformed`** com a explicação na mensagem. Os códigos que a AWS usa para isso não estão na lista da v1.
12. **Commits sem coautor**, como manda a skill `style-edsu`. Ela também pede branch e aprovação a cada commit; aqui valeu a ordem da tarefa de commitar localmente, e o repositório já trabalhava em `main`.

## 2026-12-22, T2 (autenticação)

1. **Vetores da AWS conferidos em outro endereço.** As páginas de assinatura saíram de `AmazonS3/latest/API/` para `AmazonS3/latest/developerguide/` (`sigv4-streaming`, `sigv4-streaming-trailers`, `sigv4-query-string-auth`; há versão `.md`). Os valores dos testes foram copiados de lá, e o tamanho dos dois corpos bate com o `Content-Length` da página. Nenhum cliente oficial usado aqui envia `STREAMING-AWS4-HMAC-SHA256-PAYLOAD` nem a variante com trailer: a prova desses dois modos é só o vetor e o assinador do teste.
2. **Parâmetro `x-amz-*` da query que mudaria o objeto recebe 501.** O plano manda nunca tratá-lo como cabeçalho. Só que o SDK JS move cabeçalhos para a query da URL assinada: ignorar `x-amz-copy-source` gravaria um objeto vazio no lugar da cópia, e ignorar `x-amz-meta-*` perderia o metadado, os dois com 200. O checksum da query segue ignorado, porque o SDK JS o põe em toda URL de PUT. Quem precisa de metadado em URL assinada manda como cabeçalho assinado (`unhoistableHeaders` no SDK JS, coberto por `compat/js/fumaca.mjs`). T5, ao tirar `X-Amz-Copy-Source` de `unsupportedHeaders`, tem de manter a recusa na query: `TestPresignedURL` cobra isso.
3. **Checksum de algoritmo desconhecido recebe 501.** O SDK Go já oferece SHA512, MD5 e XXHASH; aceitar calado faria o cliente acreditar que o blobyard conferiu.
4. **O trailer tem de ser exatamente o anunciado em `x-amz-trailer`.** Faltando, sobrando ou trocado, `IncompleteBody`. No modo sem assinatura de pedaço, o anúncio é a única parte assinada.
5. **O envio é cortado assim que passa de `x-amz-decoded-content-length`.** Em `aws-chunked` o `Content-Length` não limita o conteúdo, e a reserva de disco de T3 usa o tamanho declarado.
6. **URL SigV2 recebe `AuthorizationQueryParametersError` com a instrução `signature_version = s3v4`**, e não "requisição sem assinatura". É o que o AWS CLI v1 gera por padrão.
7. **Chave extra `rw` cria e apaga os buckets da própria lista.** Segue a regra "o resto é escrita". ListBuckets vale para qualquer chave e filtra pela mesma `auth.Authorize`.
8. **O segredo da chave extra é sorteado, nunca escolhido.** `auth.Create` devolve o segredo; `List` também o traz, porque o SigV4 exige guardá-lo. O console (T6) não pode repassá-lo depois da criação.
9. **`compat/cli/env.sh` compila antes de rodar.** A prova de T2 chama `auth.sh` direto e pegaria um `bin/blobyard` antigo.
10. **`composer.lock` resolvido para PHP 8.2**, o mínimo do SDK. Resolvido no PHP 8.4 desta máquina, ele travava uma versão do Symfony que não instala em 8.2 e 8.3.
11. **Criar e revogar chave passa por `index.Batch`.** A suspensão de escrita depois de erro de commit, que T3 pôs ali, vale também para as chaves.
12. **A assinatura é conferida com três formas de limpar espaço em cabeçalho.** Os clientes oficiais discordam: o SDK Go junta só o espaço comum e apara qualquer um nas pontas; o SDK PHP mexe só em espaço ASCII; o AWS CLI junta e apara qualquer espaço Unicode. Com uma forma só, algum deles recebe 403 em `Content-Disposition` com U+202F, que o macOS em inglês põe no nome da captura de tela. O blobyard tenta as três (`spaceRules`) e grava sempre o cabeçalho que chegou.

## 2026-12-22, T3 (durabilidade e integridade)

1. **A suspensão de escrita mora em `index.Batch`, não no motor.** O plano pedia um campo não exportado em `store`. As chaves extras de T2 gravam direto no índice e escapariam. O ponto de injeção dos testes é o campo `Index.Commit`, exportado porque `store`, `s3api` e `scrub` o usam em seus testes.
2. **A coleta lê o índice por `index.DurableView`.** Quando o `fsync` da meta falha, o bbolt já mostra a transação nova a quem lê. Uma coleta feita nesse instante apagaria o segmento antigo, que é o que o índice pode citar depois de reiniciar. `DurableView` espera o commit em curso e recusa se ele falhou.
3. **Erro de commit também mantém o segmento novo no conjunto em trânsito.** A coleta fica proibida de tocar nele até reiniciar.
4. **A coleta de órfãos fica em `store/scrub.go`, e `internal/scrub` só agenda e conta.** Ela precisa do conjunto em trânsito, que é interno ao motor. `recover.go` e `inflight.go`, previstos no plano, não foram criados: são uma função e um `sync.Map`.
5. **Dano é segmento ausente, truncado, com hash errado ou `EIO`.** Falta de descritor (`EMFILE`) e de permissão devolvem 500 sem marcar: a versão está inteira.
6. **Marca e verificação comparam a lista de segmentos, não só a sequência.** Bucket apagado e recriado recomeça a sequência, e a marca cairia na versão errada.
7. **`Range` entrou aqui.** `bytes=a-b`, `a-` e `-n` devolvem 206; faixa impossível, 416 com `Content-Range: bytes */N`. Mais de uma faixa ou sintaxe errada devolve o objeto inteiro com 200, como permite a RFC 9110. HEAD segue a mesma regra. T4 não precisa refazer.
8. **`If-Range` faz o `Range` ser ignorado.** A resposta é o objeto inteiro com 200, sempre correta. Avaliar a condição fica para T4, junto das outras condicionais.
9. **Nova tentativa do GET: teto de 8, medido.** Com uma tentativa só, `TestLeituraConcorrente` perdeu a corrida de 1 a 3 vezes em cada rodada, com 3.200 a 4.600 leituras inteiras. Com oito, nenhuma vez. O teste exige zero.
10. **`--reserve` aceita bytes ou `KiB`, `MiB`, `GiB` e `TiB`.** `1G` e `1GB` são recusados: não dá para saber se valem 1000 ou 1024.
11. **Verificação que falha só se repete depois do intervalo.** Conferir a cada minuto faria um erro permanente reler o disco inteiro sem parar. Pânico do bbolt com página estragada vira erro no log e não derruba o servidor.
12. **Pasta de dados que já existe também tem a pasta-mãe sincronizada.** Se a sincronização falhar, só avisa: a pasta pode ser utilizável por quem não lê a mãe.
13. **Pastas de `seg/` que faltam são recriadas ao abrir.** Vale para o mesmo backup que perde `tmp/` vazia; sem isso, todo PUT daquele prefixo falharia.

Limites conhecidos:

- O simulador cobre os segmentos. O índice é o bbolt real, e a durabilidade dele não é posta à prova aqui. `kill -9` não simula falta de energia: o que o sistema já recebeu continua no cache.
- Durante a leitura do índice pela coleta, se o bbolt precisar aumentar o mapa do arquivo, as requisições esperam a leitura acabar. Está em um comentário `ponytail:` em `store/scrub.go`. O tempo não foi medido em índice grande.

Conferência dos testes: 17 defeitos postos de propósito em uma cópia do código, um por vez. Na primeira rodada 15 foram pegos. Escaparam a coleta em uma transação por bucket e o GET sem nova tentativa; os dois testes foram reforçados e passaram a pegá-los.

## Evidência do protótipo

Comandos executados em 2026-12-22, macOS ARM64, Go 1.27.5:

```
cd docs/prototipo/clientes && go build -o proto . && ./proto <pasta temporária> <venv>/bin/aws
cd docs/prototipo/fsync && go run . <pasta temporária>
```

Resultado resumido (detalhe em `docs/arquitetura.md`, "O que o protótipo mostrou"):

- aws-sdk-go-v2 v1.51.2 e aws-cli 1.46.3: criar bucket, PutObject, GetObject com comparação, URL assinada de GET e PUT, multipart de 12 MiB e de 20 MiB, checksum CRC32, SHA-256 e CRC64NVME, em HTTP e HTTPS: todos aceitos pelo servidor de biblioteca padrão. URL assinada adulterada: 403.
- Única falha: PutObject do SDK Go com corpo não rebobinável em HTTP, recusado pelo próprio SDK antes de enviar.
- `aws s3 presign` sem configuração, em endpoint HTTP: URL sem `X-Amz-Algorithm` (SigV2). Com `signature_version = s3v4`: 200 pelo `curl`.
- `crc64nvme("123456789") = ae8b14860a799888`, igual à referência.
- fsync: 6,17 ms por objeto de 64 KiB com fsync de arquivo e de pasta; 0,22 ms sem.

Não foi testado no protótipo: assinatura de pedaços, SDK JS, SDK PHP, AWS CLI v2, estilo de host virtual, qualquer coisa em Linux.

## Dependem do dono

- Instalar o AWS CLI v2 (`brew install awscli`) se quiser a matriz com ele antes da publicação.
- Ligar o Docker se quiser a suíte rodando em Linux antes da publicação.
- Criar o repositório `edsuuu/blobyard`, ativar o GitHub Pages e o relato privado de vulnerabilidade.
- Renomear o repositório no GitHub para `blobyard` antes de publicar: os links do código já usam o nome novo.

## 2026-12-23, T4 (listagem, versionamento e semântica de objeto)

1. **`versionId` é a sequência em 16 dígitos hexadecimais, ou `null`.** O `NextVersionIdMarker` é sempre a sequência, inclusive para a versão `null`: quem pagina apagando o que recebeu (é assim que se esvazia um bucket versionado) continua de onde parou mesmo com o marcador já apagado.
2. **`x-amz-version-id` não vai para a versão `null`**, salvo quando o cliente a pede pelo nome ou quando o DELETE cria um marcador `null`. A AWS devolve `null` também no GET e no HEAD de bucket versionado; para isso o GET teria de ler o bucket a cada vez, e nenhum critério depende do cabeçalho.
3. **DeleteObjects é uma transação só**, com um `fsync` para o lote inteiro. Registro ilegível e chave inválida viram erro daquela chave; qualquer outra falha desfaz o lote. `DeleteObject` é o mesmo caminho com um alvo.
4. **O que é condicional e o blobyard não oferece recebe 501**: `If-Match` em PUT e em DELETE, `If-None-Match` diferente de `*` em PUT, `x-amz-if-match-*` e `ETag`, `LastModifiedTime` ou `Size` dentro do DeleteObjects. Ignorar apagaria ou sobrescreveria o que o cliente pediu para preservar.
5. **`PutObjectAcl` e `PutBucketAcl` continuam 501.** A ACL só é aceita no cabeçalho do PUT. Efeito conhecido: `Storage::setVisibility` do Laravel falha; vai para os limites do README.
6. **Checksum só na resposta do objeto inteiro.** Em 206 o valor guardado não confere com o pedaço e o SDK recusaria a resposta. O tipo devolvido é `FULL_OBJECT`; a T5 precisa devolver `COMPOSITE` para o checksum composto do multipart.
7. **`version-id-marker` e `versionId` desconhecidos.** DELETE de versão que não existe devolve 204; GET e HEAD devolvem `NoSuchVersion`, também quando o id tem formato estranho.
8. **`If-Range` passa a ser avaliado**, por ETag ou pela data exata; se não bater, o `Range` é ignorado.
9. **`Objects` e `Bytes` do bucket contam versões e marcadores**, não chaves visíveis. O console (T6) precisa rotular assim.
10. **A versão `null` é procurada varrendo as versões da chave.** Só pesa com o versionamento suspenso e milhares de versões da mesma chave; há um comentário `ponytail:` em `index/objects.go`.

Mudanças para as próximas tarefas: `store.Head`, `store.Get` e `store.Delete` recebem o `versionID` e podem devolver um marcador de exclusão (`Version.Marker`); a cópia da T5 tem de recusá-lo como origem.

Não testado: AWS CLI v2, Linux, e as operações novas pelos SDKs JS e PHP (ficam para a matriz da T7). Não medido: listagem de um bucket com muitas chaves apagadas, que visita cada uma.

## 2026-12-23, T5 (multipart e cópia)

1. **Registro de `u/` começa pela chave do objeto**, e não pelo `uploadId` como dizia a arquitetura. Assim ListMultipartUploads usa o mesmo `core.List` das outras listagens, com prefixo, delimitador e paginação, sem carregar os envios na memória. Toda operação que traz `uploadId` traz também a chave.
2. **`store/copy.go`, `scrub/uploads.go` e `core/etag.go`, previstos no plano, não existem.** A cópia é `store.Get` seguido de `store.Put`; no motor bastou `Reader.Read`. A expiração é uma chamada em `scrub.verify`. O ETag ficou em `core/checksum.go`, com os algoritmos que `s3api` também usa.
3. **O servidor calcula o checksum da parte quando o cliente não o manda.** Sem isso o Complete não teria como montar o checksum prometido no Create. Envio criado sem algoritmo termina sem checksum de objeto, como já acontece no PUT simples; a AWS aplicaria CRC64NVME.
4. **O tipo do checksum sai do próprio valor:** só o composto termina em `-N`, e o base64 não tem hífen. O registro da versão não ganhou campo novo.
5. **Os `x-amz-checksum-*` do Complete são do objeto, não do XML.** Saem dos cabeçalhos antes de o corpo ser conferido. Algoritmo ou tipo diferente do combinado no Create recebe `InvalidRequest`: não haveria com o que comparar.
6. **Permissão da cópia vem antes do motor.** `AccessDenied` sai também para bucket ou chave que não existe, para a chave restrita não descobrir nomes. O bucket de origem passa por `core.ValidateBucketName` antes de `auth.Authorize`, que trata nome vazio como o serviço inteiro.
7. **Marcador de exclusão não é origem:** `NoSuchKey` sem versão e `InvalidRequest` com a versão do marcador.
8. **A faixa de `x-amz-copy-source-range` tem de caber inteira.** O `Range` do GET corta no fim do objeto; numa parte, isso gravaria menos do que o cliente pediu.
9. **Copiar um objeto sobre ele mesmo sem mudar nada é aceito.** A AWS recusa. O resultado aqui é o mesmo objeto regravado.
10. **Sem `x-amz-checksum-algorithm`, a cópia usa o algoritmo da origem**, calculado sobre o conteúdo inteiro. A cópia de um objeto em partes vira um segmento só, com ETag de MD5 simples.
11. **"Parado" conta da última parte recebida**, não da criação. A idade é conferida de novo dentro da transação que aborta.
12. **Abortar funciona com registro de parte ilegível.** O segmento dela vira órfão, e a coleta, que para diante de registro ilegível, volta a andar. Esse envio não expira sozinho: o log pede para abortar à mão.
13. **O simulador de queda ganhou um passo dentro da transação.** Antes, uma queda durante a função do commit ainda era gravada pelo bbolt, e apagar segmento antes do commit do Complete passava despercebido. O conferidor também passou a comparar segmento por segmento o disco com o índice, contando as partes de envio aberto, e a repetir a operação que a queda interrompeu.

Conferência dos testes: 14 defeitos postos de propósito em uma cópia do código, um por vez, e todos pegos. Dois testes foram reforçados no caminho: o de queda não via segmento apagado antes do commit (item 13), e o das 50 conclusões com a coleta rodando não via uma coleta que ignorasse `u/`; agora cada volta espera uma coleta inteira com o envio aberto.

Limites conhecidos:

- `GET` e `HEAD` com `partNumber`, e GetObjectAttributes, seguem 501.
- O AWS CLI v2, ao copiar entre buckets um objeto acima de 8 MiB, consulta as tags da origem (`GetObjectTagging`). O primeiro CI provou que o `mv` falhava com 501. Como o blobyard recusa gravar tags, nenhum objeto tem: a leitura passou a devolver a lista vazia, e a gravação segue 501.
- CopyObject e UploadPartCopy só respondem no fim da cópia. A AWS manda espaços em branco para manter a conexão; aqui, uma cópia de vários GiB em disco lento pode passar do tempo limite do cliente. Não medido.

Não testado: SDKs JS e PHP em multipart e cópia (matriz da T7), Linux e Complete com milhares de partes.

## 2026-12-23, T6 (console web)

1. **A direção visual veio de `docs/arquitetura.md` e do padrão de design do programa.** Não foram buscadas referências externas em HTML. O desenho desta tarefa foi trocado pelo pátio de contêineres: veja a seção "mudança de nome".
2. **Fonte do sistema dentro do produto**, sem fonte da web, como a arquitetura pede. A fonte de título em WOFF2 fica para o site (T8).
3. **Dois tokens mudaram.** `--borda-forte` passou de `#8A949E` para `#737D88` no claro e de `#6B7682` para `#76818D` no escuro, para o contorno dos controles ter 3:1 também sobre o fundo e o metal. Entraram `--metal`, `--metal-luz`, `--t4` e `--alvo`. `node qa/contraste.mjs` confere os pares dos dois temas.
4. **Restaurar uma versão regrava o conteúdo como a versão mais nova**, no servidor, com os mesmos cabeçalhos, metadados e algoritmo de checksum. A antiga continua onde está. Com o versionamento suspenso, essa gravação substitui de vez a versão sem id (`null`), mesmo que ela não seja a atual; por isso o console pede confirmação antes, a não ser que a restaurada seja a própria `null`.
5. **"Mostrar versões" lista todas as versões e marcadores da pasta**, não só de um objeto.
6. **O envio pelo console é um PUT único, até 5 GiB, com crc64nvme.** Acima disso, AWS CLI ou SDK.
7. **O link assinado é só de leitura, com o endereço da API editável.** O padrão é o mesmo nome do console com a porta da API; atrás de um proxy, a pessoa troca.
8. **Cinco senhas erradas travam o endereço por 1 minuto.** A conferência e a contagem acontecem sob a mesma trava, senão tentativas em paralelo passavam todas. Atrás de um proxy, todos dividem o mesmo endereço.
9. **Sessões ficam na memória por 12 horas.** Reiniciar o blobyard encerra todas.
10. **`/healthz` responde sem sessão**, com 503 quando a escrita está suspensa.
11. **O console calcula MD5 e checksum no próprio pacote**, sem mexer no `s3api`, que outra tarefa estava alterando.
12. **Tabelas viram fichas pela largura da própria folha** (container query), não pela largura da janela: a lista de versões estourava em 768 px.
13. **Além dos arquivos do plano**, há um módulo JavaScript por classe, `favicon.svg` e `docs/design-system.html`, que usa o CSS real do console.
14. **A pasta de destino do envio vale ao pé da letra.** O console só acrescenta a `/` final; barras no começo ficam, porque `/fotos/` e `fotos/` são chaves diferentes (critério 10).
15. **"Sair" só mostra a tela de entrada quando o servidor encerrou a sessão** ou responde 401, porque ela já não existe. Em outro erro (rede fora, token anti-CSRF antigo por causa de outra aba) a tela fica e avisa "Você ainda não saiu".
16. **O diálogo apaga o próprio conteúdo ao fechar, sem esperar o evento `close`.** O Chrome só dispara esse evento junto com o próximo quadro. Com a aba oculta ele não veio em 2 s, e o segredo da chave recém-criada continuava no DOM.

Limites conhecidos: no link assinado, chave com segmento `.` ou `..` pode ser reescrita pelo navegador de quem recebe (não testado). A tela de saúde mostra até 200 envios pendentes por bucket.

Não testado: Safari, Firefox, leitor de tela, console com TLS no navegador, Linux e envio de arquivo de vários GiB pelo console.

## 2026-12-23, T7 (matriz e medições)

1. **As quatro passadas rodam a v1 inteira**, e não só bucket, objeto, listagem e URL assinada no host virtual, como dizia o plano. É menos código que manter dois roteiros por cliente e cobre mais. Cada cliente, em cada passada, começa com um servidor novo.
2. **A lista do que a v1 oferece mora no gerador (`compat/matriz`).** Célula que não rodou reprova, operação desconhecida reprova, e só o que está em `notApplicable` pode deixar de rodar. Cada script apenas anota o que executou.
3. **Cada cliente confere o host das próprias requisições.** O blobyard atende os dois estilos no mesmo servidor, então um cliente que ignorasse a opção de host virtual passaria calado em estilo de caminho.
4. **O certificado de teste leva o nome de cada bucket**, além de `*.localhost`: o `curl` não aceita curinga de um rótulo só (saiu com código 60). Um domínio real, com dois rótulos ou mais, não tem esse problema.
5. **Comportamentos de cliente que a matriz mostra, sem mudar o blobyard** (a T8 põe no README):
   - SDK PHP com `a/./b` e `a/../b`: o libcurl resolve o caminho depois de o SDK assinar, e o envio falha com `SignatureDoesNotMatch`. Com `'http' => ['curl' => [CURLOPT_PATH_AS_IS => true]]` passa. A célula só diz "normalizada pelo cliente" se esse segundo envio passar.
   - SDK PHP devolve `us-east-1` em GetBucketLocation; o blobyard responde vazio, como a AWS.
   - AWS CLI e SDK PHP só calculam CRC32C e CRC64NVME com a extensão CRT. Sem ela, o teste envia o valor pronto, e o que se prova é o servidor conferir, guardar e devolver.
   - AWS CLI não assina URL de PUT.
6. **Nenhum defeito do blobyard apareceu**, então não há correção de produto nesta tarefa.
7. **O pico de memória vem de `Maxrss` do processo do servidor**, e não de amostras do `ps`, que perderiam um pico curto. Medido nos dois jeitos de enviar 1 GiB: um PUT e multipart.
8. **A vazão é medida sem SHA-256 nem checksum do lado do cliente**, para o número ser o do servidor. O GET lê do cache do sistema; o documento diz isso.
9. **Os resultados crus ficam em `compat/matriz/resultados.tsv`**, ignorado pelo Git e sobrescrito a cada rodada: servem para conferir a matriz e a receita não precisa apagar nada.
10. **`compat/cli/completo.sh` fica fora do `make compat-cli`.** É a passada lenta: cada operação abre um processo do AWS CLI. Com a máquina dividida, o `make matriz` levou 23 minutos, quase todos nele.
11. **O gerenciador de envio continua sendo `feature/s3/manager`**, fixado no plano, apesar de marcado como obsoleto. Trocar por `transfermanager` é outra dependência e não muda o que a matriz prova.

Conferência dos testes, com o binário compilado de uma cópia do código e passado por `BLOBYARD_BIN`:

- Sem conferir assinatura, sem conferir checksum, reescrevendo a chave com `path.Clean`, ignorando `If-None-Match` e ignorando `Range`: os quatro clientes reprovam as operações correspondentes.
- Host virtual desligado no servidor: Go, JS e PHP reprovam as passadas de host virtual e seguem verdes nas de caminho.
- Cliente forçado a estilo de caminho na passada de host virtual: os quatro reprovam "estilo de endereço conferido".
- Corpo do PUT guardado inteiro na memória: o pico vai a 2643 MiB e o teste reprova o teto de 200 MiB.

A rodada achou dois defeitos nos próprios testes, corrigidos: no bash 3.2 do macOS um `[[ ]]` falso não dispara o `set -e` (o `completo.sh` passava sem conferir o ETag de multipart), e o `teste.php` morria na primeira chave reescrita em vez de anotar a falha.

Não testado: AWS CLI v2, Linux, resolução de `<bucket>.localhost` em outra máquina, e medições com disco frio.

## T8, repositório, página e CI

1. **A página usa uma fonte própria, National Park 800** (SIL OFL), contra "sem fonte da web" da arquitetura: o padrão de design do programa pede fonte de título e vale mais que o plano. O WOFF2 e a licença ficam em `site/fontes/`, tirados de `@fontsource/national-park` 5.3.1 (`npm pack --offline`). O console continua com a fonte do sistema.
2. **A ideia visual da página é o segmento em disco**: marcar "trocar um byte" mostra o que o GET entrega. É CSS puro (`:has`), funciona pelo teclado e sem movimento com `prefers-reduced-motion`.
3. **Os PNG de `site/media` são os prints do console da T6 convertidos com `sips`**, para a página não sair sem imagem. A T9 os regrava.
4. **Sem `demo.mp4`, a seção do vídeo se esconde** (`onerror` no `source`), e `make site-check` só exige o vídeo com `MEDIA=1`.
5. **`pages.yml` entrou**, fora da lista do plano: `programa/bin/publicar` liga o Pages por workflow.
6. **`make ci` instala os SDKs JavaScript e PHP pelas travas** (alvo `sdks`, usado também por `make matriz`), para funcionar em clone limpo.
7. **Caminhos pessoais saíram de `docs/plano.md` e de um caso de teste da matriz**, porque a publicação os recusa na árvore. O histórico ainda os tem: `publicar` trata disso com um commit novo.
8. **A receita de extração sem o blobyard (`docs/formato.md`) procura os registros nos bytes do `index.db`**, sem biblioteca. Pode achar versão antiga; está dito lá.
9. **Até 700 px a página mostra os prints de 375 px do console**, sem ampliar os de 1440. Até 1000 px, saúde e buckets ocupam a linha inteira. O corte de baixo é por `aspect-ratio`; no print de saúde do celular só aparece o espaço em disco, até a T9 regravar.
10. **O script de extração pula marcador de exclusão e confere a chave no cabeçalho do segmento**; `internal/store/formato_test.go` roda o script como está no documento.

## 2026-12-23, T9 (QA)

1. **O README foi seguido com portas 4160 e 4161 em `127.0.0.1`** e com o AWS CLI travado em venv temporário: 9000 e 9001 ficam fora da faixa reservada ao projeto e não há AWS CLI no sistema.
2. **`qa/servidor.mjs` junta o que o teste do console e a gravação usam** (subir o blobyard, sessão da API e envio em partes assinado), tirado de `qa/console.mjs`.
3. **O vídeo é o screencast do Chrome montado pelo `ffmpeg`**, com o tempo real de cada quadro, e o fluxo anda pelo teclado para o foco mostrar onde a ação acontece. Sem cursor desenhado por cima.
4. **O print estreito da saúde vai inteiro, de 375 x 1548**, do título ao último envio pendente: cortado em 812 px, a legenda falava do que não aparecia. O `.health img` saiu do CSS do celular.
5. **O bucket `envios-da-loja` é gravado com versões ligadas**, para o corte de 375 px mostrar os dois estados que a legenda cita.
6. **A prova foi rodada em partes**: `make ci matriz` primeiro e, depois das mudanças em `qa/` e `site/` (que ele não usa), a gravação, o `site-check` e o `ffprobe`.

## 2026-12-23, correções da validação final

1. **CopyObject sobre o próprio objeto sem mudança dá `InvalidRequest`.** Passa quando há `x-amz-metadata-directive: REPLACE`, `versionId` na origem (é como se restaura uma versão), `x-amz-storage-class` (o truque comum de "tocar" o objeto, mesmo sem classes no blobyard) ou um algoritmo de checksum que o objeto ainda não tem. A regra vem do comportamento conhecido do S3; nada foi conferido contra a AWS de verdade.
2. **O exemplo de pasta foi para a ajuda abaixo do campo.** Nenhum campo do console tem mais `placeholder`, então a cor dele saiu do CSS.
3. **Na página, a saúde e os buckets aparecem em tamanho real.** Reduzir um print de 1440 px para meia coluna é o que o deixava ilegível, e a saúde tinha o mesmo defeito (46%). Acima de 1000 px entram o print de 768 da saúde e o de 375 dos buckets, em 8 e 4 colunas. Os prints estreitos são gravados com o dobro de pontos.
4. **`qa/console.mjs` com `CAPTURE=1` só sobrescreve os prints que grava.** Print de tela que deixar de existir sai à mão.
5. **O `.gitignore` cobre `/dados*/` e `/data/`**: as pastas dos dois READMEs e a cópia do passo de backup.

## 2026-12-23, mudança de nome

1. **O projeto passou a se chamar `blobyard`, sempre em minúsculas**: módulo Go, binário, variáveis `BLOBYARD_*`, cookie, cabeçalho anti-CSRF, documentos e página. Onde o nome anterior era só a tradução de bucket, o texto diz "bucket".
2. **O formato em disco mudou junto e não há migração.** A primeira linha do `FORMAT` e a assinatura dos segmentos levam o nome novo; uma pasta criada antes é recusada ao iniciar, sem ser alterada. A versão é `0.1.0-dev` e nenhuma foi lançada. Para guardar os dados, copie os objetos com um cliente S3 usando o binário antigo.
3. **A chave de acesso criada pelo console segue com 20 caracteres**: o prefixo `BLOBYARD` e 12 sorteados. O segredo não mudou, e é ele que protege a chave.
4. **O desenho novo é o pátio visto de cima.** Cada objeto da pasta aberta é um contêiner, de 1 a 6 vagas: até 1 MiB ocupa uma, e cada vaga a mais vale oito vezes o tamanho. Escala linear deixaria os pequenos invisíveis ao lado de um arquivo de vários GiB.
5. **O pátio repete a lista e por isso fica fora da leitura de tela e do teclado.** Focar ou apontar uma linha acende o contêiner dela.
6. **O disco virou 100 vagas de 1%**, no trilho e na saúde. As vagas da reserva aparecem riscadas.
7. **Tokens:** entraram `--aco`, `--nervura`, `--sobre-aco`, `--pintura` e `--mov-patio`; saíram os do desenho anterior e a textura de zinco.
8. **Na página, o pátio da primeira dobra é o bucket do print logo abaixo**: mesmos objetos, mesma ordem e mesma escala, com o mesmo contêiner em cobre. Quem mudar os dados de `qa/gravar.mjs` muda também o `.yard` de `site/index.html`.
9. **`qa/pagina.mjs` entrou** porque os prints da página não tinham roteiro. Confere rolagem lateral, imagens, fonte e movimento reduzido em 375, 768 e 1440 px nos dois temas; com `CAPTURE=1`, grava os prints.

## 2026-12-23, correções da revisão da mudança de nome

1. **O contêiner aceso é calculado do estado da linha, não do último evento.** Cada evento de ponteiro ou de foco pergunta se a linha ou o contêiner está com `:hover` ou `:focus-within`. Corrigir só a saída do ponteiro deixaria o caso inverso: o foco sair com o ponteiro ainda na linha.
2. **Os comandos de "Rodar" nunca quebram**, em nenhuma largura: a regra de quebra saiu e o bloco rola na lateral quando não cabe. O aviso sobre a senha virou uma linha própria antes do `echo`, porque no fim da linha ficaria escondido no celular.
3. **`qa/pagina.mjs` para a animação do pórtico em quatro momentos** e exige que nada do pátio cubra o print. O quadro de 1900 ms em 1440 px fica gravado em `pagina-1440-*-portico.webp`.

## 2026-12-23, telas em três motores

1. **`qa/telas.spec.mjs` é um teste por estado, e cada um passa por 24 combinações** (6 larguras, 2 temas, com e sem movimento) sem recarregar. Uma por teste daria 792 aberturas por motor para medir o mesmo.
2. **A inspeção é medida no próprio navegador, sem dependência além do Playwright**: rolagem lateral, texto fora da tela, cortado, vazado, sobreposto ou coberto, palavra partida, alvo menor que 24 px, controle inalcançável, contraste, imagem quebrada e animação com movimento reduzido.
3. **A prova da inspeção fica na suíte**: doze testes estragam a página com um CSS cada e exigem a acusação certa.
4. **Exceções, com o motivo ao lado no código**: link no meio de frase não precisa de 24 px (WCAG 2.5.8); aviso passageiro e "Pular para o conteúdo" existem para ficar por cima; o contêiner do pátio é `aria-hidden` e repete a linha da lista, que é o alvo; os comandos de "Rodar" rolam dentro da própria caixa, com foco pelo teclado.
5. **`GET /api/session` sem sessão responde 204, não 401.** Perguntar se há sessão não é erro, e o 401 deixava uma falha no console do navegador em toda primeira visita. As outras rotas seguem com 401.
6. **`qa/pagina.mjs` saiu e `qa/console.mjs` perdeu a parte de largura e de prints**: o teste novo faz as duas. O fluxo só com teclado continua em `qa/console.mjs`.
7. **O Firefox do Playwright usa `qa/.firefox` como casa no macOS** (`CFFIXED_USER_HOME`). Fica fora de `node_modules` porque o macOS proíbe apagar as pastas que o Firefox cria nela, e o segundo `npm ci` falhava. Sem poder criar pasta em `~/Library`, ele fecha com "Could not find profile folder". No Linux a variável não tem efeito.
8. **De 701 a 1000 px a página usa prints de 768 px**, que saem no tamanho real; o de 1440 encolhia para metade. Os dois PNG de buckets saíram por falta de uso.
9. **No celular o cabeçalho do console tem duas linhas**: marca, espaço livre e Sair; depois as três seções. Abaixo de 350 px saem o espaço livre, que a Saúde mostra, e os ícones das seções.
10. **O job `telas` do CI roda só no Ubuntu** e não repete `make ci`: os três motores são os mesmos nos dois sistemas.
11. **O nome no login usa no máximo 11vw.** A 13vw ele cabia com a fonte de sistema do macOS e saía partido a 320 px no Ubuntu, onde a `system-ui` é a DejaVu Sans, mais larga. Foi o job `telas` que acusou. Para repetir no macOS, ponha Verdana na frente de `--fonte`: a largura é parecida.

## 2026-12-25, a página e o console viram o pátio

1. **O desenho saiu do molde de título à esquerda e janela embaixo.** A primeira dobra da página é o pátio inteiro, e o título está pintado na rua que o cruza. No console a barra lateral saiu: o caminho é o título, e o pátio foi para a borda direita como mapa da lista.
2. **A primeira dobra não é desenhada à mão.** `qa/record.mjs` cria um bucket de exemplo num blobyard de verdade, lê objetos, partes (`ListParts`) e versões, estraga um byte e escreve o que o servidor respondeu entre as marcas `yard:` de `site/index.html`. O link assinado da quadra C também é real: o script baixa por ele e confere que, trocado o objeto, a resposta é 403.
3. **`yard.css` é um arquivo só, com duas cópias.** A página é estática e o console vai embutido no binário, então não dá para os dois carregarem o mesmo endereço sem um passo de build. `qa/site.mjs` reprova se um byte diferir, na folha ou na fonte.
4. **A National Park entrou no binário** (20 KB, com a licença junto): sem ela, o caminho no alto do console não teria a letra da página.
5. **A rua é asfalto escuro com tinta clara nos dois temas**, com cores da própria paleta. Rua clara sobre chão claro some.
6. **Os andares das versões aparecem deslocados 4 px na quina**, além dos 2 px de sombra por andar. Só com a sombra não dava para contar dois ou três andares.
7. **A gaveta é um `<dialog>` modal.** O navegador já cuida do foco preso, do Esc e do resto inerte.
8. **O pátio em pé fica fora da leitura de tela e do Tab**: repete a tabela, que é o caminho acessível. O espaço livre no pé dele é um link para a Saúde.
9. **No celular o pátio em pé tem 44 px** e o espaço livre vai escrito de lado. A página mostra uma quadra por vez, e só os primeiros contêineres de cada uma, para a rua do título aparecer na primeira tela. Em tela com até 620 px de altura a rua vem antes das quadras, senão a linha de leitura a cobre.
10. **Os comandos de "Rodar" quebram a linha no celular.** Antes rolavam de lado, e texto escondido na lateral não é lido. O botão copia o texto certo.
11. **Ao trocar de tela no console o foco vai para o conteúdo**, que tem o título como rótulo.
12. **A inspeção de telas aprendeu duas coisas**: barra grudada com fundo pode passar por cima do que rola, desde que a linha apareça no passo seguinte; e corte com reticências (`line-clamp`) não é defeito, porque o nome inteiro está logo abaixo.
13. **Arquivos, testes, tokens e classes de tela passaram a ter nome em inglês.** Os textos seguem em português, e os documentos antigos citam os nomes que valiam na data.
14. **O vídeo foi regravado uma vez**, porque o anterior mostrava o console antigo.

## 2026-12-25, correções da revisão do pátio

1. **O foco do teclado não fica atrás de barra grudada.** O console reserva no alto a rua, já medida em `--bar`, mais o cabeçalho da tabela; a gaveta reserva a tampa; a página reserva no pé a linha de leitura (80 px, e 128 px no celular, onde ela chega a 121). É `scroll-padding`, sem script.
2. **Na página, o contêiner com foco também pede `scrollIntoView`.** O Firefox não rola até um controle que já aparece em parte, e metade do contêiner ficava atrás da leitura. Só vale para foco de teclado: clicar não move a tela.
3. **O ETag das partes sai do XML por formato**: 32 dígitos hexadecimais. Tirar aspas escapadas uma a uma deixou passar `&#34;`.
4. **Contêiner com dano tem hachura e placa com exclamação.** No pátio em pé, com menos de 12 px de altura, fica só a hachura, porque a letra não se lê. Em lista com mais de 120 objetos o dano perdia até a hachura: agora mantém.
5. **O vídeo não foi regravado**: o bucket que aparece nele não tem objeto com dano.
6. **O teste de foco espera a rolagem antes de medir.** O WebKit rola até o foco num temporizador depois da tecla, e no Linux a leitura chegava antes. A tela estava certa: `focused` agora espera um `setTimeout` e um quadro, sem repetir a tentativa nem aceitar controle coberto. O custo maior é no Chromium, quase 70 s a mais de teste: uns 20 s no console e quase 50 s na página, que passou de 2 s para 50 s de um limite de 120 s.

## 2026-12-26, faixas intactas de arquivo truncado

1. **O critério 23 vale também para arquivo truncado.** "Range fora do trecho estragado continua funcionando" vem logo depois de "Arquivo truncado ou ausente: idem". Num arquivo cortado, o trecho estragado é o bloco onde o corte caiu e tudo o que vinha depois. Bloco com os dados inteiros e o hash cortado também conta como estragado: não há como conferir.
2. **Arquivo ausente continua falhando em qualquer faixa**, e objeto em partes perde só as faixas da parte ausente.
3. **GET inteiro de arquivo cortado começa com 200 e cai no bloco cortado**, como já era com byte trocado no meio. Antes dava 500 logo ao abrir. O critério aceita os dois ("erro antes do corpo ou conexão cortada"). Se o primeiro bloco não está inteiro, continua 500.
4. **O início dos dados sai do cabeçalho, e não mais do tamanho do arquivo.** Custa uma leitura de 8 KiB por segmento aberto. Tentar primeiro pelo fim e só depois pelo cabeçalho pouparia essa leitura, mas leria fora do lugar num arquivo cortado e deixaria só o hash para notar.
5. **Cabeçalho danificado não derruba a leitura.** Nesse caso vale a conta antiga, a partir do fim. Cabeçalho danificado e arquivo cortado ao mesmo tempo perdem o segmento inteiro.
6. **Arquivo maior que o esperado continua recusado por inteiro.** Não é truncamento, e o critério não fala dele.
