#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"

fail() { printf '%s\n' "$*" >&2; exit 1; }
usage() {
  printf 'Usage: %s [--build] [--image-prefix PREFIX] RELEASE [/private/backups/new-relay.tar]\n' "$0" >&2
  exit 2
}

build_local=0
prefix_override=""
prefix_set=0
positional=()

while (($# > 0)); do
  case "$1" in
    --build)
      build_local=1
      shift
      ;;
    --image-prefix)
      (($# >= 2)) || usage
      prefix_override="$2"
      prefix_set=1
      shift 2
      ;;
    -h|--help)
      usage
      ;;
    -*)
      usage
      ;;
    *)
      positional+=("$1")
      shift
      ;;
  esac
done

((${#positional[@]} == 1 || ${#positional[@]} == 2)) || usage
release="${positional[0]#v}"
[[ "$release" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][a-z0-9-]+)?$ || "$release" == "main" || "$release" == "latest" ]] || usage

[[ -f .env ]] || fail "Run the configuration wizard (./install.sh) first."
old=$(awk -F= '$1=="RELAY_RELEASE" {print $2}' .env)
[[ -n "$old" ]] || fail "RELAY_RELEASE is missing from .env."
control=$(awk -F= '$1=="RELAY_CONTROL_HOST" {print $2}' .env)
has_old_prefix=$(awk -F= '$1=="RELAY_IMAGE_PREFIX" {found=1} END {print found+0}' .env)
old_prefix_raw=$(awk -F= '$1=="RELAY_IMAGE_PREFIX" {print substr($0, index($0, "=")+1)}' .env)

if ((has_old_prefix == 1)); then
  old_prefix_effective="$old_prefix_raw"
elif docker image inspect "relay-cloud-gateway:${old}" >/dev/null 2>&1; then
  old_prefix_effective=""
else
  old_prefix_effective="ghcr.io/germanfo1uli/"
fi

if ((build_local == 1)); then
  new_prefix=""
elif ((prefix_set == 1)); then
  new_prefix="$prefix_override"
elif [[ -n "$old_prefix_effective" ]]; then
  new_prefix="$old_prefix_effective"
else
  new_prefix="ghcr.io/germanfo1uli/"
fi

if [[ -n "$new_prefix" && "$new_prefix" != */ ]]; then
  new_prefix="${new_prefix}/"
fi

if [[ "$old" == "$release" && "$old_prefix_effective" == "$new_prefix" ]]; then
  fail "Relay is already configured for ${new_prefix:-local }${release}. Pass a new release tag or switch image source."
fi

if ((${#positional[@]} == 2)); then
  backup_path="${positional[1]}"
  [[ "$backup_path" == /* ]] || usage
else
  install -d -m 0700 /var/backups/relay-cloud
  backup_path="/var/backups/relay-cloud/relay-${old}-to-${release}-$(date -u +%Y%m%dT%H%M%SZ).tar"
fi

./backup.sh "$backup_path"

new_env=$(mktemp .env.XXXXXX)
trap 'rm -f -- "$new_env"' EXIT
awk -v new_rel="$release" -v new_pref="$new_prefix" '
  $0 !~ /^RELAY_RELEASE=/ && $0 !~ /^RELAY_IMAGE_PREFIX=/ { print }
  END {
    print "RELAY_RELEASE=" new_rel
    print "RELAY_IMAGE_PREFIX=" new_pref
  }
' .env > "$new_env"

docker compose --env-file "$new_env" config -q
if ((build_local == 1)); then
  docker compose --env-file "$new_env" --parallel 1 build gateway caddy
else
  docker compose --env-file "$new_env" pull gateway caddy ||
    fail "Failed to pull ${new_prefix}relay-cloud-{gateway,edge}:${release}. Run 'docker login ghcr.io' if packages are private, or pass --build to compile locally."
fi
docker compose --env-file "$new_env" run --rm --no-deps caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile

cp -p .env .env.previous
if ((has_old_prefix == 0)); then
  # Preserve exact rollback target (local pre-GHCR image vs GHCR) in .env.previous.
  printf 'RELAY_IMAGE_PREFIX=%s\n' "$old_prefix_effective" >> .env.previous
fi

if docker compose --env-file "$new_env" up -d --no-build --wait --wait-timeout 90; then
  mv "$new_env" .env
  if [[ -n "$control" ]] && command -v curl >/dev/null; then
    for _ in {1..8}; do
      if curl -fsS --max-time 4 --output /dev/null "https://${control}/_relay/v1/healthz"; then
        printf 'Relay updated to %s (%s) and answered over verified HTTPS.\n' "$release" "${new_prefix:-local build}"
        printf 'Backup saved at %s\n' "$backup_path"
        exit 0
      fi
      sleep 3
    done
    printf 'Relay updated to %s (%s), but HTTPS check is still pending. Inspect docker compose logs caddy gateway.\n' "$release" "${new_prefix:-local build}" >&2
  else
    printf 'Relay updated to %s (%s). Backup saved at %s\n' "$release" "${new_prefix:-local build}" "$backup_path"
  fi
else
  docker compose --env-file .env.previous up -d --no-build --wait --wait-timeout 90
  fail "Update failed. The previous application images were restored."
fi
