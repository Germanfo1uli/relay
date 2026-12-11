import { mkdirSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const matrix = {
  "win32-x64": ["windows", "amd64", "x86_64-pc-windows-msvc"],
  "darwin-arm64": ["darwin", "arm64", "aarch64-apple-darwin"],
  "darwin-x64": ["darwin", "amd64", "x86_64-apple-darwin"],
  "linux-x64": ["linux", "amd64", "x86_64-unknown-linux-gnu"],
  "linux-arm64": ["linux", "arm64", "aarch64-unknown-linux-gnu"],
};
const target = matrix[`${process.platform}-${process.arch}`];
if (!target) throw new Error("Relay Desktop requires macOS, Windows x64 or Linux x64/arm64");
const [os, arch, triple] = target;
const suffix = os === "windows" ? ".exe" : "";
const root = new URL("../../../", import.meta.url);
const output = new URL("../src-tauri/binaries/", import.meta.url);
mkdirSync(output, { recursive: true });
execFileSync("go", ["build", "-trimpath", "-ldflags=-s -w", "-o",
  fileURLToPath(new URL(`relay-agent-${triple}${suffix}`, output)), "./cmd/relay"], {
  cwd: root,
  env: { ...process.env, GOOS: os, GOARCH: arch, CGO_ENABLED: "0" },
  stdio: "inherit",
});
