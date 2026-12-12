import { Globe2, RefreshCw, Trash2 } from "lucide-react";
import type { AdminDomain, Language } from "./api";
import type { T } from "./i18n";
import { Badge, Banner, Button, IconButton, PageHeader } from "./ui";
import { getHost } from "./views";

export function AdminDomains({ domains, language, t, loading, failure, pending, onRefresh, onToggle, onDelete }: {
  domains: AdminDomain[];
  language: Language;
  t: T;
  loading: boolean;
  failure: string;
  pending: boolean;
  onRefresh: () => void;
  onToggle: (domain: AdminDomain) => void;
  onDelete: (domain: AdminDomain) => void;
}) {
  const ru = language === "ru";
  return <div className="admin-domains">
    <PageHeader title={ru ? "Домены" : "Domains"} actions={<Button icon={RefreshCw} loading={loading} onClick={onRefresh}>{t("refresh")}</Button>}/>
    {failure && <Banner>{failure}</Banner>}
    {[true, false].map(own => {
      const title = own ? (ru ? "Мои домены" : "My domains") : (ru ? "Домены пользователей" : "User domains");
      const rows = domains.filter(domain => domain.own === own);
      return <section className="profile-activity domain-group" aria-labelledby={own ? "own-domains" : "user-domains"} key={String(own)}>
        <header><h2 id={own ? "own-domains" : "user-domains"}>{title}</h2></header>
        {rows.length ? <ul aria-label={title}>
          {rows.map(domain => <li className="domain-row" key={`${domain.kind}-${domain.name}`}>
            <div className="profile-event-title"><Globe2 size={17} aria-hidden/><div>
              <strong>{getHost(domain.url)}</strong>
              <small>{[domain.label === domain.name ? "" : domain.label, domain.kind === "static" ? "Permanent Hosting" : "Live Hosting", own ? "" : domain.owner].filter(Boolean).join(" · ")}</small>
            </div></div>
            <Badge state={domain.active ? "online" : "offline"}>
              {domain.disabled ? (ru ? "Выключен" : "Disabled") : t(domain.active ? "online" : "stopped")}
            </Badge>
            <div className="domain-actions">
              <Button disabled={pending} onClick={() => onToggle(domain)}>
                {domain.disabled ? (ru ? "Включить доступ" : "Enable access") : (ru ? "Выключить" : "Disable")}
              </Button>
              <IconButton icon={Trash2} label={`${t("remove")} ${getHost(domain.url)}`} disabled={pending} onClick={() => onDelete(domain)}/>
            </div>
          </li>)}
        </ul> : !loading && !failure && <p className="profile-empty">{ru ? "Здесь пока нет доменов." : "No domains yet."}</p>}
      </section>;
    })}
  </div>;
}
