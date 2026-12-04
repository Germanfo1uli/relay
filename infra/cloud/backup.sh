#!/bin/sh
set -eu
umask 077
[ "$#" -eq 1 ] || { printf 'Usage: %s /private/backups/relay.dump\n' "$0" >&2; exit 2; }
case "$1" in /*) ;; *) printf 'Use an absolute backup path.\n' >&2; exit 2;; esac
target="$1"
work="$(mktemp "${target}.XXXXXX")"
trap 'rm -f -- "$work"' EXIT HUP INT TERM
cd -- "$(dirname -- "$0")"
docker compose exec -T postgres pg_dump -U relay_admin -d relay -Fc > "$work"
test -s "$work"
docker compose exec -T postgres pg_restore --list < "$work" >/dev/null
# A hard link publishes the complete dump atomically and refuses an existing path.
ln -- "$work" "$target"
printf 'Backup saved to %s\n' "$target"
