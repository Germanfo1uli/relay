import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { createServer } from "node:http";
import { once } from "node:events";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";

const exec = promisify(execFile);
const [install, output] = process.argv.slice(2);
await mkdir(output, { recursive: true });
const profile = await mkdtemp(join(tmpdir(), "relay-test-"));
const fixture = createServer((request, response) => {
  response.writeHead(200, { "content-type": "text/html", server: "relay-fixture" });
  response.end(request.method === "HEAD" ? undefined : "<h1>Relay Windows test</h1>");
});
fixture.listen(0, "127.0.0.1");
await once(fixture, "listening");
const port = fixture.address().port;
const cli = join(install, "relay-agent.exe");
const env = {
  ...process.env,
  RELAY_TEST_PROFILE: profile,
  RELAY_DESKTOP_SOCKET: join(profile, "relay-desktop-test", "control.pipe"),
};
let desktop;
const results = {};

async function retry(operation, description, milliseconds = 35_000) {
  const end = Date.now() + milliseconds;
  let error;
  while (Date.now() < end) {
    try {
      const result = await operation();
      if (result) return result;
    } catch (reason) { error = reason; }
    await delay(350);
  }
  throw new Error(description, { cause: error });
}


try {
  assert.match((await exec(cli, ["--help"])).stdout, /^Relay 0\.6\.2/);
  assert.match((await exec(join(install, "cloudflared.exe"), ["--version"])).stdout, /^cloudflared version 2026\.11\.2/);
  results.installedBinaries = true;
  desktop = spawn(join(install, "relay-desktop.exe"), [], { env, windowsHide: true });
  const found = await retry(async () => {
    const { stdout } = await exec(cli, ["discover", "--json"], { env, timeout: 5000, windowsHide: true });
    const services = JSON.parse(stdout);
    assert.ok(services.every(service => service.pid > 4), "Windows system services are hidden");
    return services.find(service => service.port === port);
  }, "Windows listener discovery did not return the loopback fixture");
  assert.equal(found.framework, "Relay fixture");
  const listed = JSON.parse((await exec(cli, ["list", "--json"], { env, timeout: 5000 })).stdout);
  assert.deepEqual(listed.quick, []);
  assert.deepEqual(listed.selfHosted, []);
  results.discoveryAndControlPipe = true;

  // Verify single-instance handoff: second launch focuses first and exits with code 0.
  const second = spawn(join(install, "relay-desktop.exe"), [], { env, windowsHide: true });
  const [exitCode] = await Promise.race([
    once(second, "exit"),
    delay(15_000).then(() => {
      second.kill();
      throw new Error("Second relay-desktop.exe instance did not exit within 15s");
    }),
  ]);
  assert.equal(exitCode, 0, "Second instance should exit with code 0");
  assert.equal(desktop.exitCode, null, "First instance should stay running");
  results.singleInstance = true;
  const uiTest = new URL("./desktop-windows-ui.ps1", import.meta.url);
  const stdout = await exec("powershell.exe", [
    "-NoProfile", "-File", fileURLToPath(uiTest),
    "-AppProcessId", String(desktop.pid), "-OutputDirectory", output,
  ], { env, timeout: 100_000, windowsHide: true });
  process.stdout.write(stdout.stdout);
  results.webView2 = true;
} catch (error) {
  results.error = String(error);
  if (error.cause) results.cause = String(error.cause);
  throw error;
} finally {
  if (desktop?.pid) {
    await exec("taskkill.exe", ["/PID", String(desktop.pid), "/T", "/F"]).catch(() => undefined);
  }
  fixture.close();
  await writeFile(join(output, "windows-smoke.json"), JSON.stringify(results, null, 2));
}
