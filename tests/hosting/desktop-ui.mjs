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
    await page.addInitScript(() => {
      const fixture = { managed: false, port: 0, sites: [], calls: [], handlers: new Map(), next: 0 };
      const gateway = { server: "", resolveLoopback: false, caFile: "" };
      const snapshot = () => ({
        settings: { gateway, managedGateway: fixture.managed, theme: "dark", language: "en", paletteKey: "k",
          keepRunning: true, notifications: false, discoverOnOpen: false },
        tunnels: [], projects: [], activity: [], quick: [],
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
          case "hosting_folder": return "/fixture/dist";
          case "preview_plan": return { directory: "/fixture/dist", framework: "vite", manager: "npm", buildScript: "vite build", digest: "a".repeat(64) };
          case "preview_status": return { status: fixture.port ? "ready" : "idle", port: fixture.port, code: "" };
          case "preview_run":
            if (!args.consent) throw new Error("Missing consent");
            fixture.port = 43127;
            return null;
          case "preview_stop": fixture.port = 0; return null;
          case "hosting_action":
            if (input.action === "create") fixture.sites = [{ name: "static-fixture", label: input.label,
              url: "https://static-fixture.relay-sites.test/", version: "b".repeat(64), versions: ["b".repeat(64)], spa: false }];
            if (input.action === "update") { fixture.sites[0].version = "c".repeat(64); fixture.sites[0].versions.unshift("c".repeat(64)); }
            if (input.action === "activate") fixture.sites[0].version = input.version;
            if (input.action === "delete") fixture.sites = [];
            return fixture.sites;
          default: return null;
          }
        },
      };
    });
    await page.goto(`http://127.0.0.1:${origin.address().port}/`);
    await page.getByRole("button", { name: "Choose a hosting mode" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Optimized Preview" }).click();
    await page.getByRole("button", { name: "Choose folder" }).click();
    await page.getByText("npm run build · vite build").waitFor();
    assert.equal(await page.evaluate(() => window.hostingFixture.port), 0);
    await page.getByRole("button", { name: "Confirm and build" }).click();
    await page.getByText("Preview is ready").waitFor();
    await page.screenshot({ path: joinPath("preview", width) });
    await page.getByRole("button", { name: "Stop preview" }).click();
    await page.getByRole("button", { name: "Confirm and build" }).waitFor();
    await page.getByRole("button", { name: "Close" }).click();

    await page.getByRole("button", { name: "Permanent Hosting" }).click();
    await page.getByRole("dialog").getByRole("button", { name: "Connect Relay Cloud" }).click();
    await page.getByRole("button", { name: "Choose folder" }).click();
    await page.getByRole("textbox", { name: "Site name" }).fill("portfolio");
    await page.getByRole("button", { name: "Publish", exact: true }).click();
    await page.getByText("https://static-fixture.relay-sites.test/").waitFor();
    await page.screenshot({ path: joinPath("permanent", width) });
    await page.getByRole("button", { name: "Update" }).click();
    await page.getByRole("button", { name: "Choose folder" }).click();
    await page.getByRole("button", { name: "Update", exact: true }).first().click();
    await page.getByRole("combobox", { name: "Version to restore" }).selectOption("b".repeat(64));
    await page.getByRole("button", { name: "Roll back" }).click();
    await page.getByRole("button", { name: "Delete", exact: true }).click();
    await page.getByRole("group", { name: "Delete this site and its saved versions?" }).getByRole("button", { name: "Delete" }).click();
    await page.getByText("No static sites published yet.").waitFor();
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({ width, preview: true, create: true, update: true, rollback: true, delete: true, ipc: "fixture" }));
    await page.close();
  }
} finally {
  await browser.close();
  origin.close();
}

function joinPath(name, width) { return resolve(output, `${name}-${width}.png`); }
