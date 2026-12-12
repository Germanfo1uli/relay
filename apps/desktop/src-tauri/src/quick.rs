use crate::{Desktop, Running, changed, clipboard, model::Result, process};
use serde::{Deserialize, Serialize};
use std::collections::{BTreeMap, VecDeque};
use std::io::{BufReader, Write};
use std::process::Child;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};
use tauri::{AppHandle, Manager, State};
use tauri_plugin_opener::OpenerExt;
use url::Url;

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct Traffic {
    method: String,
    path: String,
    status: u16,
    elapsed_ms: u64,
    at_ms: u64,
    bytes: i64,
    diagnostic: bool,
    request_headers: Option<BTreeMap<String, String>>,
    response_headers: Option<BTreeMap<String, String>>,
}

#[derive(Clone, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
struct WebsiteHealth {
    checked: u16,
    failed: u16,
    limited: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Event {
    status: String,
    public_url: Option<String>,
    code: Option<String>,
    http_status: Option<u16>,
    traffic: Option<Traffic>,
    health: Option<WebsiteHealth>,
}

#[derive(Clone, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct QuickView {
    port: u16,
    status: String,
    public_url: Option<String>,
    code: Option<String>,
    http_status: Option<u16>,
    traffic: VecDeque<Traffic>,
    paused: bool,
    active: bool,
    published: bool,
    checks: u64,
    provider: String,
    expires_at: Option<u64>,
    started_at: u64,
    health: Option<WebsiteHealth>,
}

struct QuickRun {
    running: Option<Running>,
    view: QuickView,
    last_traffic_update: Instant,
}

#[derive(Default)]
pub struct QuickState {
    runs: BTreeMap<u16, QuickRun>,
}

impl QuickState {
    pub fn view(&self, port: u16) -> Option<QuickView> {
        self.runs.get(&port).map(|run| run.view.clone())
    }

    pub fn summaries(&self) -> Vec<serde_json::Value> {
        self.runs.values().map(|run| serde_json::json!({
            "port": run.view.port, "status": run.view.status, "publicUrl": run.view.public_url,
            "code": run.view.code, "httpStatus": run.view.http_status,
            "provider": run.view.provider, "expiresAt": run.view.expires_at,
        })).collect()
    }

    pub fn is_running(&self, port: u16) -> bool {
        self.runs
            .get(&port)
            .is_some_and(|run| run.running.is_some())
    }

    pub fn published_ports(&self) -> impl Iterator<Item = u16> + '_ {
        self.runs.iter().filter_map(|(&port, run)| {
            (run.view.published && run.running.is_some()).then_some(port)
        })
    }

    pub fn snapshot(&self) -> Vec<QuickView> {
        self.runs.values().map(|run| run.view.clone()).collect()
    }

    pub fn active(&self) -> bool {
        self.runs.values().any(|run| run.running.is_some())
    }

    pub fn end_all(&mut self) -> Vec<Arc<Mutex<Child>>> {
        self.runs
            .values_mut()
            .filter_map(|run| {
                let process = run.running.as_mut()?;
                process.pipe.take();
                run.view.status = "stopping".into();
                run.view.public_url = None;
                run.view.http_status = None;
                Some(process.child.clone())
            })
            .collect()
    }

    pub fn first_link(&self) -> Option<String> {
        self.runs
            .values()
            .find_map(|run| run.view.public_url.clone())
    }
}

#[tauri::command]
pub async fn quick_start(app: AppHandle, port: u16, consent: bool, provider: String) -> Result<()> {
    tauri::async_runtime::spawn_blocking(move || {
        start(&app, &app.state::<Desktop>(), port, consent, &provider)
    })
    .await
    .map_err(|_| "quickStart")?
}

pub fn start(
    app: &AppHandle,
    state: &Desktop,
    port: u16,
    consent: bool,
    provider: &str,
) -> Result<()> {
    if !consent {
        return Err("consentRequired");
    }
    if port == 0 {
        return Err("invalidTunnel");
    }
    crate::discovery::require_website(port)?;
    let mut inner = state.lock()?;
    if inner.store.settings()?.account.is_some() {
        return Err("accountQuickUnavailable");
    }
    let runs = &inner.quick.runs;
    if inner.quitting || runs.get(&port).is_some_and(|run| run.running.is_some()) {
        return Err("alreadyRunning");
    }
    if provider != "cloudflare"
        && runs
            .values()
            .any(|run| run.running.is_some() && run.view.provider == provider)
    {
        return Err("providerBusy");
    }
    if runs.values().filter(|run| run.running.is_some()).count() >= 4 {
        return Err("tooManyTunnels");
    }
    let launched = process::quick(port, provider)?;
    inner
        .quick
        .runs
        .retain(|number, run| *number == port || run.running.is_some());
    inner.quick.runs.insert(
        port,
        QuickRun {
            running: Some(Running {
                child: launched.child.clone(),
                pipe: Some(launched.input),
            }),
            view: QuickView {
                port,
                status: "connecting".into(),
                public_url: None,
                code: None,
                http_status: None,
                traffic: VecDeque::new(),
                paused: false,
                active: true,
                published: false,
                checks: 0,
                started_at: crate::model::now(),
                health: None,
                provider: provider.into(),
                expires_at: (provider == "pinggy").then(|| crate::model::now() + 3_600_000),
            },
            last_traffic_update: Instant::now(),
        },
    );
    drop(inner);
    changed(app);

    let app = app.clone();
    std::thread::spawn(move || {
        let mut reader = BufReader::new(launched.output);
        while let Some(event) = process::next_frame(&mut reader) {
            handle_event(&app, port, event);
        }
        drop(reader);
        if let Ok(mut child) = launched.child.lock() {
            if matches!(child.try_wait(), Ok(None)) {
                let _ = child.kill();
            }
            let _ = child.wait();
        }
        if let Ok(mut inner) = app.state::<Desktop>().lock()
            && let Some(run) = inner.quick.runs.get_mut(&port)
        {
            run.running = None;
            run.view.active = false;
            run.view.public_url = None;
            if run.view.status == "stopping" {
                run.view.status = "stopped".into();
                run.view.code = None;
            } else if run.view.status != "error" {
                run.view.status = "error".into();
                run.view.code = Some("quickExited".into());
            }
        }
        changed(&app);
    });
    Ok(())
}

fn handle_event(app: &AppHandle, port: u16, event: Event) {
    let state = app.state::<Desktop>();
    let Ok(mut inner) = state.lock() else { return };
    let Some(run) = inner.quick.runs.get_mut(&port) else {
        return;
    };
    if run.view.status == "stopping" {
        return;
    }
    if let Some(traffic) = event.traffic {
        if run.view.paused {
            return;
        }
        run.view.traffic.push_front(traffic);
        run.view.traffic.truncate(80);
        if run.last_traffic_update.elapsed() < Duration::from_millis(250) {
            return;
        }
        run.last_traffic_update = Instant::now();
    } else {
        if !matches!(
            event.status.as_str(),
            "connecting"
                | "checking"
                | "published"
                | "warning"
                | "reconnecting"
                | "offline"
                | "error"
        ) {
            return;
        }
        if matches!(
            event.status.as_str(),
            "published" | "warning" | "offline" | "reconnecting"
        ) {
            run.view.checks += 1;
        }
        run.view.status = event.status;
        run.view.public_url = event
            .public_url
            .filter(|address| valid_link(address, &run.view.provider));
        run.view.published |= run.view.public_url.is_some()
            && matches!(run.view.status.as_str(), "published" | "warning");
        run.view.http_status = event.http_status;
        run.view.health = event.health;
        run.view.code = event.code.filter(|code| {
            matches!(
                code.as_str(),
                "quickMissing"
                    | "quickVersion"
                    | "quickStart"
                    | "quickProviderUnavailable"
                    | "quickExited"
                    | "localUnavailable"
                    | "publicUnavailable"
                    | "publicDNS"
                    | "websiteStatus"
                    | "localhostRedirect"
                    | "sshUnavailable"
                    | "sshHostKey"
                    | "sshSession"
                    | "addressChanged"
                    | "providerExpired"
                    | "edgeDNS"
                    | "edgeTLS"
                    | "edgeUnavailable"
                    | "originUnavailable"
                    | "originTimeout"
                    | "partialPage"
            )
        });
    }
    drop(inner);
    changed(app);
}

fn valid_link(address: &str, provider: &str) -> bool {
    let suffixes: &[&str] = match provider {
        "cloudflare" => &[".trycloudflare.com"],
        "pinggy" => &[
            ".run.pinggy-free.link",
            ".free.pinggy.online",
            ".a.pinggy.io",
        ],
        "localhost-run" => &[".app.lhr.life", ".lhr.life", ".lhr.rocks"],
        _ => return false,
    };
    Url::parse(address).is_ok_and(|url| {
        url.scheme() == "https"
            && url.username().is_empty()
            && url.password().is_none()
            && url.port().is_none()
            && url.path() == "/"
            && url.query().is_none()
            && url.fragment().is_none()
            && url.domain().is_some_and(|host| {
                suffixes.iter().any(|suffix| {
                    host.strip_suffix(suffix)
                        .is_some_and(crate::model::valid_label)
                })
            })
    })
}

#[tauri::command]
pub fn quick_stop(app: AppHandle, state: State<'_, Desktop>, port: u16) -> Result<()> {
    stop(&app, &state, port)
}

pub fn stop(app: &AppHandle, state: &Desktop, port: u16) -> Result<()> {
    let mut inner = state.lock()?;
    if let Some(run) = inner.quick.runs.get_mut(&port)
        && let Some(process) = run.running.as_mut()
    {
        run.view.status = "stopping".into();
        run.view.public_url = None;
        run.view.http_status = None;
        process.pipe.take();
    }
    drop(inner);
    changed(app);
    Ok(())
}

#[tauri::command]
pub fn quick_check(state: State<'_, Desktop>, port: u16) -> Result<()> {
    check(&state, port)
}

pub fn check(state: &Desktop, port: u16) -> Result<()> {
    let mut inner = state.lock()?;
    let pipe = inner
        .quick
        .runs
        .get_mut(&port)
        .and_then(|run| run.running.as_mut())
        .and_then(|process| process.pipe.as_mut())
        .ok_or("linkUnavailable")?;
    pipe.write_all(b"check\n").map_err(|_| "quickExited")
}

#[tauri::command]
pub fn quick_link(
    app: AppHandle,
    state: State<'_, Desktop>,
    port: u16,
    action: String,
) -> Result<()> {
    let address = state
        .lock()?
        .quick
        .runs
        .get(&port)
        .and_then(|run| run.view.public_url.clone())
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
pub fn quick_recording(
    app: AppHandle,
    state: State<'_, Desktop>,
    port: u16,
    action: String,
) -> Result<()> {
    let mut inner = state.lock()?;
    let run = inner.quick.runs.get_mut(&port).ok_or("linkUnavailable")?;
    match action.as_str() {
        "clear" => run.view.traffic.clear(),
        "pause" => run.view.paused = true,
        "resume" => run.view.paused = false,
        _ => return Err("invalidConfiguration"),
    }
    drop(inner);
    changed(&app);
    Ok(())
}

#[tauri::command]
pub async fn quick_preflight() -> Result<serde_json::Value> {
    tauri::async_runtime::spawn_blocking(process::preflight)
        .await
        .map_err(|_| "agentProtocol")?
}
