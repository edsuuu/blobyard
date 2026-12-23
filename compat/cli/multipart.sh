#!/usr/bin/env bash
# 64 MiB em partes com o AWS CLI: enviar, baixar, comparar, mover entre buckets e abortar.
source "$(dirname "$0")/env.sh"
start_server

fail() {
  echo "$1" >&2
  exit 1
}

segments() {
  find "$work_dir/data/seg" -type f | wc -l | tr -d ' '
}

head -c 67108864 /dev/urandom >"$work_dir/sent.bin"
s3 mb s3://origem
s3 mb s3://destino
s3 cp --only-show-errors --metadata dono=x "$work_dir/sent.bin" "s3://origem/pasta/com espaço + é.bin"
etag="$(s3api head-object --bucket origem --key "pasta/com espaço + é.bin" --query ETag --output text)"
[[ "$etag" =~ ^\"[0-9a-f]{32}-8\"$ ]] || fail "ETag devia ter 8 partes e voltou $etag"
s3 cp --only-show-errors "s3://origem/pasta/com espaço + é.bin" "$work_dir/received.bin"
cmp "$work_dir/sent.bin" "$work_dir/received.bin"

# Acima de 8 MiB o AWS CLI move com UploadPartCopy; abaixo, com CopyObject.
s3 mv --only-show-errors "s3://origem/pasta/com espaço + é.bin" s3://destino/movido.bin
s3 cp --only-show-errors s3://destino/movido.bin "$work_dir/moved.bin"
cmp "$work_dir/sent.bin" "$work_dir/moved.bin"
[ -z "$(s3 ls s3://origem --recursive)" ] || fail "a origem continuou lá depois do mv"
echo pequeno >"$work_dir/small.txt"
s3 cp --only-show-errors --metadata dono=x "$work_dir/small.txt" s3://origem/pequeno.txt
s3 mv --only-show-errors s3://origem/pequeno.txt s3://destino/pequeno.txt
owner="$(s3api head-object --bucket destino --key pequeno.txt --query Metadata.dono --output text)"
[ "$owner" = x ] || fail "o metadado voltou como $owner depois do mv"
s3 cp --only-show-errors s3://destino/pequeno.txt - | cmp - "$work_dir/small.txt"

before="$(segments)"
upload_id="$(s3api create-multipart-upload --bucket destino --key parado --query UploadId --output text)"
s3api upload-part --bucket destino --key parado --upload-id "$upload_id" --part-number 1 --body "$work_dir/small.txt" >/dev/null
[ "$(s3api list-multipart-uploads --bucket destino --query 'Uploads[0].UploadId' --output text)" = "$upload_id" ] || fail "o envio aberto não foi listado"
[ "$(s3api list-parts --bucket destino --key parado --upload-id "$upload_id" --query 'Parts[0].Size' --output text)" = 8 ] || fail "a parte não foi listada"
[ "$(segments)" = "$((before + 1))" ] || fail "a parte não está no disco"
s3api abort-multipart-upload --bucket destino --key parado --upload-id "$upload_id"
[ "$(segments)" = "$before" ] || fail "abortar não liberou o disco"
echo "multipart.sh: passou"
