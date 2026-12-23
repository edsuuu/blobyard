#!/usr/bin/env bash
# Prepara o AWS CLI travado e sobe o blobyard para os scripts desta pasta. Uso: source env.sh
# AWS_BIN troca o AWS CLI; BLOBYARD_BIN troca o binário do blobyard.
set -euo pipefail

cli_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
blobyard_bin="${BLOBYARD_BIN:-$cli_dir/../../bin/blobyard}"
# Compila o de agora, para nenhum script passar com um binário antigo.
if [ -z "${BLOBYARD_BIN:-}" ]; then
  make --silent -C "$cli_dir/../.." build
fi

install_cli() {
  local venv="$cli_dir/.venv"
  AWS_BIN="$venv/bin/aws"
  if cmp -s "$cli_dir/requirements.txt" "$venv/requirements.txt"; then
    return
  fi

  if command -v uv >/dev/null; then
    uv venv --quiet --clear --python 3.12 "$venv"
    uv pip install --quiet --require-hashes --python "$venv/bin/python" -r "$cli_dir/requirements.txt"
  else
    local python
    for python in python3 python3.14 python3.13 python3.12 python3.11 python3.10; do
      if "$python" -c 'import sys; sys.exit(sys.version_info < (3, 10))' 2>/dev/null; then
        break
      fi
      python=""
    done
    if [ -z "$python" ]; then
      echo "o AWS CLI precisa de Python 3.10 ou mais novo" >&2
      return 1
    fi
    "$python" -m venv --clear "$venv"
    "$venv/bin/pip" install --quiet --require-hashes -r "$cli_dir/requirements.txt"
  fi
  cp "$cli_dir/requirements.txt" "$venv/requirements.txt"
}

if [ -z "${AWS_BIN:-}" ]; then
  install_cli
fi

temporary_base=/private/tmp
[ -d "$temporary_base" ] || temporary_base=/tmp
work_dir="$(mktemp -d "$temporary_base/blobyard-XXXXXX")"
server_pid=""

# finish mostra o log quando o script falha e apaga só o que este script criou.
finish() {
  local status=$?
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  if [ "$status" -ne 0 ] && [ -f "$work_dir/server.log" ]; then
    cat "$work_dir/server.log" >&2
  fi
  rm -rf "$work_dir"
  exit "$status"
}
trap finish EXIT

export BLOBYARD_ROOT_ACCESS_KEY=BLOBYARDTESTE
export BLOBYARD_ROOT_SECRET_KEY=blobyard-teste-segredo
export AWS_ACCESS_KEY_ID="$BLOBYARD_ROOT_ACCESS_KEY"
export AWS_SECRET_ACCESS_KEY="$BLOBYARD_ROOT_SECRET_KEY"
export AWS_DEFAULT_REGION=us-east-1
export AWS_CONFIG_FILE=/dev/null
export AWS_SHARED_CREDENTIALS_FILE=/dev/null
export AWS_EC2_METADATA_DISABLED=true
export AWS_PAGER=""
unset AWS_PROFILE AWS_SESSION_TOKEN AWS_ENDPOINT_URL AWS_REGION

# start_server [opções do serve] usa a primeira porta livre de 4160 a 4168 e preenche port.
start_server() {
  local log="$work_dir/server.log" attempt
  for attempt in $(seq 0 179); do
    port=$((4160 + attempt % 9))
    "$blobyard_bin" serve --data "$work_dir/data" --listen "127.0.0.1:$port" --console '' "$@" 2>"$log" &
    server_pid=$!
    while kill -0 "$server_pid" 2>/dev/null; do
      if grep -q '"msg":"api s3 no ar"' "$log"; then
        return
      fi
      sleep 0.05
    done
    wait "$server_pid" || true
    server_pid=""
    if ! grep -q 'address already in use' "$log"; then
      echo "o blobyard não subiu" >&2
      return 1
    fi
    sleep 0.3
  done
  echo "nenhuma porta livre de 4160 a 4168" >&2
  return 1
}

# s3 roda aws s3 contra o servidor deste script. AWS_SCHEME=https troca o protocolo.
s3() {
  "$AWS_BIN" --endpoint-url "${AWS_SCHEME:-http}://127.0.0.1:$port" s3 "$@"
}

# s3api roda aws s3api contra o mesmo servidor.
s3api() {
  "$AWS_BIN" --endpoint-url "${AWS_SCHEME:-http}://127.0.0.1:$port" s3api "$@"
}
