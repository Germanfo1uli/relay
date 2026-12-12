import { ProgressRing } from "./progress-ring";
import { CheckCircle2 } from "lucide-react";
import { PublicationSteps, useHostedSites, usePreviewStatus, WebsiteThumbnail } from "./hosting-dashboard";
import type { HostedSite as Site, StaticIntent } from "./hosting-dashboard";
import { useEffect, useState } from "react";
import type { FormEvent } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";
import { getCurrentWebview } from "@tauri-apps/api/webview";
import { useQuery } from "@tanstack/react-query";
import type { Language } from "./api";
import { Banner, Button, Dialog } from "./ui";
import { SiteAddress, suggestAddress, useAddressCheck } from "./site-address";

type Mode = "preview" | "permanent";
export type PreviewStatus = { status: string; port: number; code: string };
type PreviewPlan = { directory: string; framework: string; manager: string; buildScript: string; startScript?: string; digest: string };
type BuildPlan = { directory: string; output?: string; expected?: string; framework: string; mode: string;
  manager?: string; script?: string; command?: string; digest?: string };
function suggestFolder(folder: string) {
  const parts = folder.split(/[/\\]/).filter(Boolean);
  const leaf = parts.pop() ?? "";
  return suggestAddress(/^(dist|out|build)$/i.test(leaf) ? parts.pop() ?? leaf : leaf);
}

type UploadProgress = { stage: string; files?: number; bytes?: number; total?: number };


type HostingIssue = { code: string; path?: string; stage: string; mime?: string; action: string };

function isHostingIssue(reason: unknown): reason is HostingIssue {
  if (!reason || typeof reason !== "object") return false;
  const issue = reason as Partial<HostingIssue>;
  return typeof issue.code === "string" && typeof issue.stage === "string" &&
    typeof issue.action === "string" && (issue.path == null || typeof issue.path === "string") &&
    (issue.mime == null || typeof issue.mime === "string");
}

function StaticIssue({ issue, language }: { issue: HostingIssue; language: Language }) {
  const ru = language === "ru";
  const reasons: Record<string, string> = {
    unsupported_asset: ru ? "Этот тип файла или путь запрещён политикой публикации." : "The file type or path is blocked by the publishing policy.",
    invalid_image: ru ? "Содержимое файла не соответствует допустимому PNG." : "The file is not a valid PNG within the publishing limits.",
    secret_file: ru ? "В файле обнаружен закрытый ключ." : "The file contains a private key.",
    missing_index: ru ? "В корне сборки отсутствует непустой index.html." : "The build root must contain a nonempty index.html.",
    path_conflict: ru ? "Два пути в сборке конфликтуют." : "Two paths in the build conflict.",
    unreadable_file: ru ? "Не удалось прочитать файл как обычный ресурс." : "The file could not be read as a regular asset.",
    size_limit: ru ? "Сборка превышает лимит размера файла или всего сайта." : "The build exceeds the per-file or total size limit.",
    entry_limit: ru ? "В сборке слишком много файлов и папок." : "The build has too many files and folders.",
    archive_limit: ru ? "Архив сборки превышает 64 МиБ." : "The build archive exceeds 64 MiB.",
    invalid_archive: ru ? "Сервер не смог проверить архив сборки." : "The server could not validate the build archive.",
  };
  const actions: Record<string, string> = {
    choose_folder: ru ? "Выберите папку сайта." : "Choose the site folder.",
    choose_output: ru ? "Выберите папку готовой сборки." : "Choose the build output folder.",
    check_file: ru ? "Проверьте указанный файл в сборке." : "Check the indicated file in the build.",
    reduce_output: ru ? "Уменьшите размер сборки и повторите публикацию." : "Reduce the build size and publish again.",
    retry: ru ? "Повторите публикацию из локальной папки сборки." : "Publish again from the local output folder.",
  };
  const report = JSON.stringify(issue, null, 2);
  return <Banner>
    <div>
      <strong>{issue.path ? <>{ru ? "Не удалось проверить файл" : "Could not check file"} <code>{issue.path}</code></>
        : ru ? "Публикация не прошла проверку" : "Publication validation failed"}</strong>
      <p>{reasons[issue.code] ?? hostingText(language).badFolder} {actions[issue.action]}</p>
      <details>
        <summary>{ru ? "Подробнее" : "Details"}</summary>
        <code>{issue.stage} / {issue.code}{issue.mime && ` / ${issue.mime}`}</code>
        <p><a download="relay-publication-report.json" href={`data:application/json,${encodeURIComponent(report)}`}>
          {ru ? "Скачать отчёт" : "Download report"}
        </a></p>
      </details>
    </div>
  </Banner>;
}

export function hostingText(language: Language) {
  return language === "ru" ? {
    connect: "Подключить Relay Cloud", invitation: "Понадобится приглашение владельца пилота.",
    preview: "Optimized Preview", permanent: "Permanent Hosting", folder: "Выбрать папку",
    drop: "Перетащите папку проекта или готовой сборки", build: "Подтвердить и собрать",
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
    folderLabel: "Выбранная папка",
    pickerError: "Не удалось открыть окно выбора папки. Нажмите «Выбрать папку» ещё раз.",
    projectError: "Эта папка не подходит для Optimized Preview. Выберите корень проекта Vite или Next.js с настроенными командами.",
    planChanged: "Команды проекта изменились. Выберите папку снова и проверьте команды.",
    previewError: "Не удалось собрать или запустить проект. Проверьте его скрипты, зависимости и пакетный менеджер.",
    badFolder: "Выберите папку готовой сборки с index.html и только общедоступными ресурсами.",
    noSpace: "На сервере закончилась квота хранения.", busy: "Сервер занят другой операцией или превышен лимит сайтов.",
    noAccess: "Подключитесь к Relay Cloud заново.", externalError: "Не удалось завершить операцию. Проверьте соединение и доступность пилота.",
  } : {
    connect: "Connect Relay Cloud", invitation: "You’ll need an invitation from the pilot operator.",
    preview: "Optimized Preview", permanent: "Permanent Hosting", folder: "Choose folder",
    drop: "Drop a project or build output folder here", build: "Confirm and build",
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
    folderLabel: "Selected folder",
    pickerError: "Couldn’t open the folder picker. Select Choose folder to try again.",
    projectError: "This folder can’t be used for Optimized Preview. Choose the root of a Vite or Next.js project with build commands configured.",
    planChanged: "The project commands changed. Choose the folder again and review the commands.",
    previewError: "Couldn’t build or start the project. Check its scripts, dependencies, and package manager.",
    badFolder: "Choose a build output folder with index.html and public assets only.",
    noSpace: "The server storage quota is exhausted.", busy: "The server is processing another change or has reached the site limit.",
    noAccess: "Reconnect to Relay Cloud.", externalError: "Couldn’t complete the operation. Check your connection and the pilot’s availability.",
  };
}

export function HostingDialog({ mode, language, connected, owner, gateway, spotlight, selection, onClose, onConnect, onPublish, onOpen, onStop, onPublished, onPreview }: {
  mode: Mode; language: Language; connected: boolean; owner: string; gateway: string; spotlight?: boolean;
  selection?: { site: Site; intent: StaticIntent }; onClose: () => void;
  onPublished: (url: string) => void;
  onPreview: () => void;
  onConnect: () => Promise<void>; onPublish: (port: number, address?: string) => void; onOpen: (port: number) => void;
  onStop: (port: number) => Promise<void>;
}) {
  const copy = hostingText(language);
  const [folder, setFolder] = useState("");
  const [name, setName] = useState("");
  const [automatic, setAutomatic] = useState(false);
  const [domains, setDomains] = useState<Site | null>(selection?.intent === "domains" ? selection.site : null);
  const [proposed, setProposed] = useState("");
  const [target, setTarget] = useState<Site | null>(selection?.intent === "update" ? selection.site : null);
  const newAddress = useAddressCheck(mode === "permanent" && connected && !target && !automatic ? name : "", gateway);
  const renameAddress = useAddressCheck(domains ? proposed : "", gateway);
  const [spa, setSPA] = useState(selection?.intent === "update" && selection.site.spa);
  const [plan, setPlan] = useState<PreviewPlan | null>(null);
  const [previewRunStarted, setPreviewRunStarted] = useState(false);
  const [removeSite, setRemove] = useState<Site | null>(selection?.intent === "delete" ? selection.site : null);
  const [publishedSite, setPublishedSite] = useState<Site | null>(null);
  const [prior, setPrior] = useState<Record<string, string>>({});
  const [message, setMessage] = useState("");
  const [progress, setProgress] = useState<UploadProgress | null>(null);
  const [availability, setAvailability] = useState<boolean | undefined>(undefined);
  const [error, setError] = useState<string | HostingIssue>("");
  const [busy, setBusy] = useState(false);
  const preview = usePreviewStatus(mode === "preview", true);
  const sites = useHostedSites(connected && mode === "permanent", owner);
  const state = preview.data?.status ?? "idle";
  const running = ["building", "starting", "ready", "stopping"].includes(state);
  const port = preview.data?.port ?? 0;

  const prepare = useQuery({ queryKey: ["hosting-prepare", folder], enabled: mode === "permanent" && !!folder,
    queryFn: () => invoke<BuildPlan>("hosting_prepare", { folder }), staleTime: Infinity, retry: false });
  const selectedBuild = prepare.data;
  const needsBuild = Boolean(selectedBuild?.digest && !selectedBuild.output);
  const canPublish = Boolean(selectedBuild?.output || needsBuild) &&
    Boolean(target || automatic || newAddress.data?.available);
  const ru = language === "ru";
  const publishLabel = target
    ? needsBuild ? ru ? "Собрать и обновить" : "Build and update" : copy.update
    : needsBuild ? ru ? "Собрать и опубликовать" : "Build and publish" : copy.publish;

  useEffect(() => {
    if (mode !== "permanent" || busy || !connected) return;
    let active = true;
    const listen = getCurrentWebview().onDragDropEvent(({ payload }) => {
      if (!active || payload.type !== "drop" || payload.paths.length !== 1) return;
      const path = payload.paths[0];
      if (!path) return;
      setFolder(path);
      setName(current => current || suggestFolder(path));
      setError("");
    });
    return () => { active = false; void listen.then(close => close(), () => undefined); };
  }, [busy, connected, mode]);

  function action(task: () => Promise<unknown>) {
    if (busy) return;
    setError("");
    setMessage("");
    setProgress(null);
    setAvailability(undefined);
    setBusy(true);
    void task().catch((reason: unknown) => setError(isHostingIssue(reason) ? reason : String(reason))).finally(() => setBusy(false));
  }

  function explain(reason: string) {
    switch (reason) {
      case "invalidBuild": return copy.badFolder;
      case "addressUnsupported": return ru ? "Relay Cloud не смог назначить выбранный адрес." : "Relay Cloud could not assign the address you chose.";
      case "addressTaken": return language === "ru" ? "Адрес занят. Выберите другое имя." : "This address has been taken. Choose another name.";
      case "invalidAddress": return language === "ru" ? "Введите другое имя сайта." : "Enter a different site name.";
      case "folderPicker": return copy.pickerError;
      case "previewProject": return copy.projectError;
      case "previewChanged": return copy.planChanged;
      case "previewFailed": return copy.previewError;
      case "buildToolMissing": return ru ? "Установите Node.js и указанный менеджер пакетов, затем попробуйте снова." : "Install Node.js and the project’s package manager, then try again.";
      case "buildInstallFailed": return ru ? "Не удалось установить зависимости проекта. Проверьте подключение и lock-файл." : "Dependency installation failed. Check your connection and lockfile.";
      case "staticBuildFailed": return ru ? "Сборка сайта завершилась ошибкой. Проверьте скрипт сборки и настройки проекта." : "The build failed. Check the build script and project settings.";
      case "nextSecurityUpdate": return ru ? "Next.js остановил сборку из-за обновления безопасности. Обновите зависимость проекта и повторите сборку." : "Next.js stopped the build for a security update. Upgrade the project dependency and try again.";
      case "nextNeedsServer": return ru ? "Этому проекту Next.js нужен сервер. Relay может собрать и запустить его на этом компьютере для Live Hosting." : "This Next.js project needs a server. Relay can build and run it on this computer for Live Hosting.";
      case "hostingQuota": return copy.noSpace;
      case "hostingBusy": return copy.busy;
      case "managedUnauthorized": return copy.noAccess;
      default: return copy.externalError;
    }
  }
  function pick() {
    if (busy) return;
    setPreviewRunStarted(false);
    action(async () => {
      const chosen = await invoke<string | null>("hosting_folder").catch(() => { throw "folderPicker"; });
      if (!chosen) return;
      setFolder(chosen);
      if (mode === "permanent") {
        setName(current => current || suggestFolder(chosen));
        if (chosen === folder) await prepare.refetch();
      }
      if (mode === "preview") {
        setPlan(null);
        setPlan(await invoke<PreviewPlan>("preview_plan", { folder: chosen }));
      }
    });
  }
  function publish(event: FormEvent) {
    event.preventDefault();
    if (!canPublish || !selectedBuild) return;
    action(async () => {
      const unlisten = await listen<UploadProgress>("relay-hosting-progress", ({ payload }) => setProgress(payload));
      try {
        const site = await invoke<Site>("hosting_action", { input: { action: target ? "update" : "create",
          folder: selectedBuild.output || folder, name: target?.name, label: target ? undefined : name.slice(0, 20).replace(/-+$/, ""),
          planDigest: needsBuild ? selectedBuild.digest : undefined, buildConsent: needsBuild,
          address: target || automatic ? undefined : name, spa: selectedBuild.framework !== "next" && spa, reportProgress: true } });
        setAvailability(site.available);
        if (site.available) {
          setPublishedSite(site);
          onPublished(site.url);
        }
      } finally {
        unlisten();
        setProgress(null);
      }
      setFolder("");
      setTarget(null);
      setName("");
      setAutomatic(false);
      await sites.refetch();
    });
  }

  const stages: Record<string, string> = language === "ru" ? {
    build: copy.building, packaging: "Проверяем и упаковываем файлы", upload: "Загружаем сборку",
    server_validation: "Ожидаем проверки сервером", activation: "Версия активирована", availability: "Проверяем адрес сайта",
  } : {
    build: copy.building, packaging: "Checking and packaging files", upload: "Uploading build",
    server_validation: "Waiting for server validation", activation: "Version activated", availability: "Checking website address",
  };
  return <Dialog title={copy[mode]} wide closeLabel={copy.close} onClose={() => { if (!busy) onClose(); }}>
    <div className={`hosting-controls form dialog-form${spotlight ? " tour-focus" : ""}`} aria-busy={busy}>
      {error && (typeof error === "string" ? <Banner>{explain(error)}</Banner> : <StaticIssue issue={error} language={language}/>)}
      {message && <p role="status">{message}</p>}
      {busy && <div className="hosting-progress">
        {progress?.total && <ProgressRing value={progress.bytes ?? 0} total={progress.total}
          caption={`${Math.round((progress.bytes ?? 0) * 100 / progress.total)}%`}
          label={language === "ru" ? "Загрузка сайта" : "Website upload"}/>}
        <p role="status">{progress ? stages[progress.stage] : copy.preparation}
          {progress?.files != null && ` · ${progress.files} ${language === "ru" ? "файлов" : "files"}`}
          {progress?.total != null && ` · ${progress.bytes ?? 0} / ${progress.total} B`}</p>
      </div>}
      {availability !== undefined && <Banner tone={availability ? undefined : "warn"}>{availability
        ? language === "ru" ? "Стартовая страница доступна. Откройте ссылку, чтобы проверить сайт." : "The home page is reachable. Open the link to check the site."
        : language === "ru" ? "Версия активирована, но проверка адреса не удалась." : "The version was activated, but the address check failed."}</Banner>}
      {!selection && <PublicationSteps language={language}
        current={publishedSite ? 4 : progress || running ? 3 : mode === "permanent" && selectedBuild ? 2 : 1}/>}
      {mode === "preview" ? <>
        <p>{copy.previewHelp}</p>
        <div className="quick-actions"><Button disabled={busy || running} onClick={pick}>{copy.folder}</Button></div>
        {plan && !running && <div>
          <p>{plan.directory}</p>
          {plan.framework === "html" ? <p>{ru ? "Готовый HTML-сайт" : "Ready HTML website"}</p> : <code>{plan.manager} run build · {plan.buildScript}</code>}
          {plan.framework === "next" && plan.startScript && <p>{ru ? "Для серверного проекта" : "For a server project"} <code>{plan.manager} run start · {plan.startScript}</code></p>}
          {plan.framework !== "html" && <p>{copy.agree}</p>}
          <Button tone="primary" disabled={busy} onClick={() => action(async () => {
            await invoke("preview_run", { folder: plan.directory, digest: plan.digest, consent: true });
            await preview.refetch();
            setPreviewRunStarted(true);
          })}>{plan.framework === "html" ? ru ? "Запустить предпросмотр" : "Start preview" : copy.build}</Button>
        </div>}
        {previewRunStarted && state === "error" && <Banner>{explain(preview.data?.code || "previewFailed")}</Banner>}
        {running && <p role="status">{copy[state as "building" | "starting" | "ready" | "stopping"]}</p>}
        {state === "ready" && preview.data?.existingExport && <Banner tone="warn">{ru ? "Открыта готовая сборка из out/. Исходники не пересобирались." : "Using the existing out/ export. Source files were not rebuilt."}</Banner>}
        {running && <div className="quick-actions">
          {port > 0 && <><Button tone="primary" onClick={() => onPublish(port, name && !automatic ? name : undefined)}>{copy.publish}</Button>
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
        {(!selection || target) && <form className="form" onSubmit={publish}>
          {target && <p>{copy.update} · <strong>{target.label}</strong></p>}
          <div className="quick-actions"><Button disabled={busy} onClick={pick}>{copy.folder}</Button><small>{copy.drop}</small></div>
          {folder && <p>{copy.folderLabel} <code>{folder}</code></p>}
          {prepare.isFetching && <p role="status">{language === "ru" ? "Проверяем файлы…" : "Checking files…"}</p>}
          {prepare.isError && (isHostingIssue(prepare.error)
            ? <StaticIssue issue={prepare.error} language={language}/>
            : <Banner>{copy.badFolder}</Banner>)}
          {selectedBuild?.output && <p role="status">{language === "ru" ? "Сборка прошла проверку" : "Build passed validation"} <code>{selectedBuild.output}</code></p>}
          {selectedBuild && !selectedBuild.output && (needsBuild ? <details className="build-details">
            <summary>{ru ? "Relay соберёт проект перед публикацией" : "Relay will build the project before publishing"}</summary>
            <p><code>{selectedBuild.manager} run {selectedBuild.script} · {selectedBuild.command}</code></p>
            <p>{selectedBuild.framework === "next"
              ? ru ? "Сборка выполняется во временной копии. Запускайте её только для знакомых проектов."
                : "This build runs in a temporary copy. Build only projects you trust."
              : copy.agree}</p>
          </details> : <Banner>{ru
            ? "Готовой статической сборки нет. Используйте Live Hosting для работающего сервера."
            : "No static output was found. Use Live Hosting for a running server."}</Banner>)}
          {error === "nextNeedsServer" && <div className="quick-actions">
            <Button disabled={busy} onClick={() => action(async () => {
              const previewPlan = await invoke<PreviewPlan>("preview_plan", { folder });
              await invoke("preview_run", { folder: previewPlan.directory, digest: previewPlan.digest, consent: true });
              setPlan(previewPlan);
              setPreviewRunStarted(true);
              onPreview();
            })}>{ru ? "Собрать и запустить для Live Hosting" : "Build and start for Live Hosting"}</Button>
          </div>}
          {!target && <SiteAddress value={name} onChange={setName} language={language} check={newAddress} gateway={gateway} disabled={busy}
            automatic={automatic} onAutomatic={setAutomatic}/>}
          {selectedBuild?.framework !== "next" && <label><input type="checkbox" checked={spa} onChange={(event) => setSPA(event.target.checked)}/> {copy.spa}</label>}
          <div className="quick-actions"><Button type="submit" tone="primary" loading={busy && progress !== null} disabled={busy || !canPublish || error === "nextNeedsServer"}>{publishLabel}</Button>
            {target && <Button onClick={() => { setTarget(null); setFolder(""); setSPA(false); }}>{copy.cancel}</Button>}</div>
        </form>}
        {publishedSite && <section className="publication-result permanent" aria-label={language === "ru" ? "Сайт опубликован" : "Website published"}>
          <div className="result-heading"><WebsiteThumbnail tone="permanent"><CheckCircle2 size={20}/></WebsiteThumbnail>
            <div><h3>{language === "ru" ? "Сайт опубликован" : "Website published"}</h3><span>{publishedSite.url}</span>
              {publishedSite.url.startsWith("http://") && <small>{ru ? "Тестовая ссылка открывается только на этом компьютере" : "Test link, available only on this computer"}</small>}</div></div>
          {publishedSite.existingExport && <Banner tone="warn">{ru ? "Опубликована готовая сборка из out/. Исходники не пересобирались." : "Published the existing out/ export. Source files were not rebuilt."}</Banner>}
          <div className="quick-actions">
            <Button onClick={() => action(() => invoke("hosting_link", { address: publishedSite.url, copy: false }))}>{copy.open}</Button>
            <Button onClick={() => action(async () => { await invoke("hosting_link", { address: publishedSite.url, copy: true }); setMessage(copy.copied); })}>{copy.copy}</Button>
            <Button onClick={() => { setDomains(publishedSite); setPublishedSite(null); }}>{language === "ru" ? "Управление" : "Manage publication"}</Button>
          </div>
        </section>}
        {sites.isError && <Banner>{explain(String(sites.error))}</Banner>}
        {sites.isSuccess && !sites.data.length && <p>{copy.noSites}</p>}
        {sites.data?.filter(site => !selection || site.name === selection.site.name).map((site) => <section key={site.name} className="quick-publication">
          <div className="result-heading"><WebsiteThumbnail tone="permanent"/><div><strong>{site.label}</strong><p><code>{site.url}</code></p></div></div>
          {site.blocked && <Banner tone="warn">{copy.blocked}</Banner>}
          <div className="quick-actions">
            <Button disabled={site.blocked || busy} onClick={() => action(() => invoke("hosting_link", { address: site.url, copy: false }))}>{copy.open}</Button>
            <Button disabled={site.blocked || busy} onClick={() => action(async () => { await invoke("hosting_link", { address: site.url, copy: true }); setMessage(copy.copied); })}>{copy.copy}</Button>
            <Button disabled={site.blocked || busy} onClick={() => { setDomains(site); setProposed(""); }}>{language === "ru" ? "Домены" : "Domains"}</Button>
            <Button disabled={site.blocked || busy} onClick={() => { setTarget(site); setSPA(site.spa); setFolder(""); }}>{copy.update}</Button>
            <Button disabled={busy} onClick={() => setRemove(site)}>{copy.remove}</Button>
          </div>
          {!site.blocked && site.versionHistory && <div className="release-history">
            <h4>{language === "ru" ? "Версии" : "Versions"}</h4>
            <ul>{site.versionHistory.map(item => <li key={item.version} className={item.version === site.version ? "is-current" : undefined}>
              <code>{item.version.slice(0, 12)}</code>
              <time dateTime={item.publishedAt}>{new Intl.DateTimeFormat(language, { dateStyle: "medium", timeStyle: "short" }).format(new Date(item.publishedAt))}</time>
              {item.version === site.version && <span>{language === "ru" ? "Текущая" : "Current"}</span>}
            </li>)}</ul>
          </div>}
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
          {domains?.name === site.name && <form className="form" onSubmit={(event) => {
            event.preventDefault();
            action(async () => {
              await invoke("hosting_action", { input: { action: "address-change", kind: "sites", name: site.name, address: proposed } });
              await sites.refetch();
              setDomains(null);
            });
          }}>
            <p>{language === "ru" ? "Старые ссылки могут перестать работать после смены адреса." : "Old links may stop working when you change the address."}</p>
            <SiteAddress value={proposed} onChange={setProposed} language={language} check={renameAddress} gateway={gateway} disabled={busy}/>
            <div className="quick-actions">
              <Button type="submit" disabled={busy || !renameAddress.data?.available}>{language === "ru" ? "Изменить адрес" : "Change address"}</Button>
              <Button disabled={busy} onClick={() => setDomains(null)}>{copy.cancel}</Button>
            </div>
          </form>}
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
