use crate::model::{AgentEvent, Gateway, Result, Tunnel, safe_code};
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use std::io::{BufRead, BufReader, Write};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::{Arc, Mutex};
use zeroize::Zeroize;

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct Handshake<'a> {
    version: u8,
    action: &'static str,
    server: &'a str,
    ca_file: &'a str,
    resolve_loopback: bool,
    name: &'a str,
    token: &'a str,
    port: u16,
    #[serde(skip_serializing_if = "str::is_empty")]
    cloudflared: &'a str,
}

pub struct Launched {
    pub child: Arc<Mutex<Child>>,
    pub input: ChildStdin,
    pub output: ChildStdout,
}

fn binary(name: &str, missing: &'static str) -> Result<PathBuf> {
    let executable = std::env::current_exe().map_err(|_| "agentMissing")?;
    let suffix = std::env::consts::EXE_SUFFIX;
    let bundled = executable.with_file_name(format!("{name}{suffix}"));
    if bundled.is_file() {
        return Ok(bundled);
    }
    #[cfg(debug_assertions)]
    {
        let triple = if cfg!(all(windows, target_arch = "aarch64")) {
            "aarch64-pc-windows-msvc"
        } else if cfg!(windows) {
            "x86_64-pc-windows-msvc"
        } else if cfg!(target_arch = "aarch64") {
            "aarch64-apple-darwin"
        } else {
            "x86_64-apple-darwin"
        };
        let local = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(format!("{name}-{triple}{suffix}"));
        if local.is_file() {
            return Ok(local);
        }
    }
    Err(missing)
}

fn launch(handshake: &impl Serialize) -> Result<Launched> {
    let mut command = Command::new(binary("relay-agent", "agentMissing")?);
    #[cfg(target_os = "macos")]
    {
        let path = std::env::var("PATH").unwrap_or_default();
        command.env(
            "PATH",
            format!("{path}:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"),
        );
    }
    #[cfg(windows)]
    {
        use std::os::windows::process::CommandExt;
        command.creation_flags(0x0800_0000); // CREATE_NO_WINDOW
    }
    let mut child = command
        .arg("__desktop")
        .env_remove("RELAY_TOKEN")
        .env_remove("RELAY_TOKEN_FILE")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|_| "agentSpawn")?;
    let (Some(mut input), Some(output)) = (child.stdin.take(), child.stdout.take()) else {
        let _ = child.kill();
        let _ = child.wait();
        return Err("agentSpawn");
    };
    if serde_json::to_writer(&mut input, handshake).is_err() || input.write_all(b"\n").is_err() {
        let _ = child.kill();
        let _ = child.wait();
        return Err("agentSpawn");
    }
    Ok(Launched {
        child: Arc::new(Mutex::new(child)),
        input,
        output,
    })
}

pub fn share(gateway: &Gateway, tunnel: &Tunnel, token: &str) -> Result<Launched> {
    launch(&Handshake {
        version: 1,
        action: "share",
        server: &gateway.server,
        ca_file: &gateway.ca_file,
        resolve_loopback: gateway.resolve_loopback,
        name: &tunnel.name,
        token,
        port: tunnel.port,
        cloudflared: "",
    })
}

pub fn quick(port: u16, provider: &str) -> Result<Launched> {
    let binary_path;
    let (action, cloudflared) = match provider {
        "cloudflare" => {
            binary_path = binary("cloudflared", "quickMissing")?;
            ("quick", binary_path.to_str().ok_or("quickMissing")?)
        }
        "pinggy" => ("pinggy", ""),
        "localhost-run" => ("localhost-run", ""),
        _ => return Err("invalidConfiguration"),
    };
    launch(&Handshake {
        version: 1,
        action,
        server: "",
        ca_file: "",
        resolve_loopback: false,
        name: "",
        token: "",
        port,
        cloudflared,
    })
}

pub fn preflight() -> Result<serde_json::Value> {
    single_frame(&Handshake {
        version: 1,
        action: "preflight",
        server: "",
        ca_file: "",
        resolve_loopback: false,
        name: "",
        token: "",
        port: 0,
        cloudflared: "",
    })
}

pub fn doctor(gateway: &Gateway) -> Result<Option<String>> {
    let event: AgentEvent = single_frame(&Handshake {
        version: 1,
        action: "doctor",
        server: &gateway.server,
        ca_file: &gateway.ca_file,
        resolve_loopback: gateway.resolve_loopback,
        name: "",
        token: "",
        port: 0,
        cloudflared: "",
    })?;
    match event.status.as_str() {
        "healthy" => Ok(None),
        "error" => Ok(safe_code(event.code.as_deref()).or(Some("unreachable".into()))),
        _ => Err("agentProtocol"),
    }
}

#[derive(Deserialize, Default)]
pub struct ManagedReply {
    pub session: Option<String>,
    pub name: Option<String>,
    pub token: Option<String>,
}

#[derive(Deserialize)]
struct ManagedEvent {
    code: Option<String>,
    managed: Option<ManagedReply>,
}

pub fn managed(
    gateway: &Gateway,
    action: &'static str,
    token: &str,
    name: &str,
) -> Result<ManagedReply> {
    let event: ManagedEvent = single_frame(&Handshake {
        version: 1,
        action,
        server: &gateway.server,
        ca_file: &gateway.ca_file,
        resolve_loopback: gateway.resolve_loopback,
        name,
        token,
        port: 0,
        cloudflared: "",
    })?;
    event.managed.ok_or(match event.code.as_deref() {
        Some("managedUnauthorized") => "managedUnauthorized",
        Some("managedNotEnabled") => "managedNotEnabled",
        Some("unreachable") => "unreachable",
        Some("busy") => "busy",
        _ => "managedUnavailable",
    })
}

fn single_frame<T: DeserializeOwned>(handshake: &impl Serialize) -> Result<T> {
    let Launched {
        child,
        input,
        output,
    } = launch(handshake)?;
    drop(input);
    let mut reader = BufReader::new(output);
    let event = next_frame(&mut reader);
    drop(reader);
    let mut child = child.lock().map_err(|_| "agentProtocol")?;
    let _ = child.wait();
    event.ok_or("agentProtocol")
}

pub fn next_event(reader: &mut BufReader<ChildStdout>) -> Option<AgentEvent> {
    next_frame(reader)
}

pub fn next_frame<T: DeserializeOwned>(reader: &mut BufReader<ChildStdout>) -> Option<T> {
    let bytes = reader.fill_buf().ok()?;
    if bytes.is_empty() {
        return None;
    }
    let mut frame = Vec::with_capacity(256);
    loop {
        let available = reader.fill_buf().ok()?;
        if available.is_empty() {
            return None;
        }
        let newline = available.iter().position(|byte| *byte == b'\n');
        let count = newline.map_or(available.len(), |index| index + 1);
        if frame.len() + count > 96 * 1024 {
            return None;
        }
        frame.extend_from_slice(&available[..count]);
        reader.consume(count);
        if newline.is_some() {
            let result = serde_json::from_slice(&frame).ok();
            frame.zeroize();
            return result;
        }
    }
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct HostingHandshake<'a> {
    #[serde(flatten)]
    base: Handshake<'a>,
    folder: &'a str,
    label: &'a str,
    static_version: &'a str,
    plan_digest: &'a str,
    spa: bool,
}

fn hosting_handshake<'a>(
    gateway: &'a Gateway,
    action: &'static str,
    token: &'a str,
    name: &'a str,
) -> HostingHandshake<'a> {
    HostingHandshake {
        base: Handshake {
            version: 1,
            action,
            server: &gateway.server,
            ca_file: &gateway.ca_file,
            resolve_loopback: gateway.resolve_loopback,
            name,
            token,
            port: 0,
            cloudflared: "",
        },
        folder: "",
        label: "",
        static_version: "",
        plan_digest: "",
        spa: false,
    }
}

#[derive(Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct HostingInput {
    pub action: String,
    name: String,
    folder: String,
    label: String,
    version: String,
    spa: bool,
}

#[derive(Deserialize)]
struct HostingReply {
    #[serde(default)]
    result: serde_json::Value,
    code: Option<String>,
}

fn read_hosting(handshake: &HostingHandshake<'_>) -> Result<serde_json::Value> {
    let reply: HostingReply = single_frame(handshake)?;
    match reply.code.as_deref() {
        None => Ok(reply.result),
        Some("managedUnauthorized") => Err("managedUnauthorized"),
        Some("hostingQuota") => Err("hostingQuota"),
        Some("hostingNotFound") => Err("hostingNotFound"),
        Some("hostingBusy") => Err("hostingBusy"),
        Some("invalidBuild") => Err("invalidBuild"),
        Some("previewProject") => Err("previewProject"),
        Some("unreachable") => Err("unreachable"),
        _ => Err("hostingUnavailable"),
    }
}

pub fn static_action(
    gateway: &Gateway,
    token: &str,
    input: &HostingInput,
) -> Result<serde_json::Value> {
    let action = match input.action.as_str() {
        "list" => "static-list",
        "create" => "static-create",
        "update" => "static-update",
        "activate" => "static-activate",
        "delete" => "static-delete",
        _ => return Err("invalidConfiguration"),
    };
    let mut handshake = hosting_handshake(gateway, action, token, &input.name);
    handshake.folder = &input.folder;
    handshake.label = &input.label;
    handshake.static_version = &input.version;
    handshake.spa = input.spa;
    read_hosting(&handshake)
}

pub fn preview_plan(folder: &str) -> Result<serde_json::Value> {
    let gateway = Gateway::default();
    let mut handshake = hosting_handshake(&gateway, "preview-plan", "", "");
    handshake.folder = folder;
    read_hosting(&handshake)
}

pub fn preview_run(folder: &str, digest: &str) -> Result<Launched> {
    let gateway = Gateway::default();
    let mut handshake = hosting_handshake(&gateway, "preview-run", "", "");
    handshake.folder = folder;
    handshake.plan_digest = digest;
    launch(&handshake)
}
