"""Start a real loopback Gateway and two HTTP apps for Relay Desktop testing."""
import argparse
from contextlib import ExitStack
from http.server import ThreadingHTTPServer
import json
from pathlib import Path
import signal
import ssl
import subprocess
import threading
import time

from smoke import CONTROL, DOMAIN, ROOT, ExampleApp, free_port, request, stop


class LocalService(ExampleApp):
    def do_GET(self):
        body = f"Relay fixture {self.server.server_port}: {self.path}".encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/html")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_HEAD(self):
        self.send_response(200)
        self.send_header("Server", "relay-fixture")
        self.send_header("Content-Type", "text/html")
        self.send_header("Content-Length", "0")
        self.end_headers()


def serve(directory, app_port, api_port, https_port):
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    with ExitStack() as stack:
        app = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", app_port), LocalService))
        api = stack.enter_context(ThreadingHTTPServer(("127.0.0.1", api_port), LocalService))
        for service in (app, api):
            threading.Thread(target=service.serve_forever, daemon=True).start()
            stack.callback(service.shutdown)
        tools = {}
        for binary in ("relay", "relay-gateway"):
            tools[binary] = directory / binary
            subprocess.run(
                ["go", "build", "-trimpath", "-o", tools[binary], f"./cmd/{binary}"],
                cwd=ROOT, timeout=120, check=True,
            )
        ca, key = directory / "cert.pem", directory / "key.pem"
        cert_config = directory / "openssl.cnf"
        cert_config.write_text(
            "[req]\nprompt=no\ndistinguished_name=subject\nx509_extensions=ext\n"
            "[subject]\nCN=Relay Local Desktop Test\n[ext]\n"
            "basicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign,digitalSignature\n"
            f"extendedKeyUsage=serverAuth\nsubjectAltName=DNS:{CONTROL},DNS:*.{DOMAIN}\n"
        )
        subprocess.run(["openssl", "req", "-new", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                        "-config", cert_config, "-out", ca, "-keyout", key], timeout=15, check=True, capture_output=True)
        devices = []
        for name in ("portfolio", "api"):
            credential = json.loads(subprocess.check_output([tools["relay"], "token", "--json"], timeout=5))
            path = directory / f"{name}.token"
            path.touch(mode=0o600, exist_ok=True)
            path.chmod(0o600)
            path.write_text(credential["token"] + "\n")
            devices.append({"tunnel": name, "sha256": credential["sha256"]})
        registry = directory / "devices.json"
        registry.write_text(json.dumps(devices))
        https_port = https_port or free_port()
        command = [
            tools["relay-gateway"], "--listen", f"127.0.0.1:{https_port}", "--devices", registry,
            "--control-host", CONTROL, "--public-domain", DOMAIN, "--public-port", str(https_port),
            "--tls-cert", ca, "--tls-key", key,
        ]
        gateway = subprocess.Popen(command)
        stack.callback(stop, gateway)
        context = ssl.create_default_context(cafile=str(ca))
        for _ in range(75):
            if gateway.poll() is not None:
                raise RuntimeError("local Gateway exited")
            try:
                if request(CONTROL, https_port, context, "/_relay/v1/healthz")[0] == 204:
                    break
            except OSError:
                time.sleep(0.08)
        else:
            raise RuntimeError("local Gateway failed health check")
        details = {
            "server": f"https://{CONTROL}:{https_port}",
            "caFile": str(ca),
            "resolveLoopback": True,
            "gatewayPid": gateway.pid,
            "gatewayCommand": list(map(str, command)),
            "tunnels": [
                {"name": name, "port": service.server_port, "tokenFile": str(directory / f"{name}.token"),
                 "publicHost": f"{name}.{DOMAIN}", "httpsPort": https_port}
                for name, service in zip(("portfolio", "api"), (app, api))
            ],
        }
        (directory / "session.json").write_text(json.dumps(details, indent=2))
        print(json.dumps(details, indent=2), flush=True)
        try:
            while True:
                time.sleep(1)
        except KeyboardInterrupt:
            pass


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--directory", type=Path, required=True)
    parser.add_argument("--app-port", type=int, default=0)
    parser.add_argument("--api-port", type=int, default=0)
    parser.add_argument("--https-port", type=int, default=0)
    args = parser.parse_args()
    signal.signal(signal.SIGTERM, signal.default_int_handler)
    serve(args.directory.resolve(), args.app_port, args.api_port, args.https_port)
