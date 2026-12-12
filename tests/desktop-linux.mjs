import assert from "node:assert/strict";
import { execFile, spawn } from "node:child_process";
import { createServer } from "node:http";
import { once } from "node:events";
import { mkdir, mkdtemp, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { promisify } from "node:util";

const exec = promisify(execFile);
const [binDir, output] = process.argv.slice(2);
if (!binDir || !output) {
  throw new Error("Usage: node tests/desktop-linux.mjs <binDir> <outputDir>");
}

await mkdir(output, { recursive: true });
const profile = await mkdtemp(join(tmpdir(), "relay-linux-test-"));
const fixture = createServer((request, response) => {
  response.writeHead(200, { "content-type": "text/html", server: "relay-fixture" });
  response.end(request.method === "HEAD" ? undefined : "<h1>Relay Linux test</h1>");
});
fixture.listen(0, "127.0.0.1");
await once(fixture, "listening");
const port = fixture.address().port;

const cli = join(binDir, "relay-agent");
const cloudflared = join(binDir, "relay-cloudflared");
const desktopBin = join(binDir, "relay-desktop");
const env = {
  ...process.env,
  RELAY_TEST_PROFILE: profile,
  RELAY_DESKTOP_SOCKET: join(profile, "relay-desktop-test", "control.sock"),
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
    } catch (reason) {
      error = reason;
    }
    await delay(350);
  }
  throw new Error(description, { cause: error });
}

async function hasTool(name) {
  try {
    await exec("which", [name]);
    return true;
  } catch {
    return false;
  }
}

try {
  assert.match((await exec(cli, ["--help"])).stdout, /^Relay 0\.6\.2/);
  assert.match((await exec(cloudflared, ["--version"])).stdout, /^cloudflared version 2026\.11\.2/);
  results.installedBinaries = true;

  desktop = spawn(desktopBin, [], { env, stdio: "ignore" });

  const found = await retry(async () => {
    const { stdout } = await exec(cli, ["discover", "--json"], { env, timeout: 5000 });
    const services = JSON.parse(stdout);
    assert.ok(services.every((service) => service.pid > 0), "Discovered services have valid PIDs");
    return services.find((service) => service.port === port);
  }, "Linux listener discovery did not return the loopback fixture");
  assert.equal(found.framework, "Relay fixture");

  const listed = JSON.parse((await exec(cli, ["list", "--json"], { env, timeout: 5000 })).stdout);
  assert.deepEqual(listed.quick, []);
  assert.deepEqual(listed.selfHosted, []);
  results.discoveryAndControlSocket = true;

  // Verify single-instance handoff: second launch focuses first and exits with code 0.
  const second = spawn(desktopBin, [], { env, stdio: "ignore" });
  const [exitCode] = await Promise.race([
    once(second, "exit"),
    delay(15_000).then(() => {
      second.kill("SIGKILL");
      throw new Error("Second relay-desktop instance did not exit within 15s");
    }),
  ]);
  assert.equal(exitCode, 0, "Second instance should exit with code 0");
  assert.equal(desktop.exitCode, null, "First instance should stay running");
  results.singleInstance = true;

  if ((await hasTool("xdotool")) && (await hasTool("import"))) {
    await retry(async () => {
      const { stdout } = await exec("xdotool", ["search", "--name", "^Relay$"], {
        env,
        timeout: 5000,
      });
      return stdout.trim().length > 0;
    }, "Relay window did not appear in X11", 30_000);
    await exec("import", ["-window", "root", join(output, "linux-window.png")], {
      env,
      timeout: 10_000,
    });
    results.windowScreenshot = true;
  } else {
    results.windowScreenshot = "skipped (xdotool/import unavailable)";
  }
} catch (error) {
  results.error = String(error);
  if (error.cause) results.cause = String(error.cause);
  throw error;
} finally {
  if (desktop && desktop.exitCode === null) {
    desktop.kill("SIGTERM");
    await Promise.race([
      once(desktop, "exit"),
      delay(3000).then(() => {
        if (desktop.exitCode === null) desktop.kill("SIGKILL");
      }),
    ]).catch(() => undefined);
  }
  fixture.close();
  await writeFile(join(output, "linux-smoke.json"), JSON.stringify(results, null, 2));
}
