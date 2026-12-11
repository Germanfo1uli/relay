#!/usr/bin/env bash
set -euo pipefail
umask 077
cd -- "$(dirname -- "$0")"
[[ $# == 2 && $1 == /* && ( $2 == --verify || $2 == --fresh-install ) ]] || {
  echo "Usage: $0 /private/backups/relay.tar --verify|--fresh-install" >&2; exit 2;
}
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
python3 - "$1" "$stage" <<'PY'
import hashlib
from pathlib import Path
import sys
import tarfile

archive, stage = Path(sys.argv[1]), Path(sys.argv[2])
payloads = {"postgres.dump", "sites.tar.gz", "caddy.tar.gz"}
names = payloads | {"SHA256SUMS"}
with tarfile.open(archive, "r:") as backup:
    entries = backup.getmembers()
    if len(entries) != len(names) or {e.name for e in entries} != names or any(not e.isfile() for e in entries):
        raise SystemExit("Unexpected backup members")
    backup.extractall(stage, filter="data")
checks = (stage / "SHA256SUMS").read_text().splitlines()
if len(checks) != len(payloads) or {line.split()[-1] for line in checks} != payloads:
    raise SystemExit("Invalid backup manifest")
for line in checks:
    digest, filename = line.split()
    with (stage / filename).open("rb") as f:
        if hashlib.file_digest(f, "sha256").hexdigest() != digest:
            raise SystemExit("Backup digest mismatch")
for name in ("sites.tar.gz", "caddy.tar.gz"):
    with tarfile.open(stage / name, "r:gz") as packed:
        for entry in packed:
            path = Path(entry.name)
            if path.is_absolute() or ".." in path.parts or not (entry.isfile() or entry.isdir()):
                raise SystemExit("Unexpected file in nested payload")
print("Backup archive and checksums verified")
PY
[[ $2 == --verify ]] && exit 0
# Restoration is supported into a fresh and healthy Relay pilot.
docker compose config -q
count=$(docker compose exec -T postgres psql -U relay_admin -d relay -Atqc 'SELECT count(*) FROM relay_accounts')
[[ $count == 0 ]] || { echo "Restore requires a fresh deployment with no accounts." >&2; exit 1; }
docker compose stop caddy gateway
# Fail closed on partial restore. Leave serving containers stopped until the operator verifies the volumes and database.
docker compose run --rm -T --no-deps maintenance sh -ec '
  test -z "$(ls -A /sites)"
  tar -C /sites -xzf -
  chown -R 65532:65532 /sites
  chmod 0700 /sites
' < "$stage/sites.tar.gz"
# Caddy can have already created test certificates on the new installation.
docker compose run --rm -T --no-deps maintenance sh -ec '
  find /certs -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +
  tar -C /certs -xzf -
' < "$stage/caddy.tar.gz"
docker compose exec -T postgres pg_restore -U relay_admin -d relay --clean --if-exists --single-transaction --exit-on-error < "$stage/postgres.dump"
docker compose up -d --wait --wait-timeout 90
