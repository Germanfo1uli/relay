#!/bin/sh
set -eu
CLOUDFLARE_API_TOKEN="$(cat /run/relay/dns-token)"
test -n "$CLOUDFLARE_API_TOKEN"
export CLOUDFLARE_API_TOKEN
exec /usr/bin/caddy "$@"
