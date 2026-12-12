use crate::{Desktop, model::Result, process, secrets};
use serde::{Deserialize, Serialize};
use std::io::BufReader;
use std::process::{Child, ChildStdin};
use std::sync::{Arc, Mutex};
use tauri::{AppHandle, Emitter, Manager, State};
use tauri_plugin_dialog::DialogExt;
use tauri_plugin_opener::OpenerExt;

#[tauri::command]
pub async fn hosting_folder(
    app: AppHandle,
    window: tauri::WebviewWindow,
) -> Result<Option<String>> {
    #[cfg(all(target_os = "macos", feature = "qa-capture"))]
    if let Some(folder) = crate::qa_capture::hosting_folder() {
        return Ok(folder);
    }
    tauri::async_runtime::spawn_blocking(move || {
        app.dialog()
            .file()
            .set_parent(&window)
            .blocking_pick_folder()
            .map(|picked| {
                picked
                    .into_path()
                    .map_err(|_| "invalidBuild")?
                    .into_os_string()
                    .into_string()
                    .map_err(|_| "invalidBuild")
            })
            .transpose()
    })
    .await
    .map_err(|_| "hostingUnavailable")?
}

#[tauri::command]
pub async fn hosting_action(
    app: AppHandle,
    input: process::HostingInput,
) -> std::result::Result<serde_json::Value, process::HostingError> {
    tauri::async_runtime::spawn_blocking(move || {
        let settings = app.state::<Desktop>().lock()?.store.settings()?;
        if !settings.managed_gateway {
            return Err("managedUnauthorized".into());
        }
        if settings
            .account
            .as_ref()
            .is_some_and(|account| account.role != "admin")
            && !matches!(input.action.as_str(), "address-check")
            && !(input.action == "address-change" && input.kind == "tunnels")
        {
            return Err("adminRequired".into());
        }
        let gateway = settings.gateway.validated()?;
        let session = secrets::read(&gateway.server, crate::cloud::SESSION)
            .map_err(|_| "managedUnauthorized")?;
        if !input.plan_digest.is_empty() && !input.build_consent {
            return Err("consentRequired".into());
        }
        process::static_action(&gateway, &session, &input, |progress| {
            let _ = app.emit("relay-hosting-progress", progress);
        })
    })
    .await
    .map_err(|_| "hostingUnavailable")?
}

#[tauri::command]
pub async fn hosting_prepare(
    folder: String,
) -> std::result::Result<serde_json::Value, process::HostingError> {
    tauri::async_runtime::spawn_blocking(move || process::inspect_hosting(&folder))
        .await
        .map_err(|_| "hostingUnavailable")?
}

#[tauri::command]
pub fn hosting_link(app: AppHandle, address: String, copy: bool) -> Result<()> {
    let url = url::Url::parse(&address).map_err(|_| "invalidSite")?;
    if (url.scheme() != "https" && !crate::model::local_publication_url(&url))
        || !url.host_str().is_some_and(|host| {
            host.starts_with("static-")
                || host.ends_with(".relayhost.online")
                || host.ends_with(".relay-tunnels.test")
                || host.ends_with(".relay.localhost")
        })
        || url.query().is_some()
        || url.fragment().is_some()
        || url.path() != "/"
        || !url.username().is_empty()
        || url.password().is_some()
    {
        return Err("invalidSite");
    }
    if copy {
        crate::clipboard(&address)
    } else {
        app.opener()
            .open_url(address, None::<&str>)
            .map_err(|_| "linkUnavailable")
    }
}

#[derive(Debug, Clone, Deserialize, Serialize)]
pub struct PreviewStatus {
    status: String,
    #[serde(default)]
    port: u16,
    #[serde(default)]
    code: String,
    #[serde(default, rename = "existingExport")]
    existing_export: bool,
}

impl PreviewStatus {
    fn new(status: &str) -> Self {
        Self {
            status: status.into(),
            port: 0,
            code: String::new(),
            existing_export: false,
        }
    }
}

struct PreviewRun {
    active: bool,
    state: PreviewStatus,
    input: Option<ChildStdin>,
    child: Option<Arc<Mutex<Child>>>,
}

pub struct PreviewState(Mutex<PreviewRun>);
impl Default for PreviewState {
    fn default() -> Self {
        Self(Mutex::new(PreviewRun {
            active: false,
            state: PreviewStatus::new("idle"),
            input: None,
            child: None,
        }))
    }
}

#[tauri::command]
pub async fn preview_plan(folder: String) -> Result<serde_json::Value> {
    if !std::path::Path::new(&folder).is_absolute() {
        return Err("previewProject");
    }
    tauri::async_runtime::spawn_blocking(move || process::preview_plan(&folder))
        .await
        .map_err(|_| "previewProject")?
}

#[tauri::command]
pub fn preview_status(state: State<'_, PreviewState>) -> Result<PreviewStatus> {
    Ok(state.0.lock().map_err(|_| "previewFailed")?.state.clone())
}

#[tauri::command]
pub async fn preview_run(
    app: AppHandle,
    folder: String,
    digest: String,
    consent: bool,
) -> Result<()> {
    if !consent {
        return Err("consentRequired");
    }
    if !std::path::Path::new(&folder).is_absolute() || digest.len() != 64 {
        return Err("previewProject");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let state = app.state::<PreviewState>();
        let mut run = state.0.lock().map_err(|_| "previewFailed")?;
        if run.active {
            return Err("alreadyRunning");
        }
        let process::Launched {
            child,
            input,
            output,
        } = process::preview_run(&folder, &digest)?;
        run.active = true;
        run.input = Some(input);
        run.child = Some(child.clone());
        run.state = PreviewStatus::new("building");
        drop(run);
        let handle = app.clone();
        std::thread::spawn(move || {
            let state = handle.state::<PreviewState>();
            let mut reader = BufReader::new(output);
            while let Some(event) = process::next_frame::<PreviewStatus>(&mut reader) {
                if let Ok(mut run) = state.0.lock() {
                    if run.input.is_some() {
                        run.state = event;
                    }
                }
            }
            if let Ok(mut child) = child.lock() {
                let _ = child.wait();
            }
            if let Ok(mut run) = state.0.lock() {
                run.input.take();
                run.child = None;
                run.active = false;
                if run.state.status != "error" {
                    run.state = PreviewStatus::new("idle");
                }
            }
        });
        Ok(())
    })
    .await
    .map_err(|_| "previewFailed")?
}

#[tauri::command]
pub fn preview_stop(state: State<'_, PreviewState>) -> Result<()> {
    let mut run = state.0.lock().map_err(|_| "previewFailed")?;
    if run.input.take().is_some() {
        run.state = PreviewStatus::new("stopping");
    }
    Ok(())
}

pub fn end_preview(app: &AppHandle) -> Option<Arc<Mutex<Child>>> {
    let state = app.state::<PreviewState>();
    let mut run = state.0.lock().ok()?;
    run.input.take();
    run.child.clone()
}
