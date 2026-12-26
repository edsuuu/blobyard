# blobyard: validação

Validação de 2026-12-23, em clone novo do commit `16d2fae`, refeita do zero depois das correções da rodada anterior. Máquina: Apple M2, 8 núcleos, 24 GiB, macOS 27.2.1, Go 1.27.5, Node 24.15.0, PHP 8.4.20, `aws-cli/1.46.3`, Chrome. A máquina era dividida com outros processos.

Os critérios são os de `docs/objetivo.md`. **31 passaram, nenhum falhou.** O 23 e o 31 passaram com ressalva: veja as [observações](#observações) e o CI, que nunca rodou no GitHub. O que não foi testado está [no fim](#não-testado).

## Comandos

| Sigla | Comando | Resultado |
|---|---|---|
| U | `go vet ./...` e `go test -race -count=1 -v ./...` | 400 `PASS`, 0 `FAIL`, 0 `SKIP` |
| CI | `make ci` | saída 0 |
| MZ | `make matriz` | saída 0 em 602 s; `docs/compatibilidade.md` regenerado sem diferença |
| C | `cd compat && go test -count=1 -v ./go/` | 101 `PASS`, 0 `FAIL`; `TestMatriz` e `TestMedicoes` pulados aqui e rodados em MZ e M |
| M | `TestMedicoes`, com `BLOBYARD_MEDIR` em arquivo temporário | passou |
| CP | dois roteiros temporários de caixa-preta, escritos para esta rodada e fora do repositório: `botocore`, requisições assinadas à mão e API do console contra o binário | 196 e 11 conferências certas; as 6 divergências do primeiro estão explicadas abaixo |
| K | `node qa/console.mjs`, também com `CAPTURE=1`, e `node qa/contraste.mjs` | fluxo só com teclado ok, em 375, 768 e 1440 px nos dois temas; 54 pares de contraste ok |
| P | `make site-check MEDIA=1` e a página aberta no Chrome | 24 recursos, 17 mídias; nenhum 404, nenhum erro, nenhum recurso de fora |

Das 6 divergências do primeiro roteiro, 5 eram dele: esperava a verificação em 6 segundos, e o blobyard só confere o prazo uma vez por minuto. Foram refeitas no segundo roteiro, com 66 segundos de espera, e passaram. A sexta é a observação 1.

## Do zero, pelo README

`go build -o blobyard ./cmd/blobyard` no clone e os blocos do README na ordem. Diferenças para o texto: clone da pasta local, portas de 4160 a 4169 em `127.0.0.1` no lugar de 9000 e 9001, AWS CLI em venv temporário pelo `compat/cli/requirements.txt` e configuração do AWS CLI em arquivo temporário.

| Passo do README | Resultado |
|---|---|
| `mb`, `cp` de ida, `cp` de volta, `cmp` | `idêntico`; um arquivo de 64 MiB também |
| `presign` sem `s3v4` | 400 |
| `presign` com `s3v4` e `curl` | 200, arquivo idêntico |
| `GET /healthz` | 200, `{"status":"ok"}` |
| `grep` do segmento (objeto corrompido) | acha o segmento; com um byte trocado o `cp` falha e não deixa arquivo; com o segmento do backup a leitura volta idêntica na hora |
| `cp -a dados dados-backup` e subir a cópia | objeto de 64 MiB idêntico |
| `git status` com `blobyard`, `dados/`, `data/` e `dados-backup/` na pasta | nada aparece |
| script de `docs/formato.md` | extrai o objeto idêntico sem o blobyard |

Início:

| Situação | Resultado |
|---|---|
| sem variáveis, sem segredo ou com segredo de 15 caracteres | saída 1, com o nome do que falta; nenhuma pasta criada |
| pasta com arquivos de outra coisa, inclusive `tmp/` e `seg/` | saída 1; nomes, tamanhos, datas, modos e SHA-1 iguais antes e depois |
| pasta só com `.DS_Store` e `lost+found`, ou inexistente | sobe e encerra com saída 0 |
| `FORMAT` sem `index.db` | saída 1, nada alterado |
| segundo processo na mesma pasta | saída 1 em 0,99 s, "pasta de dados em uso por outro processo" |

## Critérios

| Nº | Critério | Estado | Evidência |
|---|---|---|---|
| 1 | Binário, credenciais, pasta | passou | `go list -deps`: fora o blobyard, só `bbolt` v1.5.1 e o `x/sys` que ele puxa. Tabela de início acima |
| 2 | Primeiro uso só com o README | passou | tabela "Do zero" |
| 3 | SigV4, quatro clientes, HTTP e HTTPS, dois estilos | passou | MZ: 4/4 por cliente |
| 4 | Recusas com o erro certo | passou | CP: segredo errado, chave desconhecida, anônima, relógio a 16 minutos para os dois lados (a 14 passa), cabeçalho adulterado, `x-amz-*` não assinado; C `TestAuthRecusas` |
| 5 | Cinco modos de corpo | passou | CP: os cinco aceitos; SHA-256, CRC do trailer, tamanho decodificado e assinatura de cada pedaço errados dão 4xx e não criam objeto; C `TestStreaming`; U `TestDecodeBodyAcceptsTheDocumentedUploads` |
| 6 | URL assinada | passou | CP: GET e PUT, trocar qualquer um dos 64 dígitos da assinatura dá 403, expirada 403, acima de 7 dias recusada; C `TestPresign`; MZ com SDK Go e JS |
| 7 | Chave restrita | passou | CP: não lista, lê, escreve, apaga nem copia de outro bucket, com CopyObject e UploadPartCopy; só leitura não escreve; revogada para na requisição seguinte |
| 8 | Buckets | passou | CP: sete nomes inválidos, repetido, `BucketNotEmpty` com objeto, upload e versão |
| 9 | Cabeçalhos e ETag | passou | CP: quatro cabeçalhos e metadados iguais em GET e HEAD, ETag = MD5, `aws-chunked` não guardado |
| 10 | Chaves difíceis | passou | CP: 19 chaves (1024 bytes, `+`, `%`, `%2F`, acento, `//`, `/./`, `/../`, `.`, `..`, `a` e `a/b`, `A` e `a`) em APFS; 1025 bytes recusada |
| 11 | Range e condicionais | passou | CP: quatro faixas, 416, 412 e 304 em GET e HEAD; 8 PUTs simultâneos com `If-None-Match: *`, 20 vezes, um só vence |
| 12 | CopyObject e DeleteObjects | passou | CP: cópia no mesmo e em outro bucket, `REPLACE`, 1000 chaves de uma vez; C `TestCopiaDeVersao` |
| 13 | Listagem paginada | passou | CP: 2500 chaves em 3 páginas, uma vez cada, em ordem de bytes, V1 e V2; delimitador paginado |
| 14 | ACL fixa | passou | CP: `public-read` aceito, ACL privada, GET anônimo 403; MZ com o Flysystem |
| 15 | Fora da v1 dá 501 | passou | CP: GET e PUT de oito recursos do bucket, tagging de objeto e SSE |
| 16 | 64 MiB em partes | passou | README: `cp` de ida e volta idêntico; C `TestMultipartGerenciador` e `multipart.sh` no CI |
| 17 | Multipart | passou | CP: `EntityTooSmall`, `InvalidPart`, listas, cópia de parte, ETag `md5-2` recalculado à parte, abortar devolve o espaço |
| 18 | Versionamento | passou | CP: ciclo completo, com `x-amz-delete-marker: true` no 404 |
| 19 | ListObjectVersions e suspensão | passou | CP: uma versão por página, em ordem, com `IsLatest` certo; suspenso, sobrescreve só a `null` |
| 20 | Checksums | passou | CP: cinco algoritmos e `Content-MD5` certos passam; errados dão `BadDigest` sem gravar; GET devolve o guardado |
| 21 | Queda em cada passo | passou | U `TestCrashAtEveryStep` e `TestCrashCheckerCatchesBrokenOrders` |
| 22 | `kill -9` 20 vezes | passou | C `TestKill9`: 629 escritas confirmadas, 510 chaves |
| 23 | Byte trocado | passou | CP: byte trocado, truncado e ausente nunca completam; com byte trocado, a faixa fora do estrago e o vizinho seguem; a verificação marca sem ninguém ler, registra o objeto no log e mostra na saúde; restaurado, lê na hora e a marca sai depois; 41589 leituras durante sobrescrita e exclusão sem erro 500 nem marca. Arquivo truncado: a faixa fora do corte também segue desde 2026-12-26, observação 1 |
| 24 | Reserva e coleta | passou | CP: reserva recusa com 507 sem resto, DELETE segue, `tmp/` limpa ao iniciar, órfão com 25 horas sai e o recente fica, upload parado sai (com `--upload-expiry 5s`); U `TestCollectOrphans`, `TestCompleteOldPartsDuringTheCollection`, `TestDamagedRecordStopsTheCollection` |
| 25 | 1 GiB abaixo de 200 MiB | passou | M: pico de 17 MiB (um PUT) e 25 MiB (partes) |
| 26 | Console só com teclado | passou | K |
| 27 | Segurança do console | passou | CP: cookie, oito rotas sem CSRF dão 403, 429 depois de cinco erros até com a senha certa, `attachment` e `nosniff`; K: nome com HTML vira texto |
| 28 | Contraste, foco, movimento | passou | K |
| 29 | Matriz gerada | passou | MZ; AWS CLI v2 aparece como não executado |
| 30 | Números medidos | passou | abaixo |
| 31 | Repositório e página | passou, fora o CI | arquivos presentes, P, README com os limites. O CI nunca rodou |

## Números desta máquina

Carga média de 6,9 antes e 5,3 depois da medida. São referência, não promessa. SDK Go em HTTP, cliente e servidor na mesma máquina.

| Operação | Resultado |
|---|---|
| PUT de 64 KiB, 1 cliente | 72 por segundo |
| PUT de 64 KiB, 8 clientes | 114 por segundo |
| PUT de 1 GiB, mediana de 3 | 394 MB/s (356 a 406) |
| GET de 1 GiB, mediana de 3 (do cache do sistema) | 1547 MB/s (1410 a 1568) |

`docs/medicoes.md` traz a rodada da T7.

## Página

Esta seção é da rodada anterior à mudança de nome; a de depois está [abaixo](#depois-da-mudança-de-nome).

Os 6 PNG, 10 WebP e o `demo.mp4` (1440 x 900, 18,2 s) já estavam no repositório, gravados por `qa/gravar.mjs` do console de um blobyard de verdade, com dados fictícios. Foram olhados na página e em quadros do vídeo, e não precisaram ser regravados.

A página foi aberta em 375, 768 e 1440 px nos dois temas: sem rolagem horizontal, todas as imagens carregadas, fonte do título carregada. O vídeo toca.

Os seis achados da rodada anterior foram corrigidos antes desta. Reconferidos agora: campo de envio vazio e exemplo fora dele (K e vídeo), `CAPTURE=1` sem tocar nos `pagina-*`, limites no `README.en.md`, prints legíveis em 1440 px, `git status` limpo depois do README e `InvalidRequest` ao copiar um objeto sobre ele mesmo sem mudança.

## Depois da mudança de nome

Em 2026-12-23, na mesma máquina, com o nome `blobyard` em tudo e o console e a página redesenhados.

| Comando | Resultado |
|---|---|
| `make ci` | saída 0 |
| `make matriz` | saída 0, com os testes em 678 s; `docs/compatibilidade.md` regenerado sem diferença |
| `CAPTURE=1 node qa/console.mjs` | fluxo só com teclado e largura em 375, 768 e 1440 px nos dois temas: ok |
| `node qa/contraste.mjs` | 62 pares de contraste ok |
| `node qa/gravar.mjs` | 16 prints e `demo.mp4` (1440 x 900, 18,0 s) regravados |
| `CAPTURE=1 node qa/pagina.mjs` | sem rolagem lateral, imagens e fonte carregadas, nada se move com `prefers-reduced-motion`, em 375, 768 e 1440 px nos dois temas |
| `make site-check MEDIA=1` | 23 recursos, 17 mídias |
| `GOOS=linux GOARCH=amd64 go build ./cmd/blobyard` | compila; não foi executado no Linux depois da mudança |
| `blobyard serve` em pasta com o `FORMAT` antigo | saída 1, arquivos intactos |

Os prints do console, os da página e um quadro por segundo do vídeo foram olhados: todos com o nome e o símbolo novos. As outras tabelas deste documento, com as medidas e os roteiros de caixa-preta, são da rodada anterior e não foram refeitas.

### Depois das correções da revisão

Refeito em 2026-12-23, com o código do commit `dc1e982`.

| Comando | Resultado |
|---|---|
| `go test -race -count=1 -v ./...` | 401 `PASS`, 0 `FAIL`, 0 `SKIP` |
| `make ci` | saída 0 |
| `make matriz` | saída 0, com os testes em 449 s; `docs/compatibilidade.md` regenerado sem diferença |
| `node qa/console.mjs` | ok; reprova com o `yard.js` anterior e sem a margem do aviso de erro |
| `node qa/pagina.mjs` | ok; reprova sem o `isolation` da primeira dobra e com a quebra de linha nos comandos |
| `node qa/contraste.mjs` | 62 pares ok |
| `make site-check MEDIA=1` | 23 recursos, 17 mídias |

Foram regravados os prints `erro-*` e `pagina-*`. Os de `site/media` e o vídeo não mostram nada do que mudou e ficaram como estavam.

### Telas em três motores

Em 2026-12-23, com `@playwright/test` 1.66.1: Chromium 161, Firefox 162 e WebKit 27.2, sem janela, no macOS.

`npx playwright test` em `qa/`: 135 testes, 135 passaram, em 3,9 min com 2 processos.

| Motor | Testes | Telas e estados | Medições (6 larguras x 2 temas x com e sem movimento) | Provas da inspeção |
|---|---|---|---|---|
| Chromium | 45 | 33 | 792 | 12 |
| Firefox | 45 | 33 | 792 | 12 |
| WebKit | 45 | 33 | 792 | 12 |

Os 33 são 30 estados do console, a página normal e com o byte trocado, e o design system. Larguras: 320, 375, 768, 1024, 1440 e 1920 px.

**A inspeção reprova o que deve.** Em uma cópia do projeto com o CSS estragado de propósito, `buckets` e a página reprovaram por texto cortado, vazado, fora da tela e coberto e por alvo menor que 24 px; `chaves`, que não foi tocada, passou. As 12 provas da suíte fazem o mesmo a cada rodada, uma por problema.

Defeitos achados e corrigidos:

- no Firefox, a última letra de cada pasta do caminho caía para a linha de baixo ("foto" e "s");
- "blobyard" partido no login a 320 px, e chaves de acesso partidas na tabela a 1440;
- cabeçalho do console com 3 linhas a 375 px e 4 a 320, e menu da página com 2 a 320;
- links de bucket e de pasta com 21 px de altura, e link em cobre com contraste 4,1 na página;
- 401 no console do navegador em toda primeira visita;
- botões das fichas desalinhados do texto, data quebrada na Saúde, caixa de marcar encolhida por nome longo;
- prints de 1440 px encolhidos para metade no tablet.

| Comando | Resultado |
|---|---|
| `go test ./internal/console/` e `go vet ./internal/console/` | ok |
| `node qa/console.mjs` | fluxo só com teclado: ok |
| `node qa/contraste.mjs` | 62 pares ok |
| `node qa/gravar.mjs` | 20 prints e `demo.mp4` (1440 x 900, 17,9 s) regravados |
| `make site-check MEDIA=1` | 27 recursos, 21 mídias |

Os prints de 320, 375, 768 e 1440 px nos dois temas foram olhados no Chromium, em folhas com as larguras lado a lado. No Firefox e no WebKit valeu só a medição.

### A página e o console como pátio

Em 2026-12-25, com `@playwright/test` 1.66.1, sem janela, no macOS, um navegador por vez.

`npx playwright test --workers=1` em `qa/`: 159 testes, 159 passaram, em 4,9 min.

| Motor | Testes | Telas e estados | Medições (6 larguras x 2 temas x com e sem movimento) | Provas da inspeção | Interação |
|---|---|---|---|---|---|
| Chromium | 53 | 34 | 816 | 12 | 7 |
| Firefox | 53 | 34 | 816 | 12 | 7 |
| WebKit | 53 | 34 | 816 | 12 | 7 |

Os sete de interação: as setas andam no pátio da página e a linha de leitura acompanha; a prova de cada quadra sai em texto limpo; o contêiner com foco fica inteiro acima da linha de leitura em 8 tamanhos de tela, entre eles 1366 x 650 e 375 x 667; copiar os comandos levanta a cancela; tocar no contêiner do console leva a tabela até a linha; o dano leva a exclamação no pátio em pé; voltando com Shift+Tab em 1440, 1024, 768 e 375 px, e na gaveta, nenhum controle com foco fica coberto.

Depois dessa rodada mudou só a largura da placa de dano no pátio em pé do celular. Rodaram de novo as telas que a mostram: 8 testes no Chromium e 6 no Firefox e no WebKit, todos passaram.

Antes da correção, os testes de prova e de foco reprovaram com os defeitos da revisão: `&#34;` no ETag e foco coberto na página e no console.

| Comando | Resultado |
|---|---|
| `go vet ./internal/console/` e `go test ./internal/console/` | ok |
| `node qa/console.mjs` | fluxo só com teclado: ok |
| `node qa/contrast.mjs` | 44 pares ok |
| `node qa/record.mjs` | pátio da página, 14 prints e `demo.mp4` (1440 x 900) gravados; na correção da revisão, só `yard` e `prints`; o link assinado baixou o objeto e deu 403 com o objeto trocado |
| `make site-check MEDIA=1` | 21 recursos, 15 mídias |

Defeitos achados olhando as telas e corrigidos: página 48 px mais larga que a tela a 320, "cabeçalho" cortado a 768, comandos cortados na lateral do celular, cabeçalho do console com três linhas no tablet, nome comprido cortado no meio da linha na gaveta e título atrás da linha de leitura a 320 x 568.

A primeira dobra foi comparada em cinza e invertida, a 360 px, com a folha dos topos dos outros projetos: não lembra nenhum. No Firefox e no WebKit valeu só a medição.

## Observações

Para o dev. Nenhuma entrega dado errado.

1. **Corrigido em 2026-12-26: segmento truncado perdia também as faixas intactas.** Com 1 byte cortado do fim de um arquivo de 3 MiB, `Range: bytes=0-1000` dava 500. Agora os blocos inteiros são entregues e só o bloco cortado, e o que vinha depois dele, falha. O critério 23 passou a ser lido também para arquivo truncado: a interpretação está em `docs/decisoes.md`. Conferência em "Faixas intactas de arquivo truncado", abaixo.
2. **AWS CLI v1 e botocore esperam até o tempo limite depois de um PUT vazio recusado.** Passos: na mesma conexão, enviar um objeto de 0 byte que o blobyard recusa antes do corpo (412, 404 ou chave longa demais) e depois outro com corpo. Obtido: o segundo é gravado e o blobyard responde 200 em 50 ms, mas o cliente não lê a resposta e espera 60 segundos. É defeito do cliente: um servidor mínimo, sem blobyard, causa o mesmo. Fechar a conexão nessa recusa pode contornar; não foi testado.
3. **`--scrub-interval` menor que 1 minuto vale 1 minuto**, e o README não diz.

## Faixas intactas de arquivo truncado

Conferido em 2026-12-26, no macOS, na branch `work/faixas-de-arquivo-truncado`.

| Comando | Resultado |
|---|---|
| `go vet ./...` e `go test -race ./...` | ok |
| `go test -count=1 -run 'TestCorrupcao\|TestLeituraConcorrente' ./go/` em `compat/` | ok |

| Caso | Resultado |
|---|---|
| Objeto de 4 MiB e 17 bytes, 1 byte cortado do fim, `Range` em 0-1000 e nos quatro primeiros blocos | 206, bytes iguais aos enviados |
| Mesmo arquivo, `Range` no último bloco | 500 |
| Mesmo arquivo, GET inteiro | os quatro blocos inteiros e conexão cortada |
| Arquivo cortado dentro do primeiro bloco | 500 no GET inteiro e no `Range`; o objeto vizinho segue |
| Cinco cortes diferentes, bloco a bloco | os blocos inteiros voltam iguais, os outros dão erro sem nenhum byte |
| Cada byte do cabeçalho estragado, um por vez | leitura inteira |

- **Reprova antes, aprova depois.** Com o leitor antigo, os cinco cortes falharam: nenhuma faixa era lida.
- **Defeito a mais, achado pelo teste e corrigido.** Um arquivo com exatamente 1 MiB e 32 bytes a mais no fim fazia o leitor antigo devolver o segundo bloco no lugar do primeiro, com o hash certo. Agora esse arquivo é recusado ao abrir.

Não testado: `make ci` inteiro, os outros clientes S3 contra arquivo cortado, o tempo da leitura a mais de 8 KiB por segmento aberto e o CI do GitHub.

## Não testado

- `git clone` do GitHub: o repositório ainda não foi publicado.
- Linux fora do CI: a suíte passa no Ubuntu do GitHub (execução 51298217508), sem a matriz completa nem as medições.
- Portas padrão 9000 e 9001: aqui só foram usadas as de 4160 a 4169.
- AWS CLI v2 na matriz completa (os scripts de `compat/cli` passam com o v2 no CI), clientes fora dos quatro oficiais e migração do MinIO.
- Queda de energia em hardware real.
- Safari de verdade (só o WebKit do Playwright), aparelho real e leitor de tela.
- `make screens` no executor do GitHub depois do redesenho de 2026-12-25.
- Endpoint por nome e DNS de verdade; o host virtual só com `localhost`.
