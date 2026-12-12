"""Publish Next.js output unchanged through the desktop sidecar and a disposable Gateway."""

import argparse
from contextlib import ExitStack
import http.client
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import time
import ssl
import subprocess
import tempfile
import wave
from urllib.parse import urlsplit

from smoke import HTTPSLoopback, hmr_upgrade, certificate, CONTROL, DOMAIN, free_port, NEXT, request, ROOT, stop, wait_until

def native(root, port, ca, context, credentials, app, output):
    output.mkdir(parents=True, mode=0o700, exist_ok=False)
    captures = output / "captures"
    captures.mkdir()
    folder = NEXT / "out"
    updated = root / "updated-native"
    shutil.copytree(folder, updated)
    (updated / "updated.txt").write_text("new native version")
    with os.fdopen(os.open(root / "invitation", os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "wb") as target:
        target.write(credentials)
    next_port = free_port()
    fixture = dict(server=f"https://{CONTROL}:{port}", caFile=str(ca), invitationFile=str(root / "invitation"),
                   port=next_port, output=str(folder), update=str(updated))
    (root / "native.json").write_text(json.dumps(fixture))
    env = dict(os.environ, RELAY_TEST_PROFILE=str(root / "native-profile"), RELAY_QA_CAPTURE_DIR=str(captures),
               RELAY_QA_HOSTING_SCENARIO=str(root / "native.json"), RELAY_HMR_TRACE="true")
    env.pop("RELAY_QA_NO_SNAPSHOTS", None)
    hostname = f"native-live.{DOMAIN}"
    with (output / "native.log").open("w") as log, (output / "next.log").open("w") as next_log:
        next_dev = subprocess.Popen(
            ["npm", "run", "dev", "--", "--hostname", "127.0.0.1", "--port", str(next_port)], cwd=NEXT,
            env=dict(env, RELAY_FIXTURE_HOST=hostname, NEXT_TELEMETRY_DISABLED="1"), stdout=next_log,
            stderr=subprocess.STDOUT, start_new_session=True,
        )
        desktop = None
        try:
            def local_ready():
                try:
                    with socket.create_connection(("127.0.0.1", next_port), timeout=0.25):
                        return True
                except OSError:
                    return False

            wait_until(local_ready)
            desktop = subprocess.Popen([app / "Contents/MacOS/relay-desktop"], env=env, stdout=log, stderr=subprocess.STDOUT)
            deadline = time.monotonic() + 210
            report = captures / "scenario.json"
            while time.monotonic() < deadline:
                if report.is_file():
                    result = json.loads(report.read_text())
                    assert result["status"] == "passed", result
                    assert request(hostname, port, context, "/")[0] == 404
                    assert request(f"native-renamed.{DOMAIN}", port, context, "/")[0] == 404
                    print(json.dumps(result), flush=True)
                    return
                if (captures / "live-ready").is_file() and not (captures / "live-verified").exists():
                    address = f"https://{hostname}:{port}"
                    assert hmr_upgrade(HTTPSLoopback(hostname, port, context=context, timeout=8), address) == 101
                    subprocess.run(["node", "browser.mjs", "dev", address], cwd=NEXT, timeout=75, check=True)
                    (captures / "live-verified").touch()
                assert desktop.poll() is None, "native application exited"
                time.sleep(0.1)
            raise RuntimeError("native scenario timed out")
        finally:
            if desktop:
                stop(desktop)
            if next_dev.poll() is None:
                os.killpg(next_dev.pid, signal.SIGTERM)
                next_dev.wait(timeout=10)
            server = f"https://{CONTROL}:{port}"
            for line in ("@managed-session",):
                subprocess.run(["security", "delete-generic-password", "-s", "dev.relay.desktop.qa.device",
                                "-a", f"{server}|{line}"], capture_output=True, check=False)

def run(root, dsn, caddy, benchmark, app, output):
    with ExitStack() as stack:
        for binary in ("relay-gateway", "relay"):
            subprocess.run(["go", "build", "-o", str(root / binary), "./cmd/" + binary], cwd=ROOT, timeout=120, check=True)
        ca, key = certificate(root)
        with os.fdopen(os.open(root / "dsn", os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as config:
            config.write(dsn + "\n")
        env = dict(os.environ, RELAY_DATABASE_DSN_FILE=str(root / "dsn"),
                   RELAY_CONTROL_HOST=CONTROL, RELAY_PUBLIC_DOMAIN=DOMAIN)
        port = free_port()
        upstream = free_port() if caddy else port
        command = [root / "relay-gateway", "--listen", f"127.0.0.1:{upstream}", "--control-host", CONTROL,
                   "--public-domain", DOMAIN, "--public-port", str(port), "--static-root", root / "sites"]
        if caddy:
            command += ["--trusted-proxy", "127.0.0.1"]
        else:
            command += ["--tls-cert", ca, "--tls-key", key]
        process = subprocess.Popen(command, env=env)
        stack.callback(stop, process)
        if caddy:
            edge_env = dict(env, RELAY_CONTROL_CERT=str(ca), RELAY_CONTROL_KEY=str(key),
                            RELAY_WILDCARD_CERT=str(ca), RELAY_WILDCARD_KEY=str(key),
                            RELAY_HTTP_PORT=str(free_port()), RELAY_HTTPS_PORT=str(port), RELAY_EDGE_BIND="127.0.0.1",
                            RELAY_GATEWAY_UPSTREAM=f"127.0.0.1:{upstream}", XDG_DATA_HOME=str(root / "caddy-data"),
                            XDG_CONFIG_HOME=str(root / "caddy-config"))
            edge = subprocess.Popen([caddy, "run", "--config", ROOT / "infra/Caddyfile"], env=edge_env)
            stack.callback(stop, edge)
        context = ssl.create_default_context(cafile=str(ca))

        def healthy():
            try:
                return request(CONTROL, port, context, "/_relay/v1/healthz")[0] == 204
            except (OSError, http.client.HTTPException):
                return False

        wait_until(healthy)
        if app:
            invitation = subprocess.check_output([root / "relay-gateway", "admin", "issue-invite", "permanent-fixture"], env=env)
            native(root, port, ca, context, invitation, app, output)
            return
        invitation = subprocess.check_output([root / "relay-gateway", "admin", "issue-invite", "permanent-fixture"], env=env, text=True).strip()
        session_output = subprocess.check_output([root / "relay", "__desktop"], input=json.dumps({
            "version": 1, "action": "cloud-enroll", "server": f"https://{CONTROL}:{port}", "resolveLoopback": True,
            "caFile": str(ca), "token": invitation,
        }) + "\n", text=True)
        session = json.loads(session_output)["managed"]["session"]

        def sidecar(action, **fields):
            output = subprocess.check_output([root / "relay", "__desktop"], input=json.dumps({
                "version": 1, "action": action, "server": f"https://{CONTROL}:{port}",
                "resolveLoopback": True, "caFile": str(ca), "token": session, **fields,
            }) + "\n", text=True, timeout=130)
            return [json.loads(line) for line in output.splitlines()]

        def result(action, **fields):
            reply = sidecar(action, **fields)[-1]
            assert "result" in reply, (action, reply)
            return reply["result"]

        source = root / "next-source"
        shutil.copytree(NEXT, source, symlinks=True, ignore=shutil.ignore_patterns("out", ".next"))
        assert not (source / "out").exists()
        with wave.open(str(source / "public" / "sample.wav"), "wb") as audio:
            audio.setparams((1, 2, 8000, 0, "NONE", "not compressed"))
            audio.writeframes(b"\0" * 160)
        plan = result("hosting-inspect", folder=str(source))
        assert plan["framework"] == "next" and "output" not in plan
        frames = sidecar("static-create", folder=str(source), planDigest=plan["digest"],
                         label="fresh-next", address="fresh-next", reportProgress=True)
        assert frames[0]["progress"]["stage"] == "build"
        fresh = frames[-1]["result"]
        fresh_host = urlsplit(fresh["url"]).hostname
        assert fresh_host == f"fresh-next.{DOMAIN}" and fresh["available"]
        assert request(fresh_host, port, context, "/about/")[0] == 200
        assert request(fresh_host, port, context, "/sample.wav") == (200, (source / "public" / "sample.wav").read_bytes())
        assert not (source / "out").exists()
        result("static-delete", name=fresh["name"])

        folder = NEXT / "out"
        og = folder / "opengraph-image"
        assert og.read_bytes().startswith(b"\x89PNG\r\n\x1a\n")
        original = (folder / "index.html").read_bytes()
        alias = "next-fixture"
        assert result("address-check", address=alias)["available"]
        created = result("static-create", folder=str(folder), label="next", address=alias, reportProgress=True)
        name = created["name"]
        assert created["available"], created
        host = urlsplit(created["url"]).hostname
        assert host == f"{alias}.{DOMAIN}"
        assert request(host, port, context, "/") == (200, original)
        assert not result("address-check", address=alias)["available"]
        assert sidecar("cloud-allocate", name="fixture", address=alias)[-1]["code"] == "addressTaken"
        subprocess.run(["node", "browser.mjs", "static", created["url"]], cwd=NEXT, timeout=90, check=True)
        changed = root / "updated"
        shutil.copytree(folder, changed)
        (changed / "notice.txt").write_text("update fixture")
        update = result("static-update", folder=str(changed), name=name)
        assert update["url"] == created["url"] and update["version"] != created["version"]
        site_list = result("static-list")
        history = next(site["versionHistory"] for site in site_list if site["name"] == name)
        assert [entry["version"] for entry in history] == [update["version"], created["version"]]
        assert all(entry["publishedAt"] for entry in history)
        assert request(host, port, context, "/notice.txt") == (200, b"update fixture")
        (changed / "opengraph-image").write_bytes(b"bad")
        rejected = sidecar("static-update", folder=str(changed), name=name)[-1]
        assert rejected["detail"]["code"] == "invalid_image" and rejected["detail"]["path"] == "opengraph-image"
        assert request(host, port, context, "/notice.txt")[0] == 200
        result("static-activate", name=name, staticVersion=created["version"])
        assert request(host, port, context, "/notice.txt")[0] == 404
        assert request(host, port, context, "/opengraph-image") == (200, og.read_bytes())
        new = result("address-change", kind="sites", name=name, address="next-renamed")["url"]
        new_host = urlsplit(new).hostname
        assert request(host, port, context, "/")[0] == 404
        assert request(new_host, port, context, "/") == (200, original)
        assert not result("address-check", address=alias)["available"]
        result("static-delete", name=name)
        assert request(new_host, port, context, "/")[0] == 404
        assert not result("address-check", address="next-renamed")["available"]
        print(json.dumps({"static_export": True, "build_from_source": True, "wav": True, "og_png": True, "update": True, "rollback": True,
                          "unchanged_html": True, "aliases": True, "hold": True, "caddy": bool(caddy)}), flush=True)
        if benchmark:
            for _ in range(3):
                invite = subprocess.check_output([root / "relay-gateway", "admin", "issue-invite", "permanent-fixture"], env=env)
                with tempfile.TemporaryFile() as credentials:
                    credentials.write(invite)
                    credentials.seek(0)
                    font = next((folder / "_next/static/media").glob("*.woff2"))
                    subprocess.run(["node", "benchmark.mjs", "direct,gateway,permanent"], cwd=ROOT / "tests/hosting",
                                   env=dict(env, RELAY_FONT=str(font), RELAY_LAB_CA=str(ca),
                                            RELAY_LAB_ORIGIN=f"https://{CONTROL}:{port}",
                                            RELAY_TUNNEL_BINARY=str(root / "relay"),
                                            RELAY_BENCHMARK_INVITATION_FD=str(credentials.fileno())),
                                   pass_fds=(credentials.fileno(),), check=True, timeout=100)
        sidecar("cloud-signout")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--caddy", type=Path)
    parser.add_argument("--bench", action="store_true")
    parser.add_argument("--native-app", type=Path)
    parser.add_argument("--native-output", type=Path)
    args = parser.parse_args()
    if bool(args.native_app) != bool(args.native_output):
        parser.error("--native-app and --native-output are used together")
    with tempfile.TemporaryDirectory(prefix="relay-next-permanent-") as directory:
        run(Path(directory), os.environ["RELAY_TEST_POSTGRES"], args.caddy.resolve() if args.caddy else None, args.bench,
            args.native_app.resolve() if args.native_app else None, args.native_output.resolve() if args.native_output else None)
