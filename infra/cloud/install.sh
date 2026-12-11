#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $# == 0 || ( $# == 1 && $1 == --configure-only ) ]] || fail "Usage: $0 [--configure-only]"
configure_only=${1:-}
[[ $(uname -s) == Linux ]] || fail "Run on the Debian 13 or Ubuntu 24.04 LTS VPS."
[[ $(id -u) == 0 ]] || fail "Run as root to provision /etc/relay-cloud securely."
for tool in docker curl openssl getent python3; do
  command -v "$tool" >/dev/null || fail "Install $tool first."
done
docker compose version >/dev/null || fail "Install Docker Engine and its Compose plugin."
docker info >/dev/null || fail "Start Docker Engine first."
[[ ! -e .env && ! -e /etc/relay-cloud ]] || fail "A prior configuration exists. Follow the documented upgrade procedure."

read -r -p "Control hostname (a separate registered domain): " control
read -r -p "Wildcard tunnel base domain (no *. prefix): " domain
read -r -p "Public IPv4 address receiving ports 80 and 443: " public_ip
read -r -p "ACME / abuse contact email: " contact
label='[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?'
[[ "$control" =~ ^$label(\.$label)+$ && "$domain" =~ ^$label(\.$label)+$ && "$control" != "$domain" &&
   "$control" != *."$domain" && "$domain" != *."$control" && ${#domain} -le 215 ]] || fail "Invalid or overlapping DNS names."
python3 -c 'import ipaddress,sys; assert ipaddress.IPv4Address(sys.argv[1]).is_global' "$public_ip" || fail "Enter a globally routable IPv4 address."
[[ "$contact" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || fail "Enter a valid contact email."
if [[ -z "$configure_only" ]]; then
probe="relay-install-$(openssl rand -hex 5).$domain"
for host in "$control" "$probe"; do
  getent ahostsv4 "$host" | awk -v ip="$public_ip" '$1==ip {found=1} END {exit !found}' ||
    fail "Configure public DNS so $host resolves to $public_ip before running setup."
done
fi
printf 'Confirm these are different registered domains and TCP ports 80 and 443 are reachable on this VPS.\n'
printf 'The DNS token must have Zone DNS Edit and Zone Read on both Relay zones.\n'
read -r -p "Save configuration for the invite-only, single-account pilot? [y/N] " answer
[[ "$answer" == y || "$answer" == Y ]] || fail "Deployment cancelled."
read -r -s -p "Cloudflare DNS API token: " dns_token
printf '\n'
# Keep these formats aligned with the pinned Caddy Cloudflare module.
[[ "$dns_token" =~ ^[A-Za-z0-9_-]{35,50}$ ]] ||
  { [[ "$dns_token" =~ ^cf(ut|at)_[A-Za-z0-9_-]+$ ]] && (( ${#dns_token} >= 37 && ${#dns_token} <= 261 )); } ||
  fail "The DNS token has an invalid format."

# The bind-mounted script runs as the postgres user inside its container.
[[ -f postgres-init.sh && ! -L postgres-init.sh ]] || fail "No PostgreSQL bootstrap script."
chmod 0755 postgres-init.sh

install -d -m 0700 /etc/relay-cloud
printf '%s\n' "$dns_token" > /etc/relay-cloud/dns-token
unset dns_token
openssl rand -hex 32 > /etc/relay-cloud/pg-admin-password
openssl rand -hex 32 > /etc/relay-cloud/pg-app-password
# The isolated PostgreSQL container reads these two mounts as its own UID.
# The files remain inaccessible to ordinary host users behind the 0700 directory.
chmod 0444 /etc/relay-cloud/pg-{admin,app}-password
printf 'postgres://relay_app:%s@postgres:5432/relay?sslmode=disable\n' "$(< /etc/relay-cloud/pg-app-password)" > /etc/relay-cloud/database-dsn
chgrp 65532 /etc/relay-cloud/database-dsn
chmod 0440 /etc/relay-cloud/database-dsn

cat > .env <<ENV
RELAY_CONTROL_HOST=$control
RELAY_PUBLIC_DOMAIN=$domain
RELAY_ACME_EMAIL=$contact
RELAY_SECRETS_DIR=/etc/relay-cloud
RELAY_RELEASE=0.5.0
RELAY_PUBLIC_IPV4=$public_ip
ENV
docker compose config -q
if [[ -n "$configure_only" ]]; then
  printf 'Private configuration written. Review DEPLOYMENT_CHECKLIST.md before starting the pilot.\n'
  exit 0
fi
docker compose --parallel 1 build
docker compose run --rm --no-deps caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile
docker compose up -d --wait --wait-timeout 90
docker compose ps

for _ in {1..18}; do
  if curl -fsS --max-time 4 --output /dev/null "https://$control/_relay/v1/healthz"; then
    printf 'Gateway is answering over verified HTTPS.\n'
    printf 'Create the first device invitation with docker compose exec gateway /relay-gateway admin issue-invite YOUR-ACCOUNT\n'
    printf 'Run a separate validation from outside the VPS network before sharing a tunnel URL.\n'
    exit 0
  fi
  sleep 4
done
fail "Containers started, but verified HTTPS is pending. Inspect docker compose logs caddy gateway and check DNS, incoming ports and ACME."
