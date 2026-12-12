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
        } else if cfg!(all(target_os = "macos", target_arch = "aarch64")) {
            "aarch64-apple-darwin"
        } else if cfg!(target_os = "macos") {
            "x86_64-apple-darwin"
        } else if cfg!(target_arch = "aarch64") {
            "aarch64-unknown-linux-gnu"
        } else {
            "x86_64-unknown-linux-gnu"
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
    #[cfg(target_os = "linux")]
    if std::env::var_os("APPIMAGE").is_some() {
        for key in [
            "LD_LIBRARY_PATH",
            "LD_PRELOAD",
            "GIO_MODULE_DIR",
            "GDK_PIXBUF_MODULE_FILE",
            "GTK_PATH",
            "GTK_DATA_PREFIX",
            "GTK_EXE_PREFIX",
            "GSETTINGS_SCHEMA_DIR",
            "PYTHONHOME",
            "PYTHONPATH",
            "PERLLIB",
        ] {
            command.env_remove(key);
        }
    }
    let stderr = if std::env::var("RELAY_HMR_TRACE").as_deref() == Ok("true") {
        Stdio::inherit()
    } else {
        Stdio::null()
    };
    let mut child = command
        .arg("__desktop")
        .env_remove("RELAY_TOKEN")
        .env_remove("RELAY_TOKEN_FILE")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(stderr)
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

const CLOUDFLARED: &str = if cfg!(target_os = "linux") {
    "relay-cloudflared"
} else {
    "cloudflared"
};

pub fn quick(port: u16, provider: &str) -> Result<Launched> {
    let binary_path;
    let (action, cloudflared) = match provider {
        "cloudflare" => {
            binary_path = binary(CLOUDFLARED, "quickMissing")?;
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

#[derive(Clone, Deserialize, Serialize)]
pub struct AccountTunnel {
    #[serde(default)]
    pub disabled: bool,
    pub published: bool,
    pub name: String,
    pub url: String,
    pub active: bool,
}

#[derive(Deserialize, Serialize)]
pub struct AdminDomain {
    name: String,
    label: String,
    kind: String,
    owner: String,
    url: String,
    own: bool,
    active: bool,
    disabled: bool,
}

#[derive(Deserialize, Default)]
pub struct ManagedReply {
    #[serde(default)]
    pub domains: Vec<AdminDomain>,
    pub profile: Option<crate::model::Account>,
    #[serde(default)]
    pub tunnels: Vec<AccountTunnel>,
    pub session: Option<String>,
    pub name: Option<String>,
    pub token: Option<String>,
    #[serde(default, rename = "challenge_token")]
    pub challenge_token: Option<String>,
    #[serde(default, rename = "cooldown_seconds")]
    pub cooldown_seconds: Option<u16>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
struct AuthHandshake<'a> {
    version: u8,
    action: &'static str,
    server: &'a str,
    ca_file: &'a str,
    resolve_loopback: bool,
    #[serde(skip_serializing_if = "str::is_empty")]
    email: &'a str,
    #[serde(skip_serializing_if = "str::is_empty")]
    label: &'a str,
    #[serde(skip_serializing_if = "str::is_empty")]
    token: &'a str,
    #[serde(skip_serializing_if = "str::is_empty")]
    code: &'a str,
    #[serde(skip_serializing_if = "str::is_empty")]
    challenge_token: &'a str,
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
    managed_address(gateway, action, token, name, "")
}

fn map_managed_error(code: Option<&str>) -> &'static str {
    match code {
        Some("managedUnauthorized") => "managedUnauthorized",
        Some("domainUnavailable") => "domainUnavailable",
        Some("invalidCredentials") => "invalidCredentials",
        Some("emailTaken") => "emailTaken",
        Some("emailNotVerified") => "emailNotVerified",
        Some("invalidCode") => "invalidCode",
        Some("codeExpired") => "codeExpired",
        Some("codeAttemptsExceeded") => "codeAttemptsExceeded",
        Some("resendCooldown") => "resendCooldown",
        Some("mailUnavailable") => "mailUnavailable",
        Some("loginTaken") => "emailTaken",
        Some("registrationDisabled") => "registrationDisabled",
        Some("adminRequired") => "adminRequired",
        Some("managedNotEnabled") => "managedNotEnabled",
        Some("addressUnsupported") => "addressUnsupported",
        Some("addressTaken") => "addressTaken",
        Some("invalidAddress") => "invalidAddress",
        Some("unreachable") => "unreachable",
        Some("busy") => "busy",
        _ => "managedUnavailable",
    }
}

pub fn managed_address(
    gateway: &Gateway,
    action: &'static str,
    token: &str,
    name: &str,
    address: &str,
) -> Result<ManagedReply> {
    let mut handshake = hosting_handshake(gateway, action, token, name);
    handshake.address = address;
    let event: ManagedEvent = single_frame(&handshake)?;
    event.managed.ok_or(map_managed_error(event.code.as_deref()))
}

pub fn managed_auth(
    gateway: &Gateway,
    action: &'static str,
    email: &str,
    username: &str,
    secret: &str,
    code: &str,
    challenge_token: &str,
) -> Result<ManagedReply> {
    let handshake = AuthHandshake {
        version: 1,
        action,
        server: &gateway.server,
        ca_file: &gateway.ca_file,
        resolve_loopback: gateway.resolve_loopback,
        email,
        label: username,
        token: secret,
        code,
        challenge_token,
    };
    let event: ManagedEvent = single_frame(&handshake)?;
    event.managed.ok_or(map_managed_error(event.code.as_deref()))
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
    address: &'a str,
    kind: &'a str,
    static_version: &'a str,
    plan_digest: &'a str,
    spa: bool,
    report_progress: bool,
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
        address: "",
        kind: "",
        static_version: "",
        plan_digest: "",
        spa: false,
        report_progress: false,
    }
}

#[derive(Default, Deserialize)]
#[serde(default, rename_all = "camelCase")]
pub struct HostingInput {
    pub action: String,
    name: String,
    folder: String,
    label: String,
    pub address: String,
    report_progress: bool,
    pub plan_digest: String,
    pub build_consent: bool,
    pub kind: String,
    version: String,
    spa: bool,
}

#[derive(Deserialize)]
struct HostingReply {
    #[serde(default)]
    result: serde_json::Value,
    code: Option<String>,
    detail: Option<serde_json::Value>,
    progress: Option<serde_json::Value>,
}

#[derive(Serialize)]
#[serde(untagged)]
pub enum HostingError {
    Code(&'static str),
    Asset(serde_json::Value),
}

impl From<&'static str> for HostingError {
    fn from(code: &'static str) -> Self {
        Self::Code(code)
    }
}

fn read_hosting(handshake: &HostingHandshake<'_>) -> Result<serde_json::Value> {
    hosting_result(single_frame(handshake)?)
}

fn hosting_result(reply: HostingReply) -> Result<serde_json::Value> {
    match reply.code.as_deref() {
        None => Ok(reply.result),
        Some("managedUnauthorized") => Err("managedUnauthorized"),
        Some("hostingQuota") => Err("hostingQuota"),
        Some("hostingNotFound") => Err("hostingNotFound"),
        Some("hostingBusy") => Err("hostingBusy"),
        Some("invalidBuild") => Err("invalidBuild"),
        Some("addressUnsupported") => Err("addressUnsupported"),
        Some("addressTaken") => Err("addressTaken"),
        Some("invalidAddress") => Err("invalidAddress"),
        Some("previewProject") => Err("previewProject"),
        Some("previewFailed") => Err("previewFailed"),
        Some("previewChanged") => Err("previewChanged"),
        Some("buildToolMissing") => Err("buildToolMissing"),
        Some("buildInstallFailed") => Err("buildInstallFailed"),
        Some("staticBuildFailed") => Err("staticBuildFailed"),
        Some("nextNeedsServer") => Err("nextNeedsServer"),
        Some("nextSecurityUpdate") => Err("nextSecurityUpdate"),
        Some("unreachable") => Err("unreachable"),
        _ => Err("hostingUnavailable"),
    }
}

pub fn static_action(
    gateway: &Gateway,
    token: &str,
    input: &HostingInput,
    report: impl Fn(serde_json::Value),
) -> std::result::Result<serde_json::Value, HostingError> {
    let action = match input.action.as_str() {
        "list" => "static-list",
        "create" => "static-create",
        "update" => "static-update",
        "activate" => "static-activate",
        "delete" => "static-delete",
        "address-check" => "address-check",
        "address-change" => "address-change",
        _ => return Err("invalidConfiguration".into()),
    };
    let mut handshake = hosting_handshake(gateway, action, token, &input.name);
    handshake.folder = &input.folder;
    handshake.label = &input.label;
    handshake.address = &input.address;
    handshake.kind = &input.kind;
    handshake.static_version = &input.version;
    handshake.spa = input.spa;
    handshake.report_progress = input.report_progress;
    handshake.plan_digest = &input.plan_digest;
    if !input.report_progress {
        return read_hosting_detail(&handshake);
    }
    let Launched {
        child,
        input,
        output,
    } = launch(&handshake)?;
    drop(input);
    let mut reader = BufReader::new(output);
    let result = loop {
        let Some(mut reply) = next_frame::<HostingReply>(&mut reader) else {
            break Err("agentProtocol".into());
        };
        if let Some(progress) = reply.progress.take() {
            report(progress);
        } else {
            break hosting_detail(reply);
        }
    };
    drop(reader);
    let _ = child.lock().map_err(|_| "agentProtocol")?.wait();
    result
}

pub fn change_tunnel_address(
    gateway: &Gateway,
    token: &str,
    name: &str,
    address: &str,
) -> Result<()> {
    let mut handshake = hosting_handshake(gateway, "address-change", token, name);
    handshake.kind = "tunnels";
    handshake.address = address;
    read_hosting(&handshake).map(|_| ())
}

pub fn inspect_hosting(folder: &str) -> std::result::Result<serde_json::Value, HostingError> {
    let gateway = Gateway::default();
    let mut handshake = hosting_handshake(&gateway, "hosting-inspect", "", "");
    handshake.folder = folder;
    read_hosting_detail(&handshake)
}

fn read_hosting_detail(
    handshake: &HostingHandshake<'_>,
) -> std::result::Result<serde_json::Value, HostingError> {
    hosting_detail(single_frame(handshake)?)
}

fn hosting_detail(mut reply: HostingReply) -> std::result::Result<serde_json::Value, HostingError> {
    if reply.code.as_deref() == Some("invalidBuild") {
        if let Some(detail) = reply.detail.take() {
            return Err(HostingError::Asset(detail));
        }
    }
    hosting_result(reply).map_err(Into::into)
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
