import { useEffect, useState } from "react";
import { Activity as ActivityIcon, ArrowUpRight, Globe2, LockKeyhole, LogOut } from "lucide-react";
import { api } from "./api";
import type { Account, Activity, Language, Phase, Tunnel } from "./api";
import type { HostedSite } from "./hosting-dashboard";
import { describe } from "./i18n";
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
  const displayName = account.username || account.login || account.email || "User";
  const parts = displayName.split(/[\s-]+/).filter(Boolean);
  const initials = (parts.length > 1 ? parts.map(part => part[0]).slice(0, 2).join("") : displayName.slice(0, 2)).toUpperCase();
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
      <div className="profile-name">
        <h2>{displayName}</h2>
        {account.email && <p className="profile-email">{account.email}</p>}
        <span>{role}</span>
      </div>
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

type AuthStep = "login" | "login-verify" | "register" | "register-verify" | "reset-request" | "reset-confirm";

type CredentialsFormProps = {
  language: Language;
  pending: boolean;
  failure: string;
  onComplete: (task: () => Promise<void>) => void;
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

export function AccountForm({ language, pending, failure, onComplete, onInvite }: CredentialsFormProps) {
  const ru = language === "ru";
  const [step, setStep] = useState<AuthStep>("login");
  const [email, setEmail] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [challengeToken, setChallengeToken] = useState("");
  const [cooldown, setCooldown] = useState(0);
  const [busy, setBusy] = useState(false);
  const [localFailure, setLocalFailure] = useState("");
  const [notice, setNotice] = useState("");

  useEffect(() => {
    if (cooldown <= 0) return;
    const timer = window.setInterval(() => {
      setCooldown(prev => (prev > 1 ? prev - 1 : 0));
    }, 1000);
    return () => window.clearInterval(timer);
  }, [cooldown]);

  const disabled = pending || busy;
  const shownFailure = localFailure || failure;

  function goTo(next: AuthStep, keepNotice = false) {
    setStep(next);
    setLocalFailure("");
    if (!keepNotice) setNotice("");
    setCode("");
    if (next === "login" || next === "register") {
      setChallengeToken("");
      setNewPassword("");
    }
  }

  async function runStep(task: () => Promise<void>, onError?: (raw: string) => boolean) {
    setBusy(true);
    setLocalFailure("");
    setNotice("");
    try {
      await task();
    } catch (error: unknown) {
      const raw = String(error);
      if (onError && onError(raw)) return;
      setLocalFailure(describe(error, language));
    } finally {
      setBusy(false);
    }
  }

  function handleSubmit(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (disabled) return;
    const normalizedEmail = email.trim();
    const trimmedCode = code.trim();

    switch (step) {
      case "login":
        void runStep(async () => {
          const reply = await api.accountLogin(normalizedEmail, password);
          setEmail(normalizedEmail);
          setChallengeToken(reply.challengeToken);
          setCooldown(reply.cooldownSeconds || 60);
          setCode("");
          setStep("login-verify");
        }, (raw) => {
          if (raw === "emailNotVerified") {
            setEmail(normalizedEmail);
            setCode("");
            setStep("register-verify");
            setNotice(ru ? "Почта ещё не подтверждена. Введите код из письма или отправьте его повторно." : "Email is not verified yet. Enter the code from your email or request a new one.");
            return true;
          }
          return false;
        });
        break;

      case "login-verify":
        setLocalFailure("");
        setNotice("");
        onComplete(() => api.accountLoginVerify(challengeToken, trimmedCode));
        break;

      case "register":
        void runStep(async () => {
          const reply = await api.accountRegister(normalizedEmail, username.trim(), password);
          setEmail(normalizedEmail);
          setCooldown(reply.cooldownSeconds || 60);
          setCode("");
          setStep("register-verify");
        });
        break;

      case "register-verify":
        setLocalFailure("");
        setNotice("");
        onComplete(() => api.accountRegisterVerify(normalizedEmail, trimmedCode));
        break;

      case "reset-request":
        void runStep(async () => {
          const reply = await api.accountPasswordResetRequest(normalizedEmail);
          setEmail(normalizedEmail);
          setCooldown(reply.cooldownSeconds || 60);
          setCode("");
          setNewPassword("");
          setStep("reset-confirm");
        });
        break;

      case "reset-confirm":
        void runStep(async () => {
          await api.accountPasswordResetConfirm(normalizedEmail, trimmedCode, newPassword);
          setPassword("");
          setNewPassword("");
          setCode("");
          setStep("login");
          setNotice(ru ? "Пароль обновлён. Войдите с новым паролем." : "Password updated. Sign in with your new password.");
        });
        break;
    }
  }

  function handleResend() {
    if (disabled || cooldown > 0) return;
    const normalizedEmail = email.trim();
    if (step === "register-verify") {
      void runStep(async () => {
        const reply = await api.accountRegisterResend(normalizedEmail);
        setCooldown(reply.cooldownSeconds || 60);
        setNotice(ru ? "Новый код отправлен на почту." : "A new code has been sent to your email.");
      });
    } else if (step === "login-verify") {
      if (!password) {
        goTo("login");
        return;
      }
      void runStep(async () => {
        const reply = await api.accountLogin(normalizedEmail, password);
        setChallengeToken(reply.challengeToken);
        setCooldown(reply.cooldownSeconds || 60);
        setNotice(ru ? "Новый код подтверждения входа отправлен." : "A new sign-in code has been sent.");
      });
    } else if (step === "reset-confirm") {
      void runStep(async () => {
        const reply = await api.accountPasswordResetRequest(normalizedEmail);
        setCooldown(reply.cooldownSeconds || 60);
        setNotice(ru ? "Если аккаунт существует, новый код отправлен." : "If the account exists, a new code has been sent.");
      });
    }
  }

  const resendLabel = cooldown > 0
    ? (ru ? `Отправить код повторно (${cooldown} с)` : `Resend code (${cooldown}s)`)
    : (ru ? "Отправить код повторно" : "Resend code");

  return <form className="form dialog-form account-form" onSubmit={handleSubmit}>
    {notice && <p className="account-notice" role="status">{notice}</p>}

    {step === "login" && <>
      <Field label="Email">
        <input name="email" type="email" value={email} onChange={e => setEmail(e.target.value)}
          autoComplete="email" disabled={disabled} required maxLength={254} autoCapitalize="none" spellCheck={false}/>
      </Field>
      <Field label={ru ? "Пароль" : "Password"}>
        <input name="password" type="password" value={password} onChange={e => setPassword(e.target.value)}
          autoComplete="current-password" disabled={disabled} required maxLength={256}/>
      </Field>
      {shownFailure && <Banner>{shownFailure}</Banner>}
      <div className="dialog-actions">
        <Button type="button" onClick={() => goTo("register")} disabled={disabled}>
          {ru ? "Регистрация" : "Register"}
        </Button>
        <Button type="submit" tone="primary" loading={disabled}>{ru ? "Войти" : "Sign in"}</Button>
      </div>
      <div className="account-links">
        <Button type="button" tone="ghost" onClick={() => goTo("reset-request")} disabled={disabled}>
          {ru ? "Забыли пароль?" : "Forgot password?"}
        </Button>
        {onInvite && <Button type="button" tone="ghost" onClick={onInvite} disabled={disabled}>
          {ru ? "Войти по приглашению пилота" : "Use a pilot invitation"}
        </Button>}
      </div>
    </>}

    {step === "login-verify" && <>
      <p className="dim">
        {ru
          ? `Мы отправили 6-значный код подтверждения входа на ${email}.`
          : `We sent a 6-digit sign-in code to ${email}.`}
      </p>
      <Field label={ru ? "Код из письма" : "Verification code"}>
        <input name="code" inputMode="numeric" pattern="[0-9]{6}" maxLength={6} value={code}
          onChange={e => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
          autoComplete="one-time-code" disabled={disabled} required placeholder="000000"/>
      </Field>
      {shownFailure && <Banner>{shownFailure}</Banner>}
      <div className="dialog-actions">
        <Button type="button" onClick={() => goTo("login")} disabled={disabled}>
          {ru ? "Назад" : "Back"}
        </Button>
        <Button type="submit" tone="primary" loading={disabled}>{ru ? "Подтвердить вход" : "Verify sign in"}</Button>
      </div>
      <div className="account-links">
        <Button type="button" tone="ghost" onClick={handleResend} disabled={disabled || cooldown > 0}>
          {resendLabel}
        </Button>
      </div>
    </>}

    {step === "register" && <>
      <Field label="Email">
        <input name="email" type="email" value={email} onChange={e => setEmail(e.target.value)}
          autoComplete="email" disabled={disabled} required maxLength={254} autoCapitalize="none" spellCheck={false}/>
      </Field>
      <Field label={ru ? "Имя пользователя" : "Username"}>
        <input name="username" value={username} onChange={e => setUsername(e.target.value)}
          autoComplete="username" disabled={disabled} required minLength={3} maxLength={32}/>
      </Field>
      <Field label={ru ? "Пароль" : "Password"}>
        <input name="password" type="password" value={password} onChange={e => setPassword(e.target.value)}
          autoComplete="new-password" disabled={disabled} required minLength={12} maxLength={256}/>
      </Field>
      <p className="dim">
        {ru
          ? "Имя пользователя от 3 до 32 символов. Пароль от 12 символов. После отправки на почту придёт 6-значный код."
          : "Use 3–32 characters for your username and at least 12 characters for the password. We will email you a 6-digit verification code."}
      </p>
      {shownFailure && <Banner>{shownFailure}</Banner>}
      <div className="dialog-actions">
        <Button type="button" onClick={() => goTo("login")} disabled={disabled}>
          {ru ? "Уже есть аккаунт" : "I have an account"}
        </Button>
        <Button type="submit" tone="primary" loading={disabled}>{ru ? "Создать аккаунт" : "Create account"}</Button>
      </div>
    </>}

    {step === "register-verify" && <>
      <p className="dim">
        {ru
          ? `Мы отправили 6-значный код подтверждения на ${email}. Введите его для завершения регистрации.`
          : `We sent a 6-digit verification code to ${email}. Enter it to finish registration.`}
      </p>
      <Field label={ru ? "Код из письма" : "Verification code"}>
        <input name="code" inputMode="numeric" pattern="[0-9]{6}" maxLength={6} value={code}
          onChange={e => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
          autoComplete="one-time-code" disabled={disabled} required placeholder="000000"/>
      </Field>
      {shownFailure && <Banner>{shownFailure}</Banner>}
      <div className="dialog-actions">
        <Button type="button" onClick={() => goTo("register")} disabled={disabled}>
          {ru ? "Назад" : "Back"}
        </Button>
        <Button type="submit" tone="primary" loading={disabled}>{ru ? "Подтвердить почту" : "Verify email"}</Button>
      </div>
      <div className="account-links">
        <Button type="button" tone="ghost" onClick={handleResend} disabled={disabled || cooldown > 0}>
          {resendLabel}
        </Button>
      </div>
    </>}

    {step === "reset-request" && <>
      <p className="dim">
        {ru
          ? "Введите email аккаунта — мы отправим 6-значный код для сброса пароля."
          : "Enter your account email and we will send a 6-digit password reset code."}
      </p>
      <Field label="Email">
        <input name="email" type="email" value={email} onChange={e => setEmail(e.target.value)}
          autoComplete="email" disabled={disabled} required maxLength={254} autoCapitalize="none" spellCheck={false}/>
      </Field>
      {shownFailure && <Banner>{shownFailure}</Banner>}
      <div className="dialog-actions">
        <Button type="button" onClick={() => goTo("login")} disabled={disabled}>
          {ru ? "Назад ко входу" : "Back to sign in"}
        </Button>
        <Button type="submit" tone="primary" loading={disabled}>{ru ? "Отправить код" : "Send code"}</Button>
      </div>
    </>}

    {step === "reset-confirm" && <>
      <p className="dim">
        {ru
          ? `Если аккаунт ${email} существует, мы отправили на него 6-значный код. Введите код и новый пароль.`
          : `If an account exists for ${email}, we sent a 6-digit code. Enter the code and your new password.`}
      </p>
      <Field label={ru ? "Код из письма" : "Verification code"}>
        <input name="code" inputMode="numeric" pattern="[0-9]{6}" maxLength={6} value={code}
          onChange={e => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
          autoComplete="one-time-code" disabled={disabled} required placeholder="000000"/>
      </Field>
      <Field label={ru ? "Новый пароль" : "New password"}>
        <input name="newPassword" type="password" value={newPassword} onChange={e => setNewPassword(e.target.value)}
          autoComplete="new-password" disabled={disabled} required minLength={12} maxLength={256}/>
      </Field>
      {shownFailure && <Banner>{shownFailure}</Banner>}
      <div className="dialog-actions">
        <Button type="button" onClick={() => goTo("login")} disabled={disabled}>
          {ru ? "Назад ко входу" : "Back to sign in"}
        </Button>
        <Button type="submit" tone="primary" loading={disabled}>{ru ? "Сменить пароль" : "Update password"}</Button>
      </div>
      <div className="account-links">
        <Button type="button" tone="ghost" onClick={handleResend} disabled={disabled || cooldown > 0}>
          {resendLabel}
        </Button>
      </div>
    </>}
  </form>;
}
