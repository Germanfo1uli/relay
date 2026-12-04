use crate::model::{AgentEvent, Gateway, Result, Tunnel, safe_code};
use serde::Serialize;
use std::io::{BufRead, BufReader, Write};
use std::path::PathBuf;
use std::process::{Child, ChildStdin, ChildStdout, Command, Stdio};
use std::sync::{Arc, Mutex};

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
}

pub struct Launched {
    pub child: Arc<Mutex<Child>>,
    pub input: ChildStdin,
    pub output: ChildStdout,
}

fn binary() -> Result<PathBuf> {
    let executable = std::env::current_exe().map_err(|_| "agentMissing")?;
    let bundled = executable.with_file_name("relay-agent");
    if bundled.is_file() {
        return Ok(bundled);
    }
    #[cfg(debug_assertions)]
    {
        let triple = if cfg!(target_arch = "aarch64") {
            "aarch64-apple-darwin"
        } else {
            "x86_64-apple-darwin"
        };
        let local = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
            .join("binaries")
            .join(format!("relay-agent-{triple}"));
        if local.is_file() {
            return Ok(local);
        }
    }
    Err("agentMissing")
}

fn launch(handshake: &Handshake<'_>) -> Result<Launched> {
    let mut child = Command::new(binary()?)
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
    })
}

pub fn doctor(gateway: &Gateway) -> Result<Option<String>> {
    let Launched {
        child,
        input,
        output,
    } = launch(&Handshake {
        version: 1,
        action: "doctor",
        server: &gateway.server,
        ca_file: &gateway.ca_file,
        resolve_loopback: gateway.resolve_loopback,
        name: "",
        token: "",
        port: 0,
    })?;
    drop(input);
    let mut reader = BufReader::new(output);
    let event = next_event(&mut reader);
    let mut child = child.lock().map_err(|_| "agentProtocol")?;
    let _ = child.wait();
    let Some(event) = event else {
        return Err("agentProtocol");
    };
    match event.status.as_str() {
        "healthy" => Ok(None),
        "error" => Ok(safe_code(event.code.as_deref()).or(Some("unreachable".into()))),
        _ => Err("agentProtocol"),
    }
}

pub fn next_event(reader: &mut BufReader<ChildStdout>) -> Option<AgentEvent> {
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
        if frame.len() + count > 8192 {
            return None;
        }
        frame.extend_from_slice(&available[..count]);
        reader.consume(count);
        if newline.is_some() {
            return serde_json::from_slice(&frame).ok();
        }
    }
}
