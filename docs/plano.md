# blobyard: plano de implementação

> Para quem executa: uma tarefa por vez, teste primeiro. Leia antes `docs/objetivo.md` e `docs/arquitetura.md`; este plano parte deles e não repete o que está lá. Se o plano estiver errado, faça o que funciona e registre em `docs/decisoes.md`.

**Objetivo:** um binário `blobyard` que fala S3 com os clientes oficiais da AWS, não perde escrita confirmada, nunca entrega byte corrompido e traz um console web.

**Stack:** Go 1.27.5, biblioteca padrão e `go.etcd.io/bbolt` v1.5.1. Só em teste, no módulo `compat/`: `aws-sdk-go-v2` v1.51.2, `service/s3` v1.119.3, `config` v1.34.3, `feature/s3/manager` v1.23.42; `awscli` 1.46.3 (PyPI, Python 3.10 ou mais novo); `@aws-sdk/client-s3`, `@aws-sdk/lib-storage` e `@aws-sdk/s3-request-presigner` 3.1196.0; `aws/aws-sdk-php` na última 3.x estável, travada no `composer.lock`. Console e página sem build.

**Skills:** `ponytail`, `clean-code`, `clean-architecture`, `system-design`, `style-edsu` e as de Go instaladas. No console e na página, `front-end-design-system`.

## Regras globais

- Fila da máquina: compilação e suíte rodam com `python3 ~/projects/programa/bin/vez pesado 3 <comando>`; Chrome e captura, com `python3 ~/projects/programa/bin/vez tela 1 <comando>`. As provas trazem o caminho inteiro porque o shell daqui é o zsh, que não separa em palavras uma variável como `$VEZ`. O `Makefile` exporta `GOMAXPROCS=2` e `GOFLAGS=-p=2`.
- Portas só de 4160 a 4169 em `127.0.0.1`. O ajudante de teste de `compat/go` sobe o binário na primeira porta livre dessa faixa (tenta, e se o bind falhar passa para a próxima) e passa `--console ''` por padrão; só os testes do console pedem uma segunda porta da faixa. A 4169 fica para a depuração remota do Chrome. O servidor de teste nunca escuta em `::1`.
- Temporários só em `mktemp -d /private/tmp/blobyard-XXXXXX` ou `t.TempDir()`.
- O `go.mod` da raiz só tem o bbolt. Qualquer outra dependência de produção precisa de decisão registrada.
- Cliente do SDK Go nos testes é montado com `config.LoadDefaultConfig`, com `AWS_CONFIG_FILE` e `AWS_SHARED_CREDENTIALS_FILE` apontando para `/dev/null`. Nunca leia a configuração AWS do dono.
- Chaves de teste são fixas e óbvias (`BLOBYARDTESTE...`). Nada de segredo real, dado pessoal ou e-mail em arquivo.
- Código e identificadores em inglês; mensagens ao operador, README e documentos em português.
- Simplificação consciente leva comentário `ponytail:` com o teto e a saída.
- Commits pequenos, só com os arquivos da tarefa (`git commit -- <arquivos>`). Sem push.
- O que não foi executado é escrito como não testado.
- Se a build quebrar por arquivo de outra tarefa em andamento, espere e rode de novo. Não conserte arquivo alheio.
- `docs/prototipo/` é evidência descartável. Sirva-se das observações; não importe nem copie como está (ele guarda tudo em memória).

## Fluxo

T1 fio → (T2 autenticação ∥ T3 durabilidade) → T4 objetos e versões → T5 multipart e cópia → (T6 console ∥ T7 matriz) → T8 repositório e página → T9 QA.

Arquivos por tarefa não se cruzam nos pares paralelos:

| Par | Um lado | Outro lado |
|---|---|---|
| T2 ∥ T3 | `internal/sigv4`, `internal/auth`, `internal/index/keys.go`, `internal/s3api/auth.go` e `bucket.go`, `compat/js`, `compat/php`, `compat/go/auth_test.go` e `fumaca_test.go` | `internal/disk`, `internal/blob`, `internal/scrub`, `internal/store`, `internal/index/objects.go` e `scrub.go`, `internal/s3api/object.go`, `cmd/blobyard/main.go`, `compat/go/durability_test.go` |
| T6 ∥ T7 | `internal/console`, `internal/store/admin.go`, `cmd/blobyard/main.go`, `qa/`, `compat/go/keys_test.go` | resto de `compat/`, `docs/compatibilidade.md`, `Makefile`, correções fora dos arquivos de T6 |

`internal/s3api/errors.go` sai completo de T1. Quem precisar de um código que faltou acrescenta no fim do arquivo, em commit só dele.

## Cenários que o pedido não cita e o plano cobre

| Cenário | Onde |
|---|---|
| `--data` aponta para pasta com arquivos de outra coisa | T1, só inicializa pasta vazia |
| `index.db` some e `FORMAT` fica | T1, não inicia |
| Segundo `blobyard serve` na mesma pasta | T1, sai em 1 s com mensagem |
| Chave com `//`, `/./` ou `/../` | T1, roteador sem `ServeMux` |
| Cliente em HTTPS manda corpo em `aws-chunked` com checksum em trailer | T2 |
| `Content-Encoding: aws-chunked` gravado como metadado | T2 |
| URL assinada de PUT do SDK JS com checksum de corpo vazio na query | T2 |
| `A` e `a` em disco que não diferencia maiúsculas; `a` e `a/b` | T1, chave não vira caminho |
| Relógio recua entre duas versões | T1 e T4, sequência persistida |
| Queda entre o rename e o commit do índice | T3, órfão coletado |
| Unlink feito antes do commit e persistido na queda | T3, variante do simulador |
| Erro de E/S no commit do índice | T3, nada apagado e escrita suspensa |
| Coleta de órfãos durante um Complete, com índice estragado ou com índice ausente | T3 e T5 |
| Leitura enquanto outro cliente sobrescreve ou apaga a mesma chave | T3 |
| Segmento restaurado do backup depois de marcado | T3 |
| PUT maior que o espaço livre; a pessoa precisa apagar para liberar | T3, reserva com tamanho declarado |
| Byte corrompido dentro de um Range | T3, hash por bloco |
| Dois PUTs com `If-None-Match: *` ao mesmo tempo | T4, checagem dentro da transação |
| Laravel manda `x-amz-acl` em todo upload | T4 |
| Chave restrita a um bucket copia de outro | T5 e T6 |
| SDK só repete o checksum da parte se o UploadPart devolver | T5 |
| Upload multipart abandonado enchendo o disco | T5, expiração |
| HTML enviado como objeto e aberto no console | T6, origem separada, `attachment`, `textContent` |
| `aws s3 presign` do CLI v1 gera SigV2 | T2 documenta, T8 põe no README |
| SDK com endpoint `http://localhost:porta` usa host virtual sozinho | T7 testa, T8 põe no README |

---

## T1. Fio de ponta a ponta

**Papel:** dev-back · **Modelo:** opus · **Effort:** high · **Depende:** nada

**Resultado:** `blobyard serve` aceita o SDK Go e o AWS CLI em HTTP para criar bucket, enviar, baixar, listar e apagar, com a escrita já no protocolo definitivo (segmento com hash por bloco, `tmp/` → fsync → rename → fsync da pasta → commit no índice) e leitura verificada. O objeto sobrevive a reiniciar o servidor. O início nunca toca em pasta alheia.

**Arquivos:**
- `go.mod`, `go.sum`, `Makefile` (`build`, `test`, `compat`, `compat-cli`, `fio`), `.gitignore`
- `cmd/blobyard/main.go`: `serve` e `version`; flags `--data`, `--listen`, `--console`, `--region`, `--domain`, `--tls-cert`, `--tls-key`; chave raiz do ambiente; encerramento por SIGTERM
- `internal/core/`: `names.go`, `list.go` (prefixo, delimitador, `encoding-type`) e testes
- `internal/sigv4/`: `canonical.go`, `verify.go` (cabeçalho; SHA-256 literal e `UNSIGNED-PAYLOAD`) e testes
- `internal/auth/auth.go`: chave raiz
- `internal/disk/`: `fs.go` (interfaces `FS` e `File`, com espaço livre), `os.go`
- `internal/blob/`: `segment.go`, `writer.go`, `reader.go` e testes
- `internal/index/`: `index.go`, `record.go` (JSON com CRC-32C, `Refs`), `buckets.go`, `objects.go` e testes
- `internal/store/`: `store.go` (abrir e inicializar a pasta), `bucket.go`, `object.go` e testes
- `internal/s3api/`: `router.go` (caminho e host virtual), `auth.go`, `errors.go`, `xml.go`, `bucket.go`, `object.go` e testes
- `compat/go.mod`, `compat/go/server_test.go`, `compat/go/fio_test.go`
- `compat/cli/requirements.txt`, `compat/cli/env.sh`, `compat/cli/fio.sh`

**Pontos fixos para as próximas tarefas:**
- Layout de disco, formato de segmento e chaves do índice exatamente como em `docs/arquitetura.md`. A chave `chave 0x00 ^seq` já entra aqui, com uma versão `null` por chave. Os segmentos de um registro ficam no campo `segs`, lido por `index.Refs`.
- Início como em `docs/arquitetura.md`, "Início": só inicializa pasta inexistente ou vazia (tolera `lost+found` e `.DS_Store`); `FORMAT` sem `index.db` não inicia; índice aberto com `bbolt.Options{Timeout: time.Second}` e mensagem "pasta de dados em uso"; `FORMAT` gravado por último e pasta de dados sincronizada; `tmp/` só é limpa depois de `FORMAT` conferido.
- Roteador próprio, que lê `r.URL.EscapedPath()`. A API S3 não usa `http.ServeMux`: ele redireciona `//`, `/./` e `/../`.
- `internal/s3api/errors.go` com todos os códigos da v1, para ninguém editar o arquivo em paralelo depois: `AccessDenied`, `SignatureDoesNotMatch`, `InvalidAccessKeyId`, `RequestTimeTooSkewed`, `AuthorizationHeaderMalformed`, `AuthorizationQueryParametersError`, `MissingContentLength`, `InvalidDigest`, `BadDigest`, `XAmzContentSHA256Mismatch`, `IncompleteBody`, `EntityTooLarge`, `EntityTooSmall`, `InvalidPart`, `InvalidPartOrder`, `NoSuchUpload`, `NoSuchBucket`, `NoSuchKey`, `NoSuchVersion`, `BucketAlreadyOwnedByYou`, `BucketNotEmpty`, `InvalidBucketName`, `KeyTooLongError`, `InvalidArgument`, `InvalidRange`, `PreconditionFailed`, `MethodNotAllowed`, `MalformedXML`, `NotImplemented`, `InternalError`, `ServiceUnavailable`, `SlowDown` e o 507 próprio (`InsufficientStorage`).
- `auth.New` já recebe a chave raiz e o índice. Em T1 o índice não é consultado; em T2 passa a ser, sem mexer em `main.go`.
- `internal/s3api/auth.go` expõe o que `object.go` confere depois do corpo (MD5, SHA-256, checksum, tamanho). Em T1 lê cabeçalhos; em T2 passa a ler trailers sem mudar `object.go` nem o motor. `store.Put` recebe essa função.
- `--console` existe desde já: vazio desliga. Em T1 não há console; o valor só é guardado.
- `compat/go/server_test.go` expõe um ajudante que sobe o binário com opções (TLS com CA gerada no teste e nomes `127.0.0.1`, `localhost` e `*.localhost`; `--domain`; porta do console; flags extras), passa `--console ''` quando ninguém pede console e devolve endpoint, CA, pasta de dados e `Stop`, `Kill` e `Restart`.
- `compat/cli/env.sh` cria o venv (`uv venv --python 3.12` se houver `uv`, senão `python3 -m venv` com Python 3.10 ou mais novo; o `/usr/bin/python3` desta máquina é 3.9), instala `requirements.txt` e respeita `AWS_BIN` para usar outro AWS CLI.

**Operações:** CreateBucket, HeadBucket, ListBuckets, DeleteBucket, PutObject, GetObject inteiro, HeadObject, DeleteObject, ListObjectsV2 sem paginação. `Content-MD5` e checksum em cabeçalho (`crc32`, `crc32c`, `crc64nvme`, `sha1`, `sha256`) conferidos e guardados na versão.

**Testes obrigatórios:**
- Leitura de segmento com um byte trocado falha; `A` e `a` são objetos diferentes; `a` e `a/b` coexistem; chave com espaço, acento e `+`; sem chave raiz o processo sai com erro; assinatura errada dá `SignatureDoesNotMatch`.
- `a//b`, `a/./b`, `a/../b`, `a/b` e `b` são cinco objetos, cada um com seu conteúdo, pelo SDK Go e por requisição montada à mão; nenhuma resposta é redirecionamento.
- Pasta com um `tmp/x` e um `notas.txt` e sem `FORMAT`: o processo sai com erro, os dois arquivos continuam idênticos e nada novo aparece na pasta. Pasta só com `lost+found` inicializa.
- `FORMAT` presente e `index.db` removido: não inicia e `seg/` continua com os mesmos arquivos.
- Segundo processo na mesma pasta sai em até 2 segundos com "pasta de dados em uso"; o primeiro segue servindo.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make fio`. Roda `go vet`, `go test -race ./...`, `TestFio` (SDK Go: cria, envia, reinicia o servidor, baixa e compara, lista, apaga) e `compat/cli/fio.sh` (`aws s3 mb`, `cp`, `ls`, `cp` de volta, `cmp`, `rm`, `rb`). Sai com zero.

---

## T2. Autenticação completa

**Papel:** dev-back · **Modelo:** opus · **Effort:** high · **Depende:** T1

**Resultado:** critérios 3 a 7 (menos a cópia do 7, que é de T5). Os cinco modos de corpo, URL assinada, erros S3 certos, chaves extras com escopo e um primeiro contato com o SDK JS e o SDK PHP.

**Arquivos:**
- `internal/sigv4/`: `chunked.go` (decodificador `aws-chunked`, cadeia de assinatura de pedaços, trailers), `presign.go` (verificar e gerar), testes e vetores
- `internal/auth/`: `keys.go`, `authorize.go` e testes
- `internal/index/keys.go`
- `internal/s3api/auth.go`, `auth_test.go` e `bucket.go` (ListBuckets filtrado)
- `compat/go/auth_test.go`, `compat/go/fumaca_test.go`, `compat/cli/auth.sh`
- `compat/js/package.json`, `package-lock.json`, `fumaca.mjs`; `compat/php/composer.json`, `composer.lock`, `fumaca.php`

Não toca em `cmd/blobyard/main.go`, `router.go`, `internal/s3api/object.go`, `errors.go`, `internal/store` nem `internal/blob`.

**Detalhes:**
- Vetores de `STREAMING-AWS4-HMAC-SHA256-PAYLOAD` e do modo com trailer vêm da documentação da AWS (cálculo de assinatura para envio em pedaços e a página de trailers). Copie os valores da página, não de memória. Nenhum cliente oficial disponível aqui usa esses dois modos: registre isso no relatório.
- Todo cabeçalho `x-amz-*` presente tem de estar assinado. Janela de 15 minutos. Validade de URL assinada até 604800 segundos.
- Parâmetro `x-amz-*` na query de URL assinada entra só na assinatura. Nunca vira cabeçalho, e checksum vindo da query não é conferido contra o corpo nem guardado. A URL de PUT do SDK JS 3.1196.0 traz `x-amz-checksum-crc32=AAAAAA==` e `x-amz-sdk-checksum-algorithm=CRC32` (medido).
- `auth.go` tira `aws-chunked` do valor de `Content-Encoding` antes de o handler ver a requisição e mantém o resto (`aws-chunked, gzip` vira `gzip`; só `aws-chunked` vira ausente).
- Chave extra: lista de buckets e modo `rw` ou `ro`. Leitura é GET e HEAD; o resto é escrita. ListBuckets filtra. `auth.Authorize(chave, bucket, modo)` é a única checagem; T5 chama a mesma função para o bucket de origem da cópia.
- Recusas com requisição montada à mão ficam em `internal/s3api/auth_test.go`, com assinador de teste; o módulo `compat/` não importa `internal/`.
- `fumaca_test.go` sobe o servidor pelo ajudante e roda `node compat/js/fumaca.mjs` e `php compat/php/fumaca.php` com endpoint e chaves no ambiente, em HTTP e HTTPS: PutObject e GetObject com comparação e, no JS, URL assinada de PUT com corpo enviada por `fetch`. É curto de propósito: a cobertura completa é de T7, que parte destes arquivos.

**Testes obrigatórios:** cada recusa do critério 4; trailer com checksum errado não cria objeto; assinatura do segundo pedaço errada não cria objeto; `x-amz-decoded-content-length` diferente do recebido; URL assinada expirada, adulterada e com validade de 8 dias; URL assinada de PUT com `x-amz-checksum-crc32=AAAAAA==` na query e corpo não vazio devolve 200 e o objeto volta idêntico; em HTTPS, PutObject do SDK Go com corpo não rebobinável, e o HEAD seguinte não traz `aws-chunked` em `Content-Encoding`, mas traz `gzip` quando o cliente mandou; chave `ro` não escreve; chave revogada falha na requisição seguinte; estilo de host virtual com `--domain` (o transporte HTTP do teste disca sempre `127.0.0.1`, sem depender de DNS); `TestFumacaJS` e `TestFumacaPHP`.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make test && (cd compat/js && npm ci --no-audit --no-fund) && (cd compat/php && composer install --no-interaction) && python3 ~/projects/programa/bin/vez pesado 3 sh -c 'cd compat && go test -count=1 -run "TestAuth|TestPresign|TestStreaming|TestFumaca" ./go/' && python3 ~/projects/programa/bin/vez pesado 3 compat/cli/auth.sh`. O script roda `aws s3 cp` em HTTPS com `AWS_CA_BUNDLE` e `aws s3 presign` com `signature_version = s3v4` seguido de `curl`.

---

## T3. Durabilidade e integridade

**Papel:** dev-back · **Modelo:** opus · **Effort:** xhigh · **Depende:** T1

**Resultado:** critérios 21 a 24. Prova de que escrita confirmada não se perde, de que a coleta de órfãos nunca apaga dado confirmado e de que corrupção é detectada, marcada e nunca entregue, sem falso alarme.

**Arquivos:**
- `internal/disk/crashfs/`: simulador com queda programável no passo N, nas duas variantes, espaço livre e erro de disco cheio programáveis; testes do próprio simulador
- `internal/blob/`: ajustes e testes de leitura com bloco trocado, arquivo truncado e arquivo ausente
- `internal/store/`: `recover.go` (limpeza de `tmp/`), `corrupt.go` (`MarkCorrupt` e limpar marca), `inflight.go` (segmentos em trânsito), ajustes em `object.go` (releitura do índice no GET, erro de commit, reserva), `crash_test.go`
- `internal/index/`: `scrub.go` (bucket `s`), campo `corrupt` em `objects.go`
- `internal/scrub/`: `scrub.go` (blocos, órfãos) e testes
- `internal/s3api/object.go`: 507, 411, 503, corte de conexão, nova tentativa do GET
- `cmd/blobyard/main.go`: `--scrub-interval`, `--reserve`
- `compat/go/durability_test.go`

Não toca em `internal/sigv4`, `internal/auth`, `internal/s3api/auth.go`, `bucket.go` nem `errors.go`.

**Detalhes:**
- `crash_test.go` enumera os passos de disco de PUT, sobrescrita, DELETE e, quando T5 existir, Complete. Para cada passo N, derruba em N nas duas variantes (operações de diretório não sincronizadas perdidas; persistidas), reabre e confere que toda escrita confirmada está inteira e que nenhuma não confirmada aparece parcial. Dados não sincronizados se perdem nas duas. O índice é o bbolt real em diretório temporário; a durabilidade dele não é reprovada aqui e isso fica escrito.
- O conferidor da matriz tem teste próprio: uma sequência errada de propósito, escrita no teste (apagar o segmento antigo e só depois confirmar no índice), tem de ser reprovada na variante "persistidas". Se passar, o simulador está errado.
- GET: regra do passo 5 de `docs/arquitetura.md`. Falha de leitura relê o índice; versão mudou e nada foi enviado, repete (até 8 vezes, depois 503 `SlowDown`); já enviou, corta sem marcar; versão ainda referencia o segmento, `MarkCorrupt` e 500 ou corte. A marca não bloqueia leitura.
- Coleta de órfãos: os quatro passos de `docs/arquitetura.md`, nessa ordem. Os registros de `u/` ainda não existem pelo motor (são de T5); os testes gravam registros com `segs` direto no índice.
- Erro de commit: nenhum segmento apagado, 500, escrita suspensa com 503 até reiniciar. O teste injeta o erro por um campo não exportado do motor que substitui a chamada de commit.
- Reserva: livre (de `disk.FS`) menos o tamanho declarado abaixo de `--reserve` devolve 507 antes de ler o corpo. Sem tamanho declarado, 411.
- A verificação roda quando a última concluída tem mais de `--scrub-interval`, conferido ao iniciar e a cada minuto.
- Erro de `fsync` falha a requisição. Nunca tente de novo sobre o mesmo descritor.

**Testes obrigatórios:**
- Matriz de queda sem violação nas duas variantes; teste da ordem invertida reprovado como esperado.
- `TestKill9`: 20 rodadas de `kill -9` com 8 escritores do SDK; tudo que recebeu 200 volta com o mesmo SHA-256 e tudo que é listado é legível.
- `TestCorrupcao`: byte trocado no primeiro bloco dá 500; no terceiro bloco o cliente recebe erro de corpo curto; Range sobre o bloco estragado falha; Range fora dele funciona antes e depois da marca; a verificação marca e os outros objetos seguem; com o segmento restaurado de uma cópia, o GET inteiro dá 200 na hora e a verificação seguinte limpa a marca; segmento retirado da pasta dá 500 e, devolvido, volta a ser lido.
- `TestLeituraConcorrente`: bucket sem versionamento, 4 leitores, 2 sobrescritores e 1 cliente alternando DELETE e PUT na mesma chave por 5 segundos, clientes sem nova tentativa automática. Zero respostas 500, zero marcas de corrupção, e todo corpo recebido inteiro é igual a um dos conteúdos escritos. 404 depois de DELETE é resposta válida.
- `TestReserva`: com `--reserve` gigante, PUT dá 507, `tmp/` fica vazia e DELETE funciona; com `--reserve` igual ao livre menos 2 GiB, um PUT que declara 4 GiB recebe 507 sem o corpo ser lido e um PUT de 1 MiB passa (o teste se declara não executado se o disco tiver menos de 4 GiB livres). No motor, com espaço livre simulado, os limites exatos.
- Coleta: órfão novo fica e órfão com data antiga sai; segmento em trânsito com data antiga fica; registros de `u/` com data antiga movidos para `o/` entre a listagem e a transação de leitura, nenhum segmento some; um registro com CRC estragado, a coleta não remove nada e todo objeto confirmado continua legível.
- Erro de commit injetado em sobrescrita: resposta 500, segmento novo e antigo no disco, PUT seguinte dá 503, GET segue, e depois de reabrir a chave devolve inteiro um dos dois conteúdos.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make test && python3 ~/projects/programa/bin/vez pesado 3 sh -c 'cd compat && go test -count=1 -run "TestKill9|TestCorrupcao|TestLeituraConcorrente|TestReserva" ./go/'`.

---

## T4. Listagem, versionamento e semântica de objeto

**Papel:** dev-back · **Modelo:** sonnet · **Effort:** high · **Depende:** T2, T3

**Resultado:** critérios 8 a 11, 13 a 15, 18 e 19, a parte de DeleteObjects do 12 e a devolução de checksum do 20.

**Arquivos:**
- `internal/core/`: `list.go` (paginação), `versioning.go`, `range.go`, `cond.go` e testes
- `internal/index/objects.go`
- `internal/store/`: `object.go`, `versioning.go`, `list.go` e testes
- `internal/s3api/`: `object.go`, `bucket.go`, `list.go`, `acl.go`, `router.go`
- `compat/go/object_test.go`, `list_test.go`, `versioning_test.go`

**Operações:** ListObjectsV2 completo e ListObjects, ListObjectVersions, GetBucketVersioning e PutBucketVersioning, GET, HEAD e DELETE por `versionId`, marcador de exclusão, Range, condicionais, `If-None-Match: *` em PUT, DeleteObjects, cabeçalhos e metadados, parâmetros `response-*`, GetBucketLocation, ACL fixa, 501 para o que está fora da v1. GET e HEAD com `x-amz-checksum-mode: ENABLED` devolvem o checksum guardado (critério 20).

O que T3 deixou no GET (releitura do índice, marca informativa) e o roteador sem `ServeMux` de T1 continuam valendo para as rotas novas; os testes de T1 e T3 seguem passando.

**Testes obrigatórios:**
- 2500 chaves paginadas de 1000 em 1000, com e sem delimitador: cada chave uma vez, em ordem de bytes; token de continuação é opaco e vale depois de apagar a última chave devolvida. A lista inclui `a//b`, `a/./b` e `a/../b`, e cada uma aparece como foi enviada.
- Versionamento: ligar, três PUTs, GET de cada versão, DELETE cria marcador, GET dá 404 com `x-amz-delete-marker`, apagar o marcador restaura, DELETE por versão remove o segmento do disco.
- Suspenso: PUT substitui só a versão `null`. Bucket nunca versionado: sobrescrita libera o segmento antigo.
- ListObjectVersions com 3 chaves de 4 versões, paginado de 5 em 5: ordem e `IsLatest` certos.
- Dois PUTs simultâneos com `If-None-Match: *`: exatamente um 200 e um 412, e o segmento do que perdeu não fica no disco.
- Range `0-0`, `-1`, além do fim (416), e várias faixas (devolve o objeto inteiro com 200).
- DeleteBucket com versão antiga ou marcador devolve `BucketNotEmpty`.
- PUT com `x-amz-acl: private` e com `public-read` é aceito; GetObjectAcl devolve dono com `FULL_CONTROL`.
- PutBucketLifecycleConfiguration devolve 501 em XML.
- GetObject do SDK Go com `ChecksumMode` ligado valida a resposta: o log do SDK não traz "Response has no supported checksum".

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make test && python3 ~/projects/programa/bin/vez pesado 3 sh -c 'cd compat && go test -count=1 -run "TestObjeto|TestLista|TestVersao" ./go/'`.

---

## T5. Multipart e cópia

**Papel:** dev-back · **Modelo:** opus · **Effort:** high · **Depende:** T4

**Resultado:** critérios 16 e 17, CopyObject do 12, a autorização de cópia do 7 e a expiração de uploads do 24.

**Arquivos:**
- `internal/core/`: `etag.go`, `crccombine.go` e testes
- `internal/index/uploads.go`
- `internal/store/`: `multipart.go`, `copy.go` e testes; caso de Complete em `crash_test.go`
- `internal/s3api/`: `multipart.go`, `copy.go`, `copy_test.go`, `router.go`
- `internal/scrub/uploads.go`
- `cmd/blobyard/main.go`: `--upload-expiry`
- `compat/go/multipart_test.go`, `copy_test.go`; `compat/cli/multipart.sh`

**Detalhes:**
- Complete por referência, em uma transação. Nenhum dado é copiado. As partes guardam o segmento no campo `segs`, o mesmo que a coleta de órfãos lê.
- UploadPart devolve `x-amz-checksum-*` da parte. Checksum composto no Complete. `FULL_OBJECT` com CRC32, CRC32C e CRC64NVME pela combinação de CRC, conferido contra o valor que o cliente mandar.
- CopyObject e UploadPartCopy exigem `auth.Authorize` de leitura no bucket de `x-amz-copy-source` e de escrita no bucket de destino. Sem a primeira, `AccessDenied` antes de tocar no motor.
- CopyObject e UploadPartCopy leem pela leitura verificada e gravam pelo caminho normal de escrita, com a reserva calculada pelo tamanho da origem. Cópia de objeto corrompido falha.
- Limites: 10000 partes; parte de 5 MiB a 5 GiB, menos a última.

**Testes obrigatórios:**
- 64 MiB pelo gerenciador do SDK Go em HTTP e em HTTPS volta idêntico e o ETag termina em `-N`.
- Complete com parte fora de ordem, ETag errado e parte pequena; regravar a parte 2 libera o segmento antigo; Abort devolve o uso de disco ao valor anterior; Complete repetido com o mesmo `uploadId` devolve `NoSuchUpload`.
- Combinação de CRC igual ao cálculo direto para tamanhos de parte variados, inclusive zero; multipart `FULL_OBJECT` com CRC64NVME pelo SDK Go, certo e com valor errado.
- UploadPartCopy com faixa.
- Em `internal/s3api/copy_test.go`, com chave `rw` só do bucket X gravada no índice: CopyObject de `Y/segredo` para `X/a` e UploadPartCopy de `Y/segredo` para um upload em X devolvem `AccessDenied` e nada é criado em X; com chave `ro` em Y e `rw` em X, as duas passam.
- Upload com data antiga é abortado pela verificação e os segmentos das partes saem do disco.
- Partes com data de modificação de 2 dias atrás: 50 rodadas de Complete com a coleta de órfãos rodando ao mesmo tempo. Em todas, o objeto volta inteiro e nenhum segmento referenciado some.
- Queda em cada passo do Complete, nas duas variantes do simulador.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make test && python3 ~/projects/programa/bin/vez pesado 3 sh -c 'cd compat && go test -count=1 -run "TestMultipart|TestCopia" ./go/' && python3 ~/projects/programa/bin/vez pesado 3 compat/cli/multipart.sh`. O script envia 64 MiB com `aws s3 cp`, baixa, compara com `cmp` e faz `aws s3 mv` entre buckets.

---

## T6. Console

**Papel:** dev-front · **Modelo:** sonnet · **Effort:** high · **Depende:** T5

**Resultado:** critérios 26 a 28 e a prova de caixa-preta do critério 7, cópia inclusive.

**Arquivos:**
- `internal/console/`: `api.go`, `session.go`, `static.go` e testes
- `internal/console/web/`: `index.html`, `app.css`, `app.js`
- `internal/store/admin.go`: o que o console precisa e o motor ainda não expõe
- `cmd/blobyard/main.go`: liga o listener de `--console`
- `compat/go/keys_test.go`
- `qa/cdp.mjs` (Chrome sem interface pelo protocolo de depuração, com `WebSocket` e `fetch` do Node 24, sem dependência), `qa/console.mjs`, `qa/contraste.mjs`

Fora de `main.go` e `admin.go`, não toca em nada fora de `internal/console` e `qa/`.

**Detalhes:**
- Direção visual e tokens de `docs/arquitetura.md`. Use a skill `front-end-design-system`.
- API JSON em `/api/`. Só a chave raiz entra. `/healthz` sem autenticação.
- Telas: entrar; buckets (contadores, criar, apagar, versionamento); objetos (prefixos, envio com progresso, baixar, apagar, detalhe com metadados, versões, restaurar, link assinado); chaves (criar, revogar; o segredo aparece uma vez); saúde (disco, última verificação, versões marcadas como corrompidas, uploads pendentes com abortar, aviso de escrita suspensa por erro de commit).
- Na tela de saúde a marca de corrompido é informação: o texto diz que a leitura continua sendo tentada e que a marca sai sozinha na verificação seguinte ao conserto.
- Link assinado é gerado no servidor com `sigv4.Presign`.
- Portas: os testes do console pedem ao ajudante uma porta da faixa 4160 a 4168 para `--console`. Nenhum teste usa a 9001. Os demais servidores de teste seguem com `--console ''`.
- Chrome: `/Applications/Google Chrome.app/Contents/MacOS/Google Chrome`, ou `CHROME`, com `--headless=new --remote-debugging-port=4169 --user-data-dir=<temporário>`. Não abre janela.

**Testes obrigatórios:** alteração sem `X-Blobyard-CSRF` dá 403; sem sessão dá 401; seis logins errados seguidos, o sexto é bloqueado; cookie com `HttpOnly` e `SameSite=Strict`; download com `attachment` e `nosniff`; cabeçalho CSP presente; objeto chamado `<img src=x onerror=alert(1)>` aparece como texto e não executa; `qa/console.mjs` faz o fluxo do critério 26 só com teclado; `qa/contraste.mjs` lê os tokens de `app.css` e falha abaixo de 4,5 para texto e 3 para borda de controle; `TestChaves` cria chave restrita pela API do console e confere com o SDK Go o critério 7 inteiro: não lista nem lê Y, `ro` não escreve nem apaga, revogada para na requisição seguinte, e CopyObject e UploadPartCopy com origem em Y recebem `AccessDenied`.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make test && python3 ~/projects/programa/bin/vez pesado 3 sh -c 'cd compat && go test -count=1 -run TestChaves ./go/' && node qa/contraste.mjs && python3 ~/projects/programa/bin/vez tela 1 node qa/console.mjs`.

---

## T7. Matriz de compatibilidade e medições

**Papel:** tester · **Modelo:** sonnet · **Effort:** high · **Depende:** T5

**Resultado:** critérios 3, 25, 29 e 30. Os quatro clientes oficiais exercitam a v1 inteira em HTTP e HTTPS, em estilo de caminho e de host virtual, e a matriz publicada sai da execução.

**Arquivos:**
- `compat/go/`: lacunas que T1 a T5 deixaram, `memory_test.go`, `bench_test.go`
- `compat/cli/completo.sh`
- `compat/js/teste.mjs` e `compat/php/teste.php`, sobre o `package.json` e o `composer.json` que T2 criou
- `compat/matriz/`: gerador que lê os resultados e escreve `docs/compatibilidade.md`
- `docs/compatibilidade.md`, `docs/medicoes.md`
- `Makefile`: `matriz`, `medir`
- Correções de produto para falhas encontradas, com teste, fora dos arquivos de T6

**Detalhes:**
- Cada cliente cobre: bucket, objeto com metadados, chaves com caracteres especiais (espaço, acento, `+`, `%`, `a//b`, `a/./b`, `a/../b`), listagem paginada, Range, cópia, exclusão em lote, multipart de 64 MiB, URL assinada de GET e de PUT, versionamento, checksum. O PHP inclui, à parte e marcado como não oficial, um envio pelo `league/flysystem-aws-s3-v3`, que é o caminho do Laravel.
- Host virtual: uma passada de cada cliente com o servidor em `--domain localhost` e o cliente em estilo de host virtual (endpoint `http://localhost:<porta>`; no CLI, `addressing_style = virtual`), em HTTP e HTTPS, cobrindo bucket, objeto, listagem e URL assinada. O servidor escuta só em `127.0.0.1`: medido nesta máquina que `<bucket>.localhost` resolve para `::1` e `127.0.0.1` e que Python, `curl`, Node e PHP caem para `127.0.0.1`. Se em outro ambiente o nome não resolver, a célula sai como "não executado: `<bucket>.localhost` não resolve", nunca como passou.
- Se um cliente normaliza a chave antes de enviar (`a/../b` vira `b`), a célula diz "normalizada pelo cliente" e a prova daquela chave fica com o SDK Go e a requisição montada à mão de T1. URL assinada com essas chaves é testada com `curl --path-as-is`; `fetch` e `new URL` do JavaScript resolvem `/./` e `/../` por conta própria.
- A matriz traz versão de cada cliente, data, protocolo, estilo de endereço e resultado por operação. Operação que o cliente não expõe aparece como "não se aplica". Assinatura de pedaços aparece como "vetor da AWS, sem cliente oficial".
- `make matriz` instala antes as dependências travadas de `compat/js` e `compat/php` (`npm ci`, `composer install`).
- `AWS_BIN` permite rodar com o AWS CLI v2 quando houver. Sem ele, a matriz diz "AWS CLI v2: não executado nesta máquina".
- `memory_test.go`: envia 1 GiB gerado em fluxo e lê o pico de memória residente do servidor com `ps`.
- `bench_test.go`: PUT de 64 KiB com 1 e com 8 clientes, PUT e GET de 1 GiB. Só registra; não há meta.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make matriz && python3 ~/projects/programa/bin/vez pesado 3 make medir`. `make matriz` sai diferente de zero se alguma operação da v1 falhar em algum cliente, em qualquer protocolo ou estilo.

---

## T8. Repositório, página e CI

**Papel:** dev-front · **Modelo:** sonnet · **Effort:** medium · **Depende:** T6, T7

**Resultado:** critério 31, menos as mídias, que são de T9.

**Arquivos:**
- `README.md`, `README.en.md`, `LICENSE` (Apache-2.0), `NOTICE`
- `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SECURITY.md`
- `.github/ISSUE_TEMPLATE/` (erro, ideia, `config.yml`), `.github/PULL_REQUEST_TEMPLATE.md`, `.github/workflows/ci.yml`
- `docs/primeiras-tarefas.md`, `docs/formato.md`
- `site/index.html`, `site/site.css`, `site/media/LEIAME.md`
- `qa/site.mjs`
- `Makefile`: `ci`, `site-check`

**Detalhes:**
- README: o que é e para quem, instalação (a pasta de dados tem de ser nova ou vazia), primeiro uso com AWS CLI, configuração dos SDKs (estilo de caminho, ou `--domain` quando o endpoint for um nome como `localhost`; `signature_version = s3v4` no CLI v1), console, como a durabilidade funciona, o que fazer quando a tela de saúde mostra objeto corrompido, backup e restauração (`index.db` e `seg/` do mesmo momento), limites conhecidos, tabela "Onde o blobyard fica" com fonte e data, link para a matriz. Nada que `docs/validacao.md` não sustente.
- Limites que têm de estar no README: um nó e um disco, sem redundância; detecta corrupção e não conserta; queda de energia real não testada; Linux validado só no CI; clientes fora dos quatro oficiais não testados; migração a partir do MinIO não testada; GET longo de objeto multipart pode ser cortado se o objeto for sobrescrito durante a leitura; vários envios grandes simultâneos podem passar da reserva; depois de erro de E/S no índice o servidor recusa escritas até reiniciar.
- `SECURITY.md` e código de conduta apontam para o relato privado de vulnerabilidade do GitHub. Sem e-mail.
- `NOTICE` cita o bbolt (MIT).
- CI: Ubuntu e macOS, `make ci`; no Ubuntu, também `AWS_BIN=aws` para o AWS CLI v2 do executor. Não dá para rodar o Actions aqui: a prova local é o mesmo `make ci`.
- `docs/primeiras-tarefas.md`: testar rclone, restic, mc e s3cmd; SDKs Java, .NET e Rust; CORS; bucket público; métricas; reconstrução do índice; guia de migração do MinIO testado no CI; remoção adiada com contagem de leitores; reserva que desconta os envios em curso.
- `docs/formato.md`: layout da pasta de dados e formato do segmento, o bastante para alguém extrair um objeto sem o blobyard.
- Página: HTML e CSS sem build, mesma paleta do console, sem recurso externo, `lang="pt-BR"`, texto alternativo em toda imagem, vídeo com controles e sem tocar sozinho. `site/media/LEIAME.md` lista os arquivos que T9 grava.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make ci && make site-check && GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/blobyard`. `make ci` é `go vet`, `go test -race ./...`, `make compat` e `make compat-cli`. `make site-check` confere estrutura, textos alternativos, ausência de URL externa em `src` e `href` de recurso, e que toda mídia referenciada está em `LEIAME.md`.

---

## T9. QA com prints e vídeo reais

**Papel:** qa · **Modelo:** sonnet · **Effort:** high · **Depende:** T8

**Resultado:** `docs/validacao.md` com os 31 critérios, cada um com comando, saída resumida e estado (passou, falhou, não testado), e as mídias da página gravadas do produto rodando.

**Arquivos:** `docs/validacao.md`, `site/media/*`, `qa/gravar.mjs`. Não corrige código: falha vira item em `docs/validacao.md`.

**Passos:**
1. Em pasta temporária nova, seguir o README do zero como quem nunca viu o projeto. Anotar todo passo que faltou. Repetir o início apontando `--data` para uma pasta com arquivos e conferir que nada foi tocado.
2. Rodar `make ci`, `make matriz` e `make medir` e conferir critério por critério.
3. `qa/gravar.mjs` sobe o servidor com dados de exemplo, em portas da faixa 4160 a 4168, dirige o console pelo Chrome sem interface (`qa/cdp.mjs`), salva pelo menos quatro prints (buckets, objetos, versões, saúde) em tema claro e escuro e grava o fluxo com `Page.startScreencast`, montando o vídeo com `ffmpeg`. Captura só a página do produto.
4. Conferir que a página mostra as mídias e que o README não promete nada sem evidência.
5. Registrar o que depende do dono.

**Prova:** `python3 ~/projects/programa/bin/vez pesado 3 make ci matriz && python3 ~/projects/programa/bin/vez tela 1 node qa/gravar.mjs && make site-check MEDIA=1 && ffprobe -v error -show_entries format=duration -of csv=p=0 site/media/demo.mp4`. `MEDIA=1` exige que toda mídia listada exista e que cada PNG tenha pelo menos 800 px de largura; a duração do vídeo tem de passar de 10 segundos; `docs/validacao.md` tem uma linha por critério, de 1 a 31.
