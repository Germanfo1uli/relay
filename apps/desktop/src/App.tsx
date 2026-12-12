import { AdminDomains } from "./admin-domains";
import { AccountForm, AccountScreen, Profile } from "./account";
import { DiagnosticsPage } from "./diagnostics";
import { Handbook } from "./handbook";
import { NavigationRail, sectionName } from "./desktop-shell";
import { liveWebsite, Overview, PublicationSteps, PublicationWizard, PublishedCollection, useHostedSites, usePreviewStatus, WebsiteThumbnail } from "./hosting-dashboard";
import type { HostedSite, HostingMode, StaticIntent, Website } from "./hosting-dashboard";
import { activeGuide, firstTour, HostingCoach, loadHostingTour, recordAccountVisit, storeHostingTour, Welcome } from "./onboarding";
import type { HostingTour } from "./onboarding";
import { HostingDialog, hostingText } from "./hosting-ui";
import { SiteAddress, suggestAddress, useAddressCheck } from "./site-address";
import { invoke } from "@tauri-apps/api/core";
import { shortcutModifier } from "./platform";
import { useEffect, useRef, useState } from "react";
import type { FormEvent, MouseEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { create } from "zustand";
import {
  ArrowUpRight, Bell, CircleHelp, Copy, FlaskConical, Globe2, KeyRound,
  PencilLine, Play, QrCode, Search, Square, Terminal, Trash2,
} from "lucide-react";
import { activePhase, api, desktop, initialSnapshot, openLocal, setCompactWindow } from "./api";
import type { AdminDomain, Gateway, Health, Language, Page, Provider, Project, Settings, Theme, Tunnel, TunnelInput } from "./api";
import { demoServices, demoSnapshot } from "./demo";
import { describe, translate } from "./i18n";
import type { T } from "./i18n";
import { Banner, Brand, Button, Dialog, Field, IconButton, QRCode } from "./ui";
import { getHost, SettingsPage, TunnelForm } from "./views";
import { Inspector, ProjectsPage, ResizeHandle, ServicesPage, TunnelsPage } from "./workspace";
import type { TunnelActions } from "./workspace";
import { Wizard } from "./wizard";
import { Palette } from "./palette";
import { design } from "./design";
import { newTour, QuickCoach, QuickProviderInfo, QuickPublications, providerLabel, providerTerms, quickMessage, quickText, readTour, saveTour } from "./quick-ui";
import type { QuickActions, Tour } from "./quick-ui";

type Modal =
  | { kind: "tunnel"; input: TunnelInput }
  | { kind: "token"; id: number }
  | { kind: "domains"; tunnel: Tunnel }
  | { kind: "site-menu"; site: HostedSite }
  | { kind: "publish" | "deleteTunnel" | "qr"; tunnel: Tunnel }
  | { kind: "project"; project?: Project }
  | { kind: "member" | "deleteProject"; project: Project }
  | { kind: "quick-publish"; port: number; managed?: boolean }
  | { kind: "account"; port?: number }
  | { kind: "upgrade"; feature: "permanent" | "liveLimit" }
  | { kind: "adminDelete"; domain: AdminDomain }
  | { kind: "quick-qr"; url: string }
  | { kind: "guide" | "erase" | "palette" };
type Menu = { tunnel: Tunnel; x: number; y: number };

const useWorkspace = create<{
  page: Page; demo: boolean; inspector: number; demoTheme: Theme | null; demoLanguage: Language | null;
  resizeInspector: (inspector: number) => void;
  go: (page: Page) => void; setDemo: (demo: boolean) => void; demoPrefs: (theme: Theme, language: Language) => void;
}>((set) => ({
  page: "home", demo: false, inspector: 304, demoTheme: null, demoLanguage: null,
  resizeInspector: (inspector) => set({ inspector }),
  go: (page) => set({ page }), setDemo: (demo) => set({ demo, page: "tunnels" }),
  demoPrefs: (demoTheme, demoLanguage) => set({ demoTheme, demoLanguage }),
}));

export function App() {
  const queryClient = useQueryClient();
  const page = useWorkspace((workspace) => workspace.page);
  const go = useWorkspace((workspace) => workspace.go);
  const demo = useWorkspace((workspace) => workspace.demo);
  const setDemo = useWorkspace((workspace) => workspace.setDemo);
  const demoTheme = useWorkspace((workspace) => workspace.demoTheme);
  const demoLanguage = useWorkspace((workspace) => workspace.demoLanguage);
  const demoPrefs = useWorkspace((workspace) => workspace.demoPrefs);
  const [dialog, setDialog] = useState<Modal | null>(null);
  const [siteAddress, setSiteAddress] = useState("");
  const [publishPort, setPublishPort] = useState(0);
  const [chooseNewAddress, setChooseNewAddress] = useState(false);
  const [automaticAddress, setAutomaticAddress] = useState(false);
  const [localTour, setLocalTour] = useState(loadHostingTour);
  const [accountTour, setAccountTour] = useState<{ owner: string; tour: HostingTour }>();
  const [welcomeOwner, setWelcomeOwner] = useState("");
  const [providerChoice, setProviderChoice] = useState<Provider | null>(null);
  const providerCheck = useQuery({ queryKey: ["quick-preflight"], queryFn: api.quickPreflight,
    enabled: dialog?.kind === "quick-publish" && !dialog.managed, staleTime: 30_000, retry: false });
  const [menu, setMenu] = useState<Menu | null>(null);
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState("");
  const [toast, setToast] = useState("");
  const [manualScan, setManualScan] = useState(false);
  const [tested, setTested] = useState<Health | null>(null);
  const pane = useRef<HTMLElement>(null);
  const [setupSession, setSetupSession] = useState(false);
  const [continueWithInvitation, setContinueWithInvitation] = useState(false);
  const [serviceProvider, setServiceProvider] = useState<"default" | "quick" | "gateway">("default");
  const [hosting, setHosting] = useState<"preview" | "permanent" | null>(null);
  const [hostingGuide, setHostingGuide] = useState(false);
  const [staticSelection, setStaticSelection] = useState<{ site: HostedSite; intent: StaticIntent }>();
  const [recentPublication, setRecentPublication] = useState<number>();
  const [tour, setTour] = useState(readTour);
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [projectId, setProjectId] = useState<number | null>(null);
  const inspector = useWorkspace((workspace) => workspace.inspector);
  const resizeInspector = useWorkspace((workspace) => workspace.resizeInspector);
  const lastLayout = useRef<boolean | undefined>(undefined);

  const snapshot = useQuery({ queryKey: ["snapshot"], queryFn: api.snapshot, staleTime: Infinity, retry: 1 });
  const real = snapshot.data ?? initialSnapshot;
  const data = demo ? { ...demoSnapshot, settings: {
    ...demoSnapshot.settings, theme: demoTheme ?? real.settings.theme, language: demoLanguage ?? real.settings.language,
  }} : real;
  const lang = data.settings.language;
  const t = translate(lang);
  const d = design(lang);
  const q = quickText(lang);
  const hostingCopy = hostingText(lang);
  const configured = Boolean(data.settings.gateway.server);
  const account = demo ? null : real.settings.account ?? null;
  const savedInvitation = Boolean(real.accountRequired) && real.settings.managedGateway && !account;
  const needsAccount = desktop && !demo && Boolean(real.accountRequired) && !account
    && !(savedInvitation && continueWithInvitation);
  const canPublish = desktop && !demo && snapshot.isSuccess && !needsAccount;
  const allowPermanent = account?.role !== "user";
  const owner = account ? `${real.settings.gateway.server}|${account.login}` : "";
  const hostingTour = owner ? (accountTour?.owner === owner ? accountTour.tour : { ...loadHostingTour(owner), paused: true }) : localTour;
  const showAccountSites = ["home", "tunnels", "overview", "profile"].includes(page);
  const hosted = useHostedSites(canPublish && allowPermanent && real.settings.managedGateway && showAccountSites, owner);
  const remote = useQuery({
    queryKey: ["account-tunnels", owner], queryFn: api.accountTunnels,
    enabled: canPublish && Boolean(account) && showAccountSites,
    staleTime: 5000, refetchInterval: 10000, retry: false,
  });
  const domains = useQuery({
    queryKey: ["admin-domains", owner], queryFn: api.adminDomains,
    enabled: canPublish && account?.role === "admin" && page === "domains", retry: false,
  });
  const localTunnels = new Map(data.tunnels.map(tunnel => [tunnel.name, tunnel]));
  const remoteTunnels = (remote.data ?? []).filter(tunnel => {
    const local = localTunnels.get(tunnel.name);
    return tunnel.disabled || (local ? tunnel.active && local.status.phase !== "connected" : tunnel.published || tunnel.active);
  });
  const previewMetric = usePreviewStatus(canPublish && page === "home");
  const directSites = allowPermanent && real.settings.managedGateway ? hosted.data ?? [] : [];
  const displayed = demo || (snapshot.isSuccess && !needsAccount && !setupSession);
  const quickMode = desktop && !demo && !account && serviceProvider === "quick";
  const managedPublish = dialog?.kind === "quick-publish" && dialog.managed;
  const savedPublication = managedPublish ? real.tunnels.find(item =>
    item.port === publishPort && item.hasToken && item.name.startsWith(`site-${publishPort}-`)) : undefined;
  const keepAddress = Boolean(savedPublication && !chooseNewAddress);
  const addressCheck = useAddressCheck(dialog?.kind === "domains" || (managedPublish && !keepAddress && !automaticAddress) ? siteAddress : "", real.settings.gateway.server);
  const canPublishAddress = keepAddress || automaticAddress || Boolean(addressCheck.data?.available);
  const tourTunnel = real.tunnels.find(tunnel => tunnel.id === hostingTour.tunnelId && tunnel.status.phase === "connected");
  const tourURL = tourTunnel?.status.publicUrl ?? hostingTour.publication;
  const guideState = hostingTour.step === 3 && tourURL ? { ...hostingTour, step: 4 } : hostingTour;
  const welcome = canPublish && (owner ? welcomeOwner === owner : readyToWelcome(snapshot.isSuccess, configured, hostingTour));
  const selected = page === "tunnels" ? data.tunnels.find((tunnel) => tunnel.id === selectedId) : undefined;
  const proven = new Set(real.quick.filter((run) => run.status === "published" &&
    run.health && run.health.checked > 0 && run.health.failed === 0).map((run) => run.provider));
  const unsuccessful = new Set(real.quick.filter((run) => run.status === "error" ||
    (run.health?.failed ?? 0) > 0).map((run) => run.provider));
  const reachable = providerCheck.data?.filter((item) => !item.code) ?? [];
  const recommended = reachable.find(({ id }) => proven.has(id))?.id ??
    reachable.find(({ id }) => !unsuccessful.has(id))?.id;
  const provider = providerChoice ?? recommended ?? "cloudflare";
  const scanEnabled = real.settings.discoverOnOpen || manualScan;
  const discovery = useQuery({
    queryKey: ["local-services"], queryFn: api.discover, enabled: canPublish && scanEnabled,
    staleTime: 45000, retry: 0,
  });
  const services = demo ? demoServices : discovery.data ?? [];
  const refreshSnapshot = snapshot.refetch;
  const refetchServices = discovery.refetch;

  useEffect(() => {
    if (!desktop) return;
    let canceled = false;
    let unlisten: (() => void) | undefined;
    void api.subscribe(() => { if (!canceled) void refreshSnapshot(); }).then((stop) => {
      if (canceled) stop();
      else unlisten = stop;
    }).catch(() => undefined);
    return () => { canceled = true; unlisten?.(); };
  }, [refreshSnapshot]);

  useEffect(() => { if (pane.current) pane.current.scrollTop = 0; }, [page]);
  const ready = Boolean(snapshot.data);
  useEffect(() => {
    if (!desktop || !ready) return;
    if (lastLayout.current !== undefined && lastLayout.current !== displayed) {
      void setCompactWindow(!displayed).catch(() => undefined);
    }
    lastLayout.current = displayed;
  }, [displayed, ready]);
  const { server, caFile, resolveLoopback } = real.settings.gateway;
  useEffect(() => {
    if (!desktop || demo || !server) return;
    const verify = () => { void api.check({ server, caFile, resolveLoopback }).catch(() => undefined); };
    verify();
    window.addEventListener("focus", verify);
    return () => window.removeEventListener("focus", verify);
  }, [demo, server, caFile, resolveLoopback]);
  useEffect(() => {
    const preference = window.matchMedia("(prefers-color-scheme: dark)");
    const updateSystemTheme = () => { document.documentElement.dataset.systemDark = String(preference.matches); };
    document.documentElement.lang = lang;
    updateSystemTheme();
    document.documentElement.dataset.theme = data.settings.theme;
    preference.addEventListener("change", updateSystemTheme);
    return () => preference.removeEventListener("change", updateSystemTheme);
  }, [lang, data.settings.theme]);
  useEffect(() => {
    if (!toast) return;
    const timeout = window.setTimeout(() => setToast(""), 3800);
    return () => window.clearTimeout(timeout);
  }, [toast]);

  const open = (next: Modal) => {
    setProviderChoice(null); setMenu(null); setFailure("");
    if (next.kind === "quick-publish") setPublishPort(next.port);
    if (next.kind === "quick-publish" && next.managed) {
      setChooseNewAddress(false);
      setAutomaticAddress(false);
      const service = services.find(item => item.port === next.port);
      setSiteAddress(suggestAddress(service?.process ?? `site-${next.port || "preview"}`));
    } else if (next.kind === "domains") {
      setSiteAddress("");
    }
    setDialog(next);
  };
  const dismiss = () => { if (!pending) { setDialog(null); setFailure(""); } };

  function newTunnel(port = 0, project?: number) {
    if (demo || !desktop) return;
    if (quickMode) { route("services"); publishQuick(port); return; }
    if (!configured) return;
    if (account) { open({ kind: "quick-publish", port, managed: true }); return; }
    open({ kind: "tunnel", input: { id: null, name: "", label: "", port, projectId: project ?? null } });
  }

  function refreshServices() {
    if (demo) return;
    setManualScan(true);
    if (scanEnabled) void refetchServices();
  }

  useEffect(() => {
    if (!displayed) return;
    function shortcuts(event: KeyboardEvent) {
      if (event.key === "Escape" && menu) setMenu(null);
      if ((!event.metaKey && !event.ctrlKey) || event.altKey || event.shiftKey) return;
      const key = event.key.toLowerCase();
      if (key === data.settings.paletteKey && !dialog) {
        event.preventDefault();
        setFailure("");
        setMenu(null);
        setDialog({ kind: "palette" });
      } else if (key === "n" && !dialog && desktop && !demo) {
        event.preventDefault();
        setFailure("");
        if (quickMode) {
          go("services");
          setProviderChoice(null);
          setPublishPort(0);
          setDialog({ kind: "quick-publish", port: 0 });
        } else {
          setHostingGuide(true);
        }
      } else if (key === "r" && (configured || quickMode) && !demo) {
        event.preventDefault();
        setManualScan(true);
        if (scanEnabled) void refetchServices();
      }
    }
    window.addEventListener("keydown", shortcuts);
    return () => window.removeEventListener("keydown", shortcuts);
  }, [displayed, configured, data.settings.paletteKey, demo, dialog, go, quickMode, refetchServices, menu, scanEnabled]);

  async function refreshDomains() {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ["admin-domains", owner] }),
      queryClient.invalidateQueries({ queryKey: ["account-tunnels", owner] }),
      queryClient.invalidateQueries({ queryKey: ["hosted-sites", owner] }),
      refreshSnapshot(),
    ]);
  }

  async function perform(task: () => Promise<void>, success?: string) {
    setPending(true);
    setFailure("");
    try {
      await task();
      if (success) setToast(success);
    } catch (error) {
      setFailure(quickMessage(String(error), 0, lang) || describe(error, lang));
    } finally {
      setPending(false);
    }
  }

  function route(next: Page) {
    setFailure("");
    setMenu(null);
    setTested(null);
    go(next);
  }
  function toggleDemo() {
    setFailure(""); setTested(null); setDialog(null); setMenu(null); setProjectId(null); setSelectedId(null); setDemo(!demo);
  }
  function updateTour(next: Tour) {
    setTour(next);
    saveTour(next);
  }
  function chooseGateway() {
    if (configured) setServiceProvider("gateway");
    else setSetupSession(true);
  }
  function connectInvitation(port?: number) {
    void perform(async () => {
      if (!await api.managedSignIn(!configured)) return;
      setContinueWithInvitation(true);
      setServiceProvider("gateway");
      await refreshSnapshot();
      if (port) open({ kind: "quick-publish", port, managed: true });
      else setDialog(null);
    });
  }

  function changeAccount(task: () => Promise<void>, port?: number) {
    void perform(async () => {
      await task();
      setContinueWithInvitation(false);
      queryClient.removeQueries({ queryKey: ["hosted-sites"] });
      queryClient.removeQueries({ queryKey: ["account-tunnels"] });
      queryClient.removeQueries({ queryKey: ["admin-domains"] });
      setSelectedId(null);
      setRecentPublication(undefined);
      setMenu(null);
      setProjectId(null);
      setStaticSelection(undefined);
      setHostingGuide(false);
      setSetupSession(false);
      setServiceProvider("gateway");
      const next = await refreshSnapshot();
      if (next.isError) throw next.error;
      const nextAccount = next.data?.settings.account;
      if (owner) recordAccountVisit(owner);
      if (nextAccount && next.data) {
        const nextOwner = `${next.data.settings.gateway.server}|${nextAccount.login}`;
        const firstVisit = recordAccountVisit(nextOwner);
        setAccountTour({ owner: nextOwner, tour: firstVisit ? firstTour : { ...loadHostingTour(nextOwner), paused: true } });
        setWelcomeOwner(firstVisit ? nextOwner : "");
      } else {
        setAccountTour(undefined);
        setWelcomeOwner("");
      }
      if (nextAccount?.role !== "admin") setHosting(null);
      if (needsAccount || !next.data?.settings.account) route("home");
      if (port) open({ kind: "quick-publish", port, managed: true });
      else setDialog(null);
    });
  }

  function recordHostingTour(next: HostingTour) {
    if (owner) {
      setWelcomeOwner("");
      setAccountTour({ owner, tour: next });
    } else {
      setLocalTour(next);
    }
    storeHostingTour(next, owner);
  }

  function enableHints(reset = false) {
    if (reset || hostingTour.step < 1 || hostingTour.step >= 7) {
      recordHostingTour({ step: 1 });
    } else {
      recordHostingTour({ ...hostingTour, paused: false });
    }
  }

  function publicationMode(mode: HostingMode) {
    if (mode === "permanent" && !allowPermanent) {
      setHostingGuide(false);
      open({ kind: "upgrade", feature: "permanent" });
      return;
    }
    setStaticSelection(undefined);
    setHostingGuide(false);
    if (hostingTour.step > 0 && hostingTour.step < 3) recordHostingTour({ ...hostingTour, step: mode === "live" ? 2 : 3 });
    if (mode === "live") route("services");
    else setHosting(mode);
  }

  function publishLocal(port: number, address?: string) {
    if (hostingTour.step > 0 && hostingTour.step < 3) recordHostingTour({ ...hostingTour, step: 3 });
    if (quickMode) publishQuick(port);
    else if (real.settings.managedGateway) {
      if (account?.maxLive === 1 && liveCount >= 1 && !real.tunnels.some(tunnel => tunnel.port === port && tunnel.status.phase === "connected")) {
        open({ kind: "upgrade", feature: "liveLimit" });
        return;
      }
      open({ kind: "quick-publish", port, managed: true });
      if (address) setSiteAddress(address);
    }
    else if (!configured || real.settings.accountGateway || serviceProvider === "gateway") open({ kind: "account", port });
    else newTunnel(port);
  }

  function manageSite(site: HostedSite, intent: StaticIntent) {
    setDialog(null);
    setStaticSelection({ site, intent });
    setHosting("permanent");
  }

  function staticLink(site: HostedSite, copy: boolean) {
    void perform(async () => {
      await invoke("hosting_link", { address: site.url, copy });
      if (copy && guideState.step === 4 && tourURL === site.url) recordHostingTour({ ...hostingTour, step: 5 });
    }, copy ? t("copied") : undefined);
  }

  function openTourSite() {
    void perform(async () => {
      if (tourTunnel && tourURL) await api.link(tourTunnel.id, "open");
      else if (tourURL) await invoke("hosting_link", { address: tourURL, copy: false });
      else return;
      recordHostingTour({ ...hostingTour, step: 5 });
      route("tunnels");
    });
  }

  function publishQuick(port: number) {
    if (!account) open({ kind: "quick-publish", port });
  }
  const quickActions: QuickActions = {
    onRetry: (port) => publishQuick(port),
    onLink: (port, action) => {
      void perform(async () => {
        await api.quickLink(port, action);
        if (tour.port === port && action === "copy") updateTour({ ...tour, copied: true });
      }, action === "copy" ? t("copied") : undefined);
    },
    onCheck: (port) => {
      void perform(async () => {
        const checks = data.quick.find((item) => item.port === port)?.checks ?? 0;
        await api.quickCheck(port);
        if (tour.port === port) updateTour({ ...tour, checkedFrom: checks });
      });
    },
    onStop: (port) => { void perform(() => api.quickStop(port)); },
    onQR: (url) => open({ kind: "quick-qr", url }),
    onRecord: (port, action) => { void perform(() => api.quickRecording(port, action)); },
  };
  function checkGateway(gateway: Gateway) {
    void perform(async () => {
      const result = await api.check(gateway);
      setTested(result);
      if (result.state !== "online") throw result.code;
      await refreshSnapshot();
    });
  }

  function start(tunnel: Tunnel) {
    if (account?.maxLive === 1 && liveCount >= 1 && tunnel.status.phase !== "connected") {
      open({ kind: "upgrade", feature: "liveLimit" });
      return;
    }
    open(tunnel.hasToken ? { kind: "publish", tunnel } : { kind: "token", id: tunnel.id });
  }
  function prompt(id: number, publishAfter: boolean) {
    return async () => {
      const stored = await api.promptToken(id);
      const refreshed = await refreshSnapshot();
      const tunnel = refreshed.data?.tunnels.find((candidate) => candidate.id === id);
      if (stored) {
        setToast(t("tokenSaved"));
        setDialog(publishAfter && tunnel ? { kind: "publish", tunnel } : null);
      }
    };
  }
  function link(tunnel: Tunnel, action: "copy" | "open") {
    if (demo) return;
    void perform(async () => {
      await api.link(tunnel.id, action);
      if (guideState.step === 4 && tourTunnel?.id === tunnel.id) recordHostingTour({ ...hostingTour, step: 5 });
    }, action === "copy" ? t("copied") : undefined);
  }
  const actions: TunnelActions = {
    onNew: newTunnel, onStart: start,
    onStop: (tunnel) => { void perform(async () => { await api.stop(tunnel.id); await refreshSnapshot(); }); },
    onCopy: (tunnel) => link(tunnel, "copy"), onOpen: (tunnel) => link(tunnel, "open"),
    onLocal: (port) => { if (!demo) void perform(async () => { await openLocal(port); }); },
    onMenu: (event: MouseEvent, tunnel) => {
      event.preventDefault(); event.stopPropagation();
      const box = event.currentTarget.getBoundingClientRect();
      setMenu({ tunnel, x: Math.max(12, Math.min(window.innerWidth - 222, event.clientX || box.left)),
        y: Math.max(12, Math.min(window.innerHeight - 278, event.clientY || box.bottom)) });
    },
  };

  function saveSettings(settings: Settings) {
    if (demo) { demoPrefs(settings.theme, settings.language); setToast(t("settingsSaved")); return; }
    void perform(async () => {
      await api.saveSettings(settings);
      await refreshSnapshot();
    }, t("settingsSaved"));
  }

  const permanentWebsites: Website[] = directSites.map(site => ({
    key: site.name, title: site.label, tone: "permanent", url: site.url,
    state: site.blocked ? "offline" : "online",
    label: site.blocked ? t("offline") : t("online"),
    updated: site.versionHistory?.find(version => version.version === site.version)?.publishedAt,
    open: site.blocked ? undefined : () => staticLink(site, false),
    copy: site.blocked ? undefined : () => staticLink(site, true),
    menu: () => open({ kind: "site-menu", site }),
  }));
  const connectedLive = data.tunnels.filter(tunnel => tunnel.status.phase === "connected");
  const connectedQuick = data.quick.filter(site => site.status === "published" || site.status === "warning");
  const liveCount = connectedLive.length + remoteTunnels.filter(tunnel => tunnel.active).length + connectedQuick.length;
  const permanentCount = allowPermanent && hosted.data ? directSites.filter(site => !site.blocked).length : undefined;
  const liveWebsites = connectedLive.map(tunnel => liveWebsite(tunnel, t, demo ? {} : {
    open: () => link(tunnel, "open"), copy: () => link(tunnel, "copy"),
    menu: event => actions.onMenu(event, tunnel),
  }));
  const quickWebsites: Website[] = connectedQuick.map(site => ({
    key: `quick-${site.port}`, title: `localhost:${site.port}`, url: site.publicUrl, tone: "live",
    state: site.status === "published" ? "online" : "unchecked", label: t("connected"),
    updated: site.startedAt ?? undefined,
    open: () => quickActions.onLink(site.port, "open"), copy: () => quickActions.onLink(site.port, "copy"),
    menu: () => route("tunnels"),
  }));
  const remoteWebsites: Website[] = remoteTunnels.map(site => ({
    key: site.name, title: getHost(site.url), url: site.url, tone: "live",
    state: site.active ? "online" : "offline", label: site.disabled ? lang === "ru" ? "Выключен" : "Disabled" : t(site.active ? "connected" : "stopped"),
    open: site.active ? () => { void perform(() => api.accountLink(site.name, "open")); } : undefined,
    copy: () => { void perform(() => api.accountLink(site.name, "copy"), t("copied")); },
  }));
  const listedWebsites = [...liveWebsites, ...remoteWebsites, ...permanentWebsites, ...quickWebsites];
  const recent = recentPublication === undefined ? undefined : connectedLive.find(tunnel => tunnel.id === recentPublication);
  const coach = canPublish && <HostingCoach tour={guideState} allowPermanent={allowPermanent}
    language={lang} offersSites={services.length > 0} publication={tourURL} controlsShown={page === "tunnels" && !!recent}
    onChange={recordHostingTour} onFind={() => route("services")} onChoose={() => setHostingGuide(true)}
    onOpen={openTourSite} onPermanent={() => publicationMode("permanent")}/>;
  const liveResult = recent && <section className="publication-result live"><div className="result-heading">
    <WebsiteThumbnail tone="live"/><div><h2>{lang === "ru" ? "Сайт опубликован" : "Website published"}</h2><span>{recent.status.publicUrl}</span>
      {recent.status.publicUrl?.startsWith("http://") && <small>{lang === "ru" ? "Тестовая ссылка открывается только на этом компьютере" : "Test link, available only on this computer"}</small>}</div>
  </div><div className="quick-actions">
    <Button onClick={() => link(recent, "open")}>{lang === "ru" ? "Открыть сайт" : "Open website"}</Button>
    <Button className={guideState.step === 4 ? "hosting-spotlight" : ""} onClick={() => link(recent, "copy")}>{t("copy")}</Button>
    <Button onClick={() => { setSelectedId(recent.id); setRecentPublication(undefined); }}>
      {lang === "ru" ? "Управление" : "Manage publication"}
    </Button>
  </div></section>;
  const modalTitle = dialog ? (() => {
    switch (dialog.kind) {
      case "upgrade": return lang === "ru" ? "Доступ на тарифе выше" : "Available on a higher plan";
      case "adminDelete": return t("confirmDelete");
      case "guide": return t("deployment");
      case "site-menu": return dialog.site.label;
      case "account": return lang === "ru" ? "Аккаунт Relay" : "Relay account";
      case "domains": return lang === "ru" ? "Домены" : "Domains";
      case "palette": return t("palette");
      case "tunnel": return t(dialog.input.id === null ? "newTunnel" : "editTunnel");
      case "token": return t("token");
      case "publish": return t("confirmPublish");
      case "deleteTunnel": return t("confirmDelete");
      case "deleteProject": return t("confirmProjectDelete");
      case "project": return t(dialog.project ? "editProject" : "newProject");
      case "member": return t("addService");
      case "erase": return t("eraseQuestion");
      case "qr": return t("qr");
      case "quick-publish": return dialog.managed ? q.managedTitle : q.title;
      case "quick-qr": return t("qr");
    }
  })() : "";
  return <div className={`shell ${displayed ? "workspace" : "setup-shell"}${needsAccount ? " account-shell" : ""} ${selected ? "has-inspector" : ""}`}
    style={{ "--inspect-size": `${inspector}px` } as React.CSSProperties}
    onClick={() => menu && setMenu(null)}>
    <div className="window-rail" data-tauri-drag-region>
      <div className="window-drag" data-tauri-drag-region>{displayed ? <><span>{t("workspace")}</span><b>/</b><strong>{sectionName(page, t, lang)}</strong></> : <strong>Relay</strong>}</div>
      <div className="title-actions">
        {demo && <div className="demo-pill"><FlaskConical size={13}/>{t("demo")}</div>}
        {displayed ? <>
          <button className="command-button" onClick={() => open({ kind: "palette" })}><Search size={16}/><span>{t("commands")}</span><kbd>{shortcutModifier} {data.settings.paletteKey.toUpperCase()}</kbd></button>
          {data.activity.length > 0 && <IconButton icon={Bell} label={lang === "ru" ? "Активность" : "Activity"} onClick={() => route("overview")}/>}

        </>
          : <>{snapshot.isSuccess && !needsAccount && <Button tone="ghost" onClick={() => { setSetupSession(false); setServiceProvider("quick"); route("services"); }}>{q.title}</Button>}
            <Button tone="ghost" disabled={!desktop || !snapshot.isSuccess || pending} onClick={() => saveSettings({...real.settings, language: lang === "en" ? "ru" : "en"})}>{lang === "en" ? t("russian") : t("english")}</Button></>}
      </div>
    </div>

    {displayed && <NavigationRail page={page} t={t} language={lang} onNavigate={route} showProfile={!demo && Boolean(account || savedInvitation)} showDomains={account?.role === "admin"}
      spotlight={activeGuide(guideState) && guideState.step === 1 && page === "home" ? "services"
        : activeGuide(guideState) && guideState.step === 5 ? "tunnels" : undefined}/>}
    <main ref={pane} className={`main-pane ${displayed ? "work-canvas" : "setup-pane"}`} key={displayed ? page : "setup"}>
      {snapshot.isPending && !demo ? <div className="loading-view" role="status"><Brand/><span>{t("workspaceEmpty")}</span></div>
        : snapshot.isError && !demo ? <Banner>{describe(snapshot.error, lang)} <Button onClick={() => void refreshSnapshot()}>{t("refresh")}</Button></Banner>
        : needsAccount ? <AccountScreen language={lang} pending={pending} failure={failure}
          onSubmit={(login, password, register) => changeAccount(() => api.accountSignIn(login, password, register))}
          onInvite={savedInvitation ? undefined : () => connectInvitation()}
          onContinue={savedInvitation ? () => { setContinueWithInvitation(true); route("home"); } : undefined}/>
        : !displayed ? <Wizard t={t} lang={lang} settings={real.settings} services={services} tunnels={real.tunnels}
          refresh={refreshSnapshot} onBegin={() => setSetupSession(true)} onFinish={(id) => {
            setSetupSession(false); setServiceProvider("gateway"); setSelectedId(id ?? null); route("tunnels");
          }} onGuide={() => open({ kind: "guide" })} onDemo={toggleDemo}/>
          : <>
            {demo && <div className="demo-banner"><FlaskConical size={15}/><span>{t("demoNotice")}</span></div>}
            {failure && !dialog && page !== "settings" && page !== "profile" && page !== "domains" && <Banner>{failure}</Banner>}
            {page === "home" && <Overview t={t} language={lang} managed={data.settings.managedGateway}
              health={data.health} liveCount={liveCount}
              allowPermanent={allowPermanent} permanentCount={permanentCount}
              previewActive={previewMetric.data ? previewMetric.data.status === "ready" : undefined}
              websites={listedWebsites.slice(0, 7)} loading={hosted.isLoading}
              failure={hosted.isError ? describe(hosted.error, lang) : undefined}
              elevated={activeGuide(guideState) && guideState.step === 2} coach={coach}
              hintsActive={activeGuide(guideState)}
              onHints={canPublish ? () => {
                if (activeGuide(guideState)) recordHostingTour({ ...hostingTour, paused: true });
                else enableHints();
              } : undefined}
              onConnect={canPublish ? () => open({ kind: "account" }) : undefined}
              onDiagnostics={() => route("overview")} onNew={canPublish ? () => setHostingGuide(true) : undefined}
              onMode={canPublish ? (mode) => { if (mode === "live") route("tunnels"); else publicationMode(mode); } : undefined}/>}
            {page === "overview" && <DiagnosticsPage t={t} lang={lang} data={data} hostedSites={canPublish ? directSites : []}
              remoteTunnels={remoteTunnels} onOpenRemote={name => { void perform(() => api.accountLink(name, "open")); }}
              loadingSites={canPublish && (hosted.isLoading || remote.isLoading)} sitesError={canPublish && (hosted.isError || remote.isError)} enabled={canPublish} busy={pending} onSetup={chooseGateway}
              onRefresh={() => {
                if (!canPublish) return;
                void perform(async () => {
                  const gatewayCheck = configured ? api.check(data.settings.gateway) : Promise.resolve();
                  const hostedRefresh = real.settings.managedGateway && allowPermanent ? hosted.refetch() : Promise.resolve();
                  await Promise.all([gatewayCheck, hostedRefresh, account ? remote.refetch() : Promise.resolve()]);
                  await refreshSnapshot();
                });
              }}
              onOpenTunnel={tunnel => link(tunnel, "open")}
              onOpenQuick={port => quickActions.onLink(port, "open")}
              onOpenHosted={site => staticLink(site, false)}/>}
            {page === "tunnels" && <>
              <TunnelsPage t={t} lang={lang} demo={demo} rows={data.tunnels} projects={data.projects}
                projectId={projectId} onProject={setProjectId} selectedId={selectedId} onSelect={setSelectedId} actions={actions}
                onNewPublication={canPublish ? () => setHostingGuide(true) : undefined} lead={<>{coach}{liveResult}</>}/>
              {remoteWebsites.length > 0 && <PublishedCollection sites={remoteWebsites} t={t} language={lang}/>}
              {real.settings.managedGateway && !demo && allowPermanent && <PublishedCollection sites={permanentWebsites} t={t} language={lang} permanentOnly
                loading={hosted.isLoading} failure={hosted.isError ? describe(hosted.error, lang) : undefined}
                emptyAction={<Button onClick={() => publicationMode("permanent")}>{hostingCopy.permanent}</Button>}/>}
              {!demo && <QuickPublications lang={lang} t={t} tunnels={data.quick} actions={quickActions} tour={tour}/>}
            </>}
            {page === "services" && <ServicesPage t={t} lang={lang} onProjectFolder={canPublish ? () => publicationMode("preview") : undefined} demo={demo || !desktop} services={services} pending={!demo && discovery.isFetching}
              failure={discovery.isError ? describe(discovery.error, lang) : ""} scanEnabled={scanEnabled} onRefresh={refreshServices}
              quickPort={quickMode && tour.step === 2 ? tour.port : undefined}
              spotlightPort={activeGuide(guideState) && guideState.step <= 2 ? services[0]?.port : undefined}
              activePorts={quickMode ? data.quick.filter((item) => item.active).map((item) => item.port) : []}
              actions={{ ...actions, onNew: (port = 0) => publishLocal(port) }}
              lead={quickMode ? <><QuickProviderInfo lang={lang} onProvider={chooseGateway}/>
                <QuickCoach lang={lang} tour={tour} services={services} tunnels={data.quick} onChange={updateTour}/></>
                : coach}
              tail={!demo && <QuickPublications lang={lang} t={t} tunnels={data.quick} actions={quickActions} tour={tour}/>}/>}
            {page === "projects" && <ProjectsPage t={t} lang={lang} demo={demo} projects={data.projects} services={services} tunnels={data.tunnels}
              quick={data.quick} onQuickLink={(port) => quickActions.onLink(port, "copy")}
              onNew={() => open({ kind: "project" })} onEdit={(project) => open({ kind: "project", project })}
              onRemove={(project) => open({ kind: "deleteProject", project })} onMember={(project) => open({ kind: "member", project })}
              onUnlink={(project, port) => { void perform(async () => { await api.membership(project.id, port, false); await refreshSnapshot(); }); }}
              onTunnel={newTunnel} onView={(project) => { setProjectId(project.id); route("tunnels"); }}/>}
            {page === "domains" && account?.role === "admin" && <AdminDomains domains={domains.data ?? []} language={lang} t={t}
              loading={domains.isFetching} pending={pending} failure={dialog ? "" : failure || (domains.isError ? describe(domains.error, lang) : "")}
              onRefresh={() => { void domains.refetch(); }} onDelete={domain => open({ kind: "adminDelete", domain })}
              onToggle={domain => {
                void perform(async () => {
                  await api.changeDomain(domain.disabled ? "enable" : "disable", domain);
                  await refreshDomains();
                });
              }}/>}
            {page === "profile" && account && <Profile account={account} language={lang} t={t} pending={pending}
              liveCount={liveCount} permanentCount={permanentCount} activity={data.activity} tunnels={data.tunnels} sites={directSites}
              onDiagnostics={() => route("overview")} failure={failure} onSignOut={() => changeAccount(api.accountSignOut)}/>}
            {page === "profile" && !demo && savedInvitation && <AccountScreen language={lang} pending={pending} failure={failure} invitationSession
              onSubmit={(login, password, register) => changeAccount(() => api.accountSignIn(login, password, register))}/>}
            {page === "settings" && <SettingsPage key={JSON.stringify(data.settings)} t={t} lang={lang} demo={demo} initial={data.settings}
              health={tested ?? data.health} pending={pending} failure={dialog ? "" : failure} onSave={saveSettings}
              onCheck={checkGateway} onErase={() => open({ kind: "erase" })} onDemo={toggleDemo}
              onHelp={() => document.getElementById("handbook-title")?.focus()}
              onManaged={() => account ? route("profile") : open({ kind: "account" })} onTour={() => {
                if (owner) enableHints(true);
                else recordHostingTour({ ...firstTour });
                route("home");
              }}/>}
            {page === "settings" && <Handbook language={lang}
              onGuide={() => { enableHints(true); route("home"); }}
              onPublish={() => setHostingGuide(true)} onDiagnostics={() => route("overview")}/>}
            {page === "settings" && desktop && !demo && <details className="quick-publication">
              <summary>{lang === "ru" ? "Дополнительные провайдеры" : "Advanced providers"}</summary>
              <Button onClick={() => { setServiceProvider("quick"); updateTour(newTour); route("services"); }}>{q.title}</Button>
            </details>}
          </>}
    </main>
    {selected && <div className="inspector-slot">
      <ResizeHandle name={d.inspectorSize} min={280} max={350} value={inspector} reverse onResize={resizeInspector}/>
      <Inspector t={t} lang={lang} demo={demo} tunnel={selected} project={data.projects.find((item) => item.id === selected.projectId)}
        close={() => setSelectedId(null)} actions={actions}
        edit={() => open({ kind: "tunnel", input: selected })}
        token={() => open({ kind: "token", id: selected.id })}
        qr={() => open({ kind: "qr", tunnel: selected })}/>
    </div>}

    {welcome && !hostingGuide && !hosting && !dialog && <Welcome language={lang} allowPermanent={allowPermanent}
      onStart={() => { recordHostingTour({ step: 1 }); route("services"); }}
      onGuide={() => { recordHostingTour({ step: 1 }); setHostingGuide(true); }}
      onSkip={() => recordHostingTour({ step: 1, paused: true })}/>}
    {!needsAccount && hostingGuide && <Dialog title={lang === "ru" ? "Новая публикация" : "New publication"}
      closeLabel={t("close")} onClose={() => setHostingGuide(false)} wide>
      <PublicationWizard language={lang} onSelect={publicationMode} allowPermanent={allowPermanent}/>
    </Dialog>}
    {!needsAccount && hosting && <HostingDialog mode={hosting} language={lang} owner={owner} gateway={real.settings.gateway.server} connected={real.settings.managedGateway} selection={staticSelection}
      onClose={() => { setHosting(null); setStaticSelection(undefined); }}
      onPreview={() => { setStaticSelection(undefined); setHosting("preview"); }}
      spotlight={hostingTour.step === 3 && !hostingTour.paused}
      onPublished={url => {
        if (hostingTour.step === 3) recordHostingTour({ ...hostingTour, step: 4, publication: url });
      }}
      onConnect={async () => open({ kind: "account" })} onOpen={port => { void perform(() => openLocal(port)); }}
      onStop={async port => {
        if (real.quick.some(item => item.port === port && item.active)) await api.quickStop(port);
        await Promise.all(real.tunnels.filter(item => item.port === port && activePhase(item.status.phase)).map(item => api.stop(item.id)));
      }}
      onPublish={(port, address) => {
        setHosting(null);
        route("services");
        publishLocal(port, address);
      }}/>}
    {!needsAccount && menu && <div className="context-menu" role="menu" style={{ left: menu.x, top: menu.y }} onClick={(event) => event.stopPropagation()}>
      {menu.tunnel.status.publicUrl && <>
        <button role="menuitem" disabled={demo} onClick={() => { actions.onCopy(menu.tunnel); setMenu(null); }}><Copy size={15}/>{t("copy")}</button>
        <button role="menuitem" disabled={demo} onClick={() => { actions.onOpen(menu.tunnel); setMenu(null); }}><ArrowUpRight size={15}/>{t("open")}</button>
        <button role="menuitem" onClick={() => open({ kind: "qr", tunnel: menu.tunnel })}><QrCode size={15}/>{t("qr")}</button>
        <hr/>
      </>}
      <button role="menuitem" disabled={demo || menu.tunnel.status.phase === "stopping"} onClick={() => {
        if (activePhase(menu.tunnel.status.phase)) { actions.onStop(menu.tunnel); setMenu(null); } else start(menu.tunnel);
      }}>{activePhase(menu.tunnel.status.phase) ? <Square size={15}/> : <Play size={15}/>}
        {t(activePhase(menu.tunnel.status.phase) ? "stop" : "start")}</button>
      <button role="menuitem" disabled={demo || activePhase(menu.tunnel.status.phase)} onClick={() => open({ kind: "token", id: menu.tunnel.id })}><KeyRound size={15}/>{t(menu.tunnel.hasToken ? "replaceToken" : "enterToken")}</button>
      {data.settings.managedGateway && <button role="menuitem" disabled={demo} onClick={() => open({ kind: "domains", tunnel: menu.tunnel })}>
        <Globe2 size={15}/>{lang === "ru" ? "Домены" : "Domains"}
      </button>}
      <button role="menuitem" disabled={demo || activePhase(menu.tunnel.status.phase)} onClick={() => open({ kind: "tunnel", input: menu.tunnel })}><PencilLine size={15}/>{t("edit")}</button>
      <button role="menuitem" className="danger-menu" disabled={demo || activePhase(menu.tunnel.status.phase)} onClick={() => open({ kind: "deleteTunnel", tunnel: menu.tunnel })}><Trash2 size={15}/>{t("remove")}</button>
    </div>}

    {!needsAccount && dialog && <Dialog key={dialog.kind} title={modalTitle} closeLabel={t("close")} onClose={dismiss} wide={dialog.kind === "guide"} sheet={dialog.kind === "tunnel" || dialog.kind === "publish"} palette={dialog.kind === "palette"}>
      {dialog.kind === "upgrade" && <div className="dialog-form">
        <p>{dialog.feature === "permanent"
          ? lang === "ru" ? "Чтобы опубликовать сайт в Permanent Hosting, нужен тариф выше. В текущей версии этот режим доступен администратору." : "Permanent Hosting requires a higher plan. In this version it is available to administrators."
          : lang === "ru" ? "Ваш аккаунт поддерживает один активный Live-сайт. Остановите его, чтобы запустить другой, или перейдите на тариф с большим лимитом." : "Your account supports one active Live site. Stop it to publish another, or move to a plan with a higher limit."}</p>
        <div className="dialog-actions"><Button tone="primary" onClick={dismiss}>{lang === "ru" ? "Понятно" : "Got it"}</Button></div>
      </div>}
      {dialog.kind === "adminDelete" && <Confirm t={t} text={lang === "ru"
        ? "Домен перестанет открываться. Для Permanent Hosting также удалятся файлы и версии сайта."
        : "The domain will stop working. For Permanent Hosting, the site files and versions will also be deleted."}
        pending={pending} failure={failure} action={t("remove")} danger onCancel={dismiss}
        onConfirm={() => { void perform(async () => {
          await api.changeDomain("delete", dialog.domain);
          await refreshDomains();
          setDialog(null);
        }); }}>
        <strong>{getHost(dialog.domain.url)}</strong>
      </Confirm>}
      {dialog.kind === "tunnel" && <TunnelForm t={t} lang={lang} gateway={real.settings.gateway.server} initial={dialog.input} projects={data.projects} services={services}
        pending={pending} failure={failure} onClose={dismiss} onSave={(input, publish) => { void perform(async () => {
          const id = await api.saveTunnel(input);
          const fresh = await refreshSnapshot();
          const tunnel = fresh.data?.tunnels.find((candidate) => candidate.id === id);
          setSelectedId(id); setProjectId(null); route("tunnels");
          if (publish) {
            setDialog({ kind: "token", id });
            const accepted = tunnel?.hasToken || await api.promptToken(id);
            if (!accepted) return;
            if (!tunnel?.hasToken) setToast(t("tokenSaved"));
            await api.start(id);
            await refreshSnapshot();
          }
          setDialog(null);
          if (!publish) setToast(t("saved"));
        }); }}/>}
      {dialog.kind === "token" && <div className="dialog-form">
        <p>{t("tokenDesc")}</p>{failure && <Banner>{failure}</Banner>}
        <div className="dialog-actions"><Button onClick={dismiss}>{t("cancel")}</Button>
          <Button tone="primary" icon={KeyRound} loading={pending} onClick={() => { void perform(prompt(dialog.id, true)); }}>{t("enterToken")}</Button></div>
      </div>}
      {dialog.kind === "publish" && <Confirm t={t} text={t("publicWarning")} pending={pending} failure={failure} action={t("publish")} onCancel={dismiss}
        onConfirm={() => { void perform(async () => { await api.start(dialog.tunnel.id); await refreshSnapshot(); setDialog(null); }); }}>
          <div className="publication-target"><Terminal size={18}/><div><strong>{dialog.tunnel.label}</strong><small className="mono">127.0.0.1:{dialog.tunnel.port}</small></div></div>
      </Confirm>}
      {dialog.kind === "deleteTunnel" && <Confirm t={t} text={t("deleteDetails")} pending={pending} failure={failure} action={t("remove")} danger onCancel={dismiss}
        onConfirm={() => { void perform(async () => { await api.removeTunnel(dialog.tunnel.id); await refreshSnapshot(); setDialog(null); }); }}/>}
      {dialog.kind === "deleteProject" && <Confirm t={t} text={t("projectDeleteDetails")} pending={pending} failure={failure} action={t("remove")} danger onCancel={dismiss}
        onConfirm={() => { void perform(async () => { await api.removeProject(dialog.project.id); await refreshSnapshot(); setDialog(null); }); }}/>}
      {dialog.kind === "erase" && <Confirm t={t} text={t("eraseDetails")} pending={pending} failure={failure} action={t("erase")} danger onCancel={dismiss}
        onConfirm={() => { void perform(async () => { await api.clear(); await refreshSnapshot(); setDialog(null); }); }}/>}
      {dialog.kind === "qr" && dialog.tunnel.status.publicUrl && <QRCode url={dialog.tunnel.status.publicUrl} t={t}/>}
      {dialog.kind === "quick-qr" && <QRCode url={dialog.url} t={t}/>}
      {dialog.kind === "account" && <AccountForm language={lang} pending={pending} failure={failure}
        onSubmit={(login, password, register) => changeAccount(() => api.accountSignIn(login, password, register), dialog.port)}
        onInvite={!account ? () => connectInvitation(dialog.port) : undefined}/>}
      {dialog.kind === "quick-publish" && <form className={`form dialog-form${hostingTour.step === 3 && !hostingTour.paused ? " tour-focus" : ""}`} onSubmit={(event) => {
        event.preventDefault();
        const port = Number(inputValue(event, "quick-port"));
        if (dialog.managed && !canPublishAddress) return;
        setPending(true); setFailure("");
        const publish = dialog.managed ? api.managedPublish(port, keepAddress || automaticAddress ? undefined : siteAddress) : api.quickStart(port, provider);
        void publish.then(async (id) => {
          if (typeof id === "number") {
            if (hostingTour.step === 3) recordHostingTour({ ...hostingTour, tunnelId: id, publication: undefined });
            setRecentPublication(id);
            setSelectedId(null); setProjectId(null); route("tunnels");
          } else if (tour.step >= 1 && (tour.port !== port || tour.step < 2)) updateTour({ ...newTour, step: 2, port });
          await refreshSnapshot();
          setDialog(null);
        }).catch((error: unknown) => {
          if (String(error) === "hostLimit") open({ kind: "upgrade", feature: "liveLimit" });
          else if (String(error) === "adminRequired") open({ kind: "upgrade", feature: "permanent" });
          else setFailure(quickMessage(String(error), port, lang) || describe(error, lang));
        })
          .finally(() => setPending(false));
      }}>
        {dialog.managed && <PublicationSteps language={lang} current={pending ? 3 : 2}/>}
        <p>{dialog.managed ? t("publicWarning") : q.consentWarning}</p>
        {!dialog.managed && <>
          <Field label={q.providerLabel} hint={providerTerms(provider, lang)}>
            <select value={provider} onChange={(event) => setProviderChoice(event.target.value as Provider)}>
              {(["cloudflare", "localhost-run", "pinggy"] as const).map((id) => {
                const code = providerCheck.data?.find((entry) => entry.id === id)?.code;
                return <option key={id} value={id}>{providerLabel(id)}{id === recommended ? ` · ${q.recommended}` : code ? ` · ${q.unavailable}` : ""}</option>;
              })}
            </select>
          </Field>
          {providerCheck.isFetching && <span role="status">{q.preflight}</span>}
          {!providerCheck.isFetching && (providerCheck.isError || !recommended) && <Banner tone="warn">{q.noProvider}</Banner>}
        </>}
        {failure && <Banner>{failure}</Banner>}
        <Field label={q.port}><input name="quick-port" type="number" min={1} max={65535} required disabled={pending}
          value={publishPort || ""} onChange={event => {
            const port = Number(event.target.value);
            setPublishPort(port);
            setChooseNewAddress(false);
            setAutomaticAddress(false);
          }}/></Field>
        {savedPublication && <label className="address-option">
          <input type="checkbox" checked={keepAddress} disabled={pending}
            onChange={event => setChooseNewAddress(!event.target.checked)}/>
          {lang === "ru" ? "Сохранить текущий адрес" : "Keep the current address"}
        </label>}
        {keepAddress && savedPublication?.status.publicUrl && <p><code>{savedPublication.status.publicUrl}</code></p>}
        {dialog.managed && !keepAddress && <SiteAddress value={siteAddress} onChange={setSiteAddress} check={addressCheck} gateway={real.settings.gateway.server}
          language={lang} disabled={pending} automatic={automaticAddress}
          onAutomatic={savedPublication ? undefined : setAutomaticAddress}/>}
        {dialog.managed && addressCheck.data?.available && services.some(service => service.port === publishPort && service.framework === "Next.js") &&
          <details><summary>{lang === "ru" ? "Если Next.js блокирует HMR" : "If Next.js blocks HMR"}</summary>
            <p>{lang === "ru" ? "Разрешите в allowedDevOrigins только это имя и перезапустите сервер разработки."
              : "Add only this hostname to allowedDevOrigins and restart the development server."}</p>
            <code>{new URL(addressCheck.data.url).hostname}</code>
          </details>}
        <div className="dialog-actions"><Button onClick={dismiss}>{t("cancel")}</Button>
          <Button type="submit" tone="primary" icon={Play} loading={pending} disabled={dialog.managed ? !canPublishAddress : providerCheck.isFetching}>{t("publish")}</Button></div>
      </form>}
      {dialog.kind === "site-menu" && <div className="dialog-form publication-actions">
        <p>{dialog.site.url}</p>
        <div className="quick-actions">
          <Button disabled={dialog.site.blocked} onClick={() => staticLink(dialog.site, false)}>{t("open")}</Button>
          <Button disabled={dialog.site.blocked} onClick={() => staticLink(dialog.site, true)}>{t("copy")}</Button>
          <Button disabled={dialog.site.blocked} onClick={() => manageSite(dialog.site, "update")}>{hostingCopy.update}</Button>
          <Button disabled={dialog.site.blocked} onClick={() => manageSite(dialog.site, "domains")}>{lang === "ru" ? "Домены" : "Domains"}</Button>
          <Button disabled={dialog.site.blocked} onClick={() => manageSite(dialog.site, "versions")}>{lang === "ru" ? "Версии" : "Versions"}</Button>
          <Button tone="danger" onClick={() => manageSite(dialog.site, "delete")}>{hostingCopy.remove}</Button>
        </div>
      </div>}
      {dialog.kind === "domains" && <form className="form dialog-form" onSubmit={(event) => {
        event.preventDefault();
        void perform(async () => {
          await invoke("hosting_action", { input: { action: "address-change", kind: "tunnels", name: dialog.tunnel.name, address: siteAddress } });
          await refreshSnapshot();
          setDialog(null);
        });
      }}>
        {dialog.tunnel.status.publicUrl && <p><code>{dialog.tunnel.status.publicUrl}</code></p>}
        <p>{lang === "ru" ? "Старые ссылки могут перестать работать после смены адреса." : "Old links may stop working when you change the address."}</p>
        {failure && <Banner>{failure}</Banner>}
        <SiteAddress value={siteAddress} onChange={setSiteAddress} check={addressCheck} gateway={real.settings.gateway.server} language={lang} disabled={pending}/>
        <div className="dialog-actions"><Button onClick={dismiss}>{t("cancel")}</Button>
          <Button type="submit" tone="primary" loading={pending} disabled={!addressCheck.data?.available}>
            {lang === "ru" ? "Изменить адрес" : "Change address"}
          </Button></div>
      </form>}
      {dialog.kind === "project" && <form className="form dialog-form" onSubmit={(event) => {
        event.preventDefault(); const name = inputValue(event, "project-name");
        void perform(async () => { await api.saveProject(name, dialog.project?.id ?? null); await refreshSnapshot(); setDialog(null); });
      }}>
        {failure && <Banner>{failure}</Banner>}<Field label={t("projectName")}><input name="project-name" required maxLength={64} autoFocus defaultValue={dialog.project?.name ?? ""}/></Field>
        <div className="dialog-actions"><Button onClick={dismiss}>{t("cancel")}</Button><Button tone="primary" type="submit" loading={pending}>{t("save")}</Button></div>
      </form>}
      {dialog.kind === "member" && <form className="form dialog-form" onSubmit={(event) => {
        event.preventDefault(); const port = Number(inputValue(event, "member-port"));
        void perform(async () => { await api.membership(dialog.project.id, port, true); await refreshSnapshot(); setDialog(null); });
      }}>
        <p>{t("addServiceDesc")}</p>{failure && <Banner>{failure}</Banner>}
        <Field label={t("port")}><input type="number" min={1} max={65535} name="member-port" required autoFocus list="member-candidates"/>
          <datalist id="member-candidates">{services.map((service) => <option key={service.port} value={service.port}>{service.framework ?? service.process}</option>)}</datalist></Field>
        <div className="dialog-actions"><Button onClick={dismiss}>{t("cancel")}</Button><Button type="submit" tone="primary" loading={pending}>{t("add")}</Button></div>
      </form>}
      {dialog.kind === "guide" && <div className="dialog-form"><p>{t("docsIntro")}</p>
        <ol className="guide-steps"><li>{t("dnsAndTLS")}</li><li>{t("registerName")}</li><li>{t("launchGateway")}</li></ol>
        <div className="dialog-actions"><Button onClick={dismiss} tone="primary">{t("close")}</Button></div></div>}
      {dialog.kind === "palette" && <Palette t={t} lang={lang} demo={demo} configured={configured || quickMode} tunnels={data.tunnels}
        services={services} projects={data.projects} onSettings={() => { route("settings"); setDialog(null); }}
        onCreate={() => { setDialog(null); if (quickMode) { route("services"); publishQuick(0); } else newTunnel(); }} onDemo={toggleDemo}
        onShowServices={() => { setDialog(null); route("services"); }}
        onStart={(item) => { route("tunnels"); setSelectedId(item.id); start(item); }}
        onStop={(item) => { setDialog(null); actions.onStop(item); }}
        onCopy={(item) => { setDialog(null); actions.onCopy(item); }}
        onOpen={(port) => { setDialog(null); actions.onLocal(port); }}
        onProject={(id) => { setDialog(null); setProjectId(id); route("tunnels"); }}/>}
    </Dialog>}
    {toast && <div className="toast" role="status"><Globe2 size={16}/>{toast}</div>}
    {!displayed && <div className="setup-help"><IconButton icon={CircleHelp} label={t("help")} onClick={() => open({ kind: "guide" })}/></div>}
  </div>;
}

function readyToWelcome(loaded: boolean, configured: boolean, tour: HostingTour) {
  return loaded && tour.step === 0 && (!configured || tour !== firstTour);
}

function inputValue(event: FormEvent<HTMLFormElement>, key: string) {
  return String(new FormData(event.currentTarget).get(key) ?? "");
}

function Confirm({ t, text, failure, pending, action, danger, children, onCancel, onConfirm }:
  { t: T; text: string; failure: string; pending: boolean; action: string; danger?: boolean; children?: React.ReactNode; onCancel: () => void; onConfirm: () => void }) {
  return <div className="dialog-form"><Banner tone="warn">{text}</Banner>{children}{failure && <Banner>{failure}</Banner>}
    <div className="dialog-actions"><Button onClick={onCancel} disabled={pending}>{t("cancel")}</Button>
      <Button tone={danger ? "danger" : "primary"} onClick={onConfirm} loading={pending}>{action}</Button></div></div>;
}
