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
const debuggerPort = 54889;
const cli = join(install, "relay-agent.exe");
const env = {
  ...process.env,
  RELAY_TEST_PROFILE: profile,
  RELAY_DESKTOP_SOCKET: join(profile, "relay-desktop-test", "control.pipe"),
  WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-port=${debuggerPort}`,
};
let desktop;
let rpc;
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

function debuggerSocket(url) {
  const socket = new WebSocket(url);
  const started = once(socket, "open");
  const calls = new Map();
  let next = 0;
  socket.addEventListener("message", event => {
    const response = JSON.parse(event.data);
    const call = calls.get(response.id);
    if (!call) return;
    calls.delete(response.id);
    clearTimeout(call.timer);
    if (response.error) call.reject(new Error(response.error.message));
    else call.resolve(response.result);
  });
  return {
    close: () => socket.close(),
    async call(method, params) {
      await started;
      const id = ++next;
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          calls.delete(id);
          reject(new Error(`WebView2 timed out on ${method}`));
        }, 5000);
        calls.set(id, { resolve, reject, timer });
        socket.send(JSON.stringify({ id, method, params }));
      });
    },
  };
}

try {
  assert.match((await exec(cli, ["--help"])).stdout, /Relay 0\.4/);
  assert.match((await exec(join(install, "cloudflared.exe"), ["--version"])).stdout, /^cloudflared version 2026\.11\.2/);
  results.installedBinaries = true;
  desktop = spawn(join(install, "relay-desktop.exe"), [], { env, windowsHide: true });
  const found = await retry(async () => {
    const { stdout } = await exec(cli, ["discover", "--json"], { env, timeout: 5000, windowsHide: true });
    return JSON.parse(stdout).find(service => service.port === port);
  }, "Windows listener discovery did not return the loopback fixture");
  assert.equal(found.framework, "Relay fixture");
  const listed = JSON.parse((await exec(cli, ["list", "--json"], { env, timeout: 5000 })).stdout);
  assert.deepEqual(listed.quick, []);
  assert.deepEqual(listed.selfHosted, []);
  results.discoveryAndControlPipe = true;
  const page = await retry(async () => {
    const response = await fetch(`http://127.0.0.1:${debuggerPort}/json/list`, { signal: AbortSignal.timeout(1500) });
    return (await response.json()).find(target => target.type === "page" && target.url.includes("tauri.localhost"));
  }, "Relay's WebView2 did not publish its debug target");
  rpc = debuggerSocket(page.webSocketDebuggerUrl);
  const evaluate = async expression => {
    const result = await rpc.call("Runtime.evaluate", { expression, returnByValue: true });
    if (result.exceptionDetails) throw new Error(result.exceptionDetails.text);
    return result.result.value;
  };
  await retry(() => evaluate("document.querySelector('.hosting-intro h1')?.textContent"), "Relay's home view did not render");
  assert.equal(await evaluate("document.querySelector('.hosting-intro h1').textContent"), "Website hosting");
  assert.match(await evaluate("document.querySelector('.command-button kbd').textContent"), /Ctrl/);
  const home = await rpc.call("Page.captureScreenshot", { format: "png" });
  await writeFile(join(output, "Relay-Windows-Home.png"), Buffer.from(home.data, "base64"));
  await evaluate("Array.from(document.querySelectorAll('nav button')).find(button => button.textContent.includes('Local Sites')).click()");
  await retry(() => evaluate(`Array.from(document.querySelectorAll('.discovered-service code')).some(el => el.textContent.endsWith(':${port}'))`),
    "Local Sites did not show the discovered fixture");
  const sites = await rpc.call("Page.captureScreenshot", { format: "png" });
  await writeFile(join(output, "Relay-Windows-Local-Sites.png"), Buffer.from(sites.data, "base64"));
  results.webView2 = true;
} catch (error) {
  results.error = String(error);
  if (error.cause) results.cause = String(error.cause);
  throw error;
} finally {
  rpc?.close();
  if (desktop?.pid) {
    await exec("taskkill.exe", ["/PID", String(desktop.pid), "/T", "/F"]).catch(() => undefined);
  }
  fixture.close();
  await writeFile(join(output, "windows-smoke.json"), JSON.stringify(results, null, 2));
}
