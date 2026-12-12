import { shortcutModifier } from "./platform";
import { useState } from "react";
import type { ReactNode } from "react";
import { Activity as ActivityIcon, Circle, FlaskConical, KeyRound, RadioTower, RefreshCw, ShieldCheck, Terminal } from "lucide-react";
import type { Health, Language, Project, Service, Settings, Theme, TunnelInput } from "./api";
import type { Gateway } from "./api";
import { design } from "./design";
import { describe } from "./i18n";
import type { T } from "./i18n";
import { Badge, Banner, Button, Field, GatewayFields, PageHeader, Toggle } from "./ui";
import { Route } from "./route";
import { quickText } from "./quick-ui";

type Common = { t: T; lang: Language; demo: boolean };

export function SettingsPage({ t, lang, demo, initial, health, pending, failure, onSave, onCheck, onErase, onDemo, onTour, onManaged, onHelp }:
  Common & { initial: Settings; health: Health; pending: boolean; failure: string; onSave: (settings: Settings) => void; onCheck: (gateway: Gateway) => void; onErase: () => void; onDemo: () => void; onTour: () => void; onManaged: () => void; onHelp: () => void }) {
  const [settings, setSettings] = useState(initial);
  const dirty = JSON.stringify(settings) !== JSON.stringify(initial);
  const update = <Key extends keyof Settings>(key: Key, value: Settings[Key]) => setSettings((state) => ({...state, [key]: value}));
  return <>
    <PageHeader title={t("settings")} description={t("settingsDesc")} actions={<>
      <Button onClick={onHelp}>{lang === "ru" ? "Справочник" : "Handbook"}</Button>
      <Button tone="primary" loading={pending} onClick={() => onSave(settings)} disabled={!dirty || demo}>{t("save")}</Button>
    </>}/>
    {failure && <Banner>{failure}</Banner>}
    <div className="settings-stack">
      <SettingsSection title={t("connection")} desc={t("connectionDesc")} icon={<RadioTower size={18}/>}>
        <div className="form"><GatewayFields t={t} value={settings.gateway} onChange={(value) => update("gateway", value)} disabled={demo}/>
          <div className="settings-check"><Button icon={RefreshCw} onClick={() => onCheck(settings.gateway)} loading={pending} disabled={!settings.gateway.server || demo}>{t("check")}</Button>
            <Badge state={health.state}>{t(health.state)}</Badge>{health.checkedAt && <span className="dim">{t("checked")} {new Date(health.checkedAt).toLocaleTimeString(lang, {hour: "2-digit", minute: "2-digit"})}</span>}</div>
          {health.state === "offline" && !failure && <Banner>{describe(health.code, lang)}</Banner>}
          {!demo && initial.gateway.server && !dirty && <Button icon={KeyRound} onClick={onManaged} disabled={pending}>
            {initial.managedGateway ? quickText(lang).managedConnected : quickText(lang).managedConnect}
          </Button>}
        </div>
      </SettingsSection>
      <SettingsSection title={t("appearance")} icon={<Circle size={17}/>}>
        <div className="settings-row"><Field label={t("displayTheme")}><select value={settings.theme} onChange={(event) => update("theme", event.target.value as Theme)}>
          <option value="dark">{t("dark")}</option><option value="light">{t("light")}</option><option value="system">{t("system")}</option>
        </select></Field><Field label={t("displayLanguage")}><select value={settings.language} onChange={(event) => update("language", event.target.value as Language)}>
          <option value="en">{t("english")}</option><option value="ru">{t("russian")}</option></select></Field></div>
        {demo && <Button onClick={() => onSave(settings)} disabled={!dirty}>{t("save")}</Button>}
        {!demo && <Button onClick={onTour}>{quickText(lang).tour}</Button>}
      </SettingsSection>
      <SettingsSection title={t("keyboard")} icon={<Terminal size={17}/>}>
        <div className="settings-row">
          <Field label={t("palette")}><select value={settings.paletteKey} disabled={demo} onChange={(event) => update("paletteKey", event.target.value as "k" | "p")}>
            <option value="k">{shortcutModifier} K</option><option value="p">{shortcutModifier} P</option></select></Field>
          <div className="shortcuts"><span>{t("newShortcut")} <kbd>{shortcutModifier} N</kbd></span><span>{t("refreshShortcut")} <kbd>{shortcutModifier} R</kbd></span></div>
        </div>
      </SettingsSection>
      <SettingsSection title={t("menuBar")} icon={<ActivityIcon size={17}/>}>
        <Toggle title={t("windowClose")} description={t("windowCloseDesc")} checked={settings.keepRunning} disabled={demo} onChange={(value) => update("keepRunning", value)}/>
        <Toggle title={t("notifyDisconnect")} description={t("notifyDesc")} checked={settings.notifications} disabled={demo} onChange={(value) => update("notifications", value)}/>
        <Toggle title={t("scanAtLaunch")} description={t("scanDesc")} checked={settings.discoverOnOpen} disabled={demo} onChange={(value) => update("discoverOnOpen", value)}/>
      </SettingsSection>
      <SettingsSection title={t("privacy")} desc={t("storageDesc")} icon={<ShieldCheck size={18}/>}>
        <div className="settings-check"><Button tone="danger" onClick={onErase} disabled={demo}>{t("erase")}</Button>
          <Button tone="ghost" icon={FlaskConical} onClick={onDemo}>{t(demo ? "exitDemo" : "exploreDemo")}</Button>
          <span className="dim settings-version">{t("version")}</span></div>
      </SettingsSection>
    </div>
  </>;
}

export function TunnelForm({ t, lang, gateway, services, projects, initial, pending, failure, onSave, onClose }:
  { t: T; lang: Language; gateway: string; services: Service[]; projects: Project[]; initial: TunnelInput; pending: boolean;
    failure: string; onSave: (input: TunnelInput, publish: boolean) => void; onClose: () => void }) {
  const d = design(lang);
  const [input, setInput] = useState(initial);
  const edit = input.id !== null;
  const service = services.find((candidate) => candidate.port === input.port);
  return <form className="form dialog-form tunnel-sheet" onSubmit={(event) => {
    event.preventDefault();
    const submitter = (event.nativeEvent as SubmitEvent).submitter;
    onSave(input, !edit && submitter?.getAttribute("value") !== "save");
  }}>
    {failure && <Banner>{failure}</Banner>}
    <div className="split-form"><Field label={t("label")}><input required maxLength={64} placeholder="Portfolio preview"
      value={input.label} onChange={(event) => setInput({ ...input, label: event.target.value })}/></Field>
      <Field label={t("project")}><select value={input.projectId ?? ""} onChange={(event) => setInput({ ...input, projectId: Number(event.target.value) || null })}>
        <option value="">{t("noProject")}</option>{projects.map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
      </select></Field></div>
    <div className="split-form">
      <Field label={d.useDetected}><select value={service?.port ?? ""} onChange={(event) => setInput({ ...input, port: Number(event.target.value) })}>
        <option value="">{d.manual}</option>{services.map((entry) => <option key={entry.port} value={entry.port}>{entry.framework ?? entry.process} · {entry.port}</option>)}
      </select></Field>
      <Field label={t("port")}><input type="number" min={1} max={65535} step={1} required value={input.port || ""} placeholder="3000"
        onChange={(event) => setInput({ ...input, port: Number(event.target.value) })}/></Field>
    </div>
    <Field label={d.reserved} hint={t("slugHelp")}><input required maxLength={63} pattern="[a-z0-9](?:[a-z0-9\-]{0,61}[a-z0-9])?"
      value={input.name} disabled={edit} spellCheck={false} autoComplete="off" placeholder="portfolio"
      onChange={(event) => setInput({ ...input, name: event.target.value })}/></Field>
    <Route lang={lang} phase="stopped" port={input.port || undefined} gateway={gateway}/>
    {!edit && <><Banner tone="warn">{t("publicWarning")}</Banner><div className="form-note"><KeyRound size={15}/>{t("tokenDesc")}</div></>}
    <div className="dialog-actions"><Button tone="ghost" onClick={onClose}>{t("cancel")}</Button>
      {!edit && <Button type="submit" value="save" disabled={pending}>{d.savedOnly}</Button>}
      <Button tone="primary" type="submit" loading={pending}>{t(edit ? "save" : "publish")}</Button></div>
  </form>;
}

function SettingsSection({ title, desc, icon, children }: { title: string; desc?: string; icon: ReactNode; children: ReactNode }) {
  return <section className="panel settings-section"><div className="settings-title"><div className="row-icon">{icon}</div>
    <div><h2>{title}</h2>{desc && <p>{desc}</p>}</div></div><div className="settings-body">{children}</div></section>;
}

export function getHost(address: string) {
  try { return new URL(address).host; } catch { return ""; }
}
