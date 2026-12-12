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
      const fixture = { legacyGateway, managed: false, account: null, port: 0, stalePreview: true, cancelPicker: true, sites: [], nextSource: false, needsServer: false, diagnostics: false, calls: [], handlers: new Map(), next: 0 };
      if (sessionStorage.getItem("saved-invitation")) {
        Object.assign(fixture, { managed: true, accountRequired: true });
        sessionStorage.removeItem("saved-invitation");
      }
      fixture.domains = [
        { name: "admin-site", label: "Admin site", kind: "static", owner: "demo-admin", url: "https://admin-demo.relayhost.online", own: true, active: true, disabled: false },
        { name: "remote-test-site", label: "User site", kind: "live", owner: "demo-user", url: "https://user-remote.relayhost.online", own: false, active: true, disabled: false },
      ];
      const gateway = { server: "", resolveLoopback: false, caFile: "" };
      const stamp = Date.now();
      const fixtureHealth = { state: "online", code: null, checkedAt: stamp };
      const fixtureActivity = [
        { tunnel: "site-43222-fixture", phase: "connected", at: stamp, code: null },
        { tunnel: "unpublished", phase: "error", at: stamp, code: "agentSpawn" },
      ];
      const fixtureQuick = [{
        port: 43224, status: "published", publicUrl: "https://quick.trycloudflare.com", code: null,
        httpStatus: 200, active: true, published: true, checks: 1, provider: "cloudflare", startedAt: stamp - 20000,
        traffic: [], paused: false, expiresAt: null, health: { checked: 5, failed: 0, limited: false },
      }];
      const snapshot = () => ({
        accountRequired: Boolean(fixture.accountRequired),
        settings: { gateway: fixture.diagnostics ? { ...gateway, server: "https://relayhost.ru" } : gateway, managedGateway: fixture.managed, account: fixture.account, theme: legacyGateway ? "light" : "dark", language: fixture.russian ? "ru" : "en", paletteKey: "k",
          keepRunning: true, notifications: false, discoverOnOpen: false },
        tunnels: [{ id: 8, server: "", port: 43222, name: "site-43222-fixture", label: "Existing site",
          hasToken: true, projectId: null, published: fixture.diagnostics, status: fixture.diagnostics
            ? { phase: "connected", publicUrl: "https://site-fixture.relayhost.online", code: null, connectedAt: stamp - 72000 }
            : { phase: "stopped", publicUrl: null, code: null, connectedAt: null } },
          ...(fixture.diagnostics ? [
            { id: 9, server: "", port: 43225, name: "unpublished", label: "Unpublished attempt",
              hasToken: true, projectId: null, published: false, status: { phase: "error", publicUrl: null, code: "agentSpawn", connectedAt: null } },
            { id: 10, server: "", port: 43226, name: "stopped-site", label: "Stopped site",
              hasToken: true, projectId: null, published: true, status: { phase: "stopped", publicUrl: null, code: null, connectedAt: null } },
          ] : [])],
        projects: [], activity: fixture.diagnostics ? fixtureActivity : [], quick: fixture.diagnostics ? fixtureQuick : [],
        health: fixture.diagnostics ? fixtureHealth : { state: "unchecked", code: null, checkedAt: null }, startedAt: stamp,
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
          case "managed_sign_in": fixture.managed = true; return true;
          case "account_register":
            if (args.password !== "fixture-password") throw "invalidCredentials";
            fixture.pendingAccount = { username: args.username, email: args.email, role: "user", maxLive: 1 };
            return { cooldownSeconds: 60 };
          case "account_register_resend":
            return { cooldownSeconds: 60 };
          case "account_register_verify":
            if (args.code !== "123456") throw "invalidCode";
            fixture.account = fixture.pendingAccount ?? { username: "demo-user", email: args.email, role: "user", maxLive: 1 };
            fixture.managed = true;
            return null;
          case "account_login":
            if (args.password !== "fixture-password") throw "invalidCredentials";
            fixture.pendingAccount = {
              username: args.email === "admin@example.com" ? "demo-admin" : "demo-user",
              email: args.email,
              role: args.email === "admin@example.com" ? "admin" : "user",
              maxLive: args.email === "admin@example.com" ? null : 1,
            };
            return { challengeToken: "fixture-challenge-token", cooldownSeconds: 60 };
          case "account_login_verify":
            if (args.code !== "123456") throw "invalidCode";
            fixture.account = fixture.pendingAccount;
            fixture.managed = true;
            return null;
          case "account_password_reset_request":
            return { cooldownSeconds: 60 };
          case "account_password_reset_confirm":
            if (args.code !== "123456") throw "invalidCode";
            return null;
          case "admin_domains":
            if (fixture.account?.role !== "admin") throw "adminRequired";
            if (args.action === "delete") fixture.domains = fixture.domains.filter(domain => domain.name !== args.name);
            if (args.action === "disable" || args.action === "enable") {
              const domain = fixture.domains.find(domain => domain.name === args.name);
              domain.disabled = args.action === "disable";
              domain.active = !domain.disabled;
            }
            return fixture.domains;
          case "account_sign_out": fixture.account = null; fixture.managed = false; return null;
          case "account_tunnels": return fixture.account?.role === "user" ? [{
            name: "remote-test-site", active: true, published: true, url: "https://user-remote.relayhost.online",
          }] : [];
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
          case "check_gateway": return fixtureHealth;
          case "local_services": return fixture.diagnostics ? [
            { port: 43222, process: "node", pid: 5216, framework: "Next.js", hint: "header" },
            { port: 49000, process: "Vite dev", pid: 5217, framework: "Vite", hint: "header" },
            { port: 6463, process: "Discord", pid: 5218, framework: null, hint: null },
            { port: 11434, process: "Ollama", pid: 5219, framework: null, hint: null },
          ] : [];
          case "local_origin_health": return [
            { port: 43222, status: 200, responseMs: 7, checkedAt: stamp },
            { port: 43224, status: null, responseMs: null, checkedAt: stamp },
          ];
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
    await page.getByRole("dialog", { name: "Relay account" }).getByRole("button", { name: "Use a pilot invitation" }).click();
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
    await page.getByRole("dialog").waitFor({ state: "hidden" });
    assert.equal(await page.locator(".side-gateway").count(), 0);
    await page.getByRole("navigation").getByRole("button", { name: "Diagnostics" }).click();
    await page.getByRole("heading", { name: "Diagnostics", exact: true }).waitFor();
    await page.getByRole("button", { name: "Set up Gateway" }).waitFor();
    await page.getByText("No published sites yet", { exact: true }).waitFor();
    await page.evaluate(() => {
      Object.assign(window.hostingFixture, {
        diagnostics: true, port: 43127,
        sites: [{ name: "static-portfolio", label: "Cloud portfolio", url: "https://portfolio.relayhost.online", version: "b".repeat(64), versions: [], spa: false }],
      });
    });
    const refresh = page.getByRole("button", { name: "Refresh", exact: true });
    await refresh.press("Enter");
    const list = page.locator(".diagnostic-list").getByRole("list", { name: "Published sites", exact: true });
    const liveRow = list.getByRole("listitem").filter({ hasText: "Existing site" });
    await liveRow.getByText("HTTP 200", { exact: true }).waitFor();
    await liveRow.getByText("7 ms", { exact: true }).waitFor();
    await list.getByRole("listitem").filter({ hasText: "Cloudflare" }).getByText("No response", { exact: true }).waitFor();
    await list.getByRole("listitem").filter({ hasText: "Cloud portfolio" }).getByText("Hosted", { exact: true }).waitFor();
    await list.getByRole("listitem").filter({ hasText: "Stopped site" }).getByText("Stopped", { exact: true }).waitFor();
    assert.equal(await list.getByRole("listitem").count(), 4);
    for (const unrelated of ["Discord", "Ollama", "Vite dev", "Optimized Preview", "Unpublished attempt"]) {
      assert.equal(await list.getByText(unrelated, { exact: true }).count(), 0, unrelated);
    }
    assert.equal(await page.evaluate(() => window.hostingFixture.calls.filter(call => call.command === "local_services").length), 0);
    assert.equal(await page.locator(".diagnostic-running dd").textContent(), "3");
    assert.equal(await page.locator(".diagnostic-attention dd").textContent(), "1");
    await page.getByText("Recent activity", { exact: true }).click();
    const activity = page.getByRole("list", { name: "Recent activity" });
    await activity.getByText("Existing site", { exact: true }).waitFor();
    assert.equal(await activity.getByRole("listitem").count(), 1);
    await page.locator(".main-pane").evaluate(pane => { pane.scrollTop = 0; });
    await page.screenshot({ path: joinPath("diagnostics", width) });
    assert.equal(await page.locator(".main-pane").evaluate(pane => pane.scrollWidth <= pane.clientWidth), true);
    if (width === 700) {
      await page.evaluate(() => { window.hostingFixture.russian = true; });
      await refresh.press("Enter");
      await page.getByRole("heading", { name: "Диагностика", exact: true }).waitFor();
      await page.setViewportSize({ width: 390, height: 844 });
      assert.equal(await page.locator(".main-pane").evaluate(pane => pane.scrollWidth <= pane.clientWidth), true);
      await page.screenshot({ path: joinPath("diagnostics", 390) });
    }
    if (width === 1180) {
      await page.evaluate(() => sessionStorage.setItem("saved-invitation", "1"));
      await page.reload();
      const login = page.getByRole("region", { name: "Sign in to Relay" });
      await login.waitFor();
      assert.equal(await page.getByRole("navigation").count(), 0);
      await login.getByRole("button", { name: "Continue with your saved invitation" }).click();
      await page.locator(".rail-bottom").getByRole("button", { name: "Profile", exact: true }).click();
      await page.getByRole("region", { name: "Profile", exact: true })
        .getByText("You are connected with a pilot invitation.").waitFor();
      await page.getByRole("navigation").getByRole("button", { name: "Diagnostics", exact: true }).click();
      await page.evaluate(() => {
        Object.assign(window.hostingFixture, { managed: false, diagnostics: false, accountRequired: true });
      });
      await refresh.press("Enter");
      await login.waitFor();
      assert.equal(await page.getByRole("navigation").count(), 0);
      assert.equal(await page.getByRole("dialog").count(), 0);
      await page.setViewportSize({width: 390, height: 844});
      await login.getByRole("button", { name: "Register", exact: true }).click();
      await login.getByRole("textbox", { name: "Email" }).fill("user@example.com");
      await login.getByRole("textbox", { name: "Username" }).fill("demo-user");
      await login.getByLabel("Password", { exact: true }).fill("fixture-password");
      await login.getByRole("button", { name: "Create account" }).press("Enter");
      await login.getByRole("textbox", { name: "Verification code" }).fill("123456");
      await login.getByRole("button", { name: "Verify email" }).press("Enter");
      await page.getByRole("heading", { name: "Overview", exact: true }).waitFor();
      await welcome.getByRole("button", { name: "Skip the guide" }).click();
      assert.equal(await page.getByRole("navigation").getByRole("button", { name: "Domains" }).count(), 0);
      await page.getByRole("button", { name: /Permanent Hosting Administrators only/ }).click();
      await page.getByRole("dialog", { name: "Available on a higher plan" }).getByRole("button", { name: "Got it" }).click();
      const profileButton = page.locator(".rail-bottom").getByRole("button", { name: "Profile", exact: true });
      assert.equal(await page.locator(".rail-bottom button").evaluateAll(buttons => buttons.map(button => button.getAttribute("aria-label")).join(",")), "Profile,Settings");
      await profileButton.click();
      const profile = page.getByRole("region", { name: "Profile", exact: true });
      await profile.getByText("Included with your account").waitFor();
      await profile.locator(".profile-metrics > div").filter({ hasText: "Active website limit" }).locator("dd").getByText("1", { exact: true }).waitFor();
      assert.equal(await profile.evaluate(element => element.scrollWidth <= element.clientWidth), true);
      await page.screenshot({path: joinPath("account", 390)});
      await profile.getByRole("button", { name: "Sign out" }).press("Enter");
      await login.waitFor();
      assert.equal(await page.getByRole("navigation").count(), 0);
      await page.setViewportSize({width, height: 800});
      await login.getByRole("textbox", { name: "Email" }).fill("admin@example.com");
      await login.getByLabel("Password", { exact: true }).fill("incorrect-password");
      await login.getByRole("button", { name: "Sign in", exact: true }).press("Enter");
      await login.getByText(/Check your email and password/).waitFor();
      await login.getByLabel("Password", { exact: true }).fill("fixture-password");
      await login.getByRole("button", { name: "Sign in", exact: true }).press("Enter");
      await login.getByRole("textbox", { name: "Verification code" }).fill("123456");
      await login.getByRole("button", { name: "Verify sign in" }).press("Enter");
      await page.getByRole("heading", { name: "Overview", exact: true }).waitFor();
      await welcome.getByRole("button", { name: "Skip the guide" }).click();
      await page.getByRole("button", { name: "Permanent Hosting", exact: true }).waitFor();
      assert.equal(await page.getByText("user-remote.relayhost.online", { exact: true }).count(), 0);
      await profileButton.click();
      await profile.getByText("Unlimited", { exact: true }).waitFor();
      await page.screenshot({path: joinPath("account", width)});
      await page.getByRole("navigation").getByRole("button", { name: "Domains", exact: true }).click();
      await page.getByRole("list", { name: "My domains" }).getByText("admin-demo.relayhost.online", { exact: true }).waitFor();
      const userDomain = page.getByRole("list", { name: "User domains" });
      await userDomain.getByRole("button", { name: "Disable", exact: true }).click();
      await userDomain.getByText("Disabled", { exact: true }).waitFor();
      await userDomain.getByRole("button", { name: "Enable access" }).click();
      await userDomain.getByRole("button", { name: "Disable", exact: true }).waitFor();
      await profileButton.click();
      await profile.getByRole("button", { name: "Sign out" }).press("Enter");
      await login.waitFor();
      await login.getByRole("textbox", { name: "Email" }).fill("admin@example.com");
      await login.getByLabel("Password", { exact: true }).fill("fixture-password");
      await login.getByRole("button", { name: "Sign in", exact: true }).press("Enter");
      await login.getByRole("textbox", { name: "Verification code" }).fill("123456");
      await login.getByRole("button", { name: "Verify sign in" }).press("Enter");
      await page.getByRole("heading", { name: "Overview", exact: true }).waitFor();
      assert.equal(await welcome.count(), 0);
    }
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({ width, preview: true, cancelPicker: true, staleErrorHidden: true, spotlight: true, legacyGateway: width === 700, create: true, namedLive: width !== 700, nextSource: width !== 700, update: true, rollback: true, delete: true, diagnostics: true, ipc: "fixture" }));
    await page.close();
  }
} finally {
  await browser.close();
  origin.close();
}

function joinPath(name, width) { return resolve(output, `${name}-${width}.png`); }
