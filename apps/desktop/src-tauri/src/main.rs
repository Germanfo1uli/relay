#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod cloud;
mod control;
mod discovery;
mod hosting;
mod model;
mod process;
#[cfg(all(target_os = "macos", feature = "qa-capture"))]
mod qa_capture;
mod quick;
mod secrets;
mod storage;

use crate::model::{
    Activity, AgentEvent, Gateway, Health, Phase, Result, Settings, Snapshot, Status, TunnelInput,
    TunnelView, now, publication_link, safe_code,
};
use crate::storage::Store;
use std::collections::{BTreeSet, HashMap, VecDeque};
use std::io::BufReader;
use std::process::{Child, ChildStdin};
use std::sync::{Arc, Mutex, MutexGuard};
use std::time::{Duration, Instant};
use tauri::{
    AppHandle, Emitter, Manager, RunEvent, State, WindowEvent, menu::MenuBuilder,
    tray::TrayIconBuilder,
};
use tauri_plugin_notification::NotificationExt;
use tauri_plugin_opener::OpenerExt;
use zeroize::Zeroizing;

const CHANGED: &str = "relay-changed";

struct Running {
    child: Arc<Mutex<Child>>,
    pipe: Option<ChildStdin>,
}

#[derive(Default)]
struct Run {
    status: Status,
    running: Option<Running>,
}

struct Inner {
    store: Store,
    runs: HashMap<i64, Run>,
    quick: quick::QuickState,
    health: Option<(Gateway, Health)>,
    activity: VecDeque<(String, Activity)>,
    started_at: u64,
    quitting: bool,
}

struct Desktop(Mutex<Inner>);

impl Desktop {
    fn lock(&self) -> Result<MutexGuard<'_, Inner>> {
        self.0.lock().map_err(|_| "desktopState")
    }
}

impl Inner {
    fn active(&self, id: i64) -> bool {
        self.runs.get(&id).is_some_and(|run| run.running.is_some())
    }

    fn any_active(&self) -> bool {
        self.runs.values().any(|run| run.running.is_some())
    }

    fn stop(&mut self, id: i64) {
        if let Some(run) = self.runs.get_mut(&id)
            && let Some(proc) = &mut run.running
        {
            run.status = Status {
                phase: Phase::Stopping,
                ..Status::default()
            };
            proc.pipe.take();
        }
    }

    fn record(&mut self, server: &str, name: &str, phase: Phase, code: Option<String>) {
        self.activity.push_front((
            server.into(),
            Activity {
                tunnel: name.into(),
                phase,
                at: now(),
                code,
            },
        ));
        self.activity.truncate(80);
    }
}

#[tauri::command]
fn snapshot(state: State<'_, Desktop>) -> Result<Snapshot> {
    let inner = state.lock()?;
    let settings = inner.store.settings()?;
    let tunnels = inner
        .store
        .tunnels(Some(&settings.gateway.server))?
        .into_iter()
        .map(|(tunnel, has_token)| {
            let run = inner.runs.get(&tunnel.id);
            TunnelView {
                tunnel,
                has_token: settings.account.is_some() || has_token,
                status: run.map(|run| run.status.clone()).unwrap_or_default(),
            }
        })
        .collect();
    let health = inner
        .health
        .as_ref()
        .filter(|(gateway, _)| gateway == &settings.gateway)
        .map(|(_, health)| health.clone())
        .unwrap_or(Health {
            state: "unchecked",
            ..Health::default()
        });
    let activity = inner
        .activity
        .iter()
        .filter(|(server, _)| server == &settings.gateway.server)
        .map(|(_, activity)| activity.clone())
        .collect();
    Ok(Snapshot {
        account_required: settings.account_gateway || option_env!("RELAY_CLOUD_URL").is_some(),
        settings,
        tunnels,
        projects: inner.store.projects()?,
        activity,
        health,
        started_at: inner.started_at,
        quick: inner.quick.snapshot(),
    })
}

#[tauri::command]
fn save_settings(app: AppHandle, state: State<'_, Desktop>, settings: Settings) -> Result<()> {
    let mut settings = settings.validate()?;
    let inner = state.lock()?;
    let saved = inner.store.settings()?;
    if settings.gateway != saved.gateway && inner.any_active() {
        return Err("stopBeforeChange");
    }
    if saved.account.is_some() && settings.gateway != saved.gateway {
        return Err("signOutBeforeGateway");
    }
    settings.managed_gateway = settings.gateway == saved.gateway && saved.managed_gateway;
    settings.account_gateway = settings.gateway == saved.gateway && saved.account_gateway;
    settings.account = saved.account;
    inner.store.save_settings(&settings)?;
    drop(inner);
    if let Some(tray) = app.tray_by_id("relay") {
        let _ = tray.set_menu(Some(
            tray_menu(&app, settings.language == "ru").map_err(|_| "nativeMenu")?,
        ));
    }
    changed(&app);
    Ok(())
}

#[tauri::command]
async fn check_gateway(app: AppHandle, gateway: Gateway) -> Result<Health> {
    let gateway = gateway.validated()?;
    let configured = gateway.clone();
    let code = tauri::async_runtime::spawn_blocking(move || process::doctor(&configured))
        .await
        .map_err(|_| "agentProtocol")??;
    let health = Health {
        state: if code.is_none() { "online" } else { "offline" },
        code,
        checked_at: Some(now()),
    };
    app.state::<Desktop>().lock()?.health = Some((gateway, health.clone()));
    changed(&app);
    Ok(health)
}

#[tauri::command]
fn save_tunnel(app: AppHandle, state: State<'_, Desktop>, input: TunnelInput) -> Result<i64> {
    let mut inner = state.lock()?;
    if input.id.is_some_and(|id| inner.active(id)) {
        return Err("stopBeforeChange");
    }
    let server = inner.store.settings()?.gateway.server;
    if server.is_empty() {
        return Err("invalidServer");
    }
    let port_changed = input.id.is_some_and(|id| {
        inner
            .store
            .tunnel(id)
            .is_ok_and(|(tunnel, _)| tunnel.port != input.port)
    });
    let id = inner.store.save_tunnel(&server, input)?;
    if port_changed {
        inner.runs.remove(&id);
    }
    drop(inner);
    changed(&app);
    Ok(id)
}

async fn native_token(
    app: &AppHandle,
    language: String,
    name: String,
) -> Result<Option<Zeroizing<String>>> {
    #[cfg(all(target_os = "macos", feature = "qa-capture"))]
    {
        if name == cloud::SESSION
            && let Some(invitation) = qa_capture::hosting_invitation()
        {
            return Ok(Some(invitation));
        }
        let server = app
            .state::<Desktop>()
            .lock()?
            .store
            .settings()?
            .gateway
            .server;
        if let Some(token) = qa_capture::fixture_token(&server, &name) {
            return Ok(Some(token));
        }
    }
    let handle = app.clone();
    let (sender, receiver) = std::sync::mpsc::sync_channel(1);
    app.run_on_main_thread(move || {
        let window = handle.get_webview_window("main");
        let _ = sender.send(secrets::prompt(window.as_ref(), &language, &name));
    })
    .map_err(|_| "nativeDialog")?;
    tauri::async_runtime::spawn_blocking(move || receiver.recv())
        .await
        .map_err(|_| "nativeDialog")?
        .map_err(|_| "nativeDialog")?
}

#[tauri::command]
async fn prompt_token(app: AppHandle, id: i64) -> Result<bool> {
    let (tunnel, language) = {
        let state = app.state::<Desktop>();
        let inner = state.lock()?;
        if inner.active(id) {
            return Err("stopBeforeChange");
        }
        (inner.store.tunnel(id)?.0, inner.store.settings()?.language)
    };
    let Some(token) = native_token(&app, language, tunnel.name.clone()).await? else {
        return Ok(false);
    };
    save_token(&app, Some(id), &tunnel.server, &tunnel.name, &token)?;
    Ok(true)
}

#[tauri::command]
async fn register_device(app: AppHandle, name: String) -> Result<bool> {
    let name = name.trim().to_owned();
    if !model::valid_label(&name) {
        return Err("invalidTunnel");
    }
    let settings = app.state::<Desktop>().lock()?.store.settings()?;
    let gateway = settings.gateway.validated()?;
    let Some(token) = native_token(&app, settings.language, name.clone()).await? else {
        return Ok(false);
    };
    save_token(&app, None, &gateway.server, &name, &token)?;
    Ok(true)
}

fn save_token(
    app: &AppHandle,
    id: Option<i64>,
    server: &str,
    name: &str,
    token: &str,
) -> Result<()> {
    let state = app.state::<Desktop>();
    let mut inner = state.lock()?;
    if inner.store.settings()?.gateway.server != server {
        return Err("invalidServer");
    }
    let account = if let Some(id) = id {
        let current = inner.store.tunnel(id)?.0;
        if current.server != server || current.name != name {
            return Err("missingTunnel");
        }
        Some(id)
    } else {
        inner
            .store
            .tunnels(Some(server))?
            .into_iter()
            .find(|(tunnel, _)| tunnel.name == name)
            .map(|(tunnel, _)| tunnel.id)
    };
    if account.is_some_and(|id| inner.active(id)) {
        return Err("stopBeforeChange");
    }
    // Register the scope before writing the secret so that local cleanup can
    // remove it even if the process quits just after the Keychain call.
    secrets::validate(token)?;
    let tracked = inner
        .store
        .credentials()?
        .iter()
        .any(|(origin, label)| origin == server && label == name);
    if !tracked {
        inner.store.save_credential(server, name)?;
    }
    if let Err(error) = secrets::save(server, name, token) {
        if !tracked {
            let _ = inner.store.forget_credential(server, name);
        }
        return Err(error);
    }
    drop(inner);
    changed(app);
    Ok(())
}

#[tauri::command]
fn open_local(app: AppHandle, port: u16) -> Result<()> {
    if port == 0 {
        return Err("invalidTunnel");
    }
    app.opener()
        .open_url(format!("http://127.0.0.1:{port}"), None::<&str>)
        .map_err(|_| "linkUnavailable")
}

#[tauri::command]
fn set_layout(window: tauri::WebviewWindow, compact: bool) -> Result<()> {
    let (width, height) = if compact {
        (780.0, 520.0)
    } else {
        (1160.0, 750.0)
    };
    #[cfg(any(windows, target_os = "linux"))]
    if let Some(monitor) = window
        .current_monitor()
        .ok()
        .flatten()
        .or_else(|| window.primary_monitor().ok().flatten())
    {
        let area = monitor.work_area();
        let scale = monitor.scale_factor();
        let outer = window.outer_size().map_err(|_| "desktopState")?;
        let inner = window.inner_size().map_err(|_| "desktopState")?;
        let frame_width = outer.width.saturating_sub(inner.width);
        let frame_height = outer.height.saturating_sub(inner.height);
        let margin = (8.0 * scale).ceil() as u32;
        let width = ((width * scale).round() as u32)
            .min(area.size.width.saturating_sub(frame_width + margin * 2));
        let height = ((height * scale).round() as u32)
            .min(area.size.height.saturating_sub(frame_height + margin * 2));
        window
            .set_size(tauri::PhysicalSize::new(width, height))
            .map_err(|_| "desktopState")?;
        return window
            .set_position(tauri::PhysicalPosition::new(
                area.position.x + area.size.width.saturating_sub(width + frame_width) as i32 / 2,
                area.position.y + area.size.height.saturating_sub(height + frame_height) as i32 / 2,
            ))
            .map_err(|_| "desktopState");
    }
    window
        .set_size(tauri::LogicalSize::new(width, height))
        .map_err(|_| "desktopState")?;
    window.center().map_err(|_| "desktopState")
}

#[tauri::command]
async fn delete_tunnel(app: AppHandle, id: i64) -> Result<()> {
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<Desktop>();
        let mut inner = state.lock()?;
        if inner.active(id) {
            return Err("stopBeforeChange");
        }
        let (tunnel, has_token) = inner.store.tunnel(id)?;
        let settings = inner.store.settings()?;
        if settings.managed_gateway
            && settings.gateway.server == tunnel.server
            && (settings.account.is_some()
                || tunnel.name.starts_with(&format!("site-{}-", tunnel.port)))
        {
            let session =
                secrets::read(&tunnel.server, cloud::SESSION).map_err(|_| "managedUnauthorized")?;
            process::managed(&settings.gateway, "cloud-revoke", &session, &tunnel.name)?;
        }
        if has_token {
            secrets::remove(&tunnel.server, &tunnel.name)?;
        }
        inner.store.delete_tunnel(id)?;
        inner.runs.remove(&id);
        inner.activity.retain(|(server, activity)| {
            server != &tunnel.server || activity.tunnel != tunnel.name
        });
        drop(inner);
        changed(&app);
        Ok(())
    })
    .await
    .map_err(|_| "desktopState")?
}

#[tauri::command]
async fn start_tunnel(app: AppHandle, id: i64, consent: bool) -> Result<()> {
    if !consent {
        return Err("consentRequired");
    }
    tauri::async_runtime::spawn_blocking(move || start(&app, id, None))
        .await
        .map_err(|_| "agentSpawn")?
}

fn start(app: &AppHandle, id: i64, checked_port: Option<u16>) -> Result<()> {
    let desktop = app.state::<Desktop>();
    let tunnel = {
        let inner = desktop.lock()?;
        if inner.active(id) || inner.quitting {
            return Err("alreadyRunning");
        }
        let (tunnel, has_token) = inner.store.tunnel(id)?;
        if !has_token && inner.store.settings()?.account.is_none() {
            return Err("tokenRequired");
        }
        tunnel
    };
    if let Some(port) = checked_port {
        if port != tunnel.port {
            return Err("invalidTunnel");
        }
    } else {
        discovery::require_website(tunnel.port)?;
    }
    let mut inner = desktop.lock()?;
    if inner.active(id) || inner.quitting {
        return Err("alreadyRunning");
    }
    let current = inner.store.tunnel(id)?.0;
    let settings = inner.store.settings()?;
    let gateway = settings.gateway.validated()?;
    if current.server != gateway.server
        || current.name != tunnel.name
        || current.server != tunnel.server
        || current.port != tunnel.port
    {
        return Err("invalidServer");
    }
    let limit = settings
        .account
        .as_ref()
        .map_or(Some(16), |account| account.max_live);
    if limit.is_some_and(|max| {
        inner
            .runs
            .values()
            .filter(|run| run.running.is_some())
            .count()
            >= usize::from(max)
    }) {
        return Err(if settings.account.is_some() {
            "hostLimit"
        } else {
            "tooManyTunnels"
        });
    }
    let credential = if settings.account.is_some() {
        cloud::SESSION
    } else {
        &current.name
    };
    let token = secrets::read(&current.server, credential)?;
    let launched = process::share(&gateway, &current, &token)?;
    drop(token);
    inner.runs.insert(
        id,
        Run {
            status: Status {
                phase: Phase::Connecting,
                ..Status::default()
            },
            running: Some(Running {
                child: launched.child.clone(),
                pipe: Some(launched.input),
            }),
        },
    );
    inner.record(&current.server, &current.name, Phase::Connecting, None);
    drop(inner);
    changed(app);
    let app = app.clone();
    std::thread::spawn(move || {
        let mut reader = BufReader::new(launched.output);
        while let Some(event) = process::next_event(&mut reader) {
            agent_event(&app, id, &current.server, &current.name, event);
        }
        drop(reader);
        if let Ok(mut child) = launched.child.lock() {
            if matches!(child.try_wait(), Ok(None)) {
                let _ = child.kill();
            }
            let _ = child.wait();
        }
        let desktop = app.state::<Desktop>();
        if let Ok(mut inner) = desktop.lock() {
            if let Some(run) = inner.runs.get_mut(&id) {
                run.running = None;
                match run.status.phase {
                    Phase::Stopping => {
                        run.status = Status::default();
                        inner.record(&current.server, &current.name, Phase::Stopped, None);
                    }
                    Phase::Stopped | Phase::Error => {}
                    _ => {
                        let code = Some("agentExited".into());
                        run.status = Status {
                            phase: Phase::Error,
                            code: code.clone(),
                            ..Status::default()
                        };
                        inner.record(&current.server, &current.name, Phase::Error, code);
                    }
                }
            }
        }
        changed(&app);
    });
    Ok(())
}

fn agent_event(app: &AppHandle, id: i64, server: &str, name: &str, event: AgentEvent) {
    let desktop = app.state::<Desktop>();
    let Ok(mut inner) = desktop.lock() else {
        return;
    };
    let managed = inner
        .store
        .settings()
        .is_ok_and(|settings| settings.managed_gateway);
    let Some(run) = inner.runs.get_mut(&id) else {
        return;
    };
    // A queued event from before the end of the pipe must not reactivate a stopping tunnel.
    if run.status.phase == Phase::Stopping {
        return;
    }
    let code = safe_code(event.code.as_deref());
    let phase = match event.status.as_str() {
        "connecting" => Phase::Connecting,
        "connected"
            if event
                .public_url
                .as_ref()
                .is_some_and(|link| publication_link(link, name, managed)) =>
        {
            Phase::Connected
        }
        "reconnecting" => Phase::Reconnecting,
        "stopped" => Phase::Stopped,
        "error" => Phase::Error,
        _ => return,
    };
    if phase == run.status.phase && code == run.status.code {
        return;
    }
    let disconnected = phase == Phase::Reconnecting && run.status.phase == Phase::Connected;
    let connected = phase == Phase::Connected;
    run.status = Status {
        phase: phase.clone(),
        public_url: if connected { event.public_url } else { None },
        code: code.clone(),
        connected_at: connected.then(now),
    };
    if connected {
        let _ = inner.store.mark_published(id);
    }
    inner.record(server, name, phase, code);
    let settings = disconnected.then(|| inner.store.settings().ok()).flatten();
    drop(inner);
    if let Some(settings) = settings.filter(|settings| settings.notifications) {
        let russian = settings.language == "ru";
        let title = if russian {
            "Туннель отключён"
        } else {
            "Tunnel disconnected"
        };
        let body = if russian {
            format!("{name} · Relay переподключается")
        } else {
            format!("{name} · Relay is reconnecting")
        };
        let _ = app.notification().builder().title(title).body(body).show();
    }
    changed(app);
}

#[tauri::command]
fn stop_tunnel(app: AppHandle, state: State<'_, Desktop>, id: i64) -> Result<()> {
    state.lock()?.stop(id);
    changed(&app);
    Ok(())
}

#[tauri::command]
fn link_action(app: AppHandle, state: State<'_, Desktop>, id: i64, action: String) -> Result<()> {
    let address = state
        .lock()?
        .runs
        .get(&id)
        .and_then(|run| run.status.public_url.clone())
        .ok_or("linkUnavailable")?;
    match action.as_str() {
        "copy" => clipboard(&address),
        "open" => app
            .opener()
            .open_url(address, None::<&str>)
            .map_err(|_| "linkUnavailable"),
        _ => Err("invalidConfiguration"),
    }
}

#[tauri::command]
async fn local_services() -> Result<Vec<discovery::Service>> {
    tauri::async_runtime::spawn_blocking(discovery::discover)
        .await
        .map_err(|_| "discovery")?
}

#[tauri::command]
async fn local_origin_health(app: AppHandle) -> Result<Vec<discovery::OriginHealth>> {
    let ports = {
        let desktop = app.state::<Desktop>();
        let inner = desktop.lock()?;
        let gateway = inner.store.settings()?.gateway;
        let mut ports: BTreeSet<_> = inner
            .store
            .tunnels(Some(&gateway.server))?
            .into_iter()
            .filter_map(|(tunnel, _)| {
                (tunnel.published && inner.active(tunnel.id)).then_some(tunnel.port)
            })
            .collect();
        ports.extend(inner.quick.published_ports());
        ports
    };
    tauri::async_runtime::spawn_blocking(move || discovery::check_origins(ports))
        .await
        .map_err(|_| "discovery")
}

#[tauri::command]
fn save_project(
    app: AppHandle,
    state: State<'_, Desktop>,
    id: Option<i64>,
    name: String,
) -> Result<i64> {
    let id = state.lock()?.store.save_project(id, &name)?;
    changed(&app);
    Ok(id)
}

#[tauri::command]
fn delete_project(app: AppHandle, state: State<'_, Desktop>, id: i64) -> Result<()> {
    state.lock()?.store.delete_project(id)?;
    changed(&app);
    Ok(())
}

#[tauri::command]
fn set_membership(
    app: AppHandle,
    state: State<'_, Desktop>,
    id: i64,
    port: u16,
    add: bool,
) -> Result<()> {
    state.lock()?.store.membership(id, port, add)?;
    changed(&app);
    Ok(())
}

#[tauri::command]
fn clear_local_data(app: AppHandle, state: State<'_, Desktop>, consent: bool) -> Result<()> {
    if !consent {
        return Err("consentRequired");
    }
    let mut inner = state.lock()?;
    if inner.any_active() || inner.quick.active() {
        return Err("stopBeforeChange");
    }
    for (server, name) in inner.store.credentials()? {
        secrets::remove(&server, &name)?;
        inner.store.forget_credential(&server, &name)?;
    }
    inner.store.clear()?;
    inner.activity.clear();
    inner.health = None;
    inner.runs.clear();
    inner.quick = quick::QuickState::default();
    drop(inner);
    changed(&app);
    Ok(())
}

fn changed(app: &AppHandle) {
    let _ = app.emit_to("main", CHANGED, ());
}

#[cfg(target_os = "linux")]
fn clipboard(address: &str) -> Result<()> {
    static CLIPBOARD: Mutex<Option<arboard::Clipboard>> = Mutex::new(None);
    let mut guard = CLIPBOARD.lock().map_err(|_| "clipboard")?;
    if guard.is_none() {
        *guard = Some(arboard::Clipboard::new().map_err(|_| "clipboard")?);
    }
    if guard
        .as_mut()
        .ok_or("clipboard")?
        .set_text(address)
        .is_err()
    {
        *guard = None;
        return Err("clipboard");
    }
    Ok(())
}

#[cfg(not(target_os = "linux"))]
fn clipboard(address: &str) -> Result<()> {
    arboard::Clipboard::new()
        .and_then(|mut clipboard| clipboard.set_text(address))
        .map_err(|_| "clipboard")
}

fn show(app: &AppHandle) {
    if let Some(window) = app.get_webview_window("main") {
        let _ = window.show();
        let _ = window.set_focus();
    }
}

fn tray_menu(app: &AppHandle, russian: bool) -> tauri::Result<tauri::menu::Menu<tauri::Wry>> {
    MenuBuilder::new(app)
        .text(
            "show",
            if russian {
                "Открыть Relay"
            } else {
                "Open Relay"
            },
        )
        .text(
            "copy",
            if russian {
                "Скопировать последнюю ссылку"
            } else {
                "Copy latest public link"
            },
        )
        .text(
            "stop-all",
            if russian {
                "Остановить все туннели"
            } else {
                "Stop all tunnels"
            },
        )
        .separator()
        .text(
            "quit",
            if russian {
                "Выйти из Relay"
            } else {
                "Quit Relay"
            },
        )
        .build()
}

fn tray_action(app: &AppHandle, action: &str) {
    match action {
        "show" => show(app),
        "quit" => quit(app),
        "copy" => {
            let state = app.state::<Desktop>();
            let address = state.lock().ok().and_then(|inner| {
                inner
                    .runs
                    .values()
                    .filter(|run| run.status.phase == Phase::Connected)
                    .max_by_key(|run| run.status.connected_at)
                    .and_then(|run| run.status.public_url.clone())
                    .or_else(|| inner.quick.first_link())
            });
            if let Some(address) = address {
                let _ = clipboard(&address);
            }
        }
        "stop-all" => {
            let state = app.state::<Desktop>();
            if let Ok(mut inner) = state.lock() {
                let ids: Vec<_> = inner.runs.keys().copied().collect();
                for id in ids {
                    inner.stop(id);
                }
                inner.quick.end_all();
            }
            changed(app);
        }
        _ => {}
    }
}

fn quit(app: &AppHandle) {
    let state = app.state::<Desktop>();
    let mut children = Vec::new();
    if let Ok(mut inner) = state.lock() {
        if inner.quitting {
            return;
        }
        inner.quitting = true;
        children.extend(inner.quick.end_all());
        for run in inner.runs.values_mut() {
            if let Some(running) = &mut run.running {
                running.pipe.take();
                children.push(running.child.clone());
            }
        }
        drop(inner);
    }
    children.extend(hosting::end_preview(app));
    if children.is_empty() {
        app.exit(0);
        return;
    }
    let app = app.clone();
    std::thread::spawn(move || {
        let deadline = Instant::now() + Duration::from_secs(3);
        loop {
            children.retain(|child| {
                child
                    .lock()
                    .is_ok_and(|mut child| matches!(child.try_wait(), Ok(None)))
            });
            if children.is_empty() || Instant::now() >= deadline {
                break;
            }
            std::thread::sleep(Duration::from_millis(30));
        }
        for child in children {
            if let Ok(mut child) = child.lock() {
                let _ = child.kill();
                let _ = child.wait();
            }
        }
        app.exit(0);
    });
}

fn main() {
    #[cfg(target_os = "linux")]
    if std::env::var_os("WEBKIT_DISABLE_DMABUF_RENDERER").is_none()
        && std::path::Path::new("/proc/driver/nvidia/version").exists()
    {
        // SAFETY: invoked at process startup before spawning threads.
        unsafe {
            std::env::set_var("WEBKIT_DISABLE_DMABUF_RENDERER", "1");
        }
    }
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_dialog::init())
        .manage(hosting::PreviewState::default())
        .plugin(tauri_plugin_notification::init())
        .setup(|app| {
            let path = match std::env::var_os("RELAY_TEST_PROFILE") {
                Some(base) if std::path::Path::new(&base).is_absolute() => {
                    std::path::Path::new(&base).join("relay-desktop-test")
                }
                _ => app.path().app_data_dir()?,
            };
            std::fs::create_dir_all(&path)?;
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o700))?;
            }
            #[cfg(any(target_os = "linux", windows))]
            if control::focus_existing(&path) {
                std::process::exit(0);
            }
            let store = Store::open(&path.join("relay.sqlite3")).map_err(std::io::Error::other)?;
            let settings = store.settings().map_err(std::io::Error::other)?;
            let russian = settings.language == "ru";
            app.manage(Desktop(Mutex::new(Inner {
                store,
                runs: HashMap::new(),
                quick: quick::QuickState::default(),
                activity: VecDeque::new(),
                health: None,
                started_at: now(),
                quitting: false,
            })));
            control::start(app.handle(), &path)?;
            let tray = TrayIconBuilder::with_id("relay");
            #[cfg(target_os = "macos")]
            let tray = tray.icon_templated(tauri::image::Image::from_bytes(include_bytes!(
                "../icons/tray.png"
            ))?);
            #[cfg(not(target_os = "macos"))]
            let tray = tray.icon(tauri::image::Image::from_bytes(include_bytes!(
                "../icons/32x32.png"
            ))?);
            #[cfg(windows)]
            let tray = tray
                .show_menu_on_left_click(false)
                .on_tray_icon_event(|tray, event| {
                    if let tauri::tray::TrayIconEvent::Click {
                        button: tauri::tray::MouseButton::Left,
                        button_state: tauri::tray::MouseButtonState::Up,
                        ..
                    } = event
                    {
                        show(tray.app_handle());
                    }
                });
            tray.tooltip("Relay")
                .menu(&tray_menu(app.handle(), russian)?)
                .on_menu_event(|app, event| tray_action(app, event.id().as_ref()))
                .build(app)?;
            #[cfg(all(target_os = "macos", feature = "qa-capture"))]
            qa_capture::setup(app)?;
            if let Some(window) = app.get_webview_window("main") {
                set_layout(window.clone(), false).map_err(std::io::Error::other)?;
                window.show()?;
            }
            Ok(())
        })
        .on_window_event(|window, event| {
            if let WindowEvent::CloseRequested { api, .. } = event {
                api.prevent_close();
                let state = window.state::<Desktop>();
                let stay = state
                    .lock()
                    .is_ok_and(|inner| inner.store.settings().is_ok_and(|s| s.keep_running));
                if stay {
                    let _ = window.hide();
                } else {
                    quit(window.app_handle());
                }
            }
        })
        .invoke_handler(tauri::generate_handler![
            snapshot,
            save_settings,
            check_gateway,
            save_tunnel,
            prompt_token,
            delete_tunnel,
            start_tunnel,
            stop_tunnel,
            link_action,
            local_services,
            local_origin_health,
            save_project,
            delete_project,
            set_membership,
            clear_local_data,
            register_device,
            open_local,
            set_layout,
            quick::quick_start,
            quick::quick_preflight,
            quick::quick_stop,
            quick::quick_check,
            quick::quick_link,
            quick::quick_recording,
            cloud::managed_sign_in,
            cloud::account_register,
            cloud::account_register_verify,
            cloud::account_register_resend,
            cloud::account_login,
            cloud::account_login_verify,
            cloud::account_password_reset_request,
            cloud::account_password_reset_confirm,
            cloud::account_sign_out,
            cloud::account_tunnels,
            cloud::account_link,
            cloud::admin_domains,
            cloud::managed_publish,
            hosting::hosting_action,
            hosting::hosting_prepare,
            hosting::hosting_folder,
            hosting::hosting_link,
            hosting::preview_plan,
            hosting::preview_run,
            hosting::preview_stop,
            hosting::preview_status,
        ])
        .build(tauri::generate_context!())
        .expect("initialize Relay");
    app.run(|app, event| match event {
        #[cfg(target_os = "macos")]
        RunEvent::Reopen {
            has_visible_windows: false,
            ..
        } => show(app),
        RunEvent::ExitRequested { api, .. } => {
            let state = app.state::<Desktop>();
            if state.lock().is_ok_and(|inner| !inner.quitting) {
                api.prevent_exit();
                quit(app);
            }
        }
        _ => {}
    });
}
