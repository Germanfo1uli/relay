#!/usr/bin/env python3
"""Check or replace the Cloudflare token used by this Relay installation."""

import argparse
import getpass
import json
import os
from pathlib import Path
import re
import sys
import tempfile
from urllib.error import HTTPError, URLError
from urllib.parse import urlencode
from urllib.request import ProxyHandler, Request, build_opener


TOKEN_FILE = Path("/etc/relay-cloud/dns-token")
API_ORIGIN = "https://api.cloudflare.com/client/v4"
ZONE_NAME = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+")
TOKEN_CHARS = re.compile(r"[A-Za-z0-9_-]{35,261}")


class TokenRejected(Exception):
    pass


def api_get(opener, path, token):
    request = Request(API_ORIGIN + path, headers={"Accept": "application/json"})
    request.add_unredirected_header("Authorization", "Bearer " + token)
    status = 200
    try:
        try:
            with opener.open(request, timeout=12) as response:
                status = response.status
                data = json.load(response)
        except HTTPError as error:
            status = error.code
            with error:
                data = json.load(error)
    except (URLError, TimeoutError, ValueError):
        raise SystemExit("Cloudflare API could not be reached or did not return JSON. Existing token unchanged.")

    if status == 429 or status >= 500:
        raise SystemExit(f"Cloudflare API temporarily unavailable (HTTP {status}). Existing token unchanged.")
    if not isinstance(data, dict) or data.get("success") is not True:
        errors = data.get("errors", []) if isinstance(data, dict) else []
        codes = [str(error["code"]) for error in errors if isinstance(error, dict) and isinstance(error.get("code"), int)]
        detail = f", Cloudflare code {', '.join(codes)}" if codes else ""
        raise TokenRejected(f"Cloudflare rejected the request (HTTP {status}{detail}).")
    return data.get("result")


def check_token(opener, token, zones):
    if not TOKEN_CHARS.fullmatch(token):
        raise TokenRejected("Enter only the API token value, without quotes or a Bearer prefix.")

    for zone in zones:
        result = api_get(opener, "/zones?" + urlencode({"name": zone}), token)
        if not isinstance(result, list):
            raise SystemExit("Unexpected Cloudflare response. Existing token unchanged.")
        zone_id = next((item.get("id") for item in result if isinstance(item, dict) and item.get("name") == zone), None)
        if not isinstance(zone_id, str) or not re.fullmatch(r"[0-9a-f]{32}", zone_id):
            raise TokenRejected(f"The token cannot read zone {zone}. Check its Zone resources.")
        query = urlencode({"type": "TXT", "name": f"_acme-challenge.{zone}", "per_page": 5})
        api_get(opener, f"/zones/{zone_id}/dns_records?{query}", token)
        print(f"Zone and DNS API access verified for {zone}.")


def store_token(path, token):
    with tempfile.NamedTemporaryFile(mode="w", encoding="ascii", dir=path.parent, delete=False) as output:
        temporary = Path(output.name)
        try:
            output.write(token + "\n")
            output.flush()
            os.fsync(output.fileno())
            output.close()
            os.replace(temporary, path)
        finally:
            temporary.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("control_zone")
    parser.add_argument("publication_zone")
    args = parser.parse_args()
    zones = (args.control_zone, args.publication_zone)
    if os.geteuid() != 0:
        parser.error("run with sudo on the Relay server")
    if len(set(zones)) != 2 or not all(ZONE_NAME.fullmatch(zone) for zone in zones):
        parser.error("provide the two configured Relay DNS zones")
    if not TOKEN_FILE.is_file() or TOKEN_FILE.is_symlink():
        parser.error("Relay's existing DNS token file is missing")

    opener = build_opener(ProxyHandler({}))
    try:
        check_token(opener, TOKEN_FILE.read_text(encoding="ascii").strip(), zones)
    except TokenRejected as error:
        print(f"Existing token: {error}", file=sys.stderr)
    else:
        print("Existing token verified. No changes were made.")
        return

    if not sys.stdin.isatty():
        parser.error("use an interactive terminal so the new token can be entered without echo")
    replacement = getpass.getpass("New Cloudflare API token: ").strip()
    try:
        check_token(opener, replacement, zones)
    except TokenRejected as error:
        raise SystemExit(f"New token: {error} Existing token unchanged.") from None
    store_token(TOKEN_FILE, replacement)
    print("New token saved. Recreate only the Caddy container to reload it.")


if __name__ == "__main__":
    main()
