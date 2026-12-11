#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ $# == 1 && $1 == /* && ! -e $1 ]] || { echo "Usage: $0 /private/backups/new-relay.tar" >&2; exit 2; }
target=$1
stage=$(mktemp -d)
temporary=$(mktemp "${target}.XXXXXX")
restart=()
cleanup() {
  local result=$?
  trap - EXIT
  if (("${#restart[@]}" > 0)); then
    docker compose start "${restart[@]}" >/dev/null || result=1
  fi
  rm -rf -- "$stage"
  rm -f -- "$temporary"
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
docker compose config -q
for service in gateway caddy; do
  if docker compose ps --status running --services | grep -Fxq "$service"; then restart+=("$service"); fi
done
if (("${#restart[@]}" > 0)); then docker compose stop "${restart[@]}"; fi
docker compose exec -T postgres pg_dump -U relay_admin -d relay -Fc > "$stage/postgres.dump"
test -s "$stage/postgres.dump"
docker compose exec -T postgres pg_restore --list < "$stage/postgres.dump" >/dev/null
docker compose run --rm -T --no-deps maintenance tar -C /sites -czf - . > "$stage/sites.tar.gz"
docker compose run --rm -T --no-deps maintenance tar -C /certs -czf - . > "$stage/caddy.tar.gz"
if (("${#restart[@]}" > 0)); then
  docker compose start "${restart[@]}"
  restart=()
fi
(cd "$stage" && sha256sum postgres.dump sites.tar.gz caddy.tar.gz > SHA256SUMS)
COPYFILE_DISABLE=1 tar -C "$stage" -cf "$temporary" postgres.dump sites.tar.gz caddy.tar.gz SHA256SUMS
ln -- "$temporary" "$target"
printf 'Backup saved to %s\n' "$target"
