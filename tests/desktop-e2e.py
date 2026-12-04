"""Run native macOS QA using a qa-capture build, with two real loopback routes."""

import argparse
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack
from http.client import HTTPException
import json
import os
from pathlib import Path
import secrets
import signal
import ssl
import subprocess
import sys
import time

from smoke import CONTROL, ROOT, request, stop


def wait_for(predicate, seconds, reason):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        result = predicate()
        if result is not None:
            return result
        time.sleep(0.06)
    raise RuntimeError(reason)


def read_json(path):
    try:
        return json.loads(path.read_text())
    except (FileNotFoundError, json.JSONDecodeError):
        return None


def start(app, profile, captures, log, scenario=None, *, snapshots=True):
    captures.mkdir()
    env = {**os.environ, "RELAY_TEST_PROFILE": str(profile), "RELAY_QA_CAPTURE_DIR": str(captures)}
    env.pop("RELAY_QA_SCENARIO", None)
    env.pop("RELAY_QA_NO_SNAPSHOTS", None)
    if not snapshots:
        env["RELAY_QA_NO_SNAPSHOTS"] = "1"
    if scenario:
        env["RELAY_QA_SCENARIO"] = str(scenario)
    epoch = time.time_ns() // 1_000_000
    process = subprocess.Popen([app / "Contents/MacOS/relay-desktop"], env=env, stdout=log, stderr=subprocess.STDOUT)
    return process, epoch


def ready(process, captures, epoch):
    def sample():
        if process.poll() is not None:
            raise RuntimeError(f"Relay exited before rendering (status {process.returncode})")
        try:
            stamp = (captures / "ready-ms").read_text()
            return int(stamp) - epoch if stamp else None
        except FileNotFoundError:
            return None
    return wait_for(sample, 20, "No ready marker from the native QA build")


def processes(desktop_pid):
    output = subprocess.check_output(["ps", "-ax", "-o", "pid=,ppid=,rss=,%cpu=,comm="], text=True)
    desktop = None
    agents = []
    for line in output.splitlines():
        pid, parent, rss, cpu, command = line.strip().split(maxsplit=4)
        sample = {"rss_kib": int(rss), "cpu_percent": float(cpu)}
        if int(pid) == desktop_pid:
            desktop = sample
        elif int(parent) == desktop_pid and Path(command).name == "relay-agent":
            agents.append(sample)
    if desktop is None or len(agents) != 2:
        raise RuntimeError("The idle sample did not contain Relay and both agents")
    return {"desktop": desktop, "agents": sorted(agents, key=lambda value: value["rss_kib"])}


def purge_keys(session):
    for endpoint in session["tunnels"]:
        account = f'{session["server"]}|{endpoint["name"]}'
        subprocess.run(["/usr/bin/security", "delete-generic-password", "-s", "dev.relay.desktop.qa.device",
                        "-a", account], check=False, capture_output=True, timeout=5)


def run(app, output, soak_seconds, snapshots):
    output.mkdir(mode=0o700, parents=True, exist_ok=False)
    fixture_dir = output / "fixture"
    profile = output / "profile"
    captures = output / "captures"
    with ExitStack() as stack:
        fixture_log = stack.enter_context((output / "gateway.log").open("w"))
        log = stack.enter_context((output / "desktop.log").open("w"))
        fixture = subprocess.Popen(
            [sys.executable, ROOT / "tests/desktop-local.py", "--directory", fixture_dir],
            stdout=fixture_log, stderr=subprocess.STDOUT,
        )
        stack.callback(stop, fixture)
        path = fixture_dir / "session.json"
        session = wait_for(lambda: read_json(path), 30, "Could not start the desktop fixture; see gateway.log")
        stack.callback(purge_keys, session)
        endpoints = session["tunnels"]
        context = ssl.create_default_context(cafile=session["caFile"])
        pool = stack.enter_context(ThreadPoolExecutor(max_workers=2))

        def fetch(endpoint, resource):
            try:
                return request(endpoint["publicHost"], endpoint["httpsPort"], context, resource)
            except (OSError, HTTPException):
                return None

        def probe():
            resource = f"/relay-e2e/{secrets.token_hex(4)}"
            responses = list(pool.map(lambda endpoint: fetch(endpoint, resource), endpoints))
            for endpoint, response in zip(endpoints, responses, strict=True):
                expected = f'Relay fixture {endpoint["port"]}: {resource}'.encode()
                if response != (200, expected):
                    return None
            return {endpoint["name"]: 200 for endpoint in endpoints}

        desktop, epoch = start(app, profile, captures, log, path, snapshots=snapshots)
        stack.callback(stop, desktop)
        first_profile_ms = ready(desktop, captures, epoch)

        def scenario():
            if desktop.poll() is not None:
                raise RuntimeError(f"Relay exited during native scenario (status {desktop.returncode})")
            return read_json(captures / "scenario.json")

        report = wait_for(scenario, 65, "No native scenario report")
        if report["status"] != "passed":
            raise RuntimeError(report["error"])
        before = wait_for(probe, 10, "Both published URLs must return the correct fixture response")

        idle = []
        for _ in range(5):
            time.sleep(1)
            idle.append(processes(desktop.pid))

        soak_requests = 0
        start_soak = time.monotonic()
        while time.monotonic() - start_soak < soak_seconds:
            if probe() is None:
                raise RuntimeError("A known-good route failed during the stability run")
            soak_requests += len(endpoints)
            time.sleep(0.5)

        os.kill(session["gatewayPid"], signal.SIGTERM)
        wait_for(
            lambda: True if all(fetch(endpoint, "/relay-e2e/down") is None for endpoint in endpoints) else None,
            10, "Expected both URLs to become unreachable when the gateway exits",
        )
        restart_start = time.monotonic()
        gateway = subprocess.Popen(session["gatewayCommand"], stdout=fixture_log, stderr=subprocess.STDOUT)
        stack.callback(stop, gateway)
        after = wait_for(probe, 15, "The same two URLs must recover after restarting the gateway")
        restart_ms = round((time.monotonic() - restart_start) * 1000)
        code, _ = request(CONTROL, endpoints[0]["httpsPort"], context, "/_relay/v1/healthz")
        if code != 204:
            raise RuntimeError("Restarted gateway is not healthy")

        stop(desktop)
        wait_for(
            lambda: True if all((fetch(endpoint, "/relay-e2e/stopped") or (0, b""))[0] == 404 for endpoint in endpoints) else None,
            10, "The stopped desktop must release both URLs",
        )
        warm, epoch = start(app, profile, output / "warm", log)
        stack.callback(stop, warm)
        warm_ms = ready(warm, output / "warm", epoch)

        summary = {
            "native_scenario": report,
            "http_before_restart": before,
            "http_after_restart": after,
            "http_after_desktop_exit": {endpoint["name"]: 404 for endpoint in endpoints},
            "first_profile_window_ms": first_profile_ms,
            "existing_profile_window_ms": warm_ms,
            "gateway_restart_recovery_ms": restart_ms,
            "stability_seconds": soak_seconds,
            "stability_requests": soak_requests,
            "idle_samples": idle,
        }
        (output / "report.json").write_text(json.dumps(summary, indent=2) + "\n")
        print(json.dumps(summary, indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", type=Path, required=True, help="macOS application bundle built with qa-capture")
    parser.add_argument("--output", type=Path, required=True, help="new directory for captures and reports")
    parser.add_argument("--soak-seconds", type=int, default=60)
    parser.add_argument("--no-snapshots", action="store_true", help="measure without invoking the native capture API")
    args = parser.parse_args()
    if args.soak_seconds < 0:
        parser.error("--soak-seconds must be nonnegative")
    run(args.app.resolve(), args.output.resolve(), args.soak_seconds, not args.no_snapshots)
