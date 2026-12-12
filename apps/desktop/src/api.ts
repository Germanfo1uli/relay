import { invoke, isTauri } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";

export type Phase = "stopped" | "connecting" | "connected" | "reconnecting" | "stopping" | "error";
export type Page = "home" | "overview" | "tunnels" | "services" | "projects" | "domains" | "profile" | "settings";
export type Language = "en" | "ru";
export type Theme = "dark" | "light" | "system";
export type Gateway = { server: string; caFile: string; resolveLoopback: boolean };
export type Account = { username: string; email: string; role: "admin" | "user"; maxLive: number | null; login?: string };
export type AccountTunnel = { name: string; url: string; active: boolean; published: boolean; disabled?: boolean };
export type AdminDomain = {
  name: string; label: string; kind: "live" | "static"; owner: string; url: string;
  own: boolean; active: boolean; disabled: boolean;
};
export type Settings = {
  gateway: Gateway; theme: Theme; language: Language; paletteKey: "k" | "p";
  managedGateway: boolean; account?: Account | null; accountGateway?: boolean;
  keepRunning: boolean; notifications: boolean; discoverOnOpen: boolean;
};
export type Status = { phase: Phase; publicUrl: string | null; code: string | null; connectedAt: number | null };
export type Tunnel = {
  id: number; server: string; name: string; label: string; port: number;
  projectId: number | null; hasToken: boolean; published?: boolean; status: Status;
};
export type TunnelInput = { id: number | null; name: string; label: string; port: number; projectId: number | null };
export type Project = { id: number; name: string; ports: number[] };
export type Service = { port: number; process: string; pid: number; framework: string | null; hint: "header" | "heuristic" | null };
export type Health = { state: "unchecked" | "online" | "offline"; code: string | null; checkedAt: number | null };
export type OriginHealth = { port: number; status: number | null; responseMs: number | null; checkedAt: number };
export type Activity = { tunnel: string; phase: Phase; at: number; code: string | null };
export type Provider = "cloudflare" | "pinggy" | "localhost-run";
export type ProviderAvailability = { id: Provider; code?: string };
export type QuickStatus = "connecting" | "checking" | "published" | "warning" | "reconnecting" | "offline" | "error" | "stopping" | "stopped";
export type QuickTraffic = { method: string; path: string; status: number; elapsedMs: number; atMs: number; bytes: number; diagnostic: boolean ; requestHeaders?: Record<string, string>; responseHeaders?: Record<string, string> };
export type QuickTunnel = {
  port: number; status: QuickStatus; publicUrl: string | null; code: string | null;
  httpStatus: number | null; traffic: QuickTraffic[]; paused: boolean; active: boolean; published: boolean; checks: number; provider: Provider; expiresAt: number | null; startedAt: number; health: { checked: number; failed: number; limited: boolean } | null;
};
export type Snapshot = { accountRequired?: boolean; settings: Settings; tunnels: Tunnel[]; projects: Project[]; activity: Activity[]; health: Health; startedAt: number; quick: QuickTunnel[] };

export const desktop = isTauri();
export const emptyGateway: Gateway = { server: "", caFile: "", resolveLoopback: false };
export const defaultSettings: Settings = {
  gateway: emptyGateway, theme: "dark", language: "ru", paletteKey: "k",
  managedGateway: false,
  keepRunning: true, notifications: true, discoverOnOpen: true,
};
export const initialSnapshot: Snapshot = {
  settings: defaultSettings, tunnels: [], projects: [], activity: [],
  health: { state: "unchecked", code: null, checkedAt: null }, startedAt: Date.now(), quick: [],
};
export const activePhase = (phase: Phase) => phase === "connecting" || phase === "connected" || phase === "reconnecting" || phase === "stopping";

export const api = {
  snapshot: () => desktop ? invoke<Snapshot>("snapshot") : Promise.resolve(initialSnapshot),
  saveSettings: (settings: Settings) => invoke<void>("save_settings", { settings }),
  check: (gateway: Gateway) => invoke<Health>("check_gateway", { gateway }),
  saveTunnel: (input: TunnelInput) => invoke<number>("save_tunnel", { input }),
  promptToken: (id: number) => invoke<boolean>("prompt_token", { id }),
  start: (id: number) => invoke<void>("start_tunnel", { id, consent: true }),
  stop: (id: number) => invoke<void>("stop_tunnel", { id }),
  removeTunnel: (id: number) => invoke<void>("delete_tunnel", { id }),
  link: (id: number, action: "copy" | "open") => invoke<void>("link_action", { id, action }),
  discover: () => desktop ? invoke<Service[]>("local_services") : Promise.resolve([]),
  originHealth: () => invoke<OriginHealth[]>("local_origin_health"),
  saveProject: (name: string, id: number | null) => invoke<number>("save_project", { id, name }),
  removeProject: (id: number) => invoke<void>("delete_project", { id }),
  membership: (id: number, port: number, add: boolean) => invoke<void>("set_membership", { id, port, add }),
  clear: () => invoke<void>("clear_local_data", { consent: true }),
  quickPreflight: () => invoke<ProviderAvailability[]>("quick_preflight"),
  quickStart: (port: number, provider: Provider) => invoke<void>("quick_start", { port, provider, consent: true }),
  quickStop: (port: number) => invoke<void>("quick_stop", { port }),
  quickCheck: (port: number) => invoke<void>("quick_check", { port }),
  quickLink: (port: number, action: "copy" | "open") => invoke<void>("quick_link", { port, action }),
  quickRecording: (port: number, action: "clear" | "pause" | "resume") => invoke<void>("quick_recording", { port, action }),
  accountRegister: (email: string, username: string, password: string) =>
    invoke<{ cooldownSeconds: number }>("account_register", { email, username, password }),
  accountRegisterVerify: (email: string, code: string) =>
    invoke<void>("account_register_verify", { email, code }),
  accountRegisterResend: (email: string) =>
    invoke<{ cooldownSeconds: number }>("account_register_resend", { email }),
  accountLogin: (email: string, password: string) =>
    invoke<{ challengeToken: string; cooldownSeconds: number }>("account_login", { email, password }),
  accountLoginVerify: (challengeToken: string, code: string) =>
    invoke<void>("account_login_verify", { challengeToken, code }),
  accountPasswordResetRequest: (email: string) =>
    invoke<{ cooldownSeconds: number }>("account_password_reset_request", { email }),
  accountPasswordResetConfirm: (email: string, code: string, newPassword: string) =>
    invoke<void>("account_password_reset_confirm", { email, code, newPassword }),
  accountSignOut: () => invoke<void>("account_sign_out"),
  adminDomains: () => invoke<AdminDomain[]>("admin_domains", { action: "list" }),
  changeDomain: (action: "disable" | "enable" | "delete", domain: AdminDomain) =>
    invoke<AdminDomain[]>("admin_domains", { action, kind: domain.kind, name: domain.name }),
  accountLink: (name: string, action: "copy" | "open") => invoke<void>("account_link", { name, action }),
  accountTunnels: () => invoke<AccountTunnel[]>("account_tunnels"),
  managedSignIn: (defaultCloud = false) => invoke<boolean>("managed_sign_in", { defaultCloud }),
  managedPublish: (port: number, address?: string) => invoke<number>("managed_publish", { port, address, consent: true }),
  subscribe: (onChange: () => void) => listen("relay-changed", onChange),
};

export const openLocal = (port: number) => invoke<void>("open_local", { port });
export const registerDevice = (name: string) => invoke<boolean>("register_device", { name });
export const setCompactWindow = (compact: boolean) => invoke<void>("set_layout", { compact });
