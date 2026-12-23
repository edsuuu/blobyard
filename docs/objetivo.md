# blobyard: objetivo

## Para quem é

Pessoa ou time pequeno que guarda os próprios arquivos em um servidor só (VPS, homelab, servidor da empresa) e fala S3: backup, upload de aplicação (Laravel, Node, Go), artefato de build. É o caso em que hoje se usaria o MinIO em um nó.

Não é para quem precisa de alta disponibilidade, vários nós ou redundância entre discos. Para isso, veja "Onde o blobyard fica".

## O que a pessoa consegue

1. Sobe um binário com uma pasta de dados e duas variáveis de ambiente e tem um endpoint S3 em menos de 5 minutos.
2. Aponta o AWS CLI ou um SDK oficial da AWS trocando só endpoint e chaves, sem adaptar código.
3. Abre um console web para criar bucket, enviar, baixar, ver versões, gerar link assinado, criar chaves e ver a saúde do disco.
4. Confia no que foi confirmado: resposta 200 em escrita significa dado no disco, e byte corrompido é detectado e nunca entregue como bom.

## Onde o blobyard fica

Conferido em 2026-12-22 nas páginas dos próprios projetos. Nenhum deles foi executado por nós; a tabela repete o que cada um publica.

| Projeto | Estado publicado | Licença | Fonte |
|---|---|---|---|
| MinIO (comunidade) | Repositório arquivado em 2026-04-25, somente leitura. README: "THIS REPOSITORY IS NO LONGER MAINTAINED". Sem binários novos; aponta para AIStor Free e AIStor Enterprise | AGPLv3 | github.com/minio/minio |
| Silo (`pgsty/silo`, antes `pgsty/minio`) | Fork do MinIO com console completo, binários e imagens; versão `RELEASE.2026-12-16` | AGPL-3.0-or-later | github.com/pgsty/minio |
| Garage | Um daemon em Rust, pensado para vários nós modestos. A página de compatibilidade diz: "Garage does not (yet) support object versioning" | AGPL | garagehq.deuxfleurs.fr, referência de compatibilidade S3 |
| SeaweedFS | Distribuído; README lista versionamento e object lock no gateway S3; existe edição Enterprise à parte | Apache-2.0 | github.com/seaweedfs/seaweedfs |
| RustFS | README marca como disponíveis versionamento, modo de um nó, modo distribuído e console | Apache-2.0 | github.com/rustfs/rustfs |
| Versity Gateway | Gateway S3 em Go na frente de POSIX, ScoutFS, Azure ou outro S3; versionamento por `--versioning-dir`; WebGUI opcional | Apache-2.0 | github.com/versity/versitygw |
| Ceph RGW | A API S3 mais completa das opções, segundo a LWN; operação pesada, feita para escala grande | LGPL e outras | lwn.net/Articles/1077739 |

A LWN (artigo acima) registra a linha do tempo do MinIO: modo de manutenção em dezembro de 2025 e arquivamento em 2026.

O que o blobyard se propõe, e que tem de ser provado pelos critérios abaixo, não por comparação:

- Um binário Go, Apache-2.0, um nó, um disco.
- Compatibilidade demonstrada: matriz operação por cliente oficial da AWS, gerada pela suíte e publicada.
- Durabilidade explicada e testada: ordem de fsync, escrita atômica, simulação de queda em cada passo.
- Integridade conferida em toda leitura, bloco a bloco.

O que o blobyard não tem e os outros têm: redundância (erasure coding, réplica), cluster, políticas IAM, lifecycle, criptografia no servidor. Quem precisa disso deve usar uma das opções da tabela. Não afirmamos que o blobyard é mais rápido, mais seguro ou mais maduro que nenhuma delas.

## Critérios de aceite

Cada um é conferido por comando, com a saída registrada em `docs/validacao.md`. "Cliente oficial" é AWS SDK for Go v2, AWS CLI, AWS SDK for JavaScript v3 e AWS SDK for PHP v3, nas versões travadas em `compat/`.

**Instalação**

1. `go build ./cmd/blobyard` gera um binário único cuja única dependência de produção é `go.etcd.io/bbolt`. `blobyard serve --data DIR` sobe com `BLOBYARD_ROOT_ACCESS_KEY` e `BLOBYARD_ROOT_SECRET_KEY`; sem elas, ou com segredo menor que 16 caracteres, sai com código diferente de zero e mensagem que diz o que falta. Não existe credencial padrão. O blobyard só inicializa pasta inexistente ou vazia (tolera `lost+found` e `.DS_Store`): em pasta com outro conteúdo e sem `FORMAT`, ou com `FORMAT` e sem `index.db`, sai com erro claro sem criar, alterar nem apagar nada. Um segundo processo na mesma pasta sai em até 2 segundos com "pasta de dados em uso".
2. Seguindo só o README, em pasta vazia, a pessoa cria um bucket, envia e baixa um arquivo com o AWS CLI e o arquivo volta idêntico.

**Autenticação**

3. Requisições assinadas com SigV4 pelos quatro clientes oficiais são aceitas em HTTP e em HTTPS, em estilo de caminho e em estilo de host virtual (`--domain`). O host virtual é exercitado com `--domain localhost`; onde `<bucket>.localhost` não resolver, a matriz diz "não executado" para aquele cliente.
4. São recusadas com o erro S3 certo: segredo errado (`SignatureDoesNotMatch`), chave desconhecida (`InvalidAccessKeyId`), relógio fora de 15 minutos (`RequestTimeTooSkewed`), cabeçalho assinado adulterado, cabeçalho `x-amz-*` presente e não assinado, e requisição anônima (`AccessDenied`).
5. Os cinco modos de corpo são aceitos: SHA-256 literal, `UNSIGNED-PAYLOAD`, `STREAMING-UNSIGNED-PAYLOAD-TRAILER`, `STREAMING-AWS4-HMAC-SHA256-PAYLOAD` e `STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER`. Os três primeiros com cliente oficial; os dois últimos com o vetor de teste da documentação da AWS. Corpo com SHA-256 errado, assinatura de pedaço errada ou tamanho decodificado errado devolve 4xx e não cria objeto.
6. URL assinada de GET e de PUT gerada pelo SDK Go, pelo SDK JS e por `aws s3 presign` funciona com `curl` sem credencial. Expirada, adulterada ou com validade acima de 7 dias devolve 403 ou 400. A URL de PUT do SDK JS traz na query o checksum de um corpo vazio (`x-amz-checksum-crc32=AAAAAA==`): checksum que chega pela query nunca é conferido contra o corpo.
7. Uma chave extra restrita ao bucket X em modo leitura e escrita não lista nem lê o bucket Y; em modo somente leitura não escreve nem apaga; revogada, para de funcionar na requisição seguinte. CopyObject e UploadPartCopy exigem leitura no bucket de origem além de escrita no destino: a chave restrita a X que copia de Y recebe `AccessDenied` nas duas operações.

**Buckets e objetos**

8. Criar, listar, consultar e apagar bucket. Nome inválido devolve `InvalidBucketName`, repetido devolve `BucketAlreadyOwnedByYou`, e bucket com objeto, versão ou upload pendente devolve `BucketNotEmpty`.
9. Put, Get, Head e Delete preservam `Content-Type`, `Cache-Control`, `Content-Disposition`, `Content-Encoding` e `x-amz-meta-*`. `aws-chunked` em `Content-Encoding` é codificação de transporte dos SDKs: não é guardado nem devolvido; o resto do valor (por exemplo `gzip`) fica. O ETag de PUT simples é o MD5 do conteúdo.
10. Chaves com espaço, acento, `+`, `%` e 1024 bytes funcionam. `a//b`, `a/./b` e `a/../b` são chaves literais, cada uma um objeto próprio: o caminho da requisição nunca é normalizado nem redirecionado. `a` e `a/b` coexistem. `A` e `a` são objetos diferentes, inclusive em disco que não diferencia maiúsculas (APFS padrão).
11. Range (`bytes=a-b`, `a-`, `-n`) devolve 206 com `Content-Range` certo; faixa impossível devolve 416. `If-Match`, `If-None-Match`, `If-Modified-Since` e `If-Unmodified-Since` valem em GET e HEAD. `If-None-Match: *` em PUT devolve 412 se o objeto existe, mesmo com dois PUTs simultâneos.
12. CopyObject (mesmo bucket, outro bucket, versão de origem, metadados copiados ou substituídos) e DeleteObjects com até 1000 chaves.
13. ListObjectsV2 e ListObjects com prefixo, delimitador, limite, paginação e `encoding-type=url`: 2500 objetos paginados de 1000 em 1000 devolvem cada chave uma única vez, em ordem de bytes.
14. `x-amz-acl` em PUT é aceito e ignorado, e GetObjectAcl e GetBucketAcl devolvem ACL privada fixa: é o que o adaptador S3 do Flysystem (Laravel) envia por padrão. Tudo é privado.
15. Operação fora da v1 (lifecycle, política, tagging, object lock, criptografia, notificação, website, CORS) devolve `501 NotImplemented` em XML. Nunca 200 silencioso nem 500. Exceção: ler as tags de um objeto devolve a lista vazia, que é a verdade, porque o AWS CLI v2 consulta antes de copiar.

**Multipart**

16. Um arquivo de 64 MiB enviado por `aws s3 cp` e pelo gerenciador de upload do SDK Go volta idêntico byte a byte, com ETag no formato `md5-N`.
17. Create, UploadPart, UploadPartCopy, Complete, Abort, ListParts e ListMultipartUploads. Parte menor que 5 MiB que não é a última devolve `EntityTooSmall`; parte inexistente ou ETag errado devolve `InvalidPart`; abortar libera o espaço em disco.

**Versionamento**

18. Com versionamento ligado: cada PUT cria versão; GET por `versionId` devolve a versão certa; DELETE sem `versionId` cria marcador (GET passa a dar 404 com `x-amz-delete-marker: true`); DELETE com `versionId` apaga de vez; apagar o marcador traz o objeto de volta.
19. ListObjectVersions paginado devolve versões e marcadores da mais nova para a mais antiga, com `IsLatest` certo. Com versionamento suspenso, o PUT sobrescreve a versão `null` e mantém as demais.

**Integridade e durabilidade**

20. Checksums `crc32`, `crc32c`, `crc64nvme`, `sha1` e `sha256`, em cabeçalho ou em trailer, e `Content-MD5` são conferidos. Divergência devolve `BadDigest` e nada é gravado. GET com `x-amz-checksum-mode: ENABLED` devolve o checksum guardado e o SDK valida a resposta.
21. Simulação de queda de energia: para cada passo de disco de PUT, sobrescrita, DELETE e Complete de multipart, uma queda naquele ponto seguida de reabertura nunca perde escrita confirmada e nunca expõe objeto parcial. Vale nas duas variantes de queda: operações de diretório não sincronizadas perdidas e persistidas.
22. `kill -9` no servidor durante escritas concorrentes, 20 vezes seguidas: todo objeto cuja escrita recebeu 200 volta com o mesmo SHA-256; nenhum objeto listado falha ao ser lido.
23. Um byte trocado em um arquivo de dados: GET e GET com Range sobre o trecho nunca completam uma resposta 200 ou 206 com o conteúdo adulterado (erro antes do corpo ou conexão cortada). Arquivo truncado ou ausente: idem. Range fora do trecho estragado continua funcionando. A verificação em segundo plano encontra, marca, registra em log e mostra no console; a marca é informativa e não bloqueia leitura. Com o arquivo restaurado do backup, o objeto volta a ser lido na hora e a verificação seguinte limpa a marca. Leitura simultânea a sobrescrita ou DELETE da mesma chave nunca devolve 500 nem gera marca. Os outros objetos seguem intactos.
24. Quando o espaço livre menos o tamanho declarado do envio fica abaixo da reserva, PUT devolve erro antes de gravar o corpo, não deixa resto em disco e DELETE continua funcionando. Ao iniciar, `tmp/` é limpa. Segmento órfão com mais de 24 horas e upload multipart parado há mais de 7 dias são removidos pela verificação. A coleta nunca remove segmento de dado confirmado: nem quando um Complete de partes antigas acontece durante a coleta, nem com registro do índice ilegível (nesse caso não coleta nada).
25. Enviar um objeto de 1 GiB não faz a memória residente do servidor passar de 200 MiB.

**Console**

26. Entrar com a chave raiz e, só com teclado: criar bucket, enviar arquivo, navegar por prefixo, baixar, apagar, ligar versionamento, ver versões, restaurar e apagar versão, gerar link assinado, criar e revogar chave, e ver a tela de saúde (disco, última verificação, objetos corrompidos, uploads pendentes).
27. Sessão em cookie `HttpOnly` e `SameSite=Strict`. Requisição que altera estado sem o cabeçalho anti-CSRF devolve 403. Cinco senhas erradas seguidas bloqueiam novas tentativas por um tempo. Download sai com `Content-Disposition: attachment` e `X-Content-Type-Options: nosniff`. Nome de objeto com HTML aparece como texto.
28. Contraste AA em tema claro e escuro (conferido por script sobre os tokens), foco visível e `prefers-reduced-motion` respeitado.

**Prova pública**

29. `docs/compatibilidade.md` é gerado pela suíte: operação por cliente, versão do cliente, data, passou ou falhou. Toda operação da v1 passa em todo cliente oficial que a expõe. O que não foi exercitado por cliente oficial aparece como tal.
30. `docs/validacao.md` traz números medidos nesta máquina, sem promessa: PUT de 64 KiB por segundo (1 e 8 clientes) e MB/s de PUT e GET de 1 GiB.
31. Repositório com Apache-2.0, README em português e `README.en.md`, guia de contribuição, código de conduta, política de segurança, modelos de issue e PR, CI que roda a mesma suíte e lista de primeiras tarefas. `site/` estático com prints e vídeo gravados do produto rodando. O README lista os limites conhecidos.

## Fora da v1

Próximas versões, nesta ordem de interesse:

- CORS configurável para upload direto do navegador de outra origem.
- Bucket público para leitura anônima.
- Métricas Prometheus.
- Reconstrução do índice a partir dos cabeçalhos dos segmentos e backup a quente do índice.
- Guia de migração a partir do MinIO, testado contra um MinIO real.
- Lifecycle (expiração de objetos e de versões antigas).
- Testes com rclone, restic, mc, s3cmd e SDKs Java, .NET e Rust.

Fora de escopo até segunda ordem: erasure coding, vários discos, cluster e replicação, IAM com políticas, STS e OIDC, política de bucket, ACL de verdade, object lock, criptografia no servidor (SSE), notificações, tagging, website estático, S3 Select, upload por formulário POST, SigV2, SigV4A, ACME, compressão, cotas, Windows.

## O que não dá para provar aqui

- Queda de energia em hardware real. O que se prova é a ordem das operações de disco em simulação e a queda de processo.
- Linux, o alvo de produção: nesta máquina só compila (`GOOS=linux`). Execução fica para o CI, depois da publicação, ou para quando o Docker estiver ligado.
- AWS CLI v2: não está instalado e não vem de registro de pacotes. Aqui roda o AWS CLI v1 travado; o v2 roda no CI.
- Migração a partir de um MinIO real.
