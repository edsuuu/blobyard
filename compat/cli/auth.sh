#!/usr/bin/env bash
# AWS CLI em HTTPS, onde o corpo vai em aws-chunked com checksum em trailer, e URL assinada com curl.
source "$(dirname "$0")/env.sh"

openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj "/CN=blobyard teste" \
  -addext "subjectAltName=IP:127.0.0.1,DNS:localhost" \
  -keyout "$work_dir/key.pem" -out "$work_dir/ca.pem" 2>/dev/null
export AWS_CA_BUNDLE="$work_dir/ca.pem" AWS_SCHEME=https
start_server --tls-cert "$work_dir/ca.pem" --tls-key "$work_dir/key.pem"

fail() {
  echo "$1" >&2
  exit 1
}

# request MÉTODO URL [opções do curl] grava o corpo em answer.txt e imprime o status.
request() {
  local method="$1" url="$2"
  shift 2
  curl --silent --show-error --cacert "$AWS_CA_BUNDLE" --request "$method" --output "$work_dir/answer.txt" --write-out '%{http_code}' "$@" "$url"
}

head -c 3000000 /dev/urandom >"$work_dir/sent.bin"
s3 mb s3://auth
s3 cp --only-show-errors "$work_dir/sent.bin" "s3://auth/com espaço + é.bin"
s3 cp --only-show-errors --content-encoding gzip "$work_dir/sent.bin" s3://auth/gzip
s3 cp --only-show-errors "s3://auth/com espaço + é.bin" "$work_dir/received.bin"
cmp "$work_dir/sent.bin" "$work_dir/received.bin"

encoding="$(s3api head-object --bucket auth --key "com espaço + é.bin" --query ContentEncoding --output text)"
[ "$encoding" = None ] || fail "Content-Encoding devia estar vazio e voltou $encoding"
encoding="$(s3api head-object --bucket auth --key gzip --query ContentEncoding --output text)"
[ "$encoding" = gzip ] || fail "Content-Encoding devia ser gzip e voltou $encoding"

# U+202F, do nome de captura de tela do macOS: o AWS CLI o assina como espaço comum, ao contrário dos
# SDKs Go e PHP. A volta não é comparada porque o AWS CLI lê cabeçalho de resposta como Latin-1.
s3api put-object --bucket auth --key captura >/dev/null \
  --content-disposition "attachment; filename=\"Captura 10.00$(printf '\342\200\257')PM.png\""

# Sem signature_version o AWS CLI v1 assina a URL em SigV2. A recusa tem de dizer o que configurar.
url="$(s3 presign s3://auth/gzip)"
if [[ "$url" == *AWSAccessKeyId=* ]]; then
  [ "$(request GET "$url")" = 400 ] || fail "URL SigV2 não recebeu 400"
  grep -q s3v4 "$work_dir/answer.txt"
  echo "URL SigV2 recusada com explicação"
fi

printf '[default]\ns3 =\n  signature_version = s3v4\n' >"$work_dir/config"
url="$(AWS_CONFIG_FILE="$work_dir/config" s3 presign "s3://auth/com espaço + é.bin" --expires-in 600)"
[ "$(request GET "$url")" = 200 ] || fail "URL assinada recusada: $(cat "$work_dir/answer.txt")"
cmp "$work_dir/sent.bin" "$work_dir/answer.txt"
[ "$(request GET "${url/com/sem}")" = 403 ] || fail "URL adulterada aceita"
grep -q SignatureDoesNotMatch "$work_dir/answer.txt"
[ "$(request PUT "$url" --data-binary x)" = 403 ] || fail "URL de GET aceitou PUT"

url="$(AWS_CONFIG_FILE="$work_dir/config" s3 presign s3://auth/gzip --expires-in 1)"
sleep 2.1
[ "$(request GET "$url")" = 403 ] || fail "URL vencida aceita"
grep -q AccessDenied "$work_dir/answer.txt"
echo "auth.sh: passou"
