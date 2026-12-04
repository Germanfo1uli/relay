import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const version = "2026.11.2";
// SHA-256 asset digests from the official GitHub release. The provider
// publishes separate checksums for packages and tarballs.
const targets = {
  arm64: ["arm64", "aarch64-apple-darwin", "f6d58eeec91ad1ec5fd1f7e4a587303772929b2625be5d24068033851c36ff55"],
  x64: ["amd64", "x86_64-apple-darwin", "6153d9ec629174882a3adbff2f7dc5a24b4f3bdd7ccc38eaa84fba26eb890311"],
};
const target = targets[process.arch];
if (process.platform !== "darwin" || !target) throw new Error("cloudflared bundling requires macOS");
const [arch, triple, digest] = target;
const upstream = "https://github.com/cloudflare/cloudflared";
const licenseUrl = `https://raw.githubusercontent.com/cloudflare/cloudflared/${version}/LICENSE`;
const licenseDigest = "58d1e17ffe5109a7ae296caafcadfdbe6a7d176f0bc4ab01e12a689b0499d8bd";
const stage = mkdtempSync(join(tmpdir(), "relay-cloudflared-build-"));
const binaries = fileURLToPath(new URL("../src-tauri/binaries/", import.meta.url));

function fetch(url, supplied, expected, name) {
  const local = join(stage, name);
  if (!supplied) {
    execFileSync("/usr/bin/curl", [
      "--fail", "--silent", "--show-error", "--location", "--proto", "=https",
      "--proto-redir", "=https", "--max-time", "180", "--output", local, url,
    ], { stdio: "inherit" });
  }
  const input = readFileSync(supplied ?? local);
  if (createHash("sha256").update(input).digest("hex") !== expected) {
    throw new Error(`The pinned SHA-256 digest did not match ${name}`);
  }
  // Extract only from a private file containing the bytes that were verified.
  writeFileSync(local, input, { mode: 0o600 });
  return local;
}

try {
  const archive = fetch(`${upstream}/releases/download/${version}/cloudflared-darwin-${arch}.tgz`,
    process.env.RELAY_CLOUDFLARED_ARCHIVE, digest, "cloudflared.tgz");
  const license = fetch(licenseUrl, process.env.RELAY_CLOUDFLARED_LICENSE, licenseDigest, "Cloudflared-LICENSE.txt");
  const binary = join(stage, "cloudflared");
  writeFileSync(binary, execFileSync("/usr/bin/tar", ["-xOzf", archive, "cloudflared"], { maxBuffer: 128 << 20 }));
  chmodSync(binary, 0o755);
  const output = execFileSync(binary, ["--version"], { encoding: "utf8" });
  if (output.trim().split(/\s+/).slice(0, 3).join(" ") !== `cloudflared version ${version}`) {
    throw new Error("Unexpected cloudflared build");
  }
  mkdirSync(binaries, { recursive: true });
  for (const [source, name] of [[binary, `cloudflared-${triple}`], [license, "Cloudflared-LICENSE.txt"]]) {
    const temporary = join(binaries, `.${name}.${process.pid}`);
    writeFileSync(temporary, readFileSync(source), { mode: source === binary ? 0o755 : 0o644 });
    renameSync(temporary, join(binaries, name));
  }
  console.log(output.trim());
} finally {
  rmSync(stage, { recursive: true, force: true });
}
