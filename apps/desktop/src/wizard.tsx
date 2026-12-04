import { useState } from "react";
import { ArrowLeft, ArrowRight, Check, ChevronRight, Fingerprint, HardDrive, KeyRound, RadioTower, Terminal } from "lucide-react";
import { api, desktop, emptyGateway, registerDevice } from "./api";
import type { Gateway, Language, Service, Settings, Tunnel } from "./api";
import { design } from "./design";
import { describe } from "./i18n";
import type { T } from "./i18n";
import { Badge, Banner, Brand, Button, Field, GatewayFields } from "./ui";
import { Route } from "./route";

type Step = "mode" | "gateway" | "verify" | "device" | "first";
type Props = {
  t: T; lang: Language; settings: Settings; services: Service[]; tunnels: Tunnel[];
  refresh: () => Promise<unknown>; onBegin: () => void; onFinish: (id?: number) => void; onGuide: () => void; onDemo: () => void;
};

export function Wizard({ t, lang, settings, services, tunnels, refresh, onBegin, onFinish, onGuide, onDemo }: Props) {
  const d = design(lang);
  const [step, setStep] = useState<Step | "welcome">("welcome");
  const [gateway, setGateway] = useState<Gateway>(emptyGateway);
  const [local, setLocal] = useState(false);
  const [busy, setBusy] = useState(false);
  const [verified, setVerified] = useState(false);
  const [error, setError] = useState("");
  const [name, setName] = useState("");
  const [registered, setRegistered] = useState(false);
  const [port, setPort] = useState(0);
  const [servicePort, setServicePort] = useState("");
  const [label, setLabel] = useState("");
  const [published, setPublished] = useState<number>();
  const tunnel = tunnels.find((candidate) => candidate.id === published);
  const list: Step[] = ["mode", "gateway", "verify", "device", "first"];
  const index = step === "welcome" ? -1 : list.indexOf(step);
  const headings = { mode: d.mode, gateway: d.gatewaySetup, verify: d.verify, device: d.device, first: d.first };
  const hints = { mode: d.modeDesc, gateway: d.gatewaySetupDesc, verify: d.verifyDesc, device: d.deviceDesc, first: d.firstDesc };

  async function run(task: () => Promise<void>) {
    setError(""); setBusy(true);
    try { await task(); } catch (reason) { setError(describe(reason, lang)); } finally { setBusy(false); }
  }
  function move(next: Step | "welcome") { setStep(next); setError(""); }
  function verify() {
    void run(async () => {
      const result = await api.check(gateway);
      if (result.state !== "online") throw result.code;
      setVerified(true);
    });
  }
  if (step === "welcome") return <section className="welcome-scene">
    <div className="welcome-brand"><Brand/><strong>Relay</strong></div>
    <h1>{d.welcomeTitle}</h1>
    <p>{d.welcomeDesc}</p>
    <Route lang={lang} phase="example" illustrated/>
    <div className="welcome-actions">
      <Button tone="primary" icon={ArrowRight} onClick={() => { onBegin(); move("mode"); }} disabled={!desktop}>{d.getStarted}</Button>
      <Button tone="ghost" onClick={onDemo}>{d.explore}<ChevronRight size={14}/></Button>
    </div>
    {!desktop && <small>{t("browserPreview")}</small>}
  </section>;

  return <section className="wizard">
    <div className="wizard-progress" role="progressbar" aria-label={t("setupTitle")} aria-valuenow={index + 1} aria-valuemin={1} aria-valuemax={5}>
      {list.map((part, i) => <span key={part} className={i <= index ? "reached" : ""}/>)}
    </div>
    <form className="wizard-form" key={step} onSubmit={(event) => {
      event.preventDefault();
      if (step === "mode") move("gateway");
      if (step === "gateway") { move("verify"); setVerified(false); verify(); }
      if (step === "verify" && verified) {
        void run(async () => {
          await api.saveSettings({ ...settings, gateway });
          await refresh();
          move("device");
        });
      }
      if (step === "device" && registered) move("first");
      if (step === "first" && !published) {
        void run(async () => {
          const existing = tunnels.find((candidate) => candidate.name === name);
          const id = await api.saveTunnel({ id: existing?.id ?? null, name, label: label.trim() || name, port, projectId: existing?.projectId ?? null });
          await api.start(id);
          setPublished(id);
          await refresh();
        });
      }
      if (step === "first" && published) onFinish(published);
    }}>
      <header className="wizard-heading"><h1>{step === "first" && tunnel?.status.phase === "connected" ? d.ready : headings[step]}</h1><p>{hints[step]}</p></header>
      <div className="wizard-fields">
        {step === "mode" && <div className="mode-options">
          {([{ value: false, icon: RadioTower, title: d.selfHosted, body: d.selfDesc }, { value: true, icon: HardDrive, title: d.localMode, body: d.localDesc }]).map(({ value, icon: Icon, title, body }) =>
            <button type="button" className={local === value ? "mode-option selected" : "mode-option"} aria-pressed={local === value} key={title}
              onClick={() => { setLocal(value); setGateway((current) => ({ ...current, resolveLoopback: value })); }}>
              <span className="mode-icon"><Icon size={19}/></span><span><strong>{title}</strong><small>{body}</small></span><span className="mode-radio"/>
            </button>)}
        </div>}
        {step === "gateway" && <><GatewayFields t={t} value={gateway} onChange={setGateway} expanded={local}/>{local && <small className="wizard-help">{t("localLoopbackDesc")}</small>}</>}
        {step === "verify" && <>
          <Route lang={lang} phase={verified ? "verified" : busy ? "connecting" : error ? "error" : "stopped"} gateway={gateway.server}/>
          {verified && <div className="wizard-status"><Check size={17}/>{d.verifyOk}</div>}
          {!verified && !busy && <Button onClick={verify}>{t("check")}</Button>}
        </>}
        {step === "device" && <>
          <Field label={t("slug")} hint={t("slugHelp")}><input maxLength={63} spellCheck={false} required value={name} placeholder="portfolio"
            onChange={(event) => { setName(event.target.value.trim()); setRegistered(false); }}/></Field>
          <div className="device-scope"><Fingerprint size={19}/><span>{t("tokenDesc")}</span></div>
          <Button icon={registered ? Check : KeyRound} disabled={!name || registered} loading={busy} onClick={() => {
            void run(async () => { const accepted = await registerDevice(name); setRegistered(accepted); });
          }}>{registered ? d.deviceReady : d.deviceKey}</Button>
        </>}
        {step === "first" && (!published ? <>
          <div className="wizard-row"><Field label={d.useDetected}><select value={servicePort} onChange={(event) => {
            setServicePort(event.target.value);
            setPort(Number(event.target.value));
            const candidate = services.find((service) => service.port === Number(event.target.value));
            if (candidate && !label) setLabel(candidate.framework || candidate.process);
          }}><option value="">{d.manual}</option>{services.map((service) => <option value={service.port} key={service.port}>{service.framework || service.process} · {service.port}</option>)}</select></Field>
          <Field label={t("port")}><input type="number" min={1} max={65535} value={port || ""} required placeholder="3000"
            onChange={(event) => { setPort(Number(event.target.value)); setServicePort(""); }}/></Field></div>
          <Route lang={lang} phase="stopped" port={port || undefined} gateway={gateway.server}/>
          <Banner tone="warn">{t("publicWarning")}</Banner>
        </> : <>
          <Route lang={lang} phase={tunnel?.status.phase ?? "connecting"} port={port} gateway={gateway.server} url={tunnel?.status.publicUrl}/>
          <div className="wizard-status"><Badge state={tunnel?.status.phase ?? "connecting"}>{t(tunnel?.status.phase ?? "connecting")}</Badge>
            {tunnel?.status.publicUrl && <span className="mono">{tunnel.status.publicUrl}</span>}</div>
          {tunnel?.status.code && <Banner>{describe(tunnel.status.code, lang)}</Banner>}
          {tunnel?.status.phase === "error" && <Button icon={Terminal} onClick={() => setPublished(undefined)}>{d.back}</Button>}
        </>)}
        {error && <Banner>{error}</Banner>}
      </div>
      <footer className="wizard-footer">
        <Button tone="ghost" icon={ArrowLeft} disabled={busy || !!published} onClick={() => move(list[index - 1] ?? "welcome")}>{d.back}</Button>
        <div>
          {step === "gateway" && <Button tone="ghost" onClick={onGuide}>{t("help")}</Button>}
          {step === "device" && <Button tone="ghost" onClick={() => onFinish()}>{d.later}</Button>}
          <Button type="submit" tone="primary" icon={ArrowRight} loading={busy} disabled={step === "verify" && !verified || step === "device" && !registered}>
            {step === "first" ? published ? d.leave : t("publish") : d.next}
          </Button>
        </div>
      </footer>
    </form>
  </section>;
}
