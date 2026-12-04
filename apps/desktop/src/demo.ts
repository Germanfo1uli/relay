import { initialSnapshot } from "./api";
import type { Service, Snapshot, Status } from "./api";

const demoNow = Date.now();
const host = "https://control.relay.example";
const stopped: Status = { phase: "stopped", publicUrl: null, code: null, connectedAt: null };

export const demoServices: Service[] = [
  { port: 3000, process: "node", pid: 7214, framework: "Next.js", hint: "header" },
  { port: 5173, process: "node", pid: 7239, framework: "Vite", hint: "heuristic" },
  { port: 8000, process: "Python", pid: 7341, framework: "Uvicorn", hint: "header" },
  { port: 4321, process: "node", pid: 7362, framework: "Astro", hint: "heuristic" },
];
export const demoSnapshot: Snapshot = {
  ...initialSnapshot,
  startedAt: demoNow - 67 * 60 * 1000,
  settings: { ...initialSnapshot.settings, gateway: { server: host, caFile: "", resolveLoopback: false } },
  health: { state: "online", code: null, checkedAt: demoNow },
  projects: [
    { id: 1, name: "Studio website", ports: [3000, 8000] },
    { id: 2, name: "Documentation", ports: [4321, 5173] },
  ],
  tunnels: [
    { id: 1, server: host, name: "studio-preview", label: "Studio preview", port: 3000, projectId: 1, hasToken: true,
      status: { ...stopped, phase: "connected", publicUrl: "https://studio-preview.tunnels.relay.example", connectedAt: demoNow - 14 * 60 * 1000 } },
    { id: 2, server: host, name: "api-sandbox", label: "API sandbox", port: 8000, projectId: 1, hasToken: true,
      status: { ...stopped, phase: "connected", publicUrl: "https://api-sandbox.tunnels.relay.example", connectedAt: demoNow - 9 * 60 * 1000 } },
    { id: 3, server: host, name: "docs-site", label: "Docs site", port: 4321, projectId: 2, hasToken: true, status: stopped },
  ],
  activity: [
    { tunnel: "api-sandbox", phase: "connected", at: demoNow - 9 * 60 * 1000, code: null },
    { tunnel: "studio-preview", phase: "connected", at: demoNow - 14 * 60 * 1000, code: null },
    { tunnel: "docs-site", phase: "stopped", at: demoNow - 29 * 60 * 1000, code: null },
  ],
};
