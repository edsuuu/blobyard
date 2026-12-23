#!/usr/bin/env bash
# A v1 inteira pelo AWS CLI, uma linha de resultado por operação. Quem monta a matriz é
# compat/go/matriz_test.go, que passa BLOBYARD_ENDPOINT, BLOBYARD_STYLE (path ou virtual) e BLOBYARD_CA.
# Sozinho, sobe o próprio blobyard em HTTP e estilo de caminho.
source "$(dirname "$0")/env.sh"

export LC_ALL=en_US.UTF-8
endpoint="${BLOBYARD_ENDPOINT:-}"
style="${BLOBYARD_STYLE:-path}"
if [ -z "$endpoint" ]; then
  start_server
  endpoint="http://127.0.0.1:$port"
fi
if [ -n "${BLOBYARD_CA:-}" ]; then
  export AWS_CA_BUNDLE="$BLOBYARD_CA"
fi
printf '[default]\ns3 =\n  signature_version = s3v4\n  addressing_style = %s\n' "$style" >"$work_dir/config"
export AWS_CONFIG_FILE="$work_dir/config"
cd "$work_dir"

# cli roda o AWS CLI com --debug e guarda o endereço de cada requisição: é o que prova o estilo usado.
# Na saída de erro fica só o que explica a falha.
cli() {
  local status=0
  "$AWS_BIN" --endpoint-url "$endpoint" --debug "$@" 2>debug.log || status=$?
  grep -o "'url': '[^']*'" debug.log >>urls.log || true
  grep -E '^(An error occurred|fatal error|upload failed|download failed|copy failed|aws)' debug.log >&2 || true
  return "$status"
}

# Sem --debug: s3 presign só monta a URL.
presign() {
  "$AWS_BIN" --endpoint-url "$endpoint" s3 presign "$1"
}

api() {
  cli s3api "$@"
}

# query OPERAÇÃO EXPRESSÃO [opções] devolve só o que a expressão escolher, em texto.
query() {
  local operation="$1" expression="$2"
  shift 2
  api "$operation" "$@" --query "$expression" --output text
}

same() {
  [ "$1" = "$2" ] || {
    echo "voltou '$1' e era '$2'" >&2
    return 1
  }
}

# like TEXTO PADRÃO. Asserção com [[ ]] solto não serve: no bash 3.2 do macOS ele falha sem disparar o set -e.
like() {
  [[ "$1" == $2 ]] || {
    echo "voltou '$1' e devia casar com '$2'" >&2
    return 1
  }
}

# refused CÓDIGO comando... passa quando o comando falha com aquele código.
refused() {
  local code="$1"
  shift
  if "$@" >refused.out 2>refused.log; then
    echo "devia recusar com $code e aceitou" >&2
    return 1
  fi
  grep -q "($code)" refused.log || {
    cat refused.log >&2
    return 1
  }
}

failures=0
# check OPERAÇÃO função [detalhe quando passa]
check() {
  local status
  set +e
  (
    set -e
    "$2"
  ) >check.log 2>&1
  status=$?
  set -e
  if [ "$status" -eq 0 ]; then
    printf 'resultado\t%s\tpassou\t%s\n' "$1" "${3:-}"
    return
  fi
  printf 'resultado\t%s\tfalhou\t%s\n' "$1" "$(tail -c 600 check.log | tr '\t\n' '  ')"
  failures=$((failures + 1))
}

# object BUCKET CHAVE confere que o objeto guarda o texto dado.
object() {
  api get-object --bucket "$1" --key "$2" received >/dev/null
  same "$(cat received)" "$3"
}

put() {
  printf '%s' "$3" >body
  api put-object --bucket "$1" --key "$2" --body body >/dev/null
}

printf 'resultado\tversão\tpassou\t%s\n' "$("$AWS_BIN" --version 2>&1 | cut -d' ' -f1,4)"

create_bucket() {
  api create-bucket --bucket matriz-origem >/dev/null
  api create-bucket --bucket matriz-destino >/dev/null
  refused BucketAlreadyOwnedByYou api create-bucket --bucket matriz-origem
}
check CreateBucket create_bucket
head_bucket() { api head-bucket --bucket matriz-origem; }
check HeadBucket head_bucket
list_buckets() { same "$(query list-buckets 'length(Buckets)')" 2; }
check ListBuckets list_buckets
bucket_location() { same "$(query get-bucket-location LocationConstraint --bucket matriz-origem)" None; }
check GetBucketLocation bucket_location
bucket_acl() { same "$(query get-bucket-acl 'Grants[].Permission' --bucket matriz-origem)" FULL_CONTROL; }
check GetBucketAcl bucket_acl

wrong_secret() {
  AWS_SECRET_ACCESS_KEY=outro-segredo-qualquer refused SignatureDoesNotMatch api list-objects-v2 --bucket matriz-origem
}
check "segredo errado é recusado" wrong_secret
unknown_key() {
  AWS_ACCESS_KEY_ID=NAOEXISTE refused InvalidAccessKeyId api list-objects-v2 --bucket matriz-origem
}
check "chave desconhecida é recusada" unknown_key

document='conteúdo do documento'
printf '%s' "$document" >document
put_object() {
  local etag
  etag="$(query put-object ETag --bucket matriz-origem --key doc.txt --body document --content-type text/plain \
    --cache-control max-age=60 --content-disposition inline --content-language pt-BR --metadata dono=x)"
  same "${#etag}" 34
}
check PutObject put_object
head_object() { same "$(query head-object ContentLength --bucket matriz-origem --key doc.txt)" "$(wc -c <document | tr -d ' ')"; }
check HeadObject head_object
get_object() { object matriz-origem doc.txt "$document"; }
check GetObject get_object
described() {
  same "$(query head-object '[ContentType,CacheControl,ContentDisposition,ContentLanguage,Metadata.dono]' --bucket matriz-origem --key doc.txt)" \
    "$(printf 'text/plain\tmax-age=60\tinline\tpt-BR\tx')"
}
check "metadados e cabeçalhos preservados" described
private_acl() {
  api put-object --bucket matriz-origem --key acl --body document --acl public-read >/dev/null
  same "$(query get-object-acl 'Grants[].Grantee.Type' --bucket matriz-origem --key acl)" CanonicalUser
}
check "x-amz-acl aceito no PUT e GetObjectAcl privada" private_acl

special_key='pasta/com espaço + é %41.bin'
special() {
  put matriz-origem "$special_key" especial
  query list-objects-v2 'Contents[].Key' --bucket matriz-origem | tr '\t' '\n' | grep -qxF "$special_key"
  object matriz-origem "$special_key" especial
}
check "chave com espaço, acento, + e %" special
long_key="$(printf 'é%.0s' {1..512})"
long() {
  put matriz-origem "$long_key" longa
  object matriz-origem "$long_key" longa
}
check "chave de 1024 bytes" long

# a/b e b entram antes: uma chave normalizada cairia em cima deles.
put matriz-origem a/b a/b
put matriz-origem b b
for literal_key in a//b a/./b a/../b; do
  literal() {
    put matriz-origem "$literal_key" "$literal_key"
    query list-objects-v2 'Contents[].Key' --bucket matriz-origem | tr '\t' '\n' | grep -qxF "$literal_key"
    object matriz-origem a/b a/b
    object matriz-origem b b
    object matriz-origem "$literal_key" "$literal_key"
  }
  check "chave $literal_key" literal
done

printf 123456789 >digits
api put-object --bucket matriz-origem --key digitos --body digits >/dev/null
ranges() {
  local wanted expected
  for wanted in 1-3:234 7-:89 -2:89; do
    expected="${wanted#*:}"
    api get-object --bucket matriz-origem --key digitos --range "bytes=${wanted%:*}" received >/dev/null
    same "$(cat received)" "$expected"
  done
}
check Range ranges
conditions() {
  local etag
  etag="$(query head-object ETag --bucket matriz-origem --key doc.txt)"
  api get-object --bucket matriz-origem --key doc.txt --if-match "$etag" received >/dev/null
  refused PreconditionFailed api get-object --bucket matriz-origem --key doc.txt --if-match '"outro"' received
  refused 304 api get-object --bucket matriz-origem --key doc.txt --if-none-match "$etag" received
}
check "If-Match e If-None-Match no GET" conditions
only_new() {
  printf primeiro >body
  api put-object --bucket matriz-origem --key unica --body body --if-none-match '*' >/dev/null
  printf segundo >body
  refused PreconditionFailed api put-object --bucket matriz-origem --key unica --body body --if-none-match '*'
  object matriz-origem unica primeiro
}
check "If-None-Match: * no PUT" only_new

# checksum CAMPO VALOR [opções do put-object] envia os dígitos e confere o checksum devolvido.
checksum() {
  local field="$1" expected="$2"
  shift 2
  api put-object --bucket matriz-origem --key "checksum-$field" --body digits "$@" >/dev/null
  same "$(query get-object "$field" --bucket matriz-origem --key "checksum-$field" --checksum-mode ENABLED received)" "$expected"
  same "$(cat received)" 123456789
}
crc32() { checksum ChecksumCRC32 y/Q5Jg== --checksum-algorithm CRC32; }
check "checksum crc32" crc32
# O AWS CLI só calcula CRC32C e CRC64NVME com a extensão CRT: o valor vai pronto.
crc32c() { checksum ChecksumCRC32C 4waSgw== --checksum-crc32-c 4waSgw==; }
check "checksum crc32c" crc32c "valor enviado pronto: o AWS CLI só o calcula com botocore[crt]"
crc64nvme() { checksum ChecksumCRC64NVME rosUhgp5mIg= --checksum-crc64-nvme rosUhgp5mIg=; }
check "checksum crc64nvme" crc64nvme "valor enviado pronto: o AWS CLI só o calcula com botocore[crt]"
sha1() { checksum ChecksumSHA1 98O8HYCOBHMq32eZZczDTKeuNEE= --checksum-algorithm SHA1; }
check "checksum sha1" sha1
sha256() { checksum ChecksumSHA256 FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU= --checksum-algorithm SHA256; }
check "checksum sha256" sha256
bad_checksum() {
  printf 123456780 >body
  refused BadDigest api put-object --bucket matriz-origem --key recusado --body body \
    --checksum-sha256 FeKw08M4keuw8e9gnsQZQgwg4yDOlMZfvIwzEkSOsiU=
  refused 404 api head-object --bucket matriz-origem --key recusado
}
check "checksum errado é recusado" bad_checksum

listed=(p/1 p/2 p/3 'q r/é+1' z)
api create-bucket --bucket matriz-lista >/dev/null
for key in "${listed[@]}"; do
  put matriz-lista "$key" "$key"
done
expected_keys="$(printf '%s\n' "${listed[@]}")"
# keys OPERAÇÃO CAMPO percorre as páginas de duas em duas.
keys() {
  query "$1" "$2[].Key" --bucket matriz-lista --page-size 2 | tr '\t' '\n'
}
list_v2() {
  same "$(keys list-objects-v2 Contents)" "$expected_keys"
  same "$(query list-objects-v2 '[length(CommonPrefixes), length(Contents)]' --bucket matriz-lista --delimiter /)" "$(printf '2\t1')"
}
check ListObjectsV2 list_v2
list_v1() { same "$(keys list-objects Contents)" "$expected_keys"; }
check ListObjects list_v1
list_versions() { same "$(keys list-object-versions Versions)" "$expected_keys"; }
check ListObjectVersions list_versions

copy_object() {
  api copy-object --bucket matriz-destino --key copia --copy-source matriz-origem/doc.txt >/dev/null
  api copy-object --bucket matriz-destino --key trocada --copy-source matriz-origem/doc.txt \
    --metadata-directive REPLACE --metadata dono=y >/dev/null
  same "$(query head-object Metadata.dono --bucket matriz-destino --key copia)" x
  same "$(query head-object Metadata.dono --bucket matriz-destino --key trocada)" y
  object matriz-destino copia "$document"
}
check CopyObject copy_object

api create-bucket --bucket matriz-versoes >/dev/null
enable_versioning() { api put-bucket-versioning --bucket matriz-versoes --versioning-configuration Status=Enabled; }
check PutBucketVersioning enable_versioning
get_versioning() { same "$(query get-bucket-versioning Status --bucket matriz-versoes)" Enabled; }
check GetBucketVersioning get_versioning
versions() {
  local first marker
  printf um >body
  first="$(query put-object VersionId --bucket matriz-versoes --key v --body body)"
  put matriz-versoes v dois
  api get-object --bucket matriz-versoes --key v --version-id "$first" received >/dev/null
  same "$(cat received)" um
  marker="$(query delete-object VersionId --bucket matriz-versoes --key v)"
  refused NoSuchKey api get-object --bucket matriz-versoes --key v received
  same "$(query list-object-versions '[length(Versions), length(DeleteMarkers)]' --bucket matriz-versoes)" "$(printf '2\t1')"
  api delete-object --bucket matriz-versoes --key v --version-id "$marker" >/dev/null
  api delete-object --bucket matriz-versoes --key v --version-id "$first" >/dev/null
  refused NoSuchVersion api get-object --bucket matriz-versoes --key v --version-id "$first" received
  object matriz-versoes v dois
}
check "ciclo de versões e marcador de exclusão" versions

head -c 5242880 /dev/urandom >part
head -c 67108864 /dev/urandom >large
create_upload() {
  query create-multipart-upload UploadId --bucket matriz-destino --key em-partes >upload_id
}
check CreateMultipartUpload create_upload
upload_id="$(cat upload_id 2>/dev/null || true)"
partial=(--bucket matriz-destino --key em-partes --upload-id "$upload_id")
upload_part() {
  query upload-part ETag "${partial[@]}" --part-number 1 --body part >first_etag
}
check UploadPart upload_part
upload_part_copy() {
  query upload-part-copy CopyPartResult.ETag "${partial[@]}" --part-number 2 \
    --copy-source matriz-origem/digitos --copy-source-range bytes=0-3 >second_etag
  # aws s3 cp entre buckets acima de 8 MiB também usa UploadPartCopy.
  cli s3 cp --only-show-errors large s3://matriz-origem/para-copiar
  cli s3 cp --only-show-errors s3://matriz-origem/para-copiar s3://matriz-destino/copiado
  cli s3 cp --only-show-errors s3://matriz-destino/copiado received
  cmp large received
}
check UploadPartCopy upload_part_copy
list_parts() { same "$(query list-parts 'Parts[].Size' "${partial[@]}")" "$(printf '5242880\t4')"; }
check ListParts list_parts
list_uploads() { same "$(query list-multipart-uploads 'Uploads[].UploadId' --bucket matriz-destino)" "$upload_id"; }
check ListMultipartUploads list_uploads
complete_upload() {
  local etag
  printf '{"Parts":[{"PartNumber":1,"ETag":%s},{"PartNumber":2,"ETag":%s}]}' \
    "\"$(tr -d '"' <first_etag | sed 's/.*/\\"&\\"/')\"" "\"$(tr -d '"' <second_etag | sed 's/.*/\\"&\\"/')\"" >parts.json
  etag="$(query complete-multipart-upload ETag "${partial[@]}" --multipart-upload file://parts.json)"
  like "$etag" '*-2"'
  api get-object --bucket matriz-destino --key em-partes received >/dev/null
  cat part <(printf 1234) | cmp - received
}
check CompleteMultipartUpload complete_upload
abort_upload() {
  local id
  id="$(query create-multipart-upload UploadId --bucket matriz-destino --key abortado)"
  api abort-multipart-upload --bucket matriz-destino --key abortado --upload-id "$id"
  refused NoSuchUpload api list-parts --bucket matriz-destino --key abortado --upload-id "$id"
}
check AbortMultipartUpload abort_upload
managed() {
  cli s3 cp --only-show-errors large s3://matriz-destino/grande
  like "$(query head-object ETag --bucket matriz-destino --key grande)" '*-8"'
  cli s3 cp --only-show-errors s3://matriz-destino/grande received
  cmp large received
}
check "envio de 64 MiB em partes pela ferramenta do cliente" managed

# fetch URL [opções do curl] grava o corpo em received e imprime o status. --path-as-is porque, sem
# ele, /./ e /../ saem da URL assinada antes do envio.
fetch() {
  local url="$1"
  shift
  curl --silent --show-error --path-as-is ${BLOBYARD_CA:+--cacert "$BLOBYARD_CA"} --output received --write-out '%{http_code}' "$@" "$url"
}
signed_get() {
  local url
  url="$(presign s3://matriz-origem/doc.txt)"
  echo "'url': '$url'" >>urls.log
  same "$(fetch "$url")" 200
  same "$(cat received)" "$document"
  same "$(fetch "${url/doc.txt/outro}")" 403
}
check "URL assinada de GET" signed_get
signed_literal() {
  local key url
  for key in a//b a/./b a/../b; do
    put matriz-origem "$key" "assinado $key"
    url="$(presign "s3://matriz-origem/$key")"
    same "$(fetch "$url")" 200
    same "$(cat received)" "assinado $key"
  done
}
check "URL assinada com //, /./ e /../" signed_literal "só GET: o AWS CLI não assina PUT"

outside_v1() { refused NotImplemented api get-bucket-policy --bucket matriz-origem; }
check "operação fora da v1 responde NotImplemented" outside_v1
delete_object() {
  api delete-object --bucket matriz-lista --key z >/dev/null
  refused NoSuchKey api get-object --bucket matriz-lista --key z received
}
check DeleteObject delete_object
delete_objects() {
  printf '{"Objects":[{"Key":"p/1"},{"Key":"p/2"},{"Key":"p/3"},{"Key":"q r/é+1"}]}' >delete.json
  same "$(query delete-objects 'length(Deleted)' --bucket matriz-lista --delete file://delete.json)" 4
  same "$(query list-objects-v2 'length(Contents || `[]`)' --bucket matriz-lista)" 0
}
check DeleteObjects delete_objects
delete_bucket() {
  refused BucketNotEmpty api delete-bucket --bucket matriz-origem
  api delete-bucket --bucket matriz-lista
}
check DeleteBucket delete_bucket

address_style() {
  local hosts wrong
  hosts="$(sed -E "s#.*'url': 'https?://([^:/]+).*#\1#" urls.log)"
  # Sem endereço registrado não há o que conferir, e a passada não pode valer.
  [ "$(wc -l <<<"$hosts")" -gt 50 ]
  if [ "$style" = path ]; then
    wrong="$(grep -vx '127\.0\.0\.1' <<<"$hosts" || true)"
  else
    grep -q '\.localhost$' <<<"$hosts" || {
      echo "nenhuma requisição em <bucket>.localhost" >&2
      return 1
    }
    # ListBuckets não tem bucket e vai para o nome base.
    wrong="$(grep -vE '^([a-z0-9-]+\.)?localhost$' <<<"$hosts" || true)"
  fi
  same "$wrong" ""
}
check "estilo de endereço conferido nas requisições" address_style

[ "$failures" -eq 0 ]
