import assert from "node:assert/strict";
import { readFile, writeFile } from "node:fs/promises";
import { chromium } from "playwright";

const [mode, ...addresses] = process.argv.slice(2);
assert(["dev", "static"].includes(mode) && addresses.length > 0);
const names = addresses.map(address => new URL(address).hostname).filter(name => name.endsWith(".test"));
const browser = await chromium.launch({
  args: names.length ? [`--host-resolver-rules=${[...new Set(names)].map(name => `MAP ${name} 127.0.0.1`).join(",")}`, "--no-proxy-server"]
    : [],
});
const source = new URL("./app/interaction.jsx", import.meta.url);

async function newContext(address, options) {
  return browser.newContext({ ignoreHTTPSErrors: new URL(address).hostname.endsWith(".test"), ...options });
}

try {
  for (const address of addresses) {
    const context = await newContext(address);
    const page = await context.newPage();
    const errors = [];
    const criticalRequests = [];
    page.on("pageerror", error => errors.push(error.message));
    page.on("response", response => {
      if (response.status() >= 400 && ["script", "image", "font", "stylesheet"].includes(response.request().resourceType())) {
        criticalRequests.push(`${response.status()} ${new URL(response.url()).pathname}`);
      }
    });
    const hmr = mode === "dev" ? page.waitForEvent("websocket", {
      predicate: socket => new URL(socket.url()).pathname === "/_next/hmr",
    }) : undefined;
    await page.goto(address);
    if (hmr) {
      const socket = await hmr;
      assert(!socket.isClosed());
    }
    await page.getByRole("heading", { name: "Relay Next.js fixture" }).waitFor();
    await page.locator('[data-testid="intro"]').waitFor({ state: "visible", timeout: 5000 });
    await page.locator('[data-testid="intro"]').waitFor({ state: "hidden", timeout: 6500 });
    await page.getByRole("button", { name: "Count 0" }).click();
    await page.getByRole("button", { name: "Count 1" }).waitFor();
    assert(await page.locator("img").evaluate(img => img.complete && img.naturalWidth > 0));
    assert(await page.evaluate(async () => {
      const fonts = await document.fonts.load('16px Fixture');
      return fonts.length > 0 && fonts.every(font => font.status === "loaded");
    }));
    if (mode === "dev") {
      const original = await readFile(source, "utf8");
      try {
        await writeFile(source, original.replace("HMR baseline", "HMR verified"));
        await page.getByText("HMR verified", { exact: true }).waitFor({ timeout: 15000 });
        await page.getByRole("button", { name: "Count 1" }).waitFor();
      } finally {
        await writeFile(source, original);
      }
    } else {
      const metadata = await page.locator('meta[property="og:image"]').getAttribute("content");
      const image = new URL(metadata);
      assert.equal(image.pathname, "/opengraph-image");
      const result = await page.evaluate(async path => {
        const response = await fetch(path);
        return { status: response.status, type: response.headers.get("content-type"),
          nosniff: response.headers.get("x-content-type-options") };
      }, image.pathname + image.search);
      assert.deepEqual(result, { status: 200, type: "image/png", nosniff: "nosniff" });
    }
    await page.getByRole("link", { name: "About" }).click();
    await page.getByRole("heading", { name: "About the Relay fixture" }).waitFor();
    await page.reload();
    await page.getByRole("heading", { name: "About the Relay fixture" }).waitFor();
    assert.deepEqual(errors, []);
    assert.deepEqual(criticalRequests, []);
    await context.close();

    for (const scenario of ["no-js", "no-hydration", "broken-hmr", "reduced-motion", "client-exception"]) {
      if (mode === "static" && scenario === "broken-hmr") continue;
      const fallback = await newContext(address, {
        javaScriptEnabled: scenario !== "no-js",
        reducedMotion: scenario === "reduced-motion" ? "reduce" : "no-preference",
      });
      const tab = await fallback.newPage();
      if (scenario === "no-hydration") {
        await tab.route("**/_next/**", route => route.request().resourceType() === "script" ? route.abort() : route.continue());
      }
      if (scenario === "broken-hmr") await tab.routeWebSocket("**/_next/hmr?**", route => route.close());
      if (scenario === "client-exception") {
        await tab.addInitScript(() => {
          const nativeTimeout = window.setTimeout;
          window.setTimeout = (callback, delay, ...args) => {
            if (delay === 4800) {
              nativeTimeout(() => { throw new Error("Intentional fixture animation failure"); }, 50);
              return 0;
            }
            return nativeTimeout(callback, delay, ...args);
          };
        });
      }
      await tab.goto(address);
      await tab.getByRole("heading", { name: "Relay Next.js fixture" }).waitFor();
      if (scenario === "client-exception") {
        await tab.locator('[data-testid="intro"]').waitFor({ state: "visible", timeout: 5000 });
      }
      await tab.locator('[data-testid="intro"]').waitFor({ state: "hidden", timeout: 6500 });
      await tab.getByRole("link", { name: "About" }).click();
      await tab.getByRole("heading", { name: "About the Relay fixture" }).waitFor();
      await fallback.close();
    }
    console.log(JSON.stringify({ address, mode, browser: browser.version(), hydration: true, navigation: true, fallback: true }));
  }
} finally {
  await browser.close();
}
