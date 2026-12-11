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
  "win32-x64": ["windows-amd64.exe", "x86_64-pc-windows-msvc", "555b46c85582461d189cac30d14ad05480d612613801be9f110b8ce08c5b2113"],
  "darwin-arm64": ["darwin-arm64.tgz", "aarch64-apple-darwin", "f6d58eeec91ad1ec5fd1f7e4a587303772929b2625be5d24068033851c36ff55"],
  "darwin-x64": ["darwin-amd64.tgz", "x86_64-apple-darwin", "6153d9ec629174882a3adbff2f7dc5a24b4f3bdd7ccc38eaa84fba26eb890311"],
  "linux-x64": ["linux-amd64", "x86_64-unknown-linux-gnu", "56f13335143ec0e22772963290683a84a04114a35ec64cbc794a4d39ff9bb8cf"],
  "linux-arm64": ["linux-arm64", "aarch64-unknown-linux-gnu", "04a7b7f08bce85d56b26ffe1fdbfbb21a074495a363d16f0783c40e25b5c5281"],
};
const target = targets[`${process.platform}-${process.arch}`];
if (!target) throw new Error("cloudflared bundling requires macOS, Windows x64 or Linux x64/arm64");
const [asset, triple, digest] = target;
const windows = process.platform === "win32";
const linux = process.platform === "linux";
const suffix = windows ? ".exe" : "";
const outputName = linux ? `relay-cloudflared-${triple}` : `cloudflared-${triple}${suffix}`;
const downloader = windows ? join(process.env.SystemRoot, "System32", "curl.exe") : "/usr/bin/curl";
const upstream = "https://github.com/cloudflare/cloudflared";
const licenseUrl = `https://raw.githubusercontent.com/cloudflare/cloudflared/${version}/LICENSE`;
const licenseDigest = "58d1e17ffe5109a7ae296caafcadfdbe6a7d176f0bc4ab01e12a689b0499d8bd";
const stage = mkdtempSync(join(tmpdir(), "relay-cloudflared-build-"));
const binaries = fileURLToPath(new URL("../src-tauri/binaries/", import.meta.url));

function fetch(url, supplied, expected, name) {
  const local = join(stage, name);
  if (!supplied) {
    execFileSync(downloader, [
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
  const archive = fetch(`${upstream}/releases/download/${version}/cloudflared-${asset}`,
    process.env.RELAY_CLOUDFLARED_ARCHIVE, digest, `cloudflared-${asset}`);
  const license = fetch(licenseUrl, process.env.RELAY_CLOUDFLARED_LICENSE, licenseDigest, "Cloudflared-LICENSE.txt");
  const binary = join(stage, `cloudflared${suffix}`);
  const program = asset.endsWith(".tgz")
    ? execFileSync("/usr/bin/tar", ["-xOzf", archive, "cloudflared"], { maxBuffer: 128 << 20 })
    : readFileSync(archive);
  writeFileSync(binary, program);
  chmodSync(binary, 0o755);
  const output = execFileSync(binary, ["--version"], { encoding: "utf8" });
  if (output.trim().split(/\s+/).slice(0, 3).join(" ") !== `cloudflared version ${version}`) {
    throw new Error("Unexpected cloudflared build");
  }
  mkdirSync(binaries, { recursive: true });
  for (const [source, name] of [[binary, outputName], [license, "Cloudflared-LICENSE.txt"]]) {
    const temporary = join(binaries, `.${name}.${process.pid}`);
    writeFileSync(temporary, readFileSync(source), { mode: source === binary ? 0o755 : 0o644 });
    renameSync(temporary, join(binaries, name));
  }
  console.log(output.trim());
} finally {
  rmSync(stage, { recursive: true, force: true });
}
