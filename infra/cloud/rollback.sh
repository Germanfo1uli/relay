#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ ${1:-} == --compatible-schema && -f .env.previous ]] || {
  echo "Usage: $0 --compatible-schema. Use restore.sh if the previous release cannot read the database." >&2; exit 2;
}
docker compose --env-file .env.previous config -q
docker compose --env-file .env.previous up -d --no-build --wait --wait-timeout 90
cp -p .env.previous .env
echo "Previous Relay application images are running."
