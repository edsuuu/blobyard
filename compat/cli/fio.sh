#!/usr/bin/env bash
# Primeiro uso com o AWS CLI: criar bucket, enviar, listar, baixar, comparar e apagar.
source "$(dirname "$0")/env.sh"

"$AWS_BIN" --version
start_server

head -c 3000000 /dev/urandom >"$work_dir/sent.bin"
s3 mb s3://fio
s3 cp --only-show-errors "$work_dir/sent.bin" "s3://fio/pasta/com espaço + é.bin"
s3 ls | grep -q ' fio$'
s3 ls s3://fio | grep -q 'PRE pasta/$'
s3 ls s3://fio/pasta/ | grep -q ' 3000000 com espaço + é.bin$'
s3 cp --only-show-errors "s3://fio/pasta/com espaço + é.bin" "$work_dir/received.bin"
cmp "$work_dir/sent.bin" "$work_dir/received.bin"
s3 cp --only-show-errors --metadata dono=x "$work_dir/sent.bin" s3://fio/metadado
returned="$(s3api head-object --bucket fio --key metadado --query Metadata --output json | tr -d ' \n')"
if [ "$returned" != '{"dono":"x"}' ]; then
  echo "metadado voltou como $returned" >&2
  exit 1
fi
s3 rm s3://fio/metadado
if s3 rb s3://fio 2>"$work_dir/refused.txt"; then
  echo "rb apagou um bucket com objeto" >&2
  exit 1
fi
grep -q BucketNotEmpty "$work_dir/refused.txt"
s3 rm "s3://fio/pasta/com espaço + é.bin"
s3 rb s3://fio
echo "fio.sh: passou"
