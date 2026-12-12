import assert from "node:assert/strict";
import { createServer } from "node:http";
import { once } from "node:events";
import { mkdir, readFile } from "node:fs/promises";
import { extname, resolve, sep } from "node:path";
import { chromium } from "playwright";

const output = resolve(process.env.RELAY_UI_OUTPUT ?? ".local-build/ui");
await mkdir(output, { recursive: true });
const folder = resolve("apps/desktop/dist");
const mime = { ".html": "text/html", ".css": "text/css", ".js": "text/javascript" };
const origin = createServer(async (req, res) => {
  const request = new URL(req.url, "http://127.0.0.1");
  const path = resolve(folder, "." + (request.pathname === "/" ? "/index.html" : request.pathname));
  if (!path.startsWith(folder + sep)) return res.writeHead(404).end();
  try {
    const body = await readFile(path);
    res.writeHead(200, { "content-type": mime[extname(path)] ?? "application/octet-stream" }).end(body);
  } catch {
    res.writeHead(404).end();
  }
});
origin.listen(0, "127.0.0.1");
await once(origin, "listening");
const browser = await chromium.launch({ executablePath: process.env.RELAY_CHROMIUM });
try {
  for (const width of [1180, 700]) {
    const page = await browser.newPage({ viewport: { width, height: 800 }, reducedMotion: "reduce" });
    page.setDefaultTimeout(6000);
    const errors = [];
    page.on("pageerror", e => errors.push(e.message));
    await page.addInitScript(legacyGateway => {
      const fixture = { legacyGateway, managed: false, port: 0, stalePreview: true, cancelPicker: true, sites: [], nextSource: false, needsServer: false, calls: [], handlers: new Map(), next: 0 };
      const gateway = { server: "", resolveLoopback: false, caFile: "" };
      const snapshot = () => ({
        settings: { gateway, managedGateway: fixture.managed, theme: legacyGateway ? "light" : "dark", language: "en", paletteKey: "k",
          keepRunning: true, notifications: false, discoverOnOpen: false },
        tunnels: [{ id: 8, server: "", port: 43222, name: "site-43222-fixture", label: "Existing site",
          hasToken: true, projectId: null, status: { phase: "stopped", publicUrl: null, code: null, connectedAt: null } }], projects: [], activity: [], quick: [],
        health: { state: "unchecked", code: null, checkedAt: null }, startedAt: Date.now(),
      });
      window.hostingFixture = fixture;
      window.isTauri = true;
      window.__TAURI_EVENT_PLUGIN_INTERNALS__ = { unregisterListener: () => undefined };
      window.__TAURI_INTERNALS__ = {
        metadata: { currentWindow: { label: "main" }, currentWebview: { label: "main" } },
        transformCallback: callback => {
          const id = ++fixture.next;
          fixture.handlers.set(id, callback);
          return id;
        },
        unregisterCallback: id => fixture.handlers.delete(id),
        invoke: async (command, args) => {
          fixture.calls.push({ command, args });
          const input = args?.input;
          switch (command) {
          case "snapshot": return snapshot();
          case "managed_sign_in": fixture.managed = args.defaultCloud; return true;
          case "hosting_folder":
            if (fixture.cancelPicker) {
              fixture.cancelPicker = false;
              return null;
            }
            return fixture.nextSource ? "/fixture/next" : "/fixture/dist";
          case "hosting_prepare": return args.folder === "/fixture/next"
            ? { directory: args.folder, framework: "next", mode: "static", manager: "npm",
                script: "build", command: "next build", digest: "d".repeat(64) }
            : { directory: args.folder, output: args.folder, framework: "vite", mode: "static" };
          case "managed_publish": return 8;
          case "local_services": return [];
          case "preview_plan": return { directory: "/fixture/dist", framework: "vite", manager: "npm", buildScript: "vite build", digest: "a".repeat(64) };
          case "preview_status": return { status: fixture.port ? "ready" : fixture.stalePreview ? "error" : "idle", port: fixture.port, code: fixture.stalePreview ? "previewFailed" : "" };
          case "preview_run":
            if (!args.consent) throw new Error("Missing consent");
            fixture.stalePreview = false;
            fixture.port = 43127;
            return null;
          case "preview_stop": fixture.port = 0; return null;
          case "hosting_action":
            if (input.action === "address-check") {
              if (fixture.legacyGateway) throw "hostingNotFound";
              return { name: input.address, available: true, url: `https://${input.address}.relayhost.online` };
            }
            if (input.action === "create") {
              if (fixture.needsServer) throw "nextNeedsServer";
              fixture.sites = [{ name: "static-fixture", label: input.label, available: true,
                url: "https://portfolio.relayhost.online", version: "b".repeat(64), versions: ["b".repeat(64)], spa: false }];
              return fixture.sites[0];
            }
            if (input.action === "update") {
              fixture.sites[0].version = "c".repeat(64);
              fixture.sites[0].versions.unshift("c".repeat(64));
              return fixture.sites[0];
            }
            if (input.action === "activate") fixture.sites[0].version = input.version;
            if (input.action === "delete") fixture.sites = [];
            return fixture.sites;
          default: return null;
          }
        },
      };
    }, width === 700);
    await page.goto(`http://127.0.0.1:${origin.address().port}/`);
    const welcome = page.getByRole("dialog", { name: "Welcome to Relay" });
    await welcome.locator(".hosting-spotlight").waitFor();
    await welcome.getByRole("button", { name: "See how it works" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Optimized Preview" }).click();
    const picker = page.getByRole("button", { name: "Choose folder" });
    await picker.click();
    await page.waitForFunction(() => window.hostingFixture.calls.some(call => call.command === "preview_status"));
    await page.locator(".hosting-controls[aria-busy=false]").waitFor();
    assert.equal(await page.getByRole("dialog").getByRole("alert").count(), 0);
    assert.equal(await page.evaluate(() => window.hostingFixture.calls.filter(call => call.command === "preview_plan").length), 0);
    await picker.click();
    await page.getByText("npm run build · vite build").waitFor();
    assert.equal(await page.evaluate(() => window.hostingFixture.port), 0);
    await page.getByRole("button", { name: "Confirm and build" }).click();
    await page.getByText("Preview is ready").waitFor();
    await page.screenshot({ path: joinPath("preview", width) });
    await page.getByRole("button", { name: "Stop preview" }).click();
    await page.getByRole("button", { name: "Confirm and build" }).waitFor();
    await page.getByRole("button", { name: "Close" }).click();

    await page.screenshot({ path: joinPath("overview", width) });
    await page.getByRole("button", { name: "Permanent Hosting" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Connect Relay Cloud" }).click();
    if (width !== 700) await page.evaluate(() => { window.hostingFixture.nextSource = true; });
    await page.getByRole("button", { name: "Choose folder" }).click();
    await page.getByRole("textbox", { name: "Site address" }).fill("portfolio");
    if (width === 700) {
      await page.getByText("This gateway does not support custom addresses yet.").waitFor();
      assert.equal(await page.getByRole("button", { name: "Publish", exact: true }).isEnabled(), false);
      await page.getByRole("checkbox", { name: "Use a random address" }).check();
    } else {
      await page.getByText("Relay will build the project before publishing").waitFor();
    }
    await page.getByRole("button", { name: width === 700 ? "Publish" : "Build and publish", exact: true }).click();
    await page.getByRole("dialog", { name: "Permanent Hosting" }).getByText("https://portfolio.relayhost.online").first().waitFor();
    const requested = await page.evaluate(() => window.hostingFixture.calls
      .find(call => call.command === "hosting_action" && call.args?.input?.action === "create").args.input);
    assert.equal(requested.address, width === 700 ? undefined : "portfolio");
    assert.equal(requested.planDigest, width === 700 ? undefined : "d".repeat(64));
    assert.equal(requested.buildConsent, width !== 700);
    await page.evaluate(() => { window.hostingFixture.nextSource = false; });
    await page.screenshot({ path: joinPath("permanent", width) });
    await page.getByRole("button", { name: "Update", exact: true }).click();
    await page.getByRole("button", { name: "Choose folder" }).click();
    await page.getByRole("button", { name: "Update", exact: true }).first().click();
    await page.getByRole("combobox", { name: "Version to restore" }).selectOption("b".repeat(64));
    await page.getByRole("button", { name: "Roll back" }).click();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await page.getByRole("group", { name: "Delete this site and its saved versions?" }).getByRole("button", { name: "Delete" }).click();
    await page.getByText("No static sites published yet.").waitFor();
    if (width !== 700) {
      await page.evaluate(() => { Object.assign(window.hostingFixture, { nextSource: true, needsServer: true }); });
      await page.getByRole("button", { name: "Choose folder" }).click();
      await page.getByRole("textbox", { name: "Site address" }).fill("auth-project");
      await page.getByRole("button", { name: "Build and publish", exact: true }).click();
      await page.getByRole("button", { name: "Build and start for Live Hosting" }).click();
      await page.getByText("Preview is ready").waitFor();
      await page.getByRole("dialog").getByRole("button", { name: "Publish", exact: true }).click();
      assert.equal(await page.getByRole("textbox", { name: "Site address" }).inputValue(), "auth-project");
      await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
    } else {
      await page.getByRole("dialog").getByRole("button", { name: "Close" }).click();
    }

    await page.getByRole("button", { name: "Local Sites", exact: true }).click();
    await page.getByRole("button", { name: "Manual port" }).click();
    const liveDialog = page.getByRole("dialog");
    if (width === 700) {
      await liveDialog.getByRole("spinbutton").fill("43223");
      await liveDialog.getByRole("textbox", { name: "Site address" }).fill("legacy-name");
      await liveDialog.getByText("This gateway does not support custom addresses yet.").waitFor();
      assert.equal(await liveDialog.getByRole("button", { name: "Publish tunnel", exact: true }).isEnabled(), false);
      await liveDialog.getByRole("checkbox", { name: "Use a random address" }).check();
    } else {
      await liveDialog.getByRole("spinbutton").fill("43222");
      const keep = liveDialog.getByRole("checkbox", { name: "Keep the current address" });
      assert.equal(await keep.isChecked(), true);
      await keep.uncheck();
      await liveDialog.getByRole("textbox", { name: "Site address" }).fill("desired-live");
      await liveDialog.getByText("Address is available").waitFor();
    }
    await liveDialog.getByRole("button", { name: "Publish tunnel", exact: true }).click();
    await page.waitForFunction(() => window.hostingFixture.calls.some(call => call.command === "managed_publish"));
    const live = await page.evaluate(() => window.hostingFixture.calls.find(call => call.command === "managed_publish").args);
    assert.equal(live.port, width === 700 ? 43223 : 43222);
    assert.equal(live.address, width === 700 ? undefined : "desired-live");
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({ width, preview: true, cancelPicker: true, staleErrorHidden: true, spotlight: true, legacyGateway: width === 700, create: true, namedLive: width !== 700, nextSource: width !== 700, update: true, rollback: true, delete: true, ipc: "fixture" }));
    await page.close();
  }
} finally {
  await browser.close();
  origin.close();
}

function joinPath(name, width) { return resolve(output, `${name}-${width}.png`); }
