import { execFileSync, spawn } from "node:child_process";
import { readFileSync, mkdirSync, writeFileSync } from "node:fs";
import { request } from "node:https";
import { createHash, X509Certificate } from "node:crypto";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { tmpdir } from "node:os";
import { mkdtempSync, rmSync } from "node:fs";
import { once } from "node:events";
import readline from "node:readline";

export async function pilot(port, html, assets) {
  const {
    RELAY_LAB_CA: caFile, RELAY_LAB_ENV: env, RELAY_TUNNEL_BINARY: binary,
    RELAY_LAB_ORIGIN: labOrigin, RELAY_BENCHMARK_ORIGIN: publicOrigin, RELAY_BENCHMARK_INVITATION_FD: invitationFD,
  } = process.env;
  const loopback = !publicOrigin;
  if (!binary || (loopback && (!caFile || (!env && !labOrigin)))) {
    throw new Error("Set RELAY_TUNNEL_BINARY and, for the local Compose lab, RELAY_LAB_CA and RELAY_LAB_ENV");
  }
  if ((!loopback || labOrigin) && !/^(?:[3-9]|[1-9][0-9])$/.test(invitationFD ?? "")) {
    throw new Error("Pass the one-time pilot invitation on RELAY_BENCHMARK_INVITATION_FD (3–9)");
  }
  const origin = new URL(publicOrigin || labOrigin || "https://control.relay-control.test:18443");
  if (origin.protocol !== "https:" || origin.username || origin.password || origin.href !== origin.origin + "/") {
    throw new Error("Set RELAY_BENCHMARK_ORIGIN to an HTTPS origin");
  }
  const server = origin.origin;
  const connection = loopback ? {
    ca: readFileSync(caFile),
    lookup: (_host, options, done) => options.all ? done(null, [{ address: "127.0.0.1", family: 4 }]) : done(null, "127.0.0.1", 4),
  } : {};
  const compose = ["compose", "-p", "relay-cloud-local", "--env-file", env, "-f", "infra/cloud/compose.yaml", "-f", "infra/cloud/compose.local.yaml"];
  const cwd = fileURLToPath(new URL("../../", import.meta.url));

  function controlRequest(url, method, json, session) {
    return new Promise((resolve, reject) => {
      const destination = new URL(url);
      if (destination.origin !== server && (!loopback || !destination.hostname.endsWith(".test"))) {
        throw new Error("Unexpected pilot request origin");
      }
      const data = json === undefined ? undefined : JSON.stringify(json);
      const req = request(url, {
        method, ...connection, timeout: 10000,
        headers: { ...(data ? { "content-type": "application/json", "content-length": Buffer.byteLength(data) } : {}),
          ...(session ? { authorization: `Bearer ${session}` } : {}) },
      }, res => {
        const peer = res.socket.getPeerCertificate().raw;
        const fingerprint = peer ? createHash("sha256").update(new X509Certificate(peer).publicKey.export({ type: "spki", format: "der" })).digest("base64") : "";
        const chunks = [];
        res.on("data", chunk => chunks.push(chunk));
        res.on("end", () => resolve({ status: res.statusCode, content: Buffer.concat(chunks).toString(), fingerprint }));
      });
      req.on("timeout", () => req.destroy(new Error("pilot request timed out")));
      req.on("error", reject);
      req.end(data);
    });
  }

  function run(action, inputs) {
    const child = spawn(binary, ["__desktop"], { stdio: ["pipe", "pipe", "pipe"] });
    const data = { version: 1, action, server, caFile: loopback ? caFile : undefined, resolveLoopback: loopback, ...inputs };
    const begun = performance.now();
    const ready = new Promise((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error(`${action} timed out`)), 70_000);
      const stop = () => clearTimeout(timer);
      readline.createInterface({ input: child.stdout }).on("line", line => {
        let event;
        try { event = JSON.parse(line); } catch { stop(); reject(new Error("invalid sidecar event")); return; }
        if (event.status === "error") { stop(); reject(new Error(event.code)); }
        if (event.status === "connected" && event.publicUrl) {
          stop(); resolve({ url: event.publicUrl, connectMs: Math.round(performance.now()-begun) });
        } else if (action !== "share" && ("result" in event)) {
          stop(); resolve(event.result);
        }
      });
      child.once("error", err => { stop(); reject(err); });
      child.once("exit", () => { stop(); reject(new Error(`${action} exited`)); });
    });
    child.stdin.write(JSON.stringify(data) + "\n");
    if (action !== "share") child.stdin.end();
    return { child, ready };
  }

  const command = [...compose, "exec", "-T", "gateway", "/relay-gateway", "admin", "issue-invite", "local-pilot"];
  const invitation = loopback && !labOrigin
    ? execFileSync("docker", command, { cwd, encoding: "utf8" }).trim()
    : readFileSync(Number(invitationFD), "utf8").trim();
  if (!invitation || invitation.length > 200) throw new Error("Invalid pilot invitation");
  const api = server + "/_relay/v1/cloud/";
  const enrolled = await controlRequest(api + "enroll", "POST", { invitation });
  if (enrolled.status !== 201) throw new Error("pilot enrollment failed");
  const { session } = JSON.parse(enrolled.content);
  const dir = mkdtempSync(join(tmpdir(), "relay-fixture-"));
  let live;
  let site;
  let tunnel;
  const fingerprints = [];
  if (loopback) {
    const control = await controlRequest(server + "/_relay/v1/healthz", "GET");
    const wildcard = await controlRequest(labOrigin
      ? `https://certificate-probe.relay-tunnels.test:${origin.port}/`
      : "https://certificate-probe.relay-sites.test:18443/", "GET");
    fingerprints.push(...[control.fingerprint, wildcard.fingerprint].filter(Boolean));
  }

  return {
    fingerprints,
    async start(mode) {
      if (mode === "gateway") {
        const allocation = await controlRequest(api + "tunnels", "POST", { prefix: "bench", mode: "public" }, session);
        if (allocation.status !== 201) throw new Error("live allocation failed");
        tunnel = JSON.parse(allocation.content);
        const proc = run("share", { name: tunnel.name, token: tunnel.token, port });
        live = proc.child;
        return await proc.ready;
      }
      writeFileSync(join(dir, "index.html"), html);
      for (const [pathname, [, data]] of assets) {
        const localPath = join(dir, pathname.slice(1));
        mkdirSync(dirname(localPath), { recursive: true });
        writeFileSync(localPath, data);
      }
      const started = performance.now();
      site = await run("static-create", { token: session, label: "benchmark", folder: dir }).ready;
      return { url: site.url, connectMs: Math.round(performance.now() - started) };
    },
    async stop() {
      if (live && live.exitCode === null) {
        const exited = once(live, "exit");
        live.stdin.end();
        const timer = setTimeout(() => live.kill("SIGKILL"), 3500);
        try { await exited; } finally { clearTimeout(timer); }
      }
      if (tunnel) await controlRequest(api + "tunnels/" + tunnel.name, "DELETE", undefined, session);
      if (site) await controlRequest(api + "sites/" + site.name, "DELETE", undefined, session);
      await controlRequest(api + "session", "DELETE", undefined, session);
      rmSync(dir, { recursive: true, force: true });
    },
  };
}
