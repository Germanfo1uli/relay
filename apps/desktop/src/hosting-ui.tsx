import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { invoke } from "@tauri-apps/api/core";
import { getCurrentWebview } from "@tauri-apps/api/webview";
import { useQuery } from "@tanstack/react-query";
import type { Language } from "./api";
import { Banner, Button, Dialog, Field } from "./ui";

type Mode = "preview" | "permanent";
export type PreviewStatus = { status: string; port: number; code: string };
type PreviewPlan = { directory: string; framework: string; manager: string; buildScript: string; startScript?: string; digest: string };
type Site = { name: string; label: string; url: string; version: string; versions: string[]; spa: boolean; blocked?: boolean };

export function hostingText(language: Language) {
  return language === "ru" ? {
    connect: "Подключить Relay Cloud", invitation: "Понадобится приглашение владельца пилота.",
    preview: "Optimized Preview", permanent: "Permanent Hosting", folder: "Выбрать папку",
    drop: "Перетащите папку dist, build или out сюда", build: "Подтвердить и собрать",
    close: "Закрыть", stop: "Остановить Preview", publish: "Опубликовать", open: "Открыть",
    copy: "Копировать", copied: "Ссылка скопирована", update: "Обновить", rollback: "Откатить",
    remove: "Удалить", cancel: "Отмена", chooseVersion: "Версия для отката",
    removeConfirm: "Удалить сайт и сохранённые версии?", newSite: "Имя сайта",
    spa: "Возвращать index.html для маршрутов SPA", noSites: "Опубликованных статических сайтов пока нет.",
    blocked: "Сайт отключён оператором.", requiresCloud: "Подключите Relay Cloud по приглашению, чтобы опубликовать статическую сборку.",
    preparation: "Подготовка…", building: "Собираем проект…", starting: "Запускаем локальный сервер…",
    stopping: "Останавливаем…", ready: "Предпросмотр готов",
    previewHelp: "Выберите локальный проект Vite или Next.js. Параметры сборки будут показаны перед запуском.",
    agree: "Выбранный скрипт может изменять файлы проекта. Запускайте сборку только для знакомых проектов.",
    folderLabel: "Выбранная папка", previewError: "Не удалось собрать или запустить проект. Проверьте его скрипты, зависимости и пакетный менеджер.",
    badFolder: "Выберите папку готовой сборки с index.html и только общедоступными ресурсами.",
    noSpace: "На сервере закончилась квота хранения.", busy: "Сервер занят другой операцией или превышен лимит сайтов.",
    noAccess: "Подключитесь к Relay Cloud заново.", externalError: "Не удалось завершить операцию. Проверьте соединение и доступность пилота.",
  } : {
    connect: "Connect Relay Cloud", invitation: "You’ll need an invitation from the pilot operator.",
    preview: "Optimized Preview", permanent: "Permanent Hosting", folder: "Choose folder",
    drop: "Drop a dist, build, or out folder here", build: "Confirm and build",
    close: "Close", stop: "Stop preview", publish: "Publish", open: "Open",
    copy: "Copy", copied: "Link copied", update: "Update", rollback: "Roll back",
    remove: "Delete", cancel: "Cancel", chooseVersion: "Version to restore",
    removeConfirm: "Delete this site and its saved versions?", newSite: "Site name",
    spa: "Serve index.html for SPA routes", noSites: "No static sites published yet.",
    blocked: "The operator disabled this site.", requiresCloud: "Connect Relay Cloud with an invitation to publish a static build.",
    preparation: "Preparing…", building: "Building project…", starting: "Starting local server…",
    stopping: "Stopping…", ready: "Preview is ready",
    previewHelp: "Choose a local Vite or Next.js project. Review its build command before it runs.",
    agree: "The selected script can modify project files. Build only projects you trust.",
    folderLabel: "Selected folder", previewError: "Couldn’t build or start the project. Check its scripts, dependencies, and package manager.",
    badFolder: "Choose a build output folder with index.html and public assets only.",
    noSpace: "The server storage quota is exhausted.", busy: "The server is processing another change or has reached the site limit.",
    noAccess: "Reconnect to Relay Cloud.", externalError: "Couldn’t complete the operation. Check your connection and the pilot’s availability.",
  };
}

export function HostingDialog({ mode, language, connected, onClose, onConnect, onPublish, onOpen, onStop }: {
  mode: Mode; language: Language; connected: boolean; onClose: () => void;
  onConnect: () => Promise<void>; onPublish: (port: number) => void; onOpen: (port: number) => void;
  onStop: (port: number) => Promise<void>;
}) {
  const copy = hostingText(language);
  const [folder, setFolder] = useState("");
  const [name, setName] = useState("");
  const [spa, setSPA] = useState(false);
  const [plan, setPlan] = useState<PreviewPlan | null>(null);
  const [target, setTarget] = useState<Site | null>(null);
  const [removeSite, setRemove] = useState<Site | null>(null);
  const [prior, setPrior] = useState<Record<string, string>>({});
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const preview = useQuery({ queryKey: ["preview-status"], queryFn: () => invoke<PreviewStatus>("preview_status"),
    enabled: mode === "preview", refetchInterval: mode === "preview" ? 850 : false, retry: false });
  const sites = useQuery({ queryKey: ["hosted-sites"], queryFn: () => invoke<Site[]>("hosting_action", { input: { action: "list" } }),
    enabled: connected && mode === "permanent", retry: false });
  const state = preview.data?.status ?? "idle";
  const running = ["building", "starting", "ready", "stopping"].includes(state);
  const port = preview.data?.port ?? 0;

  useEffect(() => {
    if (mode !== "permanent" || busy || !connected) return;
    let active = true;
    const listen = getCurrentWebview().onDragDropEvent(({ payload }) => {
      if (!active || payload.type !== "drop" || payload.paths.length !== 1) return;
      const path = payload.paths[0];
      if (path && /(?:^|[/\\])(?:dist|build|out)[/\\]?$/i.test(path)) {
        setFolder(path);
        setError("");
      }
    });
    return () => { active = false; void listen.then(close => close(), () => undefined); };
  }, [busy, connected, mode]);

  function action(task: () => Promise<unknown>) {
    if (busy) return;
    setError("");
    setMessage("");
    setBusy(true);
    void task().catch((reason: unknown) => setError(String(reason))).finally(() => setBusy(false));
  }
  function explain(reason: string) {
    switch (reason) {
      case "invalidBuild": return copy.badFolder;
      case "previewProject":
      case "previewChanged":
      case "previewFailed": return copy.previewError;
      case "hostingQuota": return copy.noSpace;
      case "hostingBusy": return copy.busy;
      case "managedUnauthorized": return copy.noAccess;
      default: return copy.externalError;
    }
  }
  function pick() {
    action(async () => {
      const chosen = await invoke<string | null>("hosting_folder");
      if (!chosen) return;
      setFolder(chosen);
      if (mode === "preview") {
        setPlan(null);
        setPlan(await invoke<PreviewPlan>("preview_plan", { folder: chosen }));
      }
    });
  }
  function publish(event: FormEvent) {
    event.preventDefault();
    action(async () => {
      await invoke("hosting_action", { input: { action: target ? "update" : "create",
        folder, name: target?.name, label: target ? undefined : name, spa } });
      setFolder("");
      setTarget(null);
      setName("");
      await sites.refetch();
    });
  }

  return <Dialog title={copy[mode]} wide closeLabel={copy.close} onClose={() => { if (!busy) onClose(); }}>
    <div className="hosting-controls form dialog-form" aria-busy={busy}>
      {error && <Banner>{explain(error)}</Banner>}
      {message && <p role="status">{message}</p>}
      {busy && <p role="status">{copy.preparation}</p>}
      {mode === "preview" ? <>
        <p>{copy.previewHelp}</p>
        <div className="quick-actions"><Button disabled={busy || running} onClick={pick}>{copy.folder}</Button></div>
        {plan && !running && <div>
          <p>{plan.directory}</p>
          <code>{plan.manager} run build · {plan.buildScript}</code>
          {plan.framework === "next" && <p><code>{plan.manager} run start · {plan.startScript}</code></p>}
          <p>{copy.agree}</p>
          <Button tone="primary" disabled={busy} onClick={() => action(async () => {
            await invoke("preview_run", { folder: plan.directory, digest: plan.digest, consent: true });
            await preview.refetch();
          })}>{copy.build}</Button>
        </div>}
        {state === "error" && <Banner>{explain(preview.data?.code || "previewFailed")}</Banner>}
        {running && <p role="status">{copy[state as "building" | "starting" | "ready" | "stopping"]}</p>}
        {running && <div className="quick-actions">
          {port > 0 && <><Button tone="primary" onClick={() => onPublish(port)}>{copy.publish}</Button>
            <Button onClick={() => onOpen(port)}>{copy.open}</Button></>}
          <Button disabled={busy || state === "stopping"} onClick={() => action(async () => {
            if (port > 0) await onStop(port);
            await invoke("preview_stop");
            await preview.refetch();
          })}>{copy.stop}</Button>
        </div>}
      </> : !connected ? <>
        <p>{copy.requiresCloud}</p><Button tone="primary" disabled={busy} onClick={() => action(onConnect)}>{copy.connect}</Button>
      </> : <>
        <form className="form" onSubmit={publish}>
          {target && <p>{copy.update} · <strong>{target.label}</strong></p>}
          <div className="quick-actions"><Button disabled={busy} onClick={pick}>{copy.folder}</Button><small>{copy.drop}</small></div>
          {folder && <p>{copy.folderLabel} <code>{folder}</code></p>}
          {!target && <Field label={copy.newSite}><input value={name} onChange={(event) => setName(event.target.value)} required maxLength={20} pattern="[a-z0-9]([a-z0-9\-]*[a-z0-9])?" placeholder="portfolio"/></Field>}
          <label><input type="checkbox" checked={spa} onChange={(event) => setSPA(event.target.checked)}/> {copy.spa}</label>
          <div className="quick-actions"><Button type="submit" tone="primary" disabled={busy || !folder}>{target ? copy.update : copy.publish}</Button>
            {target && <Button onClick={() => { setTarget(null); setFolder(""); setSPA(false); }}>{copy.cancel}</Button>}</div>
        </form>
        {sites.isError && <Banner>{explain(String(sites.error))}</Banner>}
        {sites.isSuccess && !sites.data.length && <p>{copy.noSites}</p>}
        {sites.data?.map((site) => <section key={site.name} className="quick-publication">
          <strong>{site.label}</strong><p><code>{site.url}</code></p>
          {site.blocked && <Banner tone="warn">{copy.blocked}</Banner>}
          <div className="quick-actions">
            <Button disabled={site.blocked || busy} onClick={() => action(() => invoke("hosting_link", { address: site.url, copy: false }))}>{copy.open}</Button>
            <Button disabled={site.blocked || busy} onClick={() => action(async () => { await invoke("hosting_link", { address: site.url, copy: true }); setMessage(copy.copied); })}>{copy.copy}</Button>
            <Button disabled={site.blocked || busy} onClick={() => { setTarget(site); setSPA(site.spa); setFolder(""); }}>{copy.update}</Button>
            <Button disabled={busy} onClick={() => setRemove(site)}>{copy.remove}</Button>
          </div>
          {!site.blocked && !!site.versions?.some(version => version !== site.version) && <div className="quick-actions">
            <select aria-label={copy.chooseVersion} value={prior[site.name] ?? ""} onChange={event => {
              const value = event.target.value;
              setPrior(previous => ({ ...previous, [site.name]: value }));
            }}>
              <option value="">{copy.chooseVersion}</option>
              {site.versions.filter(version => version !== site.version).map(version => <option key={version} value={version}>{version.slice(0, 12)}</option>)}
            </select>
            <Button disabled={busy || !prior[site.name] || prior[site.name] === site.version} onClick={() => action(async () => {
              await invoke("hosting_action", { input: { action: "activate", name: site.name, version: prior[site.name] } });
              setPrior(previous => ({ ...previous, [site.name]: "" }));
              await sites.refetch();
            })}>{copy.rollback}</Button>
          </div>}
          {removeSite?.name === site.name && <div role="group" aria-label={copy.removeConfirm}>
            <p>{copy.removeConfirm}</p><div className="quick-actions">
              <Button disabled={busy} onClick={() => action(async () => {
                await invoke("hosting_action", { input: { action: "delete", name: site.name } });
                setRemove(null);
                await sites.refetch();
              })}>{copy.remove}</Button>
              <Button onClick={() => setRemove(null)}>{copy.cancel}</Button>
            </div>
          </div>}
        </section>)}
      </>}
    </div>
  </Dialog>;
}
