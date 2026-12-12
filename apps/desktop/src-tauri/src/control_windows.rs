use std::fs::OpenOptions;
use std::io::{self, BufRead, BufReader as StdBufReader, Read, Write};
use std::path::Path;
use std::ptr::null_mut;
use std::time::Duration;
use tauri::AppHandle;
use tokio::io::{AsyncBufReadExt, AsyncReadExt, AsyncWriteExt, BufReader};
use tokio::net::windows::named_pipe::{NamedPipeServer, ServerOptions};
use windows_sys::Win32::Foundation::{HWND, LocalFree, S_OK};
use windows_sys::Win32::Security::Authorization::ConvertStringSecurityDescriptorToSecurityDescriptorW;
use windows_sys::Win32::Security::{PSECURITY_DESCRIPTOR, SECURITY_ATTRIBUTES};
use windows_sys::Win32::UI::Controls::{
    TASKDIALOG_BUTTON, TASKDIALOGCONFIG, TASKDIALOGCONFIG_0, TD_WARNING_ICON,
    TDF_ALLOW_DIALOG_CANCELLATION, TDF_POSITION_RELATIVE_TO_WINDOW, TaskDialogIndirect,
};
use windows_sys::Win32::UI::WindowsAndMessaging::{IDCANCEL, IDYES};

pub fn start(app: &AppHandle, directory: &Path) -> io::Result<()> {
    let lock = OpenOptions::new()
        .create(true)
        .truncate(false)
        .read(true)
        .write(true)
        .open(directory.join("control.lock"))?;
    lock.try_lock().map_err(io::Error::other)?;
    let mut random = [0; 16];
    getrandom::fill(&mut random).map_err(|error| io::Error::other(error.to_string()))?;
    let suffix: String = random.iter().map(|byte| format!("{byte:02x}")).collect();
    let name = format!(r"\\.\pipe\relay-desktop-{suffix}");
    let marker = directory.join("control.pipe");
    let app = app.clone();
    let (ready, result) = std::sync::mpsc::sync_channel(1);
    tauri::async_runtime::spawn(async move {
        let _lock = lock;
        let mut server = match pipe(&name) {
            Ok(server) => server,
            Err(error) => {
                let _ = ready.send(Err(error));
                return;
            }
        };
        let status =
            std::fs::File::create(&marker).and_then(|mut file| file.write_all(name.as_bytes()));
        let written = status.is_ok();
        let _ = ready.send(status);
        if !written {
            return;
        }
        while server.connect().await.is_ok() {
            let _ = exchange(&app, &mut server).await;
            if server.disconnect().is_err() {
                break;
            }
        }
        let _ = std::fs::remove_file(marker);
    });
    result.recv().map_err(io::Error::other)?
}

pub fn focus_existing(directory: &Path) -> bool {
    let Ok(marker) = std::fs::read_to_string(directory.join("control.pipe")) else {
        return false;
    };
    let name = marker.trim();
    let Some(suffix) = name.strip_prefix(r"\\.\pipe\relay-desktop-") else {
        return false;
    };
    if suffix.len() != 32
        || !suffix
            .bytes()
            .all(|byte| matches!(byte, b'0'..=b'9' | b'a'..=b'f'))
    {
        return false;
    }
    let Ok(mut pipe) = OpenOptions::new().read(true).write(true).open(name) else {
        return false;
    };
    if pipe
        .write_all(b"{\"version\":1,\"action\":\"focus\"}\n")
        .is_err()
        || pipe.flush().is_err()
    {
        return false;
    }
    let mut response = String::new();
    let mut reader = StdBufReader::new(pipe.take(512));
    if reader.read_line(&mut response).is_err() {
        return false;
    }
    response.contains("\"result\"")
}

fn pipe(name: &str) -> io::Result<NamedPipeServer> {
    // OW is the Windows Owner Rights SID. Only the creating user receives
    // access, and the pipe rejects connections arriving from another machine.
    let mut descriptor: PSECURITY_DESCRIPTOR = null_mut();
    let owner_only = wide("D:P(A;;GA;;;OW)");
    unsafe {
        if ConvertStringSecurityDescriptorToSecurityDescriptorW(
            owner_only.as_ptr(),
            1,
            &mut descriptor,
            null_mut(),
        ) == 0
        {
            return Err(io::Error::last_os_error());
        }
        let mut security = SECURITY_ATTRIBUTES {
            nLength: size_of::<SECURITY_ATTRIBUTES>() as u32,
            lpSecurityDescriptor: descriptor,
            bInheritHandle: 0,
        };
        let server = ServerOptions::new()
            .first_pipe_instance(true)
            .max_instances(1)
            .reject_remote_clients(true)
            .create_with_security_attributes_raw(
                name,
                (&mut security as *mut SECURITY_ATTRIBUTES).cast(),
            );
        LocalFree(descriptor);
        server
    }
}

async fn exchange(app: &AppHandle, server: &mut NamedPipeServer) -> io::Result<()> {
    let mut frame = Vec::new();
    let mut reader = BufReader::with_capacity(256, (&mut *server).take(257));
    tokio::time::timeout(Duration::from_secs(2), reader.read_until(b'\n', &mut frame)).await??;
    drop(reader);
    let handle = app.clone();
    let response = tauri::async_runtime::spawn_blocking(move || super::reply(&handle, &frame))
        .await
        .map_err(io::Error::other)?;
    let mut bytes = serde_json::to_vec(&response)?;
    bytes.push(b'\n');
    // Keep the connection until the client drains its reply. Disconnecting a
    // Windows pipe discards unread data, even after a successful write.
    tokio::time::timeout(Duration::from_secs(2), async {
        server.write_all(&bytes).await?;
        let mut done = [0];
        let _ = server.read(&mut done).await;
        Ok::<(), io::Error>(())
    })
    .await?
}

pub(super) fn native_confirm(
    window: Option<&tauri::WebviewWindow>,
    port: u16,
    russian: bool,
) -> crate::model::Result<bool> {
    let (title, body, allow, cancel) = if russian {
        (
            "Опубликовать локальный сайт",
            format!(
                "CLI или MCP запрашивает публикацию localhost:{port} через Cloudflare Quick Tunnel. Любой, у кого есть ссылка, получит доступ."
            ),
            "Опубликовать",
            "Отмена",
        )
    } else {
        (
            "Publish a local site",
            format!(
                "CLI or MCP requested to publish localhost:{port} using Cloudflare Quick Tunnel. Anyone with the link can open it."
            ),
            "Publish",
            "Cancel",
        )
    };
    let parent: HWND = window
        .and_then(|win| win.hwnd().ok())
        .map_or(null_mut(), |hwnd| hwnd.0);
    let caption = wide("Relay");
    let instruction = wide(title);
    let content = wide(&body);
    let allow_label = wide(allow);
    let cancel_label = wide(cancel);
    let buttons = [
        TASKDIALOG_BUTTON {
            nButtonID: IDYES,
            pszButtonText: allow_label.as_ptr(),
        },
        TASKDIALOG_BUTTON {
            nButtonID: IDCANCEL,
            pszButtonText: cancel_label.as_ptr(),
        },
    ];
    let config = TASKDIALOGCONFIG {
        cbSize: size_of::<TASKDIALOGCONFIG>() as u32,
        hwndParent: parent,
        dwFlags: TDF_POSITION_RELATIVE_TO_WINDOW | TDF_ALLOW_DIALOG_CANCELLATION,
        pszWindowTitle: caption.as_ptr(),
        Anonymous1: TASKDIALOGCONFIG_0 {
            pszMainIcon: TD_WARNING_ICON,
        },
        pszMainInstruction: instruction.as_ptr(),
        pszContent: content.as_ptr(),
        cButtons: buttons.len() as u32,
        pButtons: buttons.as_ptr(),
        nDefaultButton: IDCANCEL,
        ..Default::default()
    };
    let mut pressed = 0i32;
    let status = unsafe { TaskDialogIndirect(&config, &mut pressed, null_mut(), null_mut()) };
    if status != S_OK {
        Err("nativeDialog")
    } else {
        Ok(pressed == IDYES)
    }
}

pub(crate) fn wide(value: &str) -> Vec<u16> {
    value.encode_utf16().chain(std::iter::once(0)).collect()
}
