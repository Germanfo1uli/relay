"""Check native Quick Publish using a selected, disposable HTTP fixture."""
import argparse
from contextlib import closing
import http.client
import json
import os
from pathlib import Path
import select
import subprocess
import tempfile
import time


def check_mcp(cli, env):
    messages = [
        {"id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-11-25", "capabilities": {},
            "clientInfo": {"name": "Relay QA", "version": "0.3.0"},
        }},
        {"method": "notifications/initialized"},
        {"id": 2, "method": "tools/list"},
        {"id": 3, "method": "tools/call", "params": {"name": "relay_list", "arguments": {}}},
    ]
    with subprocess.Popen([cli, "mcp"], env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as mcp:
        try:
            for request in messages:
                mcp.stdin.write(json.dumps({"jsonrpc": "2.0", **request}) + "\n")
                mcp.stdin.flush()
                if "id" not in request:
                    continue
                if not select.select([mcp.stdout], [], [], 10)[0]:
                    raise TimeoutError("MCP reply timed out")
                reply = json.loads(mcp.stdout.readline())
                if reply.get("id") != request["id"] or "result" not in reply:
                    raise RuntimeError("Unexpected MCP response")
                if request["id"] == 2:
                    names = {tool["name"] for tool in reply["result"]["tools"]}
                    assert {"relay_publish", "relay_check", "relay_stop"} <= names
                if request["id"] == 3:
                    state = json.loads(reply["result"]["content"][0]["text"])
                    assert {"quick", "selfHosted"} <= state.keys()
            return True
        finally:
            mcp.stdin.close()
            try:
                mcp.wait(timeout=5)
            except subprocess.TimeoutExpired:
                mcp.kill()


def check(args):
    with closing(http.client.HTTPConnection("127.0.0.1", args.port, timeout=15)) as web:
        web.request("HEAD", "/")
        if not 200 <= web.getresponse().status < 400:
            raise RuntimeError("The chosen local fixture does not have a working root route")
    binary = args.app.resolve() / "Contents" / "MacOS" / "relay-desktop"
    cli = binary.with_name("relay-agent")
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    with tempfile.TemporaryDirectory(prefix="r03-", dir="/tmp") as name, (output / "native.log").open("w") as log:
        env = dict(os.environ, RELAY_TEST_PROFILE=name, RELAY_QA_CAPTURE_DIR=str(output),
                   RELAY_QA_QUICK_PORT=str(args.port))
        socket = Path(name) / "relay-desktop-test" / "control.sock"
        cli_env = dict(env, RELAY_DESKTOP_SOCKET=str(socket))
        with subprocess.Popen([binary], env=env, stdout=log, stderr=subprocess.STDOUT) as desktop:
            try:
                until = time.monotonic() + 120
                cli_passed = False
                while time.monotonic() < until:
                    if desktop.poll() is not None:
                        raise RuntimeError(f"Native app exited with {desktop.returncode}")
                    if socket.exists() and not cli_passed:
                        rows = subprocess.check_output([cli, "discover", "--json"], env=cli_env, text=True, timeout=12)
                        if any(row["port"] == args.port for row in json.loads(rows)):
                            cli_passed = check_mcp(cli, cli_env)
                    scenario = output / "scenario.json"
                    if scenario.is_file():
                        report = json.loads(scenario.read_text())
                        report["sharedCliAndMcpReadVerified"] = cli_passed
                        (output / "report.json").write_text(json.dumps(report, indent=2) + "\n")
                        print(json.dumps(report, indent=2))
                        if report["status"] != "passed" or not cli_passed:
                            raise RuntimeError("Native UI or shared CLI/MCP validation failed")
                        if args.require_public and not report["publicRouteVerifiedFromThisMac"]:
                            raise RuntimeError("Public HTTPS did not reach the local fixture")
                        return
                    time.sleep(0.25)
                raise TimeoutError("Native Quick Publish scenario exceeded 120 seconds")
            finally:
                if desktop.poll() is None:
                    desktop.terminate()
                    desktop.wait(timeout=8)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", type=Path, required=True, help="QA build of Relay.app")
    parser.add_argument("--output", type=Path, required=True, help="new directory for native snapshots and report")
    parser.add_argument("--port", type=int, required=True, help="locally running disposable fixture to publish")
    parser.add_argument("--allow-public-fixture", action="store_true", required=True,
                        help="confirm anyone may access the selected test website")
    parser.add_argument("--require-public", action="store_true", help="fail if public HTTPS verification fails")
    args = parser.parse_args()
    if not 1 <= args.port <= 65535:
        parser.error("--port must be between 1 and 65535")
    check(args)


if __name__ == "__main__":
    main()
