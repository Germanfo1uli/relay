import { useEffect, useState } from "react";
import { ArrowUpRight, CircleHelp, Cloud, Copy, QrCode, RefreshCw, Share2, Square } from "lucide-react";
import type { Language, Provider, QuickTunnel, Service } from "./api";
import type { T } from "./i18n";
import { Badge, Banner, Button, IconButton } from "./ui";

export function quickText(lang: Language) {
  return lang === "ru" ? {
    title: "Быстрая публикация", selfHosted: "Свой Gateway", provider: "Cloudflare · localhost.run · Pinggy",
    managedConnect: "Войти по приглашению", managedConnected: "Повторно войти по приглашению",
    managedTitle: "Публикация через свой Gateway",
    note: "Relay проверит, какой провайдер доступен, прежде чем попросить подтверждение.",
    providerLabel: "Провайдер", recommended: "рекомендуется", unavailable: "проверка не прошла",
    retryProvider: "Выбрать провайдера", preflight: "Проверяем доступность провайдеров…", noProvider: "Проверка соединений не подтвердила доступность. Попробуйте другую сеть или выберите провайдера вручную.",
    requestHeaders: "Заголовки запроса", responseHeaders: "Заголовки ответа",
    share: "Поделиться ссылкой", expiresSoon: "Ссылка скоро истечёт", minutes: "мин.",
    consentWarning: "Любой, у кого есть ссылка, сможет открыть этот сайт через выбранного провайдера. Публикуйте только то, чем готовы поделиться.",
    port: "Порт локального сайта", link: "Публичная ссылка", verify: "Проверить сайт", stop: "Остановить",
    checking: "Проверяем загрузку", published: "Опубликован", warning: "Опубликован с предупреждениями", limited: "Проверка по HTML. API и браузерные сценарии проверяются отдельно.", connecting: "Подключаем провайдера", reconnecting: "Переподключение",
    offline: "Сайт недоступен", error: "Ошибка публикации", stopping: "Останавливаем", stopped: "Остановлен",
    unpublished: "Сайт ответил по HTTPS с ошибкой", external: "Проверка из независимой сети не выполнена",
    verified: "Сайт ответил через публичный HTTPS", active: "Быстрые публикации", inspector: "Запросы к сайту",
    trafficNote: "Здесь показаны реальные HTTP-запросы. Время измеряется до заголовков ответа.",
    query: "Поиск по методу, пути или статусу", noTraffic: "Откройте ссылку, чтобы здесь появился запрос.",
    clear: "Очистить", pause: "Пауза", resume: "Продолжить", diagnostic: "Проверка Relay",
    tour: "Как опубликовать сайт", skip: "Пропустить", back: "Назад", next: "Продолжить", finish: "Готово",
    intro: "Relay даёт временную ссылку на сайт, который работает на вашем компьютере.",
    find: "Запустите проект и обновите список. Если сайт уже запущен, выберите его ниже.",
    publish: "Нажмите «Опубликовать» у выбранного сайта. Relay проверит, что тот отвечает по HTTPS.",
    copy: "Скопируйте рабочую ссылку. Её можно отправить человеку в другой сети.",
    check: "Откройте ссылку в браузере или нажмите «Проверить сайт».",
    inspect: "В запросах видны метод, путь, статус и время ответа локального приложения.",
    finishNote: "Остановите публикацию, чтобы закрыть доступ. Пока ссылка нужна, оставьте компьютер и сайт включёнными.",
  } : {
    title: "Quick Publish", selfHosted: "Your Gateway", provider: "Cloudflare · localhost.run · Pinggy",
    managedConnect: "Sign in with invitation", managedConnected: "Renew invitation sign-in",
    managedTitle: "Publish through your Gateway",
    note: "Relay checks which providers are reachable before asking for confirmation.",
    providerLabel: "Provider", recommended: "recommended", unavailable: "check failed",
    retryProvider: "Choose provider", preflight: "Checking provider connections…", noProvider: "The connection checks did not confirm availability. Try another network or select a provider manually.",
    requestHeaders: "Request headers", responseHeaders: "Response headers",
    share: "Share link", expiresSoon: "Link expires soon", minutes: "min",
    consentWarning: "Anyone with the link can open this site through the selected provider. Publish only what you intend to share.",
    port: "Local website port", link: "Public link", verify: "Check website", stop: "Stop publishing",
    checking: "Checking website", published: "Published", warning: "Published with warnings", limited: "HTML-based check. API calls and browser behavior need a separate check.", connecting: "Connecting to provider", reconnecting: "Reconnecting",
    offline: "Website unavailable", error: "Publishing failed", stopping: "Stopping", stopped: "Stopped",
    unpublished: "The website answered over HTTPS with an error", external: "Independent network check unavailable",
    verified: "The site responded through its public HTTPS link", active: "Quick publications", inspector: "Website requests",
    trafficNote: "These are real HTTP requests. Time is measured to the response headers.",
    query: "Find a method, path or status", noTraffic: "Open the public link to see a request here.",
    clear: "Clear", pause: "Pause", resume: "Resume", diagnostic: "Relay check",
    tour: "Publish your first site", skip: "Skip", back: "Back", next: "Continue", finish: "Done",
    intro: "Relay gives you a temporary link to a site running on your computer.",
    find: "Start your project and refresh the list. If the site is already running, select it below.",
    publish: "Click Publish next to the selected site. Relay will check that the site responds over HTTPS.",
    copy: "Copy your working link. You can send it to someone on another network.",
    check: "Open the link in your browser or click Check website.",
    inspect: "Website requests show the method, path, status and response time of your local app.",
    finishNote: "Stop publishing to close access. Keep your computer and site on for as long as you need the link.",
  };
}

export function providerLabel(provider: Provider) {
  return { cloudflare: "Cloudflare", pinggy: "Pinggy", "localhost-run": "localhost.run" }[provider];
}

export function providerTerms(provider: Provider, lang: Language) {
  return lang === "ru" ? {
    cloudflare: "Временный адрес, без гарантии доступности и без SSE.",
    pinggy: "До 60 минут. При первом открытии браузер покажет страницу Pinggy.",
    "localhost-run": "Временный адрес может измениться. Бесплатный тариф использует общий канал.",
  }[provider] : {
    cloudflare: "Temporary address, no uptime guarantee or SSE.",
    pinggy: "Up to 60 minutes. A first-time browser visitor sees the Pinggy screen.",
    "localhost-run": "The temporary address may rotate. The free tier shares bandwidth.",
  }[provider];
}

export function quickMessage(code: string | null, port: number, lang: Language) {
  const local = lang === "ru";
  switch (code) {
    case "partialPage": return local ? "Часть ресурсов не загрузилась или вернулась с неверным типом данных. Откройте ссылку и проверьте запросы в браузере." : "Some resources failed to load or returned the wrong content type. Open the link and check the browser requests.";
    case "edgeDNS": return local ? "DNS не смог найти узлы Cloudflare." : "DNS could not find the Cloudflare edge.";
    case "edgeTLS": return local ? "Cloudflare Edge не подтвердил TLS-соединение." : "The TLS connection to Cloudflare Edge failed.";
    case "originUnavailable": return local ? "Туннель доступен. Локальный сайт перестал отвечать." : "The tunnel responded. The local website did not.";
    case "originTimeout": return local ? "Локальный сайт слишком долго отвечает." : "The local website took too long to respond.";
    case "sshUnavailable": return local ? "Провайдер не отвечает. Проверьте сеть или выберите другой сервис." : "The provider did not respond. Check your connection or choose a different service.";
    case "sshHostKey": return local ? "Не удалось подтвердить ключ провайдера. Выберите другой сервис." : "The provider key could not be verified. Choose a different service.";
    case "sshSession": return local ? "Провайдер не создал туннель. Попробуйте другой сервис." : "The provider did not create the tunnel. Try another service.";
    case "providerBusy": return local ? "У этого провайдера уже работает публикация. Остановите её или выберите другой сервис." : "This provider already has an active publication. Stop it or choose another service.";
    case "addressChanged": return local ? "Адрес изменился. Relay проверяет новую ссылку." : "The address changed. Relay is checking the new link.";
    case "providerExpired": return local ? "Время публикации истекло. При необходимости опубликуйте сайт снова." : "The publication expired. Publish again if you still need a link.";
    case "localUnavailable": return local
      ? `Сайт не отвечает. Запустите его на порту ${port}.` : `The site did not respond. Start it on port ${port}.`;
    case "quickMissing":
    case "quickVersion": return local
      ? "Не удалось запустить встроенный cloudflared. Установите Relay из актуального DMG."
      : "The bundled cloudflared could not run. Reinstall Relay from the current DMG.";
    case "publicDNS": return local ? "Публичный адрес ещё не разрешается в DNS. Повторите проверку позже." : "The public hostname does not resolve yet. Try again shortly.";
    case "quickProviderUnavailable":
    case "publicUnavailable": return local
      ? "Публичный адрес не доставил проверочный запрос. Попробуйте ещё раз или выберите другого провайдера."
      : "The public route did not deliver the check. Try again or choose another provider.";
    case "edgeUnavailable": return local
      ? "Cloudflare Edge не ответил. Проверьте исходящее соединение Cloudflare на порту 7844."
      : "Cloudflare Edge did not respond. Check outbound Cloudflare access on port 7844.";
    case "quickExited": return local
      ? "Процесс Cloudflare завершился. Опубликуйте сайт заново, чтобы получить новую ссылку."
      : "Cloudflare stopped. Publish the site again to get a new link.";
    case "quickStart": return local
      ? "Не удалось открыть локальное соединение. Попробуйте опубликовать сайт ещё раз."
      : "Relay could not open the local connection. Try publishing again.";
    case "websiteStatus": return "";
    case "managedUnauthorized": return local
      ? "Требуется действительное приглашение. Войдите в настройках Gateway."
      : "A valid invitation is required. Sign in from Gateway settings.";
    case "managedNotEnabled": return local
      ? "На этом Gateway нет управляемой регистрации. Проверьте адрес у его владельца."
      : "Managed enrollment is unavailable on this Gateway. Check the address with its operator.";
    case "managedUnavailable": return local
      ? "Панель управления Gateway не отвечает. Проверьте соединение и состояние сервера."
      : "The Gateway control plane did not respond. Check the connection and server status.";
    case "localhostRedirect": return local
      ? "Сайт перенаправляет посетителя на localhost. Проверьте базовый URL проекта и используйте относительные адреса."
      : "The site redirects visitors to localhost. Check the project's base URL and use relative addresses.";
    default: return "";
  }
}

export type Tour = { step: number; port: number; copied: boolean; checkedFrom: number | null };
const tourKey = "relay.quick-tour.v1";
export const newTour: Tour = { step: 0, port: 0, copied: false, checkedFrom: null };

export function readTour(): Tour {
  try {
    const saved: Partial<Tour> = JSON.parse(localStorage.getItem(tourKey) ?? "{}");
    const step = saved.step;
    if (step === -1) return { ...newTour, step };
    const port = saved.port;
    // A previous process cannot prove that a new session is published.
    if (typeof step === "number" && step > 0) {
      return { ...newTour, step: step >= 2 ? 2 : 1, port: typeof port === "number" ? port : 0 };
    }
  } catch { /* The guide works in-memory when storage is unavailable. */ }
  return newTour;
}

export function saveTour(tour: Tour) {
  try { localStorage.setItem(tourKey, JSON.stringify(tour)); } catch { /* Storage is optional. */ }
}

export function QuickCoach({ lang, tour, services, tunnels, onChange }: {
  lang: Language; tour: Tour; services: Service[]; tunnels: QuickTunnel[]; onChange: (tour: Tour) => void;
}) {
  if (tour.step < 0) return null;
  const q = quickText(lang);
  const target = tunnels.find((tunnel) => tunnel.port === tour.port);
  const messages = [q.intro, q.find, q.publish, q.copy, q.check, q.inspect, q.finishNote];
  const allowed = [true, services.length > 0, Boolean(target?.publicUrl), tour.copied,
    tour.checkedFrom !== null && (target?.checks ?? 0) > tour.checkedFrom && Boolean(target?.publicUrl),
    target?.traffic.some((row) => !row.diagnostic), target?.status === "stopped"][tour.step];
  return <section className="quick-coach" aria-label={q.tour}>
    <CircleHelp size={18}/><div>
      <header><strong>{q.tour}</strong><span aria-label={`${tour.step + 1} / 7`}>{tour.step + 1} / 7</span></header>
      <p>{messages[tour.step]}</p>
      <div className="quick-actions">
        <Button tone="ghost" onClick={() => onChange({ ...tour, step: -1 })}>{q.skip}</Button>
        {tour.step > 0 && <Button tone="ghost" onClick={() => onChange({ ...tour, step: tour.step - 1 })}>{q.back}</Button>}
        <Button disabled={!allowed} onClick={() => onChange({ ...tour,
          port: tour.step === 1 ? services[0]?.port ?? 0 : tour.port,
          step: tour.step === 6 ? -1 : tour.step + 1,
        })}>{tour.step === 6 ? q.finish : q.next}</Button>
      </div>
    </div>
  </section>;
}

export type QuickActions = {
  onRetry: (port: number) => void;
  onLink: (port: number, action: "copy" | "open") => void;
  onCheck: (port: number) => void;
  onStop: (port: number) => void;
  onQR: (url: string) => void;
  onRecord: (port: number, action: "clear" | "pause" | "resume") => void;
};

export function QuickProviderInfo({ lang, onProvider }: { lang: Language; onProvider: () => void }) {
  const q = quickText(lang);
  return <section className="quick-provider">
    <div className="service-tile"><Cloud size={17}/></div>
    <div><h2>{q.title}</h2><p>{q.provider} · {q.note}</p></div>
    <Button tone="ghost" onClick={onProvider}>{q.selfHosted}</Button>
  </section>;
}

export function QuickPublications({ lang, t, tunnels, actions, tour }: {
  lang: Language; t: T; tunnels: QuickTunnel[]; actions: QuickActions; tour: Tour;
}) {
  if (!tunnels.length) return null;
  const q = quickText(lang);
  return <section className="quick-publications" aria-label={q.active}>{tunnels.map((tunnel) =>
    <QuickCard key={tunnel.port} lang={lang} t={t} tunnel={tunnel} actions={actions}
      highlight={tour.port === tunnel.port ? tour.step : -1}/>)}</section>;
}

function QuickCard({ lang, t, tunnel, actions, highlight }: {
  lang: Language; t: T; tunnel: QuickTunnel; actions: QuickActions; highlight: number;
}) {
  const q = quickText(lang);
  const { port, status, code, httpStatus, publicUrl } = tunnel;
  const problem = tunnel.provider !== "cloudflare" && code === "publicUnavailable"
    ? quickMessage("sshUnavailable", port, lang) : quickMessage(code, port, lang);
  const [clock, setClock] = useState(Date.now);
  useEffect(() => {
    if (!tunnel.active) return;
    const timer = window.setInterval(() => setClock(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [tunnel.active]);
  const remaining = tunnel.active && tunnel.expiresAt ? Math.max(0, Math.ceil((tunnel.expiresAt - clock) / 60000)) : null;
  const badge = status === "published" ? "online"
    : status === "error" || status === "offline" ? "offline"
    : status === "stopped" ? "stopped" : "connecting";
  return <article className="quick-publication">
    <header>
      <strong>localhost:{port} · {providerLabel(tunnel.provider)}</strong><span role="status"><Badge state={badge}>{q[status]}</Badge></span>
    </header>
    {publicUrl && <div className={`quick-link-row ${highlight === 3 ? "quick-focus" : ""}`}>
      <code title={publicUrl}>{publicUrl}</code>
      <IconButton icon={Copy} label={t("copy")} onClick={() => actions.onLink(port, "copy")}/>
      <IconButton icon={ArrowUpRight} label={t("open")} onClick={() => actions.onLink(port, "open")}/>
      {typeof navigator.share === "function" && <IconButton icon={Share2} label={q.share} onClick={() => {
        void navigator.share({ url: publicUrl }).catch(() => undefined);
      }}/>}
      <IconButton icon={QrCode} label={t("qr")} onClick={() => actions.onQR(publicUrl)}/>
    </div>}
    {(status === "connecting" || status === "checking") && <small>{Math.max(0, Math.floor((clock - tunnel.startedAt) / 1000))} s</small>}
    {remaining !== null && <small>{remaining} {q.minutes}{remaining <= 5 && ` · ${q.expiresSoon}`}</small>}
    {problem && <Banner tone={status === "reconnecting" ? "warn" : "error"}>{problem}</Banner>}
    {status === "error" && !tunnel.active && <div className="quick-actions"><Button tone="ghost" onClick={() => actions.onRetry(port)}>{q.retryProvider}</Button></div>}
    {httpStatus && <p className="quick-evidence">{publicUrl ? q.verified : q.unpublished} · HTTP {httpStatus}. {q.external}.</p>}
    {publicUrl && <p className="quick-evidence">{tunnel.health && `${tunnel.health.checked - tunnel.health.failed}/${tunnel.health.checked} · `}{q.limited}</p>}
    {tunnel.active && <div className="quick-actions">
      <Button icon={RefreshCw} className={highlight === 4 ? "quick-focus" : ""} disabled={status === "connecting" || status === "checking" || status === "stopping"} onClick={() => actions.onCheck(port)}>{q.verify}</Button>
      <Button icon={Square} className={highlight === 6 ? "quick-focus" : ""} tone="ghost" disabled={status === "stopping"} onClick={() => actions.onStop(port)}>{q.stop}</Button>
    </div>}
    {(publicUrl || tunnel.traffic.length > 0) && <TrafficList key={highlight === 5 ? "guide" : "normal"} lang={lang} tunnel={tunnel} actions={actions} guided={highlight === 5}/>}
  </article>;
}

function TrafficList({ lang, tunnel, actions, guided }: {
  lang: Language; tunnel: QuickTunnel; actions: QuickActions; guided: boolean;
}) {
  const q = quickText(lang);
  const [query, setQuery] = useState("");
  const term = query.trim().toLowerCase();
  const events = tunnel.traffic.filter((row) => `${row.method} ${row.path} ${row.status}`.toLowerCase().includes(term));
  return <details className={`quick-traffic ${guided ? "quick-focus" : ""}`} open={guided || undefined}>
    <summary>{q.inspector}</summary>
    <p>{q.trafficNote}</p>
    <div className="quick-actions">
      <input aria-label={q.query} placeholder={q.query} value={query} onChange={(event) => setQuery(event.target.value)}/>
      <Button tone="ghost" onClick={() => actions.onRecord(tunnel.port, tunnel.paused ? "resume" : "pause")}>{tunnel.paused ? q.resume : q.pause}</Button>
      <Button tone="ghost" onClick={() => actions.onRecord(tunnel.port, "clear")}>{q.clear}</Button>
    </div>
    {events.length ? <ul aria-label={q.inspector}>{events.map((request, index) =>
      <li key={`${request.atMs}-${index}`}><code>{request.method}</code><code title={request.path}>{request.path}</code>
        <span>{request.status}</span><small>{request.elapsedMs} ms</small>
        <small>{request.bytes >= 0 ? `${request.bytes} B` : "—"}</small>
        <time dateTime={new Date(request.atMs).toISOString()}>{new Date(request.atMs).toLocaleTimeString(lang)}</time>
        {request.diagnostic && <small>{q.diagnostic}</small>}
        {request.requestHeaders && <TrafficHeaders title={q.requestHeaders} headers={request.requestHeaders}/>}
        {request.responseHeaders && <TrafficHeaders title={q.responseHeaders} headers={request.responseHeaders}/>}
      </li>,
    )}</ul> : <p>{term ? "—" : q.noTraffic}</p>}
  </details>;
}

function TrafficHeaders({ title, headers }: { title: string; headers: Record<string, string> }) {
  return <details className="traffic-headers">
    <summary>{title}</summary>
    <dl>{Object.entries(headers).map(([name, value]) => <div key={name}><dt>{name}</dt><dd>{value}</dd></div>)}</dl>
  </details>;
}
