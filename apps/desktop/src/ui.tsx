import { useEffect, useId, useRef, useState } from "react";
import type { ButtonHTMLAttributes, ReactNode } from "react";
import { ArrowUpRight, CircleAlert, LoaderCircle, RadioTower, X } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { Gateway, Phase } from "./api";
import type { T } from "./i18n";

export function Brand({ small = false }: { small?: boolean }) {
  return <div className={small ? "brandmark small" : "brandmark"} aria-hidden>
    <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round">
      <path d="M4 16h4l3-8h4m-2 8h3l3-8h1"/><circle cx="4" cy="16" r="1.25"/><circle cx="20" cy="8" r="1.25"/>
    </svg>
  </div>;
}

export function Button({ icon: Icon, tone = "secondary", loading, children, className = "", ...props }:
  ButtonHTMLAttributes<HTMLButtonElement> & { icon?: LucideIcon; tone?: "primary" | "secondary" | "ghost" | "danger"; loading?: boolean }) {
  return <button type="button" className={`button ${tone} ${className}`} {...props} disabled={props.disabled || loading}
    aria-busy={loading || undefined}>
    {loading ? <LoaderCircle className="spin" size={15}/> : Icon && <Icon size={15} strokeWidth={1.8}/>}
    {children}
  </button>;
}

export function IconButton({ icon: Icon, label, ...props }:
  ButtonHTMLAttributes<HTMLButtonElement> & { icon: LucideIcon; label: string }) {
  return <button type="button" className="icon-button" title={label} aria-label={label} {...props}><Icon size={16} strokeWidth={1.8}/></button>;
}

export function Badge({ state, children }: { state: Phase | "online" | "offline" | "unchecked" | "neutral"; children: ReactNode }) {
  return <span className={`badge ${state}`}><i aria-hidden/>{children}</span>;
}

export function PageHeader({ title, description, actions }: { title: string; description?: string; actions?: ReactNode }) {
  return <header className="page-header"><div><h1>{title}</h1>{description && <p>{description}</p>}</div><div className="page-actions">{actions}</div></header>;
}

export function Empty({ icon: Icon = RadioTower, title, description, action }: { icon?: LucideIcon; title: string; description?: string; action?: ReactNode }) {
  return <div className="empty"><div className="empty-glyph"><Icon size={20} strokeWidth={1.6}/></div>
    <h3>{title}</h3>{description && <p>{description}</p>}{action}</div>;
}

export function Banner({ children, tone = "error" }: { children: ReactNode; tone?: "error" | "warn" | "info" }) {
  return <div className={`banner ${tone}`} role={tone === "error" ? "alert" : "status"}><CircleAlert size={16}/><div>{children}</div></div>;
}

export function Dialog({ title, closeLabel, onClose, wide, sheet, palette, children }: { title: string; closeLabel: string; onClose: () => void; wide?: boolean; sheet?: boolean; palette?: boolean; children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  useEffect(() => {
    const element = ref.current;
    element?.showModal();
    element?.querySelector<HTMLElement>("input:not([type=hidden]):not(:disabled)")?.focus();
    return () => { if (element?.open) element.close(); };
  }, []);
  return <dialog ref={ref} className={`dialog ${wide ? "wide" : ""} ${sheet ? "native-sheet" : ""} ${palette ? "palette-dialog" : ""}`} aria-labelledby={titleId}
    onCancel={(event) => { event.preventDefault(); onClose(); }}
    onClick={(event) => { if (event.target === event.currentTarget) onClose(); }}>
    <div className="dialog-content">
      <header className="dialog-header"><h2 id={titleId}>{title}</h2><IconButton icon={X} label={closeLabel} onClick={onClose}/></header>
      {children}
    </div>
  </dialog>;
}

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return <label className="field"><span>{label}</span>{children}{hint && <small>{hint}</small>}</label>;
}

export function Toggle({ title, description, checked, onChange, disabled }: { title: string; description?: string; checked: boolean; onChange: (value: boolean) => void; disabled?: boolean }) {
  return <label className="toggle-row"><span><strong>{title}</strong>{description && <small>{description}</small>}</span>
    <input className="toggle" type="checkbox" checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)}/></label>;
}

export function GatewayFields({ t, value, onChange, disabled, expanded }: { t: T; value: Gateway; onChange: (value: Gateway) => void; disabled?: boolean; expanded?: boolean }) {
  return <>
    <Field label={t("server")}><input type="url" required autoComplete="url" spellCheck={false} placeholder="https://control.example.com"
      value={value.server} disabled={disabled} onChange={(event) => onChange({ ...value, server: event.target.value })}/></Field>
    <details className="advanced" open={expanded || undefined}>
      <summary>{t("advanced")}</summary><div>
        <Field label={t("caFile")} hint={t("caHint")}><input type="text" spellCheck={false} autoComplete="off" placeholder="/path/to/relay-ca.pem"
          value={value.caFile} disabled={disabled} onChange={(event) => onChange({ ...value, caFile: event.target.value })}/></Field>
        <Toggle title={t("localLoopback")} description={t("localLoopbackDesc")} checked={value.resolveLoopback} disabled={disabled}
          onChange={(checked) => onChange({ ...value, resolveLoopback: checked })}/>
      </div>
    </details>
  </>;
}

export function Duration({ since, t }: { since: number; t: T }) {
  const [stamp, setStamp] = useState(Date.now);
  useEffect(() => {
    const id = window.setInterval(() => { if (!document.hidden) setStamp(Date.now()); }, 15000);
    return () => window.clearInterval(id);
  }, []);
  const seconds = Math.max(0, Math.floor((stamp - since) / 1000));
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds / 60) % 60;
  return <>{hours ? `${hours}${t("durationH")} ${minutes}${t("durationM")}` : minutes ? `${minutes}${t("durationM")}` : `${seconds}${t("durationS")}`}</>;
}

export function QRCode({ url, t }: { url: string; t: T }) {
  const [src, setSrc] = useState("");
  useEffect(() => {
    let current = true;
    void import("qrcode").then(({ toDataURL }) => toDataURL(url, { width: 220, margin: 3, errorCorrectionLevel: "M" }))
      .then((source) => { if (current) setSrc(source); }).catch(() => { if (current) setSrc("error"); });
    return () => { current = false; };
  }, [url]);
  return <div className="qr-display">
    {src === "error" ? <Banner>{t("runActionFailed")}</Banner> : src
      ? <img src={src} alt={t("qr")} width={220} height={220}/> : <div className="qr-placeholder skeleton"/>}
    <p>{t("qrDesc")}</p><div className="qr-url mono"><ArrowUpRight size={14}/>{url}</div>
  </div>;
}
