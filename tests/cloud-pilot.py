"""Exercise a Relay pilot through Caddy, with verified TLS and disposable sites."""
import argparse
import concurrent.futures
import gzip
import http.client
import io
import json
import os
from pathlib import Path
import socket
import ssl
import stat
import subprocess
import urllib.parse
import zipfile

from hosting import streams

ROOT = Path(__file__).resolve().parents[1]
CONTROL = "control.relay-control.test"
PREFIX = "/_relay/v1/cloud/"

class LoopbackHTTPS(http.client.HTTPSConnection):
    def __init__(self, host, ca):
        address = urllib.parse.urlsplit("https://" + host)
        super().__init__(address.hostname, address.port or 18443, timeout=10,
                         context=ssl.create_default_context(cafile=str(ca)))

    def connect(self):
        raw = socket.create_connection(("127.0.0.1", self.port), self.timeout)
        self.sock = self._context.wrap_socket(raw, server_hostname=self.host)

def request(ca, host, method, path, body=None, headers=None):
    connection = (LoopbackHTTPS(host, ca) if ca else
                  http.client.HTTPSConnection(host, timeout=10, context=ssl.create_default_context()))
    try:
        connection.request(method, path, body, headers or {})
        response = connection.getresponse()
        return response.status, dict((k.lower(), v) for k, v in response.getheaders()), response.read()
    finally:
        connection.close()

def fixture(version, malicious=None):
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w", compression=zipfile.ZIP_DEFLATED) as result:
        result.writestr("index.html", f"<!doctype html><title>Relay {version}</title><p>{version}</p>")
        result.writestr("site.css", ("body { color: #141627; margin: 20px; }\n" * 100).encode())
        if malicious == "symlink":
            entry = zipfile.ZipInfo("link.js")
            entry.create_system = 3
            entry.external_attr = (stat.S_IFLNK | 0o777) << 16
            result.writestr(entry, "../secret")
        elif malicious == "oversized":
            result.writestr("large.txt", b" " * (33 << 20))
        elif malicious == "key":
            result.writestr("asset.txt", "-----BEGIN OPENSSH PRIVATE KEY-----\nfixture\n")
        elif malicious:
            result.writestr(malicious, "fixture")
    return data.getvalue()

def expect(response, status):
    if response[0] != status:
        suffix = response[2][:250].decode(errors="replace") if response[0] >= 400 else ""
        raise AssertionError(f"expected {status}, received {response[0]} {suffix}")
    return response

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--env", type=Path)
    parser.add_argument("--ca", type=Path)
    parser.add_argument("--invite-fd", type=int)
    parser.add_argument("--gateway")
    parser.add_argument("--agent", type=Path)
    parser.add_argument("--report", type=Path)
    args = parser.parse_args()
    loopback = args.invite_fd is None
    if loopback:
        if not (args.env and args.ca) or args.agent:
            parser.error("the local pilot requires --env and --ca")
        args.gateway = args.gateway or CONTROL
        compose = ["docker", "compose", "-p", "relay-cloud-local", "--env-file", str(args.env.resolve()),
                   "-f", "infra/cloud/compose.yaml", "-f", "infra/cloud/compose.local.yaml"]
    else:
        if args.env or args.ca or not args.gateway or not 3 <= args.invite_fd <= 9:
            parser.error("the public pilot requires --gateway and --invite-fd (3–9)")
        address = urllib.parse.urlsplit("https://" + args.gateway)
        if address.netloc != args.gateway or not address.hostname or address.username:
            parser.error("--gateway expects a hostname")

    def control(method, path, body=None, headers=None):
        return request(args.ca,args.gateway,method, PREFIX+path,body,headers)

    expect(request(args.ca,args.gateway,"GET","/_relay/v1/healthz"),204)
    if loopback:
        invitation = subprocess.check_output(
            compose + ["exec","-T","gateway","/relay-gateway","admin","issue-invite","local-pilot"],
            cwd=ROOT,text=True,
        ).strip()
    else:
        with os.fdopen(args.invite_fd, "r", encoding="ascii") as source:
            invitation = source.read(200).strip()
    if not invitation:
        raise SystemExit("Missing pilot invitation")
    session = json.loads(expect(control("POST","enroll",json.dumps({"invitation":invitation}),
                        {"Content-Type":"application/json"}),201)[2])["session"]
    auth={"Authorization":"Bearer "+session}
    uploads=auth | {"Content-Type":"application/zip","X-Relay-Site":"fixture","X-Relay-SPA":"true"}
    name = None
    live = None
    try:
        expect(control("POST","enroll",json.dumps({"invitation":invitation}),{"Content-Type":"application/json"}),401)
        expect(control("GET","sites"),401)
        if loopback:
            for invalid in ("../escape.js", ".env", "symlink", "oversized", "key"):
                expect(control("POST","sites",fixture("invalid", invalid),uploads),400)
            expect(control("POST","tunnels",json.dumps({"prefix":"static-bypass","mode":"public"}),auth|{"Content-Type":"application/json"}),400)
        site=json.loads(expect(control("POST","sites",fixture("v0"),uploads),201)[2])
        name=site["name"]
        host=urllib.parse.urlsplit(site["url"]).netloc

        def public(path,method="GET",headers=None):
            return request(args.ca,host,method,path,headers=headers)
        _,headers,body=expect(public("/deep/link",headers={"Accept":"text/html"}),200)
        assert b"v0" in body and "private" in headers["cache-control"]
        expect(public("/missing.js"),404)
        expect(public(PREFIX+"sites"),404)
        expect(control("GET","deep/link",headers=auth),404)
        _,headers,data=expect(public("/site.css"),200)
        assert headers["content-type"].startswith("text/css")
        expect(public("/site.css",headers={"If-None-Match":headers["etag"]}),304)
        _,part_headers,part=expect(public("/site.css",headers={"Range":"bytes=0-31"}),206)
        assert part==data[:32] and part_headers["content-range"].startswith("bytes 0-31/")
        _,encoded,compressed=expect(public("/site.css",headers={"Accept-Encoding":"gzip"}),200)
        assert encoded.get("content-encoding")=="gzip" and gzip.decompress(compressed)==data

        def read_during_update():
            for _ in range(8):
                status,_,body=public("/")
                assert status==200 and b"Relay v" in body
        with concurrent.futures.ThreadPoolExecutor(max_workers=4) as worker:
            readers=[worker.submit(read_during_update) for _ in range(4)]
            for version in range(1,6):
                expect(control("POST",f"sites/{name}/versions",fixture(f"v{version}"),uploads),201)
            for reader in readers:
                reader.result()
        current=json.loads(expect(control("GET","sites",headers=auth),200)[2])
        record=next(item for item in current if item["name"]==name)
        assert len(record["versions"])==4 and site["version"] not in record["versions"]
        expect(control("POST",f"sites/{name}/activate",json.dumps({"version":site["version"]}),auth|{"Content-Type":"application/json"}),404)
        expect(control("POST",f"sites/{name}/activate",json.dumps({"version":record["versions"][1]}),auth|{"Content-Type":"application/json"}),204)
        assert b"v4" in expect(public("/"),200)[2]
        if loopback:
            subprocess.run(compose + ["exec","-T","gateway","/relay-gateway","admin","block-site",name], cwd=ROOT, check=True)
            expect(public("/"),404)
            expect(control("POST",f"sites/{name}/versions",fixture("forbidden"),uploads),404)
        expect(control("DELETE",f"sites/{name}",headers=auth),204)
        expect(public("/"),404)
        if args.agent:
            allocation = json.loads(expect(control(
                "POST","tunnels",json.dumps({"prefix":"live-fixture","mode":"public"}),
                auth | {"Content-Type":"application/json"},
            ),201)[2])
            try:
                live = streams.exercise(args.agent.resolve(), f"https://{args.gateway}", allocation)
            finally:
                expect(control("DELETE",f"tunnels/{allocation['name']}",headers=auth),204)
    finally:
        if name:
            control("DELETE",f"sites/{name}",headers=auth)
        expect(control("DELETE","session",headers=auth),204)
        expect(control("GET","sites",headers=auth),401)
    result = {"tlsVerified":True,"inviteSingleUse":True,"sessionRevocation":True,
              "archiveRejections":5 if loopback else None,"range":True,"mime":True,"gzip":True,
              "retainedVersions":4,"concurrentReadsDuringUpdate":32,"rollback":True,"operatorBlock":True if loopback else None,"delete":True,
              "scope":"loopback Docker Compose, Caddy internal CA" if loopback else "public HTTPS",
              "testedURL":site["url"]}
    if live:
        result["live"] = live
    print(json.dumps(result,indent=2))
    if args.report:
        args.report.write_text(json.dumps(result,indent=2)+"\n")

if __name__=="__main__":
    main()
