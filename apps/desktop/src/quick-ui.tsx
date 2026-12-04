import { useState } from "react";
import { ArrowUpRight, CircleHelp, Cloud, Copy, QrCode, RefreshCw, Square } from "lucide-react";
import type { Language, QuickTunnel, Service } from "./api";
import type { T } from "./i18n";
import { Badge, Banner, Button, IconButton } from "./ui";

export function quickText(lang: Language) {
  return lang === "ru" ? {
    title: "Быстрая публикация", selfHosted: "Свой Gateway", provider: "Cloudflare Quick Tunnel",
    managedConnect: "Войти по приглашению", managedConnected: "Повторно войти по приглашению",
    managedTitle: "Публикация через свой Gateway",
    note: "Временная ссылка без аккаунта. До 200 одновременных запросов у провайдера, без SSE и гарантий доступности.",
    warning: "Любой, у кого есть ссылка, сможет открыть этот сайт через Cloudflare. Публикуйте только то, чем готовы поделиться.",
    port: "Порт локального сайта", link: "Публичная ссылка", verify: "Проверить сайт", stop: "Остановить",
    checking: "Проверяем HTTPS", published: "Опубликован", connecting: "Подключаем Cloudflare", reconnecting: "Переподключение",
    offline: "Сайт недоступен", error: "Ошибка публикации", stopping: "Останавливаем", stopped: "Остановлен",
    unpublished: "Сайт ответил по HTTPS с ошибкой", external: "Проверка из независимой сети не выполнена",
    verified: "Сайт ответил через публичный HTTPS", active: "Быстрые публикации", inspector: "Запросы к сайту",
    trafficNote: "Здесь показаны реальные HTTP-запросы. Время измеряется до заголовков ответа.",
    query: "Поиск по методу, пути или статусу", noTraffic: "Откройте ссылку, чтобы здесь появился запрос.",
    clear: "Очистить", pause: "Пауза", resume: "Продолжить", diagnostic: "Проверка Relay",
    tour: "Как опубликовать сайт", skip: "Пропустить", back: "Назад", next: "Продолжить", finish: "Готово",
    intro: "Relay даёт временную ссылку на сайт, который работает на вашем Mac.",
    find: "Запустите проект и обновите список. Если сайт уже запущен, выберите его ниже.",
    publish: "Нажмите «Опубликовать» у выбранного сайта. Relay проверит, что тот отвечает по HTTPS.",
    copy: "Скопируйте рабочую ссылку. Её можно отправить человеку в другой сети.",
    check: "Откройте ссылку в браузере или нажмите «Проверить сайт».",
    inspect: "В запросах видны метод, путь, статус и время ответа локального приложения.",
    finishNote: "Остановите публикацию, чтобы закрыть доступ. Пока ссылка нужна, оставьте Mac и сайт включёнными.",
  } : {
    title: "Quick Publish", selfHosted: "Your Gateway", provider: "Cloudflare Quick Tunnel",
    managedConnect: "Sign in with invitation", managedConnected: "Renew invitation sign-in",
    managedTitle: "Publish through your Gateway",
    note: "Temporary links with no account. Provider limit of 200 in-flight requests, with no SSE or uptime guarantee.",
    warning: "Anyone with the link can open this site through Cloudflare. Publish only what you intend to share.",
    port: "Local website port", link: "Public link", verify: "Check website", stop: "Stop publishing",
    checking: "Checking HTTPS", published: "Published", connecting: "Connecting to Cloudflare", reconnecting: "Reconnecting",
    offline: "Website unavailable", error: "Publishing failed", stopping: "Stopping", stopped: "Stopped",
    unpublished: "The website answered over HTTPS with an error", external: "Independent network check unavailable",
    verified: "The site responded through its public HTTPS link", active: "Quick publications", inspector: "Website requests",
    trafficNote: "These are real HTTP requests. Time is measured to the response headers.",
    query: "Find a method, path or status", noTraffic: "Open the public link to see a request here.",
    clear: "Clear", pause: "Pause", resume: "Resume", diagnostic: "Relay check",
    tour: "Publish your first site", skip: "Skip", back: "Back", next: "Continue", finish: "Done",
    intro: "Relay gives you a temporary link to a site running on your Mac.",
    find: "Start your project and refresh the list. If the site is already running, select it below.",
    publish: "Click Publish next to the selected site. Relay will check that the site responds over HTTPS.",
    copy: "Copy your working link. You can send it to someone on another network.",
    check: "Open the link in your browser or click Check website.",
    inspect: "Website requests show the method, path, status and response time of your local app.",
    finishNote: "Stop publishing to close access. Keep your Mac and site on for as long as you need the link.",
  };
}

export function quickMessage(code: string | null, port: number, lang: Language) {
  const local = lang === "ru";
  switch (code) {
    case "localUnavailable": return local
      ? `Сайт не отвечает. Запустите его на порту ${port}.` : `The site did not respond. Start it on port ${port}.`;
    case "quickMissing":
    case "quickVersion": return local
      ? "Не удалось запустить встроенный cloudflared. Установите Relay из актуального DMG."
      : "The bundled cloudflared could not run. Reinstall Relay from the current DMG.";
    case "quickProviderUnavailable":
    case "publicUnavailable":
    case "edgeUnavailable": return local
      ? "Cloudflare не смог доставить запрос к сайту. Проверьте интернет и исходящее соединение Cloudflare на порту 7844."
      : "Cloudflare could not reach the site. Check your internet connection and outbound Cloudflare access on port 7844.";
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
  const allowed = [true, services.length > 0, target?.status === "published", tour.copied,
    tour.checkedFrom !== null && (target?.checks ?? 0) > tour.checkedFrom && target?.status === "published",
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
  const problem = quickMessage(code, port, lang);
  const badge = status === "published" ? "online"
    : status === "error" || status === "offline" ? "offline"
    : status === "stopped" ? "stopped" : "connecting";
  return <article className="quick-publication">
    <header>
      <strong>localhost:{port}</strong><span role="status"><Badge state={badge}>{q[status]}</Badge></span>
    </header>
    {publicUrl && <div className={`quick-link-row ${highlight === 3 ? "quick-focus" : ""}`}>
      <code title={publicUrl}>{publicUrl}</code>
      <IconButton icon={Copy} label={t("copy")} onClick={() => actions.onLink(port, "copy")}/>
      <IconButton icon={ArrowUpRight} label={t("open")} onClick={() => actions.onLink(port, "open")}/>
      <IconButton icon={QrCode} label={t("qr")} onClick={() => actions.onQR(publicUrl)}/>
    </div>}
    {problem && <Banner tone={status === "reconnecting" ? "warn" : "error"}>{problem}</Banner>}
    {httpStatus && <p className="quick-evidence">{code ? q.unpublished : q.verified} · HTTP {httpStatus}. {q.external}.</p>}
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
        {request.diagnostic && <small>{q.diagnostic}</small>}</li>,
    )}</ul> : <p>{term ? "—" : q.noTraffic}</p>}
  </details>;
}
