import { useState } from "react";
import { Activity as ActivityIcon, ArrowUpRight, Globe2, LockKeyhole, LogOut } from "lucide-react";
import type { Account, Activity, Language, Phase, Tunnel } from "./api";
import type { HostedSite } from "./hosting-dashboard";
import type { T } from "./i18n";
import { Badge, Banner, Brand, Button, Field } from "./ui";

export function Profile({ account, language, t, pending, failure, liveCount, permanentCount, activity, tunnels, sites, onDiagnostics, onSignOut }: {
  account: Account;
  language: Language;
  t: T;
  pending: boolean;
  failure: string;
  liveCount: number;
  permanentCount?: number;
  activity: Activity[];
  tunnels: Tunnel[];
  sites: HostedSite[];
  onDiagnostics: () => void;
  onSignOut: () => void;
}) {
  const ru = language === "ru";
  const admin = account.role === "admin";
  const role = admin ? (ru ? "Администратор" : "Administrator") : (ru ? "Пользователь" : "User");
  const parts = account.login.split("-").filter(Boolean);
  const initials = (parts.length > 1 ? parts.map(part => part[0]).slice(0, 2).join("") : account.login.slice(0, 2)).toUpperCase();
  const labels = new Map(tunnels.map(tunnel => [tunnel.name, tunnel.label]));
  const events: { key: string; label: string; detail: string; phase: Phase | "online"; at: number }[] =
    activity.flatMap((event, index) => {
      const label = labels.get(event.tunnel);
      return label ? [{ key: `live-${index}`, label, detail: t(event.phase), phase: event.phase, at: event.at }] : [];
    });
  for (const site of sites) {
    const activeVersion = site.versionHistory?.find(version => version.version === site.version);
    if (!activeVersion) continue;
    const at = Date.parse(activeVersion.publishedAt);
    if (Number.isFinite(at)) events.push({
      key: `static-${site.name}`, label: site.label, detail: ru ? "Опубликован" : "Published",
      phase: "online", at,
    });
  }
  events.sort((left, right) => right.at - left.at);
  const formatter = new Intl.DateTimeFormat(language, { day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

  return <section className="account-profile" aria-labelledby="profile-title">
    <header className="page-header"><h1 id="profile-title">{ru ? "Профиль" : "Profile"}</h1></header>
    <div className="profile-identity">
      <span className="profile-avatar" aria-hidden>{initials}</span>
      <div className="profile-name"><h2>{account.login}</h2><span>{role}</span></div>
      <Button icon={LogOut} onClick={onSignOut} loading={pending}>{ru ? "Выйти из аккаунта" : "Sign out"}</Button>
    </div>
    {failure && <Banner>{failure}</Banner>}
    <dl className="profile-metrics">
      <div><dt>{ru ? "Активные Live-сайты" : "Active Live sites"}</dt><dd>{liveCount}</dd></div>
      <div><dt>{ru ? "Лимит активных сайтов" : "Active website limit"}</dt><dd>{account.maxLive ?? (ru ? "Без лимита" : "Unlimited")}</dd></div>
      <div><dt>Permanent Hosting</dt><dd>{admin ? permanentCount ?? "—" : <><LockKeyhole size={15} aria-hidden/>{ru ? "Только для администратора" : "Administrators only"}</>}</dd></div>
    </dl>
    <section className="profile-activity" aria-labelledby="profile-activity-title">
      <header><h2 id="profile-activity-title">{ru ? "Последняя активность" : "Recent activity"}</h2>
        <Button tone="ghost" icon={ArrowUpRight} onClick={onDiagnostics}>{ru ? "Диагностика" : "Diagnostics"}</Button>
      </header>
      {events.length ? <ul>
        {events.slice(0, 8).map(event => <li key={event.key}>
          <div className="profile-event-title"><Globe2 size={16} aria-hidden/><strong>{event.label}</strong></div>
          <Badge state={event.phase}>{event.detail}</Badge>
          <time dateTime={new Date(event.at).toISOString()}>{formatter.format(event.at)}</time>
        </li>)}
      </ul> : <p className="profile-empty"><ActivityIcon size={18} aria-hidden/>{ru ? "Пока нет событий публикации." : "No publication activity yet."}</p>}
    </section>
    {!admin && <footer className="profile-access">
      <strong>{ru ? "Доступно в вашем аккаунте" : "Included with your account"}</strong>
      <p>{ru ? "Один активный Live-сайт, локальный предпросмотр и диагностика своих публикаций." : "One active Live site, local previews, and diagnostics for your own publications."}</p>
    </footer>}
  </section>;
}

type CredentialsFormProps = {
  language: Language;
  pending: boolean;
  failure: string;
  onSubmit: (login: string, password: string, register: boolean) => void;
  onInvite?: () => void;
};

export function AccountScreen(props: CredentialsFormProps & { onContinue?: () => void; invitationSession?: boolean }) {
  const ru = props.language === "ru";
  const title = props.invitationSession ? (ru ? "Профиль" : "Profile") : (ru ? "Вход в Relay" : "Sign in to Relay");
  return <section className="account-screen" aria-labelledby="account-title">
    <div className="account-card">
      <header className="account-heading"><Brand/><h1 id="account-title">{title}</h1></header>
      {props.invitationSession && <p className="dim">{ru ? "Сейчас вы подключены по приглашению пилота." : "You are connected with a pilot invitation."}</p>}
      <AccountForm {...props}/>
      {props.onContinue && <Button tone="ghost" onClick={props.onContinue} disabled={props.pending}>
        {ru ? "Продолжить по сохранённому приглашению" : "Continue with your saved invitation"}
      </Button>}
    </div>
  </section>;
}

export function AccountForm({ language, pending, failure, onSubmit, onInvite }: CredentialsFormProps) {
  const [register, setRegister] = useState(false);
  const ru = language === "ru";
  return <form className="form dialog-form account-form" onSubmit={(event) => {
    event.preventDefault();
    if (pending) return;
    const form = new FormData(event.currentTarget);
    onSubmit(String(form.get("login") ?? ""), String(form.get("password") ?? ""), register);
  }}>
    <Field label={ru ? "Логин" : "Login"}><input name="login" autoComplete="username" disabled={pending} required
      minLength={register ? 3 : undefined} maxLength={32} autoCapitalize="none" spellCheck={false}/></Field>
    <Field label={ru ? "Пароль" : "Password"}><input key={String(register)} name="password" type="password" disabled={pending}
      autoComplete={register ? "new-password" : "current-password"} required minLength={register ? 12 : undefined} maxLength={256}/></Field>
    {register && <p className="dim">{ru ? "Логин из 3–32 латинских букв, цифр или дефисов. Пароль от 12 символов." : "Use 3–32 Latin letters, digits or hyphens for the login and at least 12 characters for the password."}</p>}
    {failure && <Banner>{failure}</Banner>}
    <div className="dialog-actions">
      <Button type="button" onClick={() => setRegister(!register)} disabled={pending}>
        {register ? (ru ? "Уже есть аккаунт" : "I have an account") : (ru ? "Регистрация" : "Register")}
      </Button>
      <Button type="submit" tone="primary" loading={pending}>{register ? (ru ? "Создать аккаунт" : "Create account") : (ru ? "Войти" : "Sign in")}</Button>
    </div>
    {!register && onInvite && <Button type="button" tone="ghost" onClick={onInvite} disabled={pending}>
      {ru ? "Войти по приглашению пилота" : "Use a pilot invitation"}
    </Button>}
  </form>;
}
