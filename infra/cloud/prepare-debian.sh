#!/usr/bin/env bash
set -euo pipefail
cd -- "$(dirname -- "$0")"

fail() { printf '%s\n' "$*" >&2; exit 1; }
usage() {
  fail "Usage: $0 [--build] [--release VERSION] [--image-prefix PREFIX] CONTROL_HOST PUBLIC_DOMAIN"
}

build_local=0
release="${RELAY_RELEASE:-0.6.2}"
image_prefix="${RELAY_IMAGE_PREFIX-ghcr.io/germanfo1uli/}"
positional=()

while (($# > 0)); do
  case "$1" in
    --build)
      build_local=1
      shift
      ;;
    --release)
      (($# >= 2)) || usage
      release="${2#v}"
      shift 2
      ;;
    --image-prefix)
      (($# >= 2)) || usage
      image_prefix="$2"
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

((${#positional[@]} == 2)) || usage
[[ $(id -u) == 0 ]] || fail "Run with sudo on the Relay VPS."
control=${positional[0]}
domain=${positional[1]}
label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
[[ "$control" =~ ^$label(\.$label)+$ && "$domain" =~ ^$label(\.$label)+$ &&
   "$control" != "$domain" && "$control" != *."$domain" && "$domain" != *."$control" ]] ||
  fail "Enter separate DNS domains."
[[ "$release" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][a-z0-9-]+)?$ || "$release" == "main" || "$release" == "latest" ]] ||
  fail "Invalid release tag: $release"

if ((build_local == 1)); then
  image_prefix=""
elif [[ -n "$image_prefix" && "$image_prefix" != */ ]]; then
  image_prefix="${image_prefix}/"
fi

. /etc/os-release
case "${ID:-}:${VERSION_ID:-}:${VERSION_CODENAME:-}" in
  debian:13:trixie)
    docker_repo="https://download.docker.com/linux/debian"
    docker_suite="trixie"
    ;;
  ubuntu:24.04:noble)
    docker_repo="https://download.docker.com/linux/ubuntu"
    docker_suite="noble"
    ;;
  *)
    fail "This bootstrap supports Debian 13 (trixie) and Ubuntu 24.04 LTS (noble)."
    ;;
esac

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
  curl -fsSL --proto '=https' --proto-redir '=https' "${docker_repo}/gpg" -o "$staging/docker.asc"
  cat > "$staging/docker.sources" <<APT
Types: deb
URIs: ${docker_repo}
Suites: ${docker_suite}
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

compose_env=(
  RELAY_CONTROL_HOST="$control"
  RELAY_PUBLIC_DOMAIN="$domain"
  RELAY_ACME_EMAIL=preflight@example.invalid
  RELAY_SECRETS_DIR=/etc/relay-cloud
  RELAY_RELEASE="$release"
  RELAY_IMAGE_PREFIX="$image_prefix"
)

if ((build_local == 1)); then
  env "${compose_env[@]}" docker compose --env-file /dev/null --parallel 1 build gateway caddy
else
  env "${compose_env[@]}" docker compose --env-file /dev/null pull gateway caddy postgres storage-init ||
    fail "Failed to pull prebuilt images from ${image_prefix}. Run 'docker login ghcr.io' if packages are private, or pass --build to compile locally."
fi

docker image inspect --format '{{index .RepoTags 0}} {{.Os}}/{{.Architecture}}' \
  "${image_prefix}relay-cloud-gateway:${release}" \
  "${image_prefix}relay-cloud-edge:${release}"
printf 'Images prepared. Run ./install.sh to supply the DNS token and configure Relay.\n'
