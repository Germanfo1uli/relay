import { WebsiteThumbnail } from "./hosting-dashboard";
import { useState } from "react";
import type { MouseEvent, KeyboardEvent, PointerEvent } from "react";
import {
  Activity as ActivityIcon, ArrowRight, ArrowUpRight, Atom, Boxes, Braces, Code2, Container, Copy, Folder, Globe2, Hexagon,
  KeyRound, Link2, MoreHorizontal, PencilLine, Plus, QrCode, RadioTower, RefreshCw, ScanLine, Search, Terminal, X, Zap,
} from "lucide-react";
import { activePhase } from "./api";
import type { Language, Project, QuickTunnel, Service, Snapshot, Tunnel } from "./api";
import { design } from "./design";
import { describe } from "./i18n";
import type { T } from "./i18n";
import { Badge, Banner, Button, Duration, Empty, IconButton, PageHeader } from "./ui";
import { Route } from "./route";
import { getHost } from "./views";

export type TunnelActions = {
  onNew: (port?: number, project?: number) => void; onStart: (tunnel: Tunnel) => void; onStop: (tunnel: Tunnel) => void;
  onCopy: (tunnel: Tunnel) => void; onOpen: (tunnel: Tunnel) => void; onLocal: (port: number) => void;
  onMenu: (event: MouseEvent, tunnel: Tunnel) => void;
};

type Common = { t: T; lang: Language; demo: boolean };

export function TunnelsPage({ t, lang, demo, rows, projects, projectId, onProject, selectedId, onSelect, actions, onNewPublication, lead }:
  Common & { rows: Tunnel[]; projects: Project[]; projectId: number | null; onProject: (id: number | null) => void;
    selectedId: number | null; onSelect: (id: number) => void; actions: TunnelActions; onNewPublication?: () => void; lead?: React.ReactNode }) {
  const d = design(lang);
  const [query, setQuery] = useState("");
  const [onlyActive, setOnlyActive] = useState(false);
  const needle = query.trim().toLocaleLowerCase(lang);
  const visible = rows.filter((row) =>
    (projectId === null || row.projectId === projectId)
    && (!onlyActive || activePhase(row.status.phase))
    && (!needle || `${row.name} ${row.label} ${row.port} ${row.status.publicUrl ?? ""}`.toLocaleLowerCase(lang).includes(needle)),
  );
  const sections = [
    ...projects.map((project) => ({ id: project.id as number | null, name: project.name })),
    { id: null, name: d.ungrouped },
  ].map((group) => ({ ...group, items: visible.filter((row) => row.projectId === group.id) })).filter((group) => group.items.length);
  return <>
    <PageHeader title={t("tunnels")} description={t("tunnelDesc")} actions={
      <Button tone="primary" icon={Plus} onClick={onNewPublication ?? (() => actions.onNew(undefined, projectId ?? undefined))} disabled={demo}>
        {onNewPublication ? lang === "ru" ? "Новая публикация" : "New publication" : t("newTunnel")}</Button>}/>
    {lead}
    <div className="work-tools">
      <label className="search-field"><Search size={15}/><input aria-label={t("filterTunnels")} placeholder={t("filterTunnels")} value={query} onChange={(event) => setQuery(event.target.value)}/></label>
      <div className="view-filters">
        <select className="inline-select" aria-label={t("project")} value={projectId ?? ""} onChange={(event) => onProject(Number(event.target.value) || null)}>
          <option value="">{d.allProjects}</option>{projects.map((project) => <option value={project.id} key={project.id}>{project.name}</option>)}
        </select>
        <button className="filter-toggle" aria-pressed={onlyActive} onClick={() => setOnlyActive(!onlyActive)}><span/>{t("active")}</button>
      </div>
    </div>
    {sections.length === 0 && <div className="lined-empty"><Empty icon={Link2} title={rows.length ? t("noMatches") : t("emptyTunnels")}
      description={rows.length ? undefined : t("emptyTunnelsDesc")}
      action={!rows.length && <Button icon={Plus} onClick={() => actions.onNew()} disabled={demo}>{t("newTunnel")}</Button>}/></div>}
    <div className="route-groups">{sections.map((group) =>
      <section key={group.id ?? 0} className="route-group">
        <header><Folder size={14}/><h2>{group.name}</h2><span className="mono">{group.items.length}</span></header>
        <div className="routes">
          {group.items.map((row) => <TunnelRow key={row.id} t={t} lang={lang} demo={demo} tunnel={row} selected={selectedId === row.id}
            onSelect={() => onSelect(row.id)} actions={actions}/>)}
        </div>
      </section>,
    )}</div>
  </>;
}

function TunnelRow({ t, lang, demo, tunnel, selected, onSelect, actions }:
  Common & { tunnel: Tunnel; selected: boolean; onSelect: () => void; actions: TunnelActions }) {
  const phase = tunnel.status.phase;
  const url = tunnel.status.publicUrl;
  return <div className={`tunnel-row ${selected ? "selected" : ""} ${phase}`} onContextMenu={(event) => actions.onMenu(event, tunnel)}>
    <button className="route-main" aria-pressed={selected} onClick={onSelect}>
      <WebsiteThumbnail tone="live"><Link2 size={17} strokeWidth={1.75}/></WebsiteThumbnail>
      <span className="route-label"><strong>{tunnel.label}</strong><span className="route-inline mono">
        <span>localhost:{tunnel.port}</span><ArrowRight size={12}/><span className={url ? "routed" : "route-pending"} title={url ?? tunnel.name}>{url ? getHost(url) : tunnel.name}</span>
      </span></span>
    </button>
    <div className="route-actions">
      <Badge state={phase}>{t(phase)}</Badge>
      {tunnel.status.code && <small className="sr-only">{describe(tunnel.status.code, lang)}</small>}
      {url && <IconButton icon={Copy} label={t("copy")} onClick={() => actions.onCopy(tunnel)} disabled={demo}/>}
      <button type="button" className={`publish-switch ${activePhase(phase) ? "checked" : ""}`} role="switch" aria-checked={activePhase(phase)}
        aria-label={t(activePhase(phase) ? "stop" : "start")} title={t(activePhase(phase) ? "stop" : "start")} disabled={demo || phase === "stopping"}
        onClick={() => activePhase(phase) ? actions.onStop(tunnel) : actions.onStart(tunnel)}><span/></button>
      <IconButton icon={MoreHorizontal} label={t("menu")} aria-haspopup="menu" onClick={(event) => actions.onMenu(event, tunnel)}/>
    </div>
  </div>;
}

export function Inspector({ t, lang, demo, tunnel, project, close, actions, edit, token, qr }: Common & {
  tunnel: Tunnel; project?: Project; close: () => void; actions: TunnelActions; edit: () => void; token: () => void; qr: () => void;
}) {
  const d = design(lang);
  const status = tunnel.status;
  return <aside className="inspector" aria-label={d.inspector} key={tunnel.id}>
    <header className="inspector-top"><span>{d.inspector}</span><IconButton icon={X} label={d.closeInspector} onClick={close}/></header>
    <div className="inspector-body">
      <div className="inspected-title"><span className="service-tile"><Globe2 size={19}/></span>
        <div className="min-w-0"><h2 title={tunnel.label}>{tunnel.label}</h2><small>{project?.name ?? d.ungrouped}</small></div></div>
      <div className="inspect-status"><Badge state={status.phase}>{t(status.phase)}</Badge>
        {status.connectedAt && <span>{d.connectedAt} {new Date(status.connectedAt).toLocaleTimeString(lang, {hour: "2-digit", minute: "2-digit"})}</span>}</div>
      {status.code && <Banner>{describe(status.code, lang)}</Banner>}
      <div className="inspect-section"><h3>{d.route}</h3>
        <Route lang={lang} phase={status.phase} port={tunnel.port} gateway={tunnel.server} url={status.publicUrl} vertical/>
        {status.publicUrl && <div className="inspect-tools">
          <Button tone="secondary" icon={Copy} onClick={() => actions.onCopy(tunnel)} disabled={demo}>{t("copy")}</Button>
          <IconButton icon={ArrowUpRight} label={t("open")} onClick={() => actions.onOpen(tunnel)} disabled={demo}/>
          <IconButton icon={QrCode} label={t("qr")} onClick={qr}/>
        </div>}
      </div>
      <div className="inspect-section inspect-meta">
        <div><span>{d.reserved}</span><strong className="mono">{tunnel.name}</strong></div>
        <div><span>{t("project")}</span><strong>{project?.name ?? d.ungrouped}</strong></div>
        <div><span>{t("token")}</span><strong>{t(tunnel.hasToken ? "saved" : "tokenMissing")}</strong></div>
      </div>
      <div className="inspect-secondary">
        <Button tone="ghost" icon={ArrowUpRight} onClick={() => actions.onLocal(tunnel.port)} disabled={demo}>{d.browseLocal}</Button>
        <Button tone="ghost" icon={PencilLine} onClick={edit} disabled={demo || activePhase(status.phase)}>{t("editTunnel")}</Button>
        <Button tone="ghost" icon={KeyRound} onClick={token} disabled={demo || activePhase(status.phase)}>{t(tunnel.hasToken ? "replaceToken" : "enterToken")}</Button>
      </div>
    </div>
  </aside>;
}

function TechIcon({ service }: { service: Service }) {
  const technology = (service.framework ?? service.process).toLowerCase();
  if (service.framework === "Next.js") return <span className="tech-letter next">N</span>;
  if (technology.includes("vite")) return <Zap size={17}/>;
  if (technology === "react") return <Atom size={17}/>;
  if (technology.includes("docker")) return <Container size={17}/>;
  if (["python", "uvicorn", "werkzeug"].includes(technology)) return <Braces size={17}/>;
  if (technology.includes("node")) return <Hexagon size={17}/>;
  return <Terminal size={17}/>;
}

export function ServicesPage({ t, lang, demo, services, pending, failure, scanEnabled, onRefresh, actions, quickPort, spotlightPort, activePorts, lead, tail }:
  Common & { services: Service[]; pending: boolean; failure: string; scanEnabled: boolean; onRefresh: () => void; actions: TunnelActions;
    quickPort?: number; spotlightPort?: number; activePorts: number[]; lead?: React.ReactNode; tail?: React.ReactNode }) {
  const d = design(lang);
  const [query, setQuery] = useState("");
  const term = query.trim().toLocaleLowerCase(lang);
  const rows = services.filter((service) => `${service.port} ${service.process} ${service.framework ?? ""}`.toLocaleLowerCase(lang).includes(term));
  return <>
    <PageHeader title={t("services")} description={t("servicesDesc")} actions={<>
      <IconButton icon={RefreshCw} label={t("refresh")} disabled={demo || pending} onClick={onRefresh}/>
      <Button icon={Plus} onClick={() => actions.onNew()} disabled={demo}>{t("manualPort")}</Button>
    </>}/>
    {lead}
    <div className="work-tools"><label className="search-field"><Search size={15}/><input aria-label={t("sortPort")} placeholder={t("sortPort")}
      value={query} onChange={(event) => setQuery(event.target.value)}/></label>
      <span className="scan-note"><ScanLine size={14}/>{t("local")}</span>
    </div>
    {failure && <Banner>{failure}</Banner>}
    {pending && !services.length ? <div className="skeleton-list" aria-busy>{[1, 2, 3].map((item) => <div className="skeleton" key={item}/>)}</div>
      : rows.length ? <div role="list" className="service-list">{rows.map((service) =>
        <div role="listitem" className="discovered-service" key={service.port}>
          <WebsiteThumbnail tone="preview"><TechIcon service={service}/></WebsiteThumbnail>
          <div className="discovered-identity"><strong>{service.framework ?? service.process ?? "HTTP"}</strong>
            <small>{service.process} · <span className="mono">PID {service.pid}</span>
              {service.hint === "heuristic" && <span className="estimate">{t("frameworkGuess")}</span>}</small></div>
          <code>127.0.0.1:{service.port}</code>
          <span className="service-state"><Badge state="online">{d.reachable}</Badge></span>
          <IconButton icon={ArrowUpRight} label={d.browseLocal} onClick={() => actions.onLocal(service.port)} disabled={demo}/>
          <Button className={spotlightPort === service.port ? "hosting-spotlight" : quickPort === service.port ? "quick-focus" : ""}
            tone={quickPort === service.port || spotlightPort === service.port ? "primary" : "ghost"}
            icon={Plus} onClick={() => actions.onNew(service.port)} disabled={demo || activePorts.includes(service.port)}>{t("publish")}</Button>
        </div>,
      )}</div> : <div className="lined-empty"><Empty icon={Terminal} title={term ? t("noMatches") : t(scanEnabled ? "noServices" : "noScan")}
        description={term ? undefined : t(scanEnabled ? "noServicesDesc" : "noScanDesc")}
        action={!term && <Button icon={ScanLine} disabled={demo} onClick={onRefresh}>{t("discoverNow")}</Button>}/></div>}
    {tail}
  </>;
}

export function ProjectsPage({ t, lang, demo, projects, services, tunnels, quick, onQuickLink, onNew, onEdit, onRemove, onMember, onUnlink, onTunnel, onView }:
  Common & { projects: Project[]; services: Service[]; tunnels: Tunnel[]; onNew: () => void; onEdit: (project: Project) => void;
    quick: QuickTunnel[]; onQuickLink: (port: number) => void;
    onRemove: (project: Project) => void; onMember: (project: Project) => void; onUnlink: (project: Project, port: number) => void;
    onTunnel: (port: number, project: number) => void; onView: (project: Project) => void }) {
  const [selection, setSelection] = useState<number>();
  const project = projects.find((candidate) => candidate.id === selection) ?? projects[0];
  return <>
    <PageHeader title={t("projects")} description={t("projectsDesc")} actions={<Button tone="primary" icon={Plus} onClick={onNew} disabled={demo}>{t("newProject")}</Button>}/>
    {project ? <div className="project-workspace">
      <div className="project-index" aria-label={t("projects")}>{projects.map((item) =>
        <button key={item.id} aria-pressed={item.id === project.id} onClick={() => setSelection(item.id)}><Folder size={16}/><span>{item.name}</span><small>{item.ports.length}</small></button>,
      )}</div>
      <section className="project-detail" key={project.id}>
        <header><div className="service-tile"><Folder size={19}/></div><div><h2>{project.name}</h2>
          <button className="text-button" onClick={() => onView(project)}>{tunnels.filter((row) => row.projectId === project.id).length} {t("savedTunnels").toLocaleLowerCase(lang)} <ArrowRight size={12}/></button></div>
          <div className="project-ops"><IconButton icon={PencilLine} label={t("edit")} onClick={() => onEdit(project)} disabled={demo}/></div>
        </header>
        <div className="project-service-header"><strong>{t("savedServices")}</strong><Button icon={Plus} tone="ghost" onClick={() => onMember(project)} disabled={demo}>{t("addService")}</Button></div>
        {project.ports.map((port) => {
          const publication = quick.find((row) => row.port === port);
          return <div className="project-service" key={port}>
          <span className="row-icon"><Code2 size={15}/></span><div><strong>{services.find((service) => service.port === port)?.framework ?? `localhost:${port}`}</strong><small className="mono">127.0.0.1:{port}</small></div>
          {publication?.publicUrl
            ? <IconButton icon={Copy} label={t("copy")} onClick={() => onQuickLink(port)}/>
            : <IconButton icon={Plus} label={t("newTunnel")} disabled={demo || publication?.active} onClick={() => onTunnel(port, project.id)}/>}
          <IconButton icon={X} label={t("removeService")} disabled={demo} onClick={() => onUnlink(project, port)}/>
        </div>;})}
        {!project.ports.length && <div className="quiet">{t("noProjectServices")}</div>}
        <footer><Button tone="ghost" onClick={() => onRemove(project)} disabled={demo}>{t("remove")}</Button></footer>
      </section>
    </div> : <div className="lined-empty"><Empty icon={Boxes} title={t("emptyProjects")} description={t("emptyProjectsDesc")}
      action={<Button icon={Plus} onClick={onNew}>{t("newProject")}</Button>}/></div>}
  </>;
}

export function GatewayPage({ t, lang, demo, data, busy, onCheck }: Common & { data: Snapshot; busy: boolean; onCheck: () => void }) {
  return <>
    <PageHeader title={t("gateway")} description={data.settings.gateway.server}
      actions={<Button icon={RefreshCw} loading={busy} onClick={onCheck} disabled={demo}>{t("check")}</Button>}/>
    <div className="gateway-current"><RadioTower size={20}/><Badge state={data.health.state}>{t(data.health.state)}</Badge>
      <span className="mono">{t("sessionUptime")} · <Duration since={data.startedAt} t={t}/></span>
      {data.health.checkedAt && <small>{t("checked")} {new Date(data.health.checkedAt).toLocaleTimeString(lang)}</small>}</div>
    <div className="work-activity"><h2><ActivityIcon size={16}/>{t("activity")}</h2>
      {data.activity.length ? <ol className="events">{data.activity.map((activity, index) =>
        <li key={`${activity.at}:${index}`}><i className={`event-dot ${activity.phase}`}/><div><strong>{activity.tunnel}</strong><span>{t(activity.phase)}</span></div>
          <time dateTime={new Date(activity.at).toISOString()}>{new Date(activity.at).toLocaleTimeString(lang)}</time></li>,
      )}</ol> : <p className="quiet">{t("noActivity")}</p>}
    </div>
  </>;
}

export function ResizeHandle({ name, value, min, max, reverse, onResize }:
  { name: string; value: number; min: number; max: number; reverse?: boolean; onResize: (width: number) => void }) {
  const [gesture, setGesture] = useState<{ x: number; start: number }>();
  const bound = (width: number) => Math.min(max, Math.max(min, width));
  const step = (event: KeyboardEvent) => {
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
    event.preventDefault();
    onResize(bound(value + (event.key === "ArrowRight" ? 8 : -8) * (reverse ? -1 : 1)));
  };
  return <div className="resize-handle" role="separator" aria-orientation="vertical" aria-label={name} aria-valuenow={value} aria-valuemin={min} aria-valuemax={max}
    tabIndex={0} onKeyDown={step} onPointerDown={(event: PointerEvent<HTMLDivElement>) => {
      event.currentTarget.setPointerCapture(event.pointerId);
      setGesture({ x: event.clientX, start: value });
    }} onPointerMove={(event) => {
      if (gesture) onResize(bound(gesture.start + (event.clientX - gesture.x) * (reverse ? -1 : 1)));
    }} onPointerUp={() => setGesture(undefined)} onLostPointerCapture={() => setGesture(undefined)}/>;
}
