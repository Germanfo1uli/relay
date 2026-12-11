"""Small loopback origin for public Relay WebSocket and SSE acceptance checks."""

import base64
import hashlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import http.client
import json
import os
import select
import socket
import ssl
import subprocess
from threading import Thread
import time
from urllib.parse import urlsplit


WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
WS_MESSAGE = b"relay public websocket"


def websocket_accept(key):
    return base64.b64encode(hashlib.sha1((key + WS_GUID).encode("ascii")).digest()).decode("ascii")


class Fixture(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def do_GET(self):
        self.close_connection = True
        if self.path == "/events":
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Connection", "close")
            self.end_headers()
            self.wfile.write(b"data: first\n\n")
            self.wfile.flush()
            time.sleep(0.8)
            self.wfile.write(b"data: second\n\n")
        elif self.path == "/socket" and self.headers.get("Upgrade", "").lower() == "websocket":
            key = self.headers["Sec-WebSocket-Key"]
            self.send_response(101)
            self.send_header("Connection", "Upgrade")
            self.send_header("Upgrade", "websocket")
            self.send_header("Sec-WebSocket-Accept", websocket_accept(key))
            self.end_headers()
            frame = self.rfile.read(2)
            if frame != bytes([0x81, 0x80 | len(WS_MESSAGE)]):
                return
            mask = self.rfile.read(4)
            content = bytes(byte ^ mask[index % 4] for index, byte in enumerate(self.rfile.read(len(WS_MESSAGE))))
            self.wfile.write(bytes([0x81, len(content)]) + content)
        else:
            body = b"Relay live fixture"
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)


def verify_websocket(host, port):
    key = base64.b64encode(os.urandom(16)).decode("ascii")
    request = (
        f"GET /socket HTTP/1.1\r\nHost: {host}\r\nConnection: Upgrade\r\n"
        f"Upgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: {key}\r\n\r\n"
    )
    with socket.create_connection((host, port), timeout=12) as raw:
        with ssl.create_default_context().wrap_socket(raw, server_hostname=host) as connection:
            connection.sendall(request.encode("ascii"))
            with connection.makefile("rb") as response:
                assert response.readline().split()[1] == b"101", "WebSocket upgrade did not return HTTP 101"
                headers = http.client.parse_headers(response)
                assert headers["Sec-WebSocket-Accept"] == websocket_accept(key)
                mask = os.urandom(4)
                payload = bytes(byte ^ mask[index % 4] for index, byte in enumerate(WS_MESSAGE))
                connection.sendall(bytes([0x81, 0x80 | len(WS_MESSAGE)]) + mask + payload)
                assert response.read(2) == bytes([0x81, len(WS_MESSAGE)])
                assert response.read(len(WS_MESSAGE)) == WS_MESSAGE


def verify_sse(host, port):
    connection = http.client.HTTPSConnection(host, port, timeout=12)
    try:
        connection.request("GET", "/events", headers={"Accept": "text/event-stream"})
        response = connection.getresponse()
        assert response.status == 200 and response.getheader("Content-Type").startswith("text/event-stream")
        assert response.readline() == b"data: first\n"
        first = time.monotonic()
        assert response.readline() == b"\n" and response.readline() == b"data: second\n"
        return round((time.monotonic() - first) * 1000)
    finally:
        connection.close()


def start_agent(binary, origin, allocation, port):
    proc = subprocess.Popen([str(binary), "__desktop"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL)
    try:
        request = {"version":1,"action":"share","server":origin,"port":port,
                   "name":allocation["name"],"token":allocation["token"]}
        proc.stdin.write((json.dumps(request) + "\n").encode())
        proc.stdin.flush()
        deadline = time.monotonic() + 25
        buffer = b""
        while time.monotonic() < deadline:
            if not select.select([proc.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
                break
            block = os.read(proc.stdout.fileno(), 8192)
            if not block:
                break
            buffer += block
            while b"\n" in buffer:
                line, buffer = buffer.split(b"\n", 1)
                event = json.loads(line)
                if event["status"] == "error":
                    raise RuntimeError(f"Relay Agent reported {event.get('code', 'error')}")
                if event["status"] == "connected" and event.get("publicUrl"):
                    return proc, event["publicUrl"]
        raise RuntimeError("Relay Agent did not connect")
    except BaseException:
        stop_agent(proc)
        raise


def stop_agent(proc):
    if proc:
        proc.stdin.close()
        try:
            proc.wait(timeout=8)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        proc.stdout.close()


def verify_stopped(url):
    address = urlsplit(url)
    deadline = time.monotonic() + 15
    while time.monotonic() < deadline:
        connection = http.client.HTTPSConnection(address.hostname, address.port, timeout=6)
        try:
            connection.request("GET", "/")
            if connection.getresponse().status == 404:
                return
        finally:
            connection.close()
        time.sleep(0.3)
    raise RuntimeError("Stopped tunnel did not return HTTP 404")


def exercise(binary, origin, allocation):
    with ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as server:
        worker = Thread(target=server.serve_forever, daemon=True)
        worker.start()
        proc = None
        try:
            proc, url = start_agent(binary, origin, allocation, server.server_port)
            address = urlsplit(url)
            https_port = address.port or 443
            verify_websocket(address.hostname, https_port)
            interval = verify_sse(address.hostname, https_port)
            assert interval >= 350, f"SSE stream appeared buffered ({interval} ms between events)"
            stop_agent(proc)
            proc = None
            verify_stopped(url)

            proc, restored_url = start_agent(binary, origin, allocation, server.server_port)
            assert url == restored_url
            verify_websocket(address.hostname, https_port)
            stop_agent(proc)
            proc = None
            verify_stopped(url)
            return {"websocketEcho":True,"sse":True,"sseIntervalMs":interval,
                    "reconnectedToSameURL":True,"stopReturns404":True,"testedURL":url}
        finally:
            stop_agent(proc)
            server.shutdown()
            worker.join()
