"""Exercise the built CLI and gateway against a real loopback HTTP application."""

import argparse
import http.client
import json
import os
from pathlib import Path
import queue
import socket
import ssl
import subprocess
import tempfile
import threading
import time
from contextlib import ExitStack
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ROOT = Path(__file__).resolve().parents[1]
NEXT = ROOT / "tests/fixtures/next-export"
CONTROL = "control.relay-control.test"
DOMAIN = "relay-tunnels.test"
PUBLIC = f"portfolio.{DOMAIN}"


class ExampleApp(BaseHTTPRequestHandler):
    def do_GET(self):
        body = f"portfolio application: {self.path}".encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/plain")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


class HTTPSLoopback(http.client.HTTPSConnection):
    def connect(self):
        sock = socket.create_connection(("127.0.0.1", self.port), self.timeout)
        self.sock = self._context.wrap_socket(sock, server_hostname=self.host)


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def request(host, port, context, path):
    conn = HTTPSLoopback(host, port, timeout=3, context=context)
    try:
        conn.request("GET", path)
        response = conn.getresponse()
        return response.status, response.read()
    finally:
        conn.close()


def wait_until(predicate):
    for _ in range(100):
        if predicate():
            return
        time.sleep(0.08)
    raise RuntimeError("local service did not reach the expected state")


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=12)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()


def receive_events(proc, channel):
    with proc.stdout:
        for line in proc.stdout:
            channel.put(json.loads(line))


def wait_event(channel, status):
    deadline = time.monotonic() + 10
    last = None
    while time.monotonic() < deadline:
        try:
            last = channel.get(timeout=max(0.001, deadline - time.monotonic()))
        except queue.Empty:
            break
        if last["status"] == status:
            return last
    raise RuntimeError(f"agent did not report {status!r}; last event {last!r}")


def certificate(install):
    ca, key = install / "cert.pem", install / "key.pem"
    cert_config = install / "openssl.cnf"
    cert_config.write_text(
        "[req]\nprompt=no\ndistinguished_name=subject\nx509_extensions=ext\n"
        "[subject]\nCN=Relay Local Smoke Test\n[ext]\n"
        "basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign,digitalSignature\n"
        f"extendedKeyUsage=serverAuth\nsubjectAltName=DNS:{CONTROL},DNS:*.{DOMAIN}\n"
    )
    subprocess.run(
        ["openssl", "req", "-new", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
         "-config", str(cert_config), "-out", str(ca), "-keyout", str(key)],
        check=True, capture_output=True, timeout=15,
    )
    return ca, key


def hmr_upgrade(connection, origin):
    try:
        connection.request("GET", "/_next/hmr?id=relay-fixture", headers={
            "Origin": origin, "Connection": "Upgrade", "Upgrade": "websocket",
            "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ==",
        })
        return connection.getresponse().status
    finally:
        connection.close()


def run(directory, caddy, next_mode=None):
    install = Path(directory)
    with ExitStack() as stack:
        if next_mode:
            port = free_port()
            env = dict(os.environ, NEXT_TELEMETRY_DISABLED="1")
            if next_mode == "allowed":
                env["RELAY_FIXTURE_HOST"] = PUBLIC
            else:
                env.pop("RELAY_FIXTURE_HOST", None)
            app = subprocess.Popen(
                ["npm", "run", "dev", "--", "--hostname", "127.0.0.1", "--port", str(port)],
                cwd=NEXT, env=env, start_new_session=True,
            )

            def stop_next():
                if app.poll() is None:
                    os.killpg(app.pid, 15)
                    app.wait(timeout=10)

            stack.callback(stop_next)

            def next_ready():
                try:
                    with socket.create_connection(("127.0.0.1", port), timeout=0.25):
                        return True
                except OSError:
                    return False

            wait_until(next_ready)
        else:
            app = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", 0), ExampleApp))
            threading.Thread(target=app.serve_forever, daemon=True).start()
            stack.callback(app.shutdown)
            port = app.server_port
        for binary in ("relay", "relay-gateway"):
            subprocess.run(
                ["go", "build", "-trimpath", "-o", str(install / binary), f"./cmd/{binary}"],
                cwd=ROOT, timeout=120, check=True,
            )

        ca, key = certificate(install)
        context = ssl.create_default_context(cafile=str(ca))
        credentials = json.loads(subprocess.check_output([install / "relay", "token", "--json"], timeout=5))
        registry = install / "devices.json"
        registry.write_text(json.dumps([{"tunnel": "portfolio", "sha256": credentials["sha256"]}]))
        secret = install / "device-token"
        secret.touch(mode=0o600)
        secret.write_text(credentials["token"] + "\n")

        public_port = free_port()
        upstream_port = free_port() if caddy else public_port
        if upstream_port == public_port and caddy:
            upstream_port = free_port()
        base = f"https://{CONTROL}:{public_port}"
        prefix = (
            [install / "relay-gateway", "--listen", f"127.0.0.1:{upstream_port}", "--devices", registry,
             "--control-host", CONTROL, "--public-domain", DOMAIN, "--public-port", str(public_port)]
        )
        if caddy:
            prefix += ["--trusted-proxy", "127.0.0.1"]
            caddy_env = {
                **os.environ,
                "XDG_DATA_HOME": str(install / "caddy-data"),
                "XDG_CONFIG_HOME": str(install / "caddy-config"),
                "RELAY_CONTROL_HOST": CONTROL,
                "RELAY_PUBLIC_DOMAIN": DOMAIN,
                "RELAY_CONTROL_CERT": str(ca),
                "RELAY_CONTROL_KEY": str(key),
                "RELAY_WILDCARD_CERT": str(ca),
                "RELAY_WILDCARD_KEY": str(key),
                "RELAY_HTTP_PORT": str(free_port()),
                "RELAY_HTTPS_PORT": str(public_port),
                "RELAY_EDGE_BIND": "127.0.0.1",
                "RELAY_GATEWAY_UPSTREAM": f"127.0.0.1:{upstream_port}",
            }
            config = ["--config", ROOT / "infra/Caddyfile", "--adapter", "caddyfile"]
            subprocess.run([caddy, "validate", *config], env=caddy_env, check=True, timeout=10)
            edge = subprocess.Popen([caddy, "run", *config], env=caddy_env)
            stack.callback(stop, edge)
        else:
            prefix += ["--tls-cert", ca, "--tls-key", key]

        def launch_gateway():
            gateway = subprocess.Popen(prefix)
            stack.callback(stop, gateway)
            return gateway

        gateway = launch_gateway()

        def healthy():
            try:
                return request(CONTROL, public_port, context, "/_relay/v1/healthz")[0] == 204
            except (OSError, http.client.HTTPException):
                return False

        wait_until(healthy)
        subprocess.run(
            [install / "relay-gateway", "probe", f"127.0.0.1:{upstream_port}"], check=True, timeout=5,
        )
        flags = ["--server", base, "--ca-file", ca, "--resolve-loopback", "--json"]
        subprocess.run([install / "relay", "doctor", *flags], check=True, timeout=10)
        share = subprocess.Popen(
            [install / "relay", "share", str(port), "--name", "portfolio", *flags],
            stdout=subprocess.PIPE, text=True, env={**os.environ, "RELAY_TOKEN_FILE": str(secret), "RELAY_TOKEN": ""},
        )
        stack.callback(stop, share)
        events = queue.Queue()
        threading.Thread(target=receive_events, args=(share, events), daemon=True).start()
        address = wait_event(events, "connected")["public_url"]
        if next_mode:
            direct = f"http://127.0.0.1:{port}"
            assert hmr_upgrade(http.client.HTTPConnection("127.0.0.1", port, timeout=8), direct) == 101
            proxy_status = hmr_upgrade(HTTPSLoopback(PUBLIC, public_port, context=context, timeout=8), address)
            expected_status = 101 if next_mode == "allowed" else 403
            print(f"HMR direct=101, relayed={proxy_status}, expected={expected_status}", flush=True)
            assert proxy_status == expected_status
            if next_mode == "allowed":
                subprocess.run(["node", "browser.mjs", "dev", direct, address], cwd=NEXT, check=True, timeout=100)
            return
        path = "/projects/relay?view=client"
        expected = (200, f"portfolio application: {path}".encode())
        assert address == f"https://{PUBLIC}:{public_port}", address
        assert request(PUBLIC, public_port, context, path) == expected
        print(f"HTTPS forwarded real HTTP from 127.0.0.1:{app.server_port} at {address}", flush=True)

        stop(gateway)
        if gateway.returncode != 0:
            raise RuntimeError(f"gateway exited with {gateway.returncode}")
        wait_event(events, "reconnecting")
        launch_gateway()
        wait_until(healthy)
        assert wait_event(events, "connected")["public_url"] == address
        assert request(PUBLIC, public_port, context, path) == expected

        stop(share)
        if share.returncode != 0:
            raise RuntimeError(f"agent exited with {share.returncode}")
        wait_event(events, "stopped")
        wait_until(lambda: request(PUBLIC, public_port, context, path)[0] == 404)
        print("Reconnect restored the same URL; stopping the agent returned HTTP 404.", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--caddy", type=Path, help="run the repository Caddyfile with this Caddy binary")
    parser.add_argument("--next", choices=["allowed", "blocked"], help="exercise the pinned Next.js HMR fixture")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="relay-smoke-") as workdir:
        run(workdir, args.caddy.resolve() if args.caddy else None, args.next)
