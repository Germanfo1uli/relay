import { ArrowDownToLine, ArrowRight, ArrowUpRight, Boxes, ChevronRight, CircleHelp, Cloud, Copy, Globe2, LayoutGrid, List, LockKeyhole, Monitor, MoreHorizontal, Plus, Rocket } from "lucide-react";
import { useState } from "react";
import type { ComponentType, MouseEvent, ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { invoke } from "@tauri-apps/api/core";
import { Badge, Banner, Button, IconButton } from "./ui";
import type { Health, Language, Tunnel } from "./api";
import type { T } from "./i18n";
import { macDesktop } from "./platform";
import { getHost } from "./views";

export type HostingMode = "live" | "preview" | "permanent";
export type HostedSite = {
  existingExport?: boolean; available?: boolean; name: string; label: string; url: string; version: string; versions: string[];
  spa: boolean; blocked?: boolean; versionHistory?: { version: string; publishedAt: string }[];
};
export type StaticIntent = "domains" | "update" | "versions" | "delete";
export const modes = [
  { id: "live", label: "Live Hosting", icon: Monitor },
  { id: "preview", label: "Optimized Preview", icon: Boxes },
  { id: "permanent", label: "Permanent Hosting", icon: ArrowDownToLine },
] as const;

export function useHostedSites(enabled: boolean, owner = "") {
  return useQuery({
    queryKey: ["hosted-sites", owner],
    queryFn: () => invoke<HostedSite[]>("hosting_action", { input: { action: "list" } }),
    enabled,
    staleTime: 15_000,
    retry: false,
  });
}

export function usePreviewStatus(enabled: boolean, polling = false) {
  return useQuery({
    queryKey: ["preview-status"],
    queryFn: () => invoke<{ status: string; port: number; code: string; existingExport?: boolean }>("preview_status"),
    enabled,
    refetchInterval: polling ? 850 : 4000,
    retry: false,
  });
}

function modeHelp(mode: HostingMode, ru: boolean) {
  const machine = macDesktop ? "this Mac" : "your computer";
  switch (mode) {
    case "live": return ru ? "Поделитесь сайтом, который уже запущен. Для доступа компьютер должен оставаться включённым." : `Share a site that’s already running. Keep ${machine} on while the link is in use.`;
    case "preview": return ru ? "Соберите проект и проверьте готовую версию по ссылке." : "Build your project locally and share a preview of the result.";
    case "permanent": return ru ? "Выберите папку проекта или готовую сборку. Статический сайт останется доступен после выключения компьютера." : `Choose a project folder or a ready build. A static site stays online when ${machine} is off.`;
  }
}

export function HostingModeCards({ language, onSelect, allowPermanent = true }: { language: Language; onSelect?: (mode: HostingMode) => void; allowPermanent?: boolean }) {
  return <div className="hosting-mode-cards">
    {modes.map(({ id, label, icon: Icon }) => {
      const locked = !allowPermanent && id === "permanent";
      const content = <><span className="metric-icon">{locked ? <LockKeyhole size={19}/> : <Icon size={19} strokeWidth={1.65}/>}</span>
        <strong>{label}</strong><span>{locked ? permanentAccess(language) : modeHelp(id, language === "ru")}</span>
        {onSelect && !locked && <ChevronRight className="mode-arrow" size={18}/>}</>;
      return onSelect ? <button className={`mode-card ${id}`} key={id} aria-label={locked ? undefined : label}
        data-locked={locked || undefined} aria-haspopup={locked ? "dialog" : undefined} onClick={() => onSelect(id)}>{content}</button>
        : <div className={`mode-card ${id}`} data-locked={locked || undefined} key={id}>{content}</div>;
    })}
  </div>;
}

export function PublicationSteps({ language, current }: { language: Language; current: number }) {
  const ru = language === "ru";
  const labels = ru ? ["Режим", "Проект", "Адрес", "Публикация", "Результат"] : ["Mode", "Project", "Address", "Publish", "Result"];
  return <ol className="publication-steps" aria-label={ru ? "Этапы публикации" : "Publication steps"}>
    {labels.map((step, index) => <li key={step} data-completed={index < current}
      aria-current={index === current ? "step" : undefined}>{step}</li>)}
  </ol>;
}

export function PublicationWizard({ language, onSelect, allowPermanent }: { language: Language; onSelect: (mode: HostingMode) => void; allowPermanent: boolean }) {
  return <div className="dialog-form publication-wizard">
    <PublicationSteps language={language} current={0}/>
    <HostingModeCards language={language} onSelect={onSelect} allowPermanent={allowPermanent}/>
  </div>;
}

export function WebsiteThumbnail({ tone, children }: { tone: "live" | "preview" | "permanent"; children?: ReactNode }) {
  return <span className={`website-thumbnail ${tone}`} aria-hidden="true">{children ?? <Globe2 size={18} strokeWidth={1.6}/>}</span>;
}

export type Website = {
  key: string; title: string; url?: string | null; updated?: string | number;
  tone: "live" | "permanent"; state: "online" | "offline" | "unchecked"; label: string;
  open?: () => void; copy?: () => void; menu?: (event: MouseEvent<HTMLButtonElement>) => void;
};

function WebsiteRow({ site, t, language }: { site: Website; t: T; language: Language }) {
  return <li className="website-row">
    <WebsiteThumbnail tone={site.tone}/>
    <div className="website-identity">
      <strong title={site.title}>{site.title}</strong>
      {site.url && <span title={site.url}>{getHost(site.url)}</span>}
    </div>
    <div className="website-type"><span>{site.tone === "live" ? "Live Hosting" : "Permanent Hosting"}</span>
      {site.updated && <time dateTime={new Date(site.updated).toISOString()}>
        {new Intl.DateTimeFormat(language, { month: "short", day: "numeric" }).format(new Date(site.updated))}
      </time>}
    </div>
    <Badge state={site.state}>{site.label}</Badge>
    <div className="website-actions">
      {site.open && <IconButton icon={ArrowUpRight} label={t("open")} onClick={site.open}/>}
      {site.copy && <IconButton icon={Copy} label={t("copy")} onClick={site.copy}/>}
      {site.menu && <IconButton icon={MoreHorizontal} label={t("menu")} onClick={site.menu}/>}
    </div>
  </li>;
}

export function PublishedCollection({ sites, t, language, loading, failure, emptyAction, permanentOnly }: {
  sites: Website[]; t: T; language: Language; loading?: boolean; failure?: string; emptyAction?: ReactNode; permanentOnly?: boolean;
}) {
  const ru = language === "ru";
  const [grid, setGrid] = useState(false);
  return <section className="website-list" aria-labelledby="websites-heading">
    <header className="collection-heading">
      <h2 id="websites-heading">{permanentOnly ? "Permanent Hosting" : ru ? "Ваши сайты" : "Your websites"}</h2>
      {sites.length > 1 && <div className="view-switch">
        <IconButton icon={List} label={ru ? "Список" : "List"} aria-pressed={!grid} onClick={() => setGrid(false)}/>
        <IconButton icon={LayoutGrid} label={ru ? "Сетка" : "Grid"} aria-pressed={grid} onClick={() => setGrid(true)}/>
      </div>}
    </header>
    {failure && <Banner>{failure}</Banner>}
    {loading && <div className="skeleton-list website-skeleton" aria-label={ru ? "Загрузка сайтов" : "Loading websites"} aria-busy>
      <div className="skeleton"/><div className="skeleton"/>
    </div>}
    {!loading && !failure && !sites.length && <div className="website-empty">
      <span className="metric-icon"><Globe2 size={20}/></span>
      <div><h3>{permanentOnly ? ru ? "Постоянных сайтов пока нет" : "No permanent sites yet"
        : ru ? "Публикаций пока нет" : "No published sites yet"}</h3>
        <p>{ru ? "Выберите локальный сайт или готовую сборку." : "Choose a local site or a build to publish."}</p>{emptyAction}</div>
    </div>}
    {sites.length > 0 && <ul className={`website-rows${grid ? " as-grid" : ""}`}>
      {sites.map(site => <WebsiteRow site={site} key={site.key} t={t} language={language}/>)}
    </ul>}
  </section>;
}

export function liveWebsite(tunnel: Tunnel, t: T, actions: Pick<Website, "open" | "copy" | "menu"> = {}): Website {
  return {
    key: `live-${tunnel.id}`, title: tunnel.label, url: tunnel.status.publicUrl, tone: "live",
    updated: tunnel.status.connectedAt ?? undefined, label: t(tunnel.status.phase),
    state: tunnel.status.phase === "connected" ? "online" : tunnel.status.phase === "error" ? "offline" : "unchecked",
    ...actions,
  };
}

function permanentAccess(language: Language) {
  return language === "ru" ? "Только для администратора" : "Administrators only";
}

function MetricCard({ tone, title, icon: Icon, count, detail, onOpen, locked }: {
  tone: HostingMode; title: string; icon: ComponentType<{ size?: number; strokeWidth?: number }>;
  count: number | undefined; detail: string; onOpen?: () => void; locked?: boolean;
}) {
  const content = <><span className="metric-label">{title}</span>
    <strong className="metric-value">{locked ? <LockKeyhole size={29} aria-hidden/> : count ?? "—"}</strong>
    <small>{detail}</small>
    <span className="metric-foot"><span className="metric-icon"><Icon size={18} strokeWidth={1.7}/></span>{onOpen && !locked && <ArrowUpRight size={17}/>}</span></>;
  return onOpen ? <button className={`metric-card ${tone}`} aria-label={locked ? undefined : title} data-locked={locked || undefined} aria-haspopup={locked ? "dialog" : undefined} onClick={onOpen}>{content}</button>
    : <div className={`metric-card ${tone}`}>{content}</div>;
}

export function Overview({ t, language, managed, health, liveCount, permanentCount, previewActive, websites,
  onConnect, onDiagnostics, onMode, onNew, loading, failure, elevated, coach, hintsActive, onHints, allowPermanent }: {
  t: T; language: Language; managed: boolean; health: Health; liveCount: number;
  permanentCount?: number; previewActive?: boolean; websites: Website[]; allowPermanent: boolean;
  onConnect?: () => void; onDiagnostics?: () => void; onMode?: (mode: HostingMode) => void; onNew?: () => void;
  loading?: boolean; failure?: string; elevated?: boolean; coach?: ReactNode; hintsActive?: boolean; onHints?: () => void;
}) {
  const ru = language === "ru";
  const availableSites = permanentCount === undefined ? liveCount : liveCount + permanentCount;
  const cloudLabel = managed ? t(health.state) : ru ? "Не подключено" : "Not connected";
  return <div className="overview">
    <header className="page-header hosting-intro">
      <div><h1>{ru ? "Обзор" : "Overview"}</h1></div>
      {onHints && <Button icon={CircleHelp} aria-pressed={hintsActive} onClick={onHints}>
        {ru ? "Подсказки" : "Hints"}
      </Button>}
    </header>
    <div className="overview-heading"><h2>Relay Cloud</h2><h2>{ru ? "Режимы хостинга" : "Hosting modes"}</h2></div>
    <div className="overview-metrics">
      <section className="cloud-card">
        <div className="cloud-card-top">
          <Badge state={health.state}>{cloudLabel}</Badge>
          <span className="metric-icon"><Cloud size={21} strokeWidth={1.65}/></span>
        </div>
        <div className="cloud-total"><strong>{availableSites}</strong><span>{permanentCount === undefined
          ? ru ? "Активные Live-сайты" : "Active Live sites"
          : ru ? "Сайты в интернете" : "Websites online"}</span></div>
        <div className="cloud-card-foot">
          <span>{managed ? health.checkedAt
            ? `${ru ? "Проверено" : "Checked"} ${new Intl.DateTimeFormat(language, { timeStyle: "short" }).format(health.checkedAt)}`
            : "" : ru ? "Аккаунт Relay" : "Relay account"}</span>
          {(!managed ? onConnect : onDiagnostics) && <Button onClick={!managed ? onConnect : onDiagnostics}>
            {managed ? ru ? "Диагностика" : "Diagnostics" : ru ? "Подключить" : "Connect"} <ArrowRight size={14}/>
          </Button>}
        </div>
      </section>
      <div className="overview-mode-grid">
        {[modes[0], modes[2], modes[1]].map(mode => <MetricCard key={mode.id} tone={mode.id} title={mode.label} icon={mode.icon} locked={mode.id === "permanent" && !allowPermanent}
          count={mode.id === "live" ? liveCount : mode.id === "permanent" ? permanentCount : previewActive === undefined ? undefined : Number(previewActive)}
          detail={mode.id === "live" ? ru ? "Активные сайты" : "Active sites"
            : mode.id === "permanent" ? !allowPermanent ? permanentAccess(language) : ru ? "Постоянные сайты" : "Hosted sites"
              : ru ? "Работающий предпросмотр" : "Running preview"}
          onOpen={onMode ? () => onMode(mode.id) : undefined}/>)}
      </div>
    </div>
    {coach}
    <div className="overview-bottom">
      <PublishedCollection sites={websites} t={t} language={language} loading={loading} failure={failure}/>
      <section className="new-publication-card">
        <span className="metric-icon"><Rocket size={22} strokeWidth={1.5}/></span>
        <h2>{ru ? "Ваш следующий сайт" : "Your next idea, online."}</h2>
        <p>{ru ? "Опубликуйте проект за несколько действий." : "Publish your website in just a few clicks."}</p>
        {onNew && <Button tone="primary" icon={Plus} className={elevated ? "hosting-spotlight" : undefined}
          onClick={onNew}>{ru ? "Новая публикация" : "New publication"}</Button>}
      </section>
    </div>
  </div>;
}
