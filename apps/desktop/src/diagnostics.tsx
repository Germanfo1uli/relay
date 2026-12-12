import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, ChevronDown, Globe2, Monitor, RadioTower, RefreshCw } from "lucide-react";
import { activePhase, api } from "./api";
import type { AccountTunnel, Health, Language, Phase, Snapshot, Tunnel } from "./api";
import type { HostedSite } from "./hosting-dashboard";
import { describe } from "./i18n";
import type { T } from "./i18n";
import { providerLabel, quickMessage, quickText } from "./quick-ui";
import { Badge, Button, Duration, IconButton, PageHeader } from "./ui";
import { getHost } from "./views";
import "./diagnostics.css";

const labels = {
  ru: {
    cloudStatus: "Шлюз не настроен", setup: "Настроить шлюз", running: "Активные публикации",
    attention: "Требуют внимания", sites: "Опубликованные сайты", site: "Сайт", state: "Состояние",
    localHttp: "Локальный HTTP", endpoint: "Адрес", noSites: "Пока нет опубликованных сайтов",
    responseMissing: "Нет ответа", testing: "Проверяем…", testFailed: "Проверка недоступна",
    hosted: "Размещён", blocked: "Отключён", warning: "Есть предупреждение", sitesError: "Не удалось получить список сайтов",
    checkedLocally: "Последняя локальная проверка", ms: "мс", publicHttp: "Публичный HTTP",
  },
  en: {
    cloudStatus: "Gateway not configured", setup: "Set up Gateway", running: "Active publications",
    attention: "Need attention", sites: "Published sites", site: "Website", state: "Status",
    localHttp: "Local HTTP", endpoint: "Address", noSites: "No published sites yet",
    responseMissing: "No response", testing: "Checking…", testFailed: "Check unavailable",
    hosted: "Hosted", blocked: "Disabled", warning: "Warning", sitesError: "Could not load websites",
    checkedLocally: "Last local check", ms: "ms", publicHttp: "Public HTTP",
  },
};

type DiagnosticsProps = {
  t: T; lang: Language; data: Snapshot; hostedSites: HostedSite[]; loadingSites: boolean; sitesError: boolean;
  remoteTunnels: AccountTunnel[]; onOpenRemote: (name: string) => void;
  enabled: boolean; busy: boolean; onSetup: () => void; onRefresh: () => void;
  onOpenTunnel: (tunnel: Tunnel) => void; onOpenQuick: (port: number) => void; onOpenHosted: (site: HostedSite) => void;
};

type Publication = {
  key: string; title: string; port?: number; mode: string; kind: "live" | "permanent";
  active: boolean; phase: Phase | Health["state"] | "neutral"; state: string; warning?: string;
  since?: number; url?: string | null; onOpen?: () => void; publicStatus?: number | null;
};

const quickPhase = {
  published: "connected", warning: "connecting", checking: "connecting",
  connecting: "connecting", reconnecting: "reconnecting", stopping: "stopping",
  offline: "offline", error: "error", stopped: "stopped",
} as const;

export function DiagnosticsPage({ t, lang, data, hostedSites, loadingSites, sitesError, remoteTunnels, onOpenRemote, enabled, busy,
  onSetup, onRefresh, onOpenTunnel, onOpenQuick, onOpenHosted }: DiagnosticsProps) {
  const d = labels[lang];
  const q = quickText(lang);
  const knownProjects = new Map(data.projects.map(project => [project.id, project.name]));
  const configured = Boolean(data.settings.gateway.server);
  const timeFormatter = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", second: "2-digit" });

  const remoteNames = new Set(remoteTunnels.map(tunnel => tunnel.name));
  const publishedTunnels = data.tunnels.filter(tunnel => !remoteNames.has(tunnel.name) && (tunnel.published || tunnel.status.publicUrl));
  const publications: Publication[] = publishedTunnels.map(tunnel => ({
    key: `live-${tunnel.id}`, title: tunnel.label, port: tunnel.port,
    mode: tunnel.projectId ? knownProjects.get(tunnel.projectId) ?? "Live Hosting" : "Live Hosting",
    kind: "live", active: activePhase(tunnel.status.phase), phase: tunnel.status.phase,
    state: t(tunnel.status.phase), warning: tunnel.status.code ? describe(tunnel.status.code, lang) : undefined,
    since: tunnel.status.connectedAt ?? undefined, url: tunnel.status.publicUrl, onOpen: () => onOpenTunnel(tunnel),
  }));
  publications.push(...data.quick.filter(run => run.published).map((run): Publication => ({
    key: `quick-${run.port}`, title: q.title, port: run.port,
    mode: providerLabel(run.provider), kind: "live", active: run.active, phase: quickPhase[run.status],
    state: run.status === "warning" ? d.warning : q[run.status],
    warning: run.code ? quickMessage(run.code, run.port, lang) || describe(run.code, lang) : undefined,
    since: run.active ? run.startedAt : undefined, url: run.publicUrl, onOpen: () => onOpenQuick(run.port),
    publicStatus: run.httpStatus,
  })));
  publications.push(...remoteTunnels.map((site): Publication => ({
    key: `remote-${site.name}`, title: getHost(site.url), mode: "Live Hosting", kind: "live",
    active: site.active, phase: site.active ? "connected" : "stopped",
    state: site.disabled ? lang === "ru" ? "Выключен" : "Disabled" : t(site.active ? "connected" : "stopped"), url: site.url,
    onOpen: site.active ? () => onOpenRemote(site.name) : undefined,
  })));
  publications.push(...hostedSites.map((site): Publication => ({
    key: `static-${site.name}`, title: site.label, mode: "Permanent Hosting", kind: "permanent",
    active: !site.blocked, phase: site.blocked ? "offline" : "neutral",
    state: site.blocked ? d.blocked : d.hosted, url: site.url,
    onOpen: site.blocked ? undefined : () => onOpenHosted(site),
  })));
  const ports = [...new Set(publications.flatMap(site => site.active && site.port ? [site.port] : []))].sort((a, b) => a - b);
  const origins = useQuery({
    queryKey: ["diagnostic-origins", ports], queryFn: api.originHealth,
    enabled: enabled && ports.length > 0, staleTime: 8000, refetchInterval: 15000, retry: false,
  });
  const probes = new Map((origins.isError ? [] : origins.data ?? []).map(probe => [probe.port, probe]));
  const originFor = (site: Publication) => site.active && site.port ? probes.get(site.port) : undefined;
  const activeCount = publications.filter(site => site.active).length;
  const needsAttention = (site: Publication) => {
    const probe = originFor(site);
    return site.phase === "offline" || site.phase === "error" || Boolean(site.warning) ||
      site.phase === "reconnecting" || (probe !== undefined && (probe.status === null || probe.status >= 500));
  };
  publications.sort((a, b) => Number(needsAttention(b)) - Number(needsAttention(a)));
  const attentionCount = publications.filter(needsAttention).length;
  const lastProbe = Math.max(0, ...publications.map(site => originFor(site)?.checkedAt ?? 0));
  const tunnelLabels = new Map(publishedTunnels.map(tunnel => [tunnel.name, tunnel.label]));
  const activity = data.activity.filter(event => tunnelLabels.has(event.tunnel));
  const refresh = () => {
    onRefresh();
    if (ports.length > 0) void origins.refetch();
  };

  return <div className="diagnostics">
    <PageHeader title={t("overview")} actions={<Button icon={RefreshCw} onClick={refresh}
      loading={busy} disabled={!enabled}>{t("refresh")}</Button>}/>
    <div className="diagnostic-summary">
      <section className="diagnostic-gateway" aria-label={t("gateway")}>
        <span className="metric-icon"><RadioTower aria-hidden size={19}/></span>
        <div><h2>{data.settings.managedGateway ? "Relay Cloud" : t("gateway")}</h2>
          {configured && !data.settings.managedGateway && <span className="diagnostic-host mono" title={data.settings.gateway.server}>{getHost(data.settings.gateway.server)}</span>}
          <div className="diagnostic-gateway-meta">
            <Badge state={data.health.state}>{configured ? t(data.health.state) : d.cloudStatus}</Badge>
            {data.health.checkedAt && <time dateTime={new Date(data.health.checkedAt).toISOString()}>
              {t("checked")} {timeFormatter.format(data.health.checkedAt)}</time>}
          </div>
          {data.health.code && <small className="diagnostic-warning">{describe(data.health.code, lang)}</small>}
        </div>
        {!configured && enabled && <Button onClick={onSetup}>{d.setup}</Button>}
      </section>
      <dl className="diagnostic-tally diagnostic-running"><dt>{d.running}</dt><dd>{activeCount}</dd></dl>
      <dl className="diagnostic-tally diagnostic-attention" data-attention={attentionCount > 0}><dt>{d.attention}</dt><dd>{attentionCount}</dd></dl>
    </div>

    <section aria-labelledby="diagnostic-servers">
      <div className="diagnostic-heading"><h2 id="diagnostic-servers">{d.sites}</h2>
        {lastProbe > 0 && <span>{d.checkedLocally} <time dateTime={new Date(lastProbe).toISOString()}>{timeFormatter.format(lastProbe)}</time></span>}
      </div>
      {sitesError && <p className="diagnostic-site-error" role="status">{d.sitesError}</p>}
      {publications.length ? <div className="diagnostic-list">
        <div className="diagnostic-grid diagnostic-columns" aria-hidden="true">
          <span>{d.site}</span><span>{d.state}</span><span>{d.localHttp}</span><span>{d.endpoint}</span>
        </div>
        <ul aria-label={d.sites}>{publications.map(server => {
          const probe = originFor(server);
          const publicHost = server.url && getHost(server.url);
          const originText = probe?.status ? `HTTP ${probe.status}` : probe ? d.responseMissing
            : server.active && server.port && origins.isError ? d.testFailed
              : server.active && server.port && origins.isFetching ? d.testing : "—";
          return <li className="diagnostic-grid diagnostic-server" key={server.key}>
            <div className="diagnostic-identity">
              <span className={`website-thumbnail ${server.kind}`}>{server.kind === "permanent" ? <Globe2 aria-hidden size={18}/> : <Monitor aria-hidden size={18}/>}</span>
              <div><strong>{server.title}</strong>
                <span>{[server.port ? `localhost:${server.port}` : null, server.mode || null].filter(Boolean).join(" · ")}</span>
              </div>
            </div>
            <div className="diagnostic-cell"><span className="diagnostic-mobile-label">{d.state}</span>
              <Badge state={server.phase}>{server.state}</Badge>
              {server.since && <small><Duration since={server.since} t={t}/></small>}
              {server.warning && <small className="diagnostic-warning">{server.warning}</small>}
            </div>
            <div className="diagnostic-cell"><span className="diagnostic-mobile-label">{d.localHttp}</span>
              <span className={`diagnostic-http${probe && (probe.status === null || probe.status >= 500) ? " diagnostic-warning" : ""}`}>{originText}</span>
              {probe?.responseMs != null && <small>{probe.responseMs} {d.ms}</small>}
            </div>
            <div className="diagnostic-cell"><span className="diagnostic-mobile-label">{d.endpoint}</span>
              {publicHost ? <div className="diagnostic-link">
                <span className="mono" title={server.url ?? undefined}>{publicHost}</span>
                {enabled && server.onOpen && <IconButton icon={ArrowUpRight} label={`${t("open")} ${server.title}`} onClick={server.onOpen}/>}
              </div> : <span className="diagnostic-http">—</span>}
              {server.publicStatus && <small>{d.publicHttp} {server.publicStatus}</small>}
            </div>
          </li>;
        })}</ul>
      </div> : !sitesError && <div className="diagnostic-empty" role="status"><Globe2 aria-hidden size={19}/>{loadingSites ? d.testing : d.noSites}</div>}
    </section>

    {activity.length > 0 && <details className="diagnostic-activity">
      <summary><span>{t("activity")}</span><ChevronDown aria-hidden size={16}/></summary>
      <ol aria-label={t("activity")}>{activity.map((event, index) => <li key={`${event.at}:${index}`}>
        <Badge state={event.phase}>{t(event.phase)}</Badge>
        <div><strong>{tunnelLabels.get(event.tunnel)}</strong>{event.code && <small>{describe(event.code, lang)}</small>}</div>
        <time dateTime={new Date(event.at).toISOString()}>{timeFormatter.format(event.at)}</time>
      </li>)}</ol>
    </details>}
  </div>;
}
