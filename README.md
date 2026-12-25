# blobyard

[English](README.en.md)

Armazenamento compatível com S3 para um servidor só: um binário em Go, uma pasta de dados, um disco, com console web. Para quem guarda os próprios arquivos (backup, envios de uma aplicação, artefatos de build) em VPS, homelab ou servidor da empresa.

Não é para quem precisa de alta disponibilidade, vários nós ou redundância entre discos: veja [onde o blobyard fica](#onde-o-blobyard-fica).

Versão `0.1.0-dev`.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/evidencias/design/top-1440-dark.webp">
  <img src="docs/evidencias/design/top-1440-light.webp" width="1440" alt="Página do blobyard: um pátio de contêineres visto de cima, com três quadras separadas por ruas e o título S3 no seu próprio disco pintado na rua do meio.">
</picture>

## Instalação

Precisa do Go 1.27.5 ou mais novo. O blobyard roda em macOS e Linux (veja os [limites](#limites-conhecidos)).

```sh
git clone https://github.com/edsuuu/blobyard
cd blobyard
go build -o blobyard ./cmd/blobyard
```

Não existe credencial padrão. A chave raiz vem do ambiente e o segredo tem de ter pelo menos 16 caracteres:

```sh
export BLOBYARD_ROOT_ACCESS_KEY=admin
export BLOBYARD_ROOT_SECRET_KEY="$(openssl rand -hex 24)"
echo "$BLOBYARD_ROOT_SECRET_KEY"   # guarde em um lugar seguro
./blobyard serve --data ./dados
```

A pasta de dados tem de ser **nova ou vazia** (`lost+found` e `.DS_Store` são tolerados) na primeira vez. Em pasta com outro conteúdo o blobyard não inicia e não altera nada. Só um processo usa a pasta por vez.

A API S3 escuta em `:9000`, **em todas as interfaces e sem TLS**. Fora de uma máquina de teste, use `--tls-cert` e `--tls-key`, ou `--listen 127.0.0.1:9000` atrás de um proxy reverso que preserve o cabeçalho `Host`. O console escuta só em `127.0.0.1:9001`.

## Primeiro uso com o AWS CLI

Em outro terminal:

```sh
export AWS_ACCESS_KEY_ID=admin
export AWS_SECRET_ACCESS_KEY='o segredo que você guardou'
export AWS_DEFAULT_REGION=us-east-1
alias s3='aws --endpoint-url http://127.0.0.1:9000 s3'

s3 mb s3://fotos
s3 cp foto.jpg s3://fotos/foto.jpg
s3 cp s3://fotos/foto.jpg volta.jpg
cmp foto.jpg volta.jpg && echo idêntico
```

Para gerar URL assinada com o AWS CLI v1 é preciso escolher SigV4, porque o blobyard recusa SigV2:

```sh
aws configure set default.s3.signature_version s3v4
s3 presign s3://fotos/foto.jpg --expires-in 600
```

O AWS CLI só assina URL de leitura. Para URL de envio (PUT), use um SDK.

## Configuração dos SDKs

Troque o endpoint e as chaves. Há duas formas de endereçar o bucket:

- **Estilo de caminho** (`http://servidor:9000/fotos/foto.jpg`): é o que funciona sem configurar nada no blobyard. Com endpoint por IP, os SDKs e o CLI já usam. Com endpoint por nome, ligue no cliente: `UsePathStyle: true` (Go), `forcePathStyle: true` (JavaScript), `'use_path_style_endpoint' => true` (PHP), `AWS_USE_PATH_STYLE_ENDPOINT=true` (Laravel).
- **Host virtual** (`http://fotos.s3.exemplo:9000/foto.jpg`): suba o blobyard com `--domain s3.exemplo` (ou `--domain localhost`), com DNS e certificado que cubram `*.s3.exemplo`.

Particularidades vistas nos testes:

- SDK PHP: chaves com `/./` ou `/../` só chegam intactas com a opção `CURLOPT_PATH_AS_IS`, porque o libcurl reescreve o caminho depois da assinatura.
- O `curl` não aceita certificado com curinga `*.localhost`.
- A região padrão é `us-east-1`; troque com `--region`.

A tabela completa de operações por cliente, em HTTP e HTTPS e nos dois estilos, está em [docs/compatibilidade.md](docs/compatibilidade.md). Os testes usam o SDK for Go v2, o AWS CLI v1, o SDK for JavaScript v3 e o SDK for PHP v3.

## O que funciona

- Buckets; PUT, GET, HEAD, DELETE, DeleteObjects e CopyObject; Range e cabeçalhos condicionais; metadados.
- Envio em partes, versionamento, ListObjects (v1 e v2) e ListObjectVersions.
- SigV4 por cabeçalho e por URL assinada; checksums `crc32`, `crc32c`, `crc64nvme`, `sha1`, `sha256` e `Content-MD5`.
- Chaves extras limitadas a buckets, só leitura ou leitura e escrita.
- Lifecycle, política, tagging, object lock, criptografia no servidor, notificação, website e CORS respondem `501 NotImplemented`. `x-amz-acl` é aceito e ignorado: tudo é privado. Ler as tags de um objeto devolve uma lista vazia; gravar tags responde `501`.

## Console

Abra `http://127.0.0.1:9001` e entre com a chave raiz. Dá para criar bucket, enviar, baixar, apagar, ligar o versionamento, restaurar versão, gerar link com prazo, criar e revogar chaves e ver a saúde do disco, pelo mouse ou pelo teclado. `--console ''` desliga. A sessão dura 12 horas.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/media/objects-dark.png">
  <img src="site/media/objects-light.png" width="1440" alt="Console no bucket backups: o caminho no alto, a tabela de objetos na largura toda e, na borda direita, o pátio em miniatura com um contêiner por linha.">
</picture>

O caminho fica no alto e a tabela ocupa a tela. A faixa da direita é a lista inteira em miniatura: a altura do contêiner segue o tamanho do objeto, a hachura marca dano, e um toque leva até a linha. O nome do objeto abre a gaveta, com link assinado, versões e integridade.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/media/drawer-dark.png">
  <img src="site/media/drawer-light.png" width="1440" alt="Gaveta de um objeto aberta por cima do console, com tamanho, data, link assinado, versões e os blocos com SHA-256.">
</picture>


Para usar de outra máquina, prefira um túnel (`ssh -L 9001:127.0.0.1:9001 servidor`) a expor a porta.

`GET /healthz`, na porta do console, responde sem sessão: `200`, ou `503` quando o blobyard parou de aceitar escrita.

## Opções

| Opção | Padrão | Efeito |
|---|---|---|
| `--data` | obrigatória | pasta de dados |
| `--listen` | `:9000` | API S3 |
| `--console` | `127.0.0.1:9001` | console; vazio desliga |
| `--region` | `us-east-1` | região aceita na assinatura |
| `--domain` | vazio | liga o estilo de host virtual |
| `--tls-cert`, `--tls-key` | vazio | HTTPS na API e no console |
| `--reserve` | `1GiB` | espaço livre que tem de sobrar depois de um envio |
| `--scrub-interval` | `168h` | intervalo da verificação dos dados, no mínimo `1m`; `0` desliga |
| `--upload-expiry` | `168h` | aborta envio em partes parado, na verificação; `0` desliga |

## Como a durabilidade funciona

Uma escrita só recebe `200` depois desta ordem: o conteúdo é gravado em `tmp/` com o SHA-256 de cada bloco de 1 MiB, sincronizado (`fsync`), renomeado para `seg/`, a pasta é sincronizada, e só então o índice confirma a versão. Queda antes da confirmação deixa no máximo lixo que o blobyard limpa depois; queda depois não perde a escrita.

Toda leitura confere os blocos pedidos. Bloco que não confere nunca é entregue: o cliente recebe erro ou um corpo incompleto. A verificação em segundo plano relê tudo a cada `--scrub-interval`.

Isso foi testado com simulação de queda em cada passo de disco e com `kill -9` durante escritas. Queda de energia em hardware real não foi testada. O formato em disco está em [docs/formato.md](docs/formato.md).

## A tela de saúde mostra objeto corrompido

O blobyard detecta e não conserta. Os outros objetos seguem íntegros e a marca é só informativa.

1. Veja se o disco está com defeito (SMART, log do sistema). Se estiver, mova os dados para outro disco.
2. Se você ainda tem o arquivo original, envie de novo.
3. Senão, ache os segmentos do objeto e copie os mesmos arquivos do backup, no mesmo caminho. Segmentos não mudam depois de gravados.

   ```sh
   grep -l '"key":"caminho/do/objeto"' dados/seg/*/*
   ```

   Se o segmento sumiu do disco, rode o `grep` na pasta do backup.

A leitura volta na hora e a marca sai na verificação seguinte.

## Backup e restauração

O `index.db` diz quais arquivos de `seg/` formam cada objeto, então **`index.db` e `seg/` têm de ser do mesmo momento**. Um índice antigo sobre um `seg/` novo faz os objetos recentes serem tratados como órfãos e apagados depois de 24 horas.

A v1 não tem backup a quente. Pare o blobyard (ou use um snapshot atômico do sistema de arquivos) e copie a pasta inteira:

```sh
cp -a dados dados-backup          # com o blobyard parado
```

Para restaurar, pare o blobyard, ponha a cópia inteira no lugar e inicie. Guarde o backup em outro disco: ele tem os objetos e os segredos das chaves extras, sem criptografia.

## Limites conhecidos

- Um nó e um disco, sem redundância: disco perdido é dado perdido, se não houver backup.
- Detecta corrupção e não conserta.
- Queda de energia em hardware real não foi testada.
- O blobyard foi desenvolvido no macOS. No Linux, a suíte roda só no CI (Ubuntu); a matriz completa e as medições são do macOS.
- Clientes fora dos quatro oficiais (SDK Go, AWS CLI, SDK JavaScript, SDK PHP) não foram testados. O AWS CLI v2 roda no CI só nos scripts de `compat/cli`, em Linux.
- Migração a partir do MinIO não foi testada.
- Um GET longo de objeto enviado em partes pode ser cortado se o objeto for sobrescrito ou apagado durante a leitura.
- A reserva de espaço é conferida por requisição: vários envios grandes ao mesmo tempo podem passar dela e encher o disco.
- Depois de um erro de E/S no índice, o servidor recusa escritas até ser reiniciado. Leituras seguem.
- Sem backup a quente e sem reconstrução do índice a partir dos segmentos.
- O console é testado no Chromium, no Firefox e no WebKit do Playwright, de 320 a 1920 px. Safari, aparelho real e leitor de tela não foram testados. Entrar de novo no mesmo navegador não encerra a sessão anterior no servidor, que vale até completar 12 horas.
- Sem Windows, SigV2, SigV4A, CORS, bucket público e métricas.

## Onde o blobyard fica

Conferido em 2026-12-22 nas páginas dos próprios projetos. Nenhum foi executado por nós; a tabela repete o que cada um publica.

| Projeto | Estado publicado | Licença | Fonte |
|---|---|---|---|
| MinIO (comunidade) | repositório arquivado em 2026-04-25, sem binários novos | AGPLv3 | <https://github.com/minio/minio> |
| Silo (`pgsty/silo`) | fork do MinIO com console, binários e imagens | AGPL-3.0-or-later | <https://github.com/pgsty/minio> |
| Garage | em Rust, pensado para vários nós; declara não ter versionamento | AGPL | <https://garagehq.deuxfleurs.fr> |
| SeaweedFS | distribuído; gateway S3 com versionamento e object lock | Apache-2.0 | <https://github.com/seaweedfs/seaweedfs> |
| RustFS | um nó e distribuído, com versionamento e console | Apache-2.0 | <https://github.com/rustfs/rustfs> |
| Versity Gateway | gateway S3 sobre POSIX e outros armazenamentos | Apache-2.0 | <https://github.com/versity/versitygw> |
| Ceph RGW | a API S3 mais completa das opções, com operação pesada | LGPL e outras | <https://lwn.net/Articles/1077739> |

Quem precisa de erasure coding, réplica, cluster, IAM, lifecycle ou criptografia no servidor deve usar uma dessas.

## Desenvolvimento

`make ci` roda o que o CI roda. Veja [CONTRIBUTING.md](CONTRIBUTING.md) e as [primeiras tarefas](docs/primeiras-tarefas.md). Números medidos em uma máquina de desenvolvimento estão em [docs/medicoes.md](docs/medicoes.md).

## Licença

[Apache-2.0](LICENSE). Componentes de terceiros em [NOTICE](NOTICE).
