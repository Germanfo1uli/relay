#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $# == 2 ]] || fail "Usage: $0 CONTROL_HOST PUBLIC_DOMAIN"
[[ $(id -u) == 0 ]] || fail "Run with sudo on the Relay VPS."
control=$1
domain=$2
label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
[[ "$control" =~ ^$label(\.$label)+$ && "$domain" =~ ^$label(\.$label)+$ &&
   "$control" != "$domain" && "$control" != *."$domain" && "$domain" != *."$control" ]] ||
  fail "Enter separate DNS domains."

. /etc/os-release
[[ "$ID" == debian && "$VERSION_ID" == 13 && "$VERSION_CODENAME" == trixie ]] ||
  fail "This bootstrap is for Debian 13 (trixie)."
arch=$(dpkg --print-architecture)
[[ "$arch" == amd64 || "$arch" == arm64 ]] || fail "Expected amd64 or arm64."

if ! command -v docker >/dev/null; then
  for package in docker.io docker-compose docker-doc podman-docker containerd runc; do
    status=$(dpkg-query -W -f '${db:Status-Status}' "$package" 2>/dev/null || true)
    [[ "$status" != installed ]] || fail "Existing package $package needs review before installing Docker Engine."
  done
  key=/etc/apt/keyrings/docker.asc
  source=/etc/apt/sources.list.d/docker.sources
  [[ ! -L "$key" && ! -L "$source" ]] || fail "An existing Docker apt setup needs review."

  apt=(apt-get -o DPkg::Lock::Timeout=60)
  "${apt[@]}" update
  "${apt[@]}" install -y --no-install-recommends ca-certificates curl openssl python3
  install -d -m 0755 /etc/apt/keyrings
  staging=$(mktemp -d)
  trap 'rm -rf -- "$staging"' EXIT
  curl -fsSL --proto '=https' --proto-redir '=https' https://download.docker.com/linux/debian/gpg -o "$staging/docker.asc"
  cat > "$staging/docker.sources" <<APT
Types: deb
URIs: https://download.docker.com/linux/debian
Suites: trixie
Components: stable
Architectures: $arch
Signed-By: $key
APT
  for file in "$key" "$source"; do
    candidate="$staging/${file##*/}"
    if [[ -e "$file" ]]; then
      cmp -s -- "$file" "$candidate" || fail "Existing $file differs. Review the Docker apt setup."
    else
      install -m 0644 "$candidate" "$file"
    fi
  done
  "${apt[@]}" update
  "${apt[@]}" install -y --no-install-recommends docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
fi

docker compose version
docker info --format 'Docker Engine {{.ServerVersion}} ({{.Architecture}})'
RELAY_CONTROL_HOST="$control" RELAY_PUBLIC_DOMAIN="$domain" \
  RELAY_ACME_EMAIL=preflight@example.invalid RELAY_SECRETS_DIR=/etc/relay-cloud RELAY_RELEASE=0.5.0 \
  docker compose --env-file /dev/null --parallel 1 build gateway caddy
docker image inspect --format '{{index .RepoTags 0}} {{.Os}}/{{.Architecture}}' \
  relay-cloud-gateway:0.5.0 relay-cloud-edge:0.5.0
printf 'Images prepared. Run the interactive installer to supply the DNS token and configure Relay.\n'
