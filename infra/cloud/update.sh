#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ $# == 2 && $2 == /* && $1 =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][a-z0-9-]+)?$ ]] || {
  echo "Usage: $0 RELEASE /private/backups/new-relay.tar" >&2; exit 2;
}
[[ -f .env ]] || { echo "Run the configuration wizard first." >&2; exit 1; }
old=$(awk -F= '$1=="RELAY_RELEASE" {print $2}' .env)
[[ -n $old && $old != "$1" ]] || { echo "Use a new release tag." >&2; exit 1; }
./backup.sh "$2"
new_env=$(mktemp .env.XXXXXX)
trap 'rm -f -- "$new_env"' EXIT
awk -v new="$1" '$0 !~ /^RELAY_RELEASE=/ { print } END { print "RELAY_RELEASE=" new }' .env > "$new_env"
docker compose --env-file "$new_env" config -q
docker compose --env-file "$new_env" --parallel 1 build gateway caddy
docker compose --env-file "$new_env" run --rm --no-deps caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
cp -p .env .env.previous
if docker compose --env-file "$new_env" up -d --no-build --wait --wait-timeout 90; then
  mv "$new_env" .env
  echo "Relay updated to $1."
else
  docker compose --env-file .env.previous up -d --no-build --wait --wait-timeout 90
  echo "Update failed. The previous application images were restored." >&2
  exit 1
fi
