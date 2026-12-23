# Compatibilidade do blobyard

Gerado por `make matriz` em 2026-12-23. Não edite à mão.

Cada célula resume quatro passadas, cada uma contra um servidor novo em `127.0.0.1`: HTTP e HTTPS, em estilo de caminho e de host virtual (`--domain localhost`). "passou 4/4" quer dizer que passou nas quatro; o que foge disso diz em qual. Os números entre colchetes são as notas do fim.

## Clientes

| Cliente | Versão executada |
|---|---|
| SDK Go | SDK for Go v2 v1.51.2, service/s3 v1.119.3 |
| AWS CLI | aws-cli/1.46.3 botocore/1.43.62 |
| SDK JavaScript | SDK for JavaScript v3, client-s3 3.1196.0, lib-storage 3.1196.0, Node 24.15.0 |
| SDK PHP | SDK for PHP v3 3.415.5, PHP 8.4.20, flysystem-aws-s3-v3 3.35.3 |

## Assinatura e endereço

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| estilo de endereço conferido nas requisições | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| segredo errado é recusado | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| chave desconhecida é recusada | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |

## Buckets

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| CreateBucket | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| HeadBucket | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| ListBuckets | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| GetBucketLocation | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| GetBucketAcl | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| PutBucketVersioning | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| GetBucketVersioning | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| DeleteBucket | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |

## Objetos

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| PutObject | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| HeadObject | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| GetObject | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| metadados e cabeçalhos preservados | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| x-amz-acl aceito no PUT e GetObjectAcl privada | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| Range | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| If-Match e If-None-Match no GET | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| If-None-Match: * no PUT | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| CopyObject | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| DeleteObject | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| DeleteObjects | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| ciclo de versões e marcador de exclusão | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| operação fora da v1 responde NotImplemented | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |

## Chaves

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| chave com espaço, acento, + e % | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| chave de 1024 bytes | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| chave a//b | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| chave a/./b | passou 4/4 | passou 4/4 | passou 4/4 | normalizada pelo cliente [1] |
| chave a/../b | passou 4/4 | passou 4/4 | passou 4/4 | normalizada pelo cliente [1] |

## Listagem

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| ListObjectsV2 | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| ListObjects | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| ListObjectVersions | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |

## Multipart

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| CreateMultipartUpload | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| UploadPart | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| UploadPartCopy | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| ListParts | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| ListMultipartUploads | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| CompleteMultipartUpload | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| AbortMultipartUpload | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| envio de 64 MiB em partes pela ferramenta do cliente | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |

## Integridade

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| checksum crc32 | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| checksum crc32c | passou 4/4 | passou 4/4 [2] | passou 4/4 | passou 4/4 [3] |
| checksum crc64nvme | passou 4/4 | passou 4/4 [2] | passou 4/4 | passou 4/4 [3] |
| checksum sha1 | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| checksum sha256 | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| checksum errado é recusado | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |

## URL assinada

| Operação | SDK Go | AWS CLI | SDK JavaScript | SDK PHP |
|---|---|---|---|---|
| URL assinada de GET | passou 4/4 | passou 4/4 | passou 4/4 | passou 4/4 |
| URL assinada de PUT | passou 4/4 | não se aplica [4] | passou 4/4 | passou 4/4 |
| URL assinada com //, /./ e /../ | passou 4/4 | passou 4/4 [5] | passou 4/4 | passou 4/4 |

## Fora dos clientes oficiais

| O que | Resultado |
|---|---|
| Flysystem (Laravel): gravar, ler, listar, copiar, mover e apagar | passou 4/4 |

## O que nenhum cliente oficial daqui exercitou

| O que | Situação |
|---|---|
| Corpo em `STREAMING-AWS4-HMAC-SHA256-PAYLOAD` | vetor da AWS, sem cliente oficial |
| Corpo em `STREAMING-AWS4-HMAC-SHA256-PAYLOAD-TRAILER` | vetor da AWS, sem cliente oficial |
| AWS CLI v2 | não executado nesta máquina |

## Notas

1. o libcurl reescreve o caminho depois de assinado; passa com 'http' => ['curl' => [CURLOPT_PATH_AS_IS => true]]
2. valor enviado pronto: o AWS CLI só o calcula com botocore[crt]
3. valor enviado pronto: o SDK PHP só o calcula com a extensão awscrt
4. o AWS CLI não assina URL de PUT
5. só GET: o AWS CLI não assina PUT
