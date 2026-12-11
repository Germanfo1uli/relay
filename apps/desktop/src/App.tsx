import { HostingDialog, hostingText } from "./hosting-ui";
import { shortcutModifier } from "./platform";
import { useEffect, useRef, useState } from "react";
import type { FormEvent, MouseEvent } from "react";
import { useQuery } from "@tanstack/react-query";
import { create } from "zustand";
import {
  ArrowUpRight, CircleHelp, Copy, FlaskConical, FolderClosed, Globe2, House, KeyRound,
  Link2, PencilLine, Play, QrCode, RadioTower, Search, Settings2, Square, Terminal, Trash2,
} from "lucide-react";
import { activePhase, api, desktop, initialSnapshot, openLocal, setCompactWindow } from "./api";
import type { Gateway, Health, Language, Page, Provider, Project, Settings, Theme, Tunnel, TunnelInput } from "./api";
import { demoServices, demoSnapshot } from "./demo";
import { describe, translate } from "./i18n";
import type { T } from "./i18n";
import { Banner, Brand, Button, Dialog, Field, IconButton, QRCode } from "./ui";
import { getHost, SettingsPage, TunnelForm } from "./views";
import { GatewayPage, Inspector, ProjectsPage, ResizeHandle, ServicesPage, TunnelsPage } from "./workspace";
import type { TunnelActions } from "./workspace";
import { Wizard } from "./wizard";
import { Palette } from "./palette";
import { design } from "./design";
import { newTour, QuickCoach, QuickProviderInfo, QuickPublications, providerLabel, providerTerms, quickMessage, quickText, readTour, saveTour } from "./quick-ui";
import type { QuickActions, Tour } from "./quick-ui";

const pages = [
  { page: "home", icon: House },
  { page: "services", icon: Terminal },
  { page: "tunnels", icon: Link2 },
  { page: "projects", icon: FolderClosed },
] as const;

type Modal =
  | { kind: "tunnel"; input: TunnelInput }
  | { kind: "token"; id: number }
  | { kind: "publish" | "deleteTunnel" | "qr"; tunnel: Tunnel }
  | { kind: "project"; project?: Project }
  | { kind: "member" | "deleteProject"; project: Project }
  | { kind: "quick-publish"; port: number; managed?: boolean }
  | { kind: "quick-qr"; url: string }
  | { kind: "guide" | "erase" | "palette" };
type Menu = { tunnel: Tunnel; x: number; y: number };

const useWorkspace = create<{
  page: Page; demo: boolean; sidebar: number; inspector: number; demoTheme: Theme | null; demoLanguage: Language | null;
  resizeSidebar: (sidebar: number) => void; resizeInspector: (inspector: number) => void;
  go: (page: Page) => void; setDemo: (demo: boolean) => void; demoPrefs: (theme: Theme, language: Language) => void;
}>((set) => ({
  page: "home", demo: false, sidebar: 202, inspector: 304, demoTheme: null, demoLanguage: null,
  resizeSidebar: (sidebar) => set({ sidebar }), resizeInspector: (inspector) => set({ inspector }),
  go: (page) => set({ page }), setDemo: (demo) => set({ demo, page: "tunnels" }),
  demoPrefs: (demoTheme, demoLanguage) => set({ demoTheme, demoLanguage }),
}));

export function App() {
  const page = useWorkspace((workspace) => workspace.page);
  const go = useWorkspace((workspace) => workspace.go);
  const demo = useWorkspace((workspace) => workspace.demo);
  const setDemo = useWorkspace((workspace) => workspace.setDemo);
  const demoTheme = useWorkspace((workspace) => workspace.demoTheme);
  const demoLanguage = useWorkspace((workspace) => workspace.demoLanguage);
  const demoPrefs = useWorkspace((workspace) => workspace.demoPrefs);
  const [dialog, setDialog] = useState<Modal | null>(null);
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
  const [serviceProvider, setServiceProvider] = useState<"default" | "quick" | "gateway">("default");
  const [hosting, setHosting] = useState<"preview" | "permanent" | null>(null);
  const [hostingGuide, setHostingGuide] = useState(false);
  const [tour, setTour] = useState(readTour);
  const [selectedId, setSelectedId] = useState<number | null>(null);
  const [projectId, setProjectId] = useState<number | null>(null);
  const sidebar = useWorkspace((workspace) => workspace.sidebar);
  const inspector = useWorkspace((workspace) => workspace.inspector);
  const resizeSidebar = useWorkspace((workspace) => workspace.resizeSidebar);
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
  const displayed = demo || !setupSession;
  const quickMode = desktop && !demo && (serviceProvider === "quick" || !configured || (serviceProvider === "default" && !data.settings.managedGateway));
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
    queryKey: ["local-services"], queryFn: api.discover, enabled: desktop && !demo && !!snapshot.data && scanEnabled,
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
    document.documentElement.lang = lang;
    document.documentElement.dataset.theme = data.settings.theme;
  }, [lang, data.settings.theme]);
  useEffect(() => {
    if (!toast) return;
    const timeout = window.setTimeout(() => setToast(""), 3800);
    return () => window.clearTimeout(timeout);
  }, [toast]);

  const open = (next: Modal) => { setProviderChoice(null); setMenu(null); setFailure(""); setDialog(next); };
  const dismiss = () => { if (!pending) { setDialog(null); setFailure(""); } };

  function newTunnel(port = 0, project?: number) {
    if (demo || !desktop) return;
    if (quickMode) { route("services"); publishQuick(port); return; }
    if (!configured) return;
    open({ kind: "tunnel", input: { id: null, name: "", label: "", port, projectId: project ?? null } });
  }

  function refreshServices() {
    if (demo) return;
    setManualScan(true);
    if (scanEnabled) void refetchServices();
  }

  useEffect(() => {
    function shortcuts(event: KeyboardEvent) {
      if (event.key === "Escape" && menu) setMenu(null);
      if ((!event.metaKey && !event.ctrlKey) || event.altKey || event.shiftKey) return;
      const key = event.key.toLowerCase();
      if (key === data.settings.paletteKey && !dialog) {
        event.preventDefault();
        setFailure("");
        setMenu(null);
        setDialog({ kind: "palette" });
      } else if (key === "n" && !dialog && (configured || quickMode) && !demo) {
        event.preventDefault();
        setFailure("");
        if (quickMode) {
          go("services");
          setProviderChoice(null);
          setDialog({ kind: "quick-publish", port: 0 });
        } else {
          setDialog({ kind: "tunnel", input: { id: null, name: "", label: "", port: 0, projectId: null } });
        }
      } else if (key === "r" && (configured || quickMode) && !demo) {
        event.preventDefault();
        setManualScan(true);
        if (scanEnabled) void refetchServices();
      }
    }
    window.addEventListener("keydown", shortcuts);
    return () => window.removeEventListener("keydown", shortcuts);
  }, [configured, data.settings.paletteKey, demo, dialog, go, quickMode, refetchServices, menu, scanEnabled]);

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
  async function connectCloud() {
    if (await api.managedSignIn(true)) {
      setServiceProvider("gateway");
      await refreshSnapshot();
    }
  }

  function publishQuick(port: number) {
    open({ kind: "quick-publish", port });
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
    void perform(async () => { await api.link(tunnel.id, action); }, action === "copy" ? t("copied") : undefined);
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

  const modalTitle = dialog ? (() => {
    switch (dialog.kind) {
      case "guide": return t("deployment");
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
  return <div className={`shell ${displayed ? "workspace" : "setup-shell"} ${selected ? "has-inspector" : ""}`}
    style={{ "--side-size": `${sidebar}px`, "--inspect-size": `${inspector}px` } as React.CSSProperties}
    onClick={() => menu && setMenu(null)}>
    <div className="window-rail" data-tauri-drag-region>
      <div className="window-drag" data-tauri-drag-region>{displayed ? <><span>{t("workspace")}</span><b>/</b><strong>{t(page === "overview" ? "gateway" : page)}</strong></> : <strong>Relay</strong>}</div>
      <div className="title-actions">
        {demo && <div className="demo-pill"><FlaskConical size={13}/>{t("demo")}</div>}
        {displayed ? <button className="command-button" onClick={() => open({ kind: "palette" })}><Search size={15}/><span>{t("commands")}</span><kbd>{shortcutModifier} {data.settings.paletteKey.toUpperCase()}</kbd></button>
          : <><Button tone="ghost" onClick={() => { setSetupSession(false); setServiceProvider("quick"); route("services"); }}>{q.title}</Button>
            <Button tone="ghost" disabled={!desktop} onClick={() => saveSettings({...real.settings, language: lang === "en" ? "ru" : "en"})}>{lang === "en" ? t("russian") : t("english")}</Button></>}
      </div>
    </div>

    {displayed && <aside className="sidebar">
      <div className="identity"><Brand/><div><strong>Relay</strong><small>{t("localWorkspace")}</small></div></div>
      <div className="nav-caption">{t("workspace")}</div>
      <nav aria-label={t("workspace")}>{pages.map(({ page: item, icon: Icon }) =>
        <button key={item} aria-current={page === item ? "page" : undefined} onClick={() => route(item)} title={t(item)}>
          <Icon size={17} strokeWidth={1.75}/><span>{t(item)}</span>{page === item && <i aria-hidden/>}
        </button>)}</nav>
      <div className="sidebar-footer">
        {demo && <Button tone="ghost" icon={FlaskConical} onClick={toggleDemo}>{t("exitDemo")}</Button>}
        <button className="side-settings" onClick={() => route("settings")} aria-current={page === "settings" ? "page" : undefined} title={t("settings")}><Settings2 size={16}/><span>{t("settings")}</span></button>
        <button className="side-gateway" onClick={() => { if (!configured && !demo) chooseGateway(); else route("overview"); }} title={t("gateway")}>
          <div className="side-glyph"><RadioTower size={16}/></div><div className="min-w-0"><strong>{t("gateway")}</strong><small className="ellipsis">{getHost(data.settings.gateway.server)}</small></div>
          <i className={data.health.state}/>
        </button>
      </div>
      <ResizeHandle name={d.sidebarSize} min={188} max={250} value={sidebar} onResize={resizeSidebar}/>
    </aside>}

    <main ref={pane} className={`main-pane ${displayed ? "work-canvas" : "setup-pane"}`} key={displayed ? page : "setup"}>
      {snapshot.isPending && !demo ? <div className="loading-view" role="status"><Brand/><span>{t("workspaceEmpty")}</span></div>
        : snapshot.isError && !demo ? <Banner>{describe(snapshot.error, lang)} <Button onClick={() => void refreshSnapshot()}>{t("refresh")}</Button></Banner>
        : !displayed ? <Wizard t={t} lang={lang} settings={real.settings} services={services} tunnels={real.tunnels}
          refresh={refreshSnapshot} onBegin={() => setSetupSession(true)} onFinish={(id) => {
            setSetupSession(false); setServiceProvider("gateway"); setSelectedId(id ?? null); route("tunnels");
          }} onGuide={() => open({ kind: "guide" })} onDemo={toggleDemo}/>
          : <>
            {demo && <div className="demo-banner"><FlaskConical size={15}/><span>{t("demoNotice")}</span></div>}
            {failure && !dialog && page !== "settings" && <Banner>{failure}</Banner>}
            {page === "home" && <>
              <header className="hosting-intro">
                <h1>{lang === "ru" ? "Публикация сайтов" : "Website hosting"}</h1>
                <p>{lang === "ru" ? "Выберите локальный сайт, чтобы получить публичную HTTPS-ссылку." : "Choose a local site to get a public HTTPS link."}</p>
                <div className="quick-actions">
                  <Button onClick={() => route("services")}>{t("services")}</Button>
                  {desktop && !demo && !data.settings.managedGateway && <Button loading={pending} onClick={() => { void perform(connectCloud); }}>
                    {hostingCopy.connect}
                  </Button>}
                  {desktop && !demo && <Button tone="ghost" onClick={() => setHostingGuide(true)}>
                    {lang === "ru" ? "Как опубликовать сайт" : "Choose a hosting mode"}
                  </Button>}
                </div>
                <dl className="hosting-modes">
                  <div><dt>Live Hosting</dt><dd>{lang === "ru" ? "Компьютер и локальный сайт должны оставаться включёнными." : "Your computer and local site must stay on."}</dd></div>
                  <div><dt>Optimized Preview</dt><dd>{lang === "ru" ? "Соберите проект и опубликуйте предпросмотр." : "Build your project and publish a preview."}</dd>
                    {desktop && !demo && <Button tone="ghost" onClick={() => setHosting("preview")}>{hostingCopy.preview}</Button>}</div>
                  <div><dt>Permanent Hosting</dt><dd>{lang === "ru" ? "Статический сайт останется доступен после отключения компьютера." : "A static site stays online when your computer is off."}</dd>
                    {desktop && !demo && <Button tone="ghost" onClick={() => setHosting("permanent")}>{hostingCopy.permanent}</Button>}</div>
                </dl>
              </header>
              {!demo && <QuickPublications lang={lang} t={t} tunnels={data.quick} actions={quickActions} tour={tour}/>}
              {(demo || data.tunnels.length > 0) && <div className="quick-actions"><Button tone="ghost" onClick={() => route("tunnels")}>{t("tunnels")}</Button></div>}
            </>}
            {page === "overview" && <GatewayPage t={t} lang={lang} demo={demo} data={data} busy={pending} onCheck={() => checkGateway(data.settings.gateway)}/>}
            {page === "tunnels" && <>
              {desktop && !demo && <div className="quick-actions"><Button tone="ghost" onClick={() => setHosting("permanent")}>{hostingCopy.permanent}</Button></div>}
              {(data.tunnels.length > 0 || data.quick.length === 0) && <TunnelsPage t={t} lang={lang} demo={demo} rows={data.tunnels} projects={data.projects}
                projectId={projectId} onProject={setProjectId} selectedId={selectedId} onSelect={setSelectedId} actions={actions}/>}
              {!demo && <QuickPublications lang={lang} t={t} tunnels={data.quick} actions={quickActions} tour={tour}/>}
            </>}
            {page === "services" && <ServicesPage t={t} lang={lang} demo={demo || !desktop} services={services} pending={!demo && discovery.isFetching}
              failure={discovery.isError ? describe(discovery.error, lang) : ""} scanEnabled={scanEnabled} onRefresh={refreshServices}
              quickPort={quickMode && tour.step === 2 ? tour.port : undefined}
              activePorts={quickMode ? data.quick.filter((item) => item.active).map((item) => item.port) : []}
              actions={quickMode ? { ...actions, onNew: (port = 0) => publishQuick(port) }
                : !demo && data.settings.managedGateway ? { ...actions, onNew: (port = 0) => open({ kind: "quick-publish", port, managed: true }) } : actions}
              lead={quickMode ? <><QuickProviderInfo lang={lang} onProvider={chooseGateway}/>
                <QuickCoach lang={lang} tour={tour} services={services} tunnels={data.quick} onChange={updateTour}/></>
                : !demo && desktop && <div className="quick-actions provider-switch"><Button onClick={() => setServiceProvider("quick")}>{q.title}</Button></div>}
              tail={!demo && <QuickPublications lang={lang} t={t} tunnels={data.quick} actions={quickActions} tour={tour}/>}/>}
            {page === "projects" && <ProjectsPage t={t} lang={lang} demo={demo} projects={data.projects} services={services} tunnels={data.tunnels}
              quick={data.quick} onQuickLink={(port) => quickActions.onLink(port, "copy")}
              onNew={() => open({ kind: "project" })} onEdit={(project) => open({ kind: "project", project })}
              onRemove={(project) => open({ kind: "deleteProject", project })} onMember={(project) => open({ kind: "member", project })}
              onUnlink={(project, port) => { void perform(async () => { await api.membership(project.id, port, false); await refreshSnapshot(); }); }}
              onTunnel={newTunnel} onView={(project) => { setProjectId(project.id); route("tunnels"); }}/>}
            {page === "settings" && <SettingsPage key={JSON.stringify(data.settings)} t={t} lang={lang} demo={demo} initial={data.settings}
              health={tested ?? data.health} pending={pending} failure={dialog ? "" : failure} onSave={saveSettings}
              onCheck={checkGateway} onErase={() => open({ kind: "erase" })} onDemo={toggleDemo}
              onManaged={() => { void perform(async () => {
                if (await api.managedSignIn()) {
                  setServiceProvider("gateway");
                  await refreshSnapshot();
                  route("services");
                }
              }); }} onTour={() => {
                updateTour(newTour); setServiceProvider("quick"); route("services");
              }}/>}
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

    {hostingGuide && <Dialog title={lang === "ru" ? "Как опубликовать сайт" : "Choose a hosting mode"}
      closeLabel={t("close")} onClose={() => setHostingGuide(false)} wide>
      <div className="dialog-form form">
        <p>{lang === "ru" ? "Сайт уже запущен на компьютере? Опубликуйте его, пока он работает." : "Is your site already running locally? Publish it while it is running."}</p>
        <Button onClick={() => { setHostingGuide(false); if (quickMode) updateTour(newTour); route("services"); }}>Live Hosting</Button>
        <p>{lang === "ru" ? "Хотите показать результат сборки Vite или Next.js? Соберите проект перед публикацией." : "Want to share a Vite or Next.js build? Build your project before publishing."}</p>
        <Button onClick={() => { setHostingGuide(false); setHosting("preview"); }}>Optimized Preview</Button>
        <p>{lang === "ru" ? "Нужно выключить компьютер и сохранить ссылку? Загрузите готовую статическую сборку." : "Need the link to work while your computer is off? Upload a static build."}</p>
        <Button onClick={() => { setHostingGuide(false); setHosting("permanent"); }}>Permanent Hosting</Button>
      </div>
    </Dialog>}
    {hosting && <HostingDialog mode={hosting} language={lang} connected={real.settings.managedGateway} onClose={() => setHosting(null)}
      onConnect={connectCloud} onOpen={port => { void perform(() => openLocal(port)); }}
      onStop={async port => {
        if (real.quick.some(item => item.port === port && item.active)) await api.quickStop(port);
        await Promise.all(real.tunnels.filter(item => item.port === port && activePhase(item.status.phase)).map(item => api.stop(item.id)));
      }}
      onPublish={port => {
        setHosting(null);
        route("services");
        if (real.settings.managedGateway) open({ kind: "quick-publish", port, managed: true });
        else if (quickMode) publishQuick(port);
        else newTunnel(port);
      }}/>}
    {menu && <div className="context-menu" role="menu" style={{ left: menu.x, top: menu.y }} onClick={(event) => event.stopPropagation()}>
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
      <button role="menuitem" disabled={demo || activePhase(menu.tunnel.status.phase)} onClick={() => open({ kind: "tunnel", input: menu.tunnel })}><PencilLine size={15}/>{t("edit")}</button>
      <button role="menuitem" className="danger-menu" disabled={demo || activePhase(menu.tunnel.status.phase)} onClick={() => open({ kind: "deleteTunnel", tunnel: menu.tunnel })}><Trash2 size={15}/>{t("remove")}</button>
    </div>}

    {dialog && <Dialog key={dialog.kind} title={modalTitle} closeLabel={t("close")} onClose={dismiss} wide={dialog.kind === "guide"} sheet={dialog.kind === "tunnel" || dialog.kind === "publish"} palette={dialog.kind === "palette"}>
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
      {dialog.kind === "quick-publish" && <form className="form dialog-form" onSubmit={(event) => {
        event.preventDefault();
        const port = Number(inputValue(event, "quick-port"));
        setPending(true); setFailure("");
        const publish = dialog.managed ? api.managedPublish(port) : api.quickStart(port, provider);
        void publish.then(async (id) => {
          if (typeof id === "number") {
            setSelectedId(id); setProjectId(null); route("tunnels");
          } else if (tour.step >= 1 && (tour.port !== port || tour.step < 2)) updateTour({ ...newTour, step: 2, port });
          await refreshSnapshot();
          setDialog(null);
        }).catch((error: unknown) => setFailure(quickMessage(String(error), port, lang) || describe(error, lang)))
          .finally(() => setPending(false));
      }}>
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
        <Field label={q.port}><input name="quick-port" type="number" min={1} max={65535} required defaultValue={dialog.port || ""}/></Field>
        <div className="dialog-actions"><Button onClick={dismiss}>{t("cancel")}</Button>
          <Button type="submit" tone="primary" icon={Play} loading={pending} disabled={!dialog.managed && providerCheck.isFetching}>{t("publish")}</Button></div>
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

function inputValue(event: FormEvent<HTMLFormElement>, key: string) {
  return String(new FormData(event.currentTarget).get(key) ?? "");
}

function Confirm({ t, text, failure, pending, action, danger, children, onCancel, onConfirm }:
  { t: T; text: string; failure: string; pending: boolean; action: string; danger?: boolean; children?: React.ReactNode; onCancel: () => void; onConfirm: () => void }) {
  return <div className="dialog-form"><Banner tone="warn">{text}</Banner>{children}{failure && <Banner>{failure}</Banner>}
    <div className="dialog-actions"><Button onClick={onCancel} disabled={pending}>{t("cancel")}</Button>
      <Button tone={danger ? "danger" : "primary"} onClick={onConfirm} loading={pending}>{action}</Button></div></div>;
}
