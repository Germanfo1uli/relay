use crate::{Desktop, discovery, quick, show};
use serde::Deserialize;
use serde_json::{Value, json};
#[cfg(unix)]
use std::fs::OpenOptions;
#[cfg(unix)]
use std::io::{BufRead, BufReader, Read, Write};
#[cfg(unix)]
use std::os::unix::fs::{OpenOptionsExt, PermissionsExt};
#[cfg(unix)]
use std::os::unix::net::{UnixListener, UnixStream};
#[cfg(unix)]
use std::path::Path;
use std::sync::mpsc;
#[cfg(unix)]
use std::time::Duration;
use tauri::{AppHandle, Manager};

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
struct Request {
    version: u8,
    action: String,
    #[serde(default)]
    port: u16,
}

#[cfg(unix)]
pub fn start(app: &AppHandle, directory: &Path) -> std::io::Result<()> {
    let path = directory.join("control.sock");
    if path.as_os_str().as_encoded_bytes().len() >= 103 {
        // macOS limits Unix socket paths. The UI can still use native IPC.
        return Ok(());
    }
    let lock = OpenOptions::new()
        .create(true)
        .truncate(false)
        .mode(0o600)
        .read(true)
        .write(true)
        .open(directory.join("control.lock"))?;
    lock.try_lock().map_err(std::io::Error::other)?;
    match std::fs::remove_file(&path) {
        Ok(()) => (),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => (),
        Err(error) => return Err(error),
    }
    let listener = UnixListener::bind(&path)?;
    std::fs::set_permissions(&path, std::fs::Permissions::from_mode(0o600))?;

    let app = app.clone();
    std::thread::spawn(move || {
        let _lock = lock;
        for stream in listener.incoming().flatten() {
            let _ = exchange(&app, stream);
        }
    });
    Ok(())
}

#[cfg(unix)]
fn exchange(app: &AppHandle, mut stream: UnixStream) -> std::io::Result<()> {
    stream.set_read_timeout(Some(Duration::from_secs(2)))?;
    stream.set_write_timeout(Some(Duration::from_secs(2)))?;
    let mut reader = BufReader::with_capacity(256, (&stream).take(257));
    let mut frame = Vec::new();
    reader.read_until(b'\n', &mut frame)?;
    serde_json::to_writer(&mut stream, &reply(app, &frame))?;
    stream.write_all(b"\n")
}

fn reply(app: &AppHandle, frame: &[u8]) -> Value {
    let request = if frame.len() <= 256 && frame.last() == Some(&b'\n') {
        serde_json::from_slice::<Request>(frame).ok()
    } else {
        None
    };
    match request {
        Some(request) if request.version == 1 => match dispatch(app, request) {
            Ok(value) => json!({ "result": value }),
            Err(error) => json!({ "error": error }),
        },
        _ => json!({ "error": "invalidRequest" }),
    }
}

fn dispatch(app: &AppHandle, request: Request) -> crate::model::Result<Value> {
    let state = app.state::<Desktop>();
    let port = request.port;
    match request.action.as_str() {
        "discover" => Ok(json!(discovery::discover()?)),
        "list" => {
            let inner = state.lock()?;
            let configured = inner.store.settings()?.gateway.server;
            let stored: Vec<_> = inner
                .store
                .tunnels(Some(&configured))?
                .into_iter()
                .map(|(row, _)| {
                    json!({"port": row.port, "name": row.name, "status":
                        inner.runs.get(&row.id).map(|run| run.status.clone()).unwrap_or_default()})
                })
                .collect();
            Ok(json!({"quick":inner.quick.summaries(), "selfHosted":stored}))
        }
        "inspect" if port != 0 => Ok(json!(
            state.lock()?.quick.view(port).ok_or("linkUnavailable")?
        )),
        "check" if port != 0 => {
            quick::check(&state, port)?;
            Ok(json!({"status":"checking"}))
        }
        "stop" if port != 0 => {
            quick::stop(app, &state, port)?;
            Ok(json!({"status":"stopping"}))
        }
        "publish" if port != 0 => {
            let language = state.lock()?.store.settings()?.language;
            if state.lock()?.quick.is_running(port) {
                return Err("alreadyRunning");
            }
            if !confirm(app, &language, port)? {
                return Err("consentRequired");
            }
            quick::start(app, &state, port, true, "cloudflare")?;
            Ok(json!({"status":"connecting", "port":port}))
        }
        "focus" => {
            show(app);
            Ok(json!({"status":"shown"}))
        }
        _ => Err("invalidRequest"),
    }
}

fn confirm(app: &AppHandle, language: &str, port: u16) -> crate::model::Result<bool> {
    let (send, receive) = mpsc::sync_channel(1);
    let russian = language == "ru";
    let handle = app.clone();
    app.run_on_main_thread(move || {
        show(&handle);
        let window = handle.get_webview_window("main");
        let _ = send.send(native_confirm(window.as_ref(), port, russian));
    })
    .map_err(|_| "nativeDialog")?;
    receive.recv().map_err(|_| "nativeDialog")?
}

#[cfg(target_os = "macos")]
fn native_confirm(
    _window: Option<&tauri::WebviewWindow>,
    port: u16,
    russian: bool,
) -> crate::model::Result<bool> {
    use objc2::MainThreadMarker;
    use objc2_app_kit::{NSAlert, NSAlertFirstButtonReturn};
    use objc2_foundation::NSString;
    let marker = MainThreadMarker::new().ok_or("nativeDialog")?;
    let dialog = NSAlert::new(marker);
    let (title, body, allow, cancel) = if russian {
        (
            "Опубликовать локальный сайт",
            format!(
                "Запрос из CLI или MCP предлагает опубликовать localhost:{port} через Cloudflare Quick Tunnel. Любой, у кого есть ссылка, получит доступ."
            ),
            "Опубликовать",
            "Отмена",
        )
    } else {
        (
            "Publish a local site",
            format!(
                "A CLI or MCP request wants to publish localhost:{port} using Cloudflare Quick Tunnel. Anyone with the link can open it."
            ),
            "Publish",
            "Cancel",
        )
    };
    dialog.setMessageText(&NSString::from_str(title));
    dialog.setInformativeText(&NSString::from_str(&body));
    dialog.addButtonWithTitle(&NSString::from_str(allow));
    dialog.addButtonWithTitle(&NSString::from_str(cancel));
    Ok(dialog.runModal() == NSAlertFirstButtonReturn)
}

#[cfg(windows)]
#[path = "control_windows.rs"]
mod windows;
#[cfg(windows)]
use windows::native_confirm;
#[cfg(windows)]
pub(crate) use windows::wide;
#[cfg(windows)]
pub use windows::{focus_existing, start};

#[cfg(target_os = "linux")]
#[path = "control_linux.rs"]
mod linux;
#[cfg(target_os = "linux")]
use linux::native_confirm;

#[cfg(target_os = "linux")]
pub fn focus_existing(directory: &Path) -> bool {
    let Ok(mut stream) = UnixStream::connect(directory.join("control.sock")) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_secs(1)));
    let _ = stream.set_write_timeout(Some(Duration::from_secs(1)));
    if stream
        .write_all(b"{\"version\":1,\"action\":\"focus\"}\n")
        .is_err()
    {
        return false;
    }
    let mut response = String::new();
    let mut reader = BufReader::new(stream.take(512));
    if reader.read_line(&mut response).is_err() {
        return false;
    }
    response.contains("\"result\"")
}
