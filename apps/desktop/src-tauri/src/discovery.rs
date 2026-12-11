use crate::model::Result;
use serde::Serialize;
use std::collections::BTreeMap;
use std::io::{BufRead, BufReader, Write};
use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr, TcpStream};
#[cfg(target_os = "macos")]
use std::process::Command;
use std::sync::Mutex;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;
use std::time::Duration;

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Service {
    pub port: u16,
    pub process: String,
    pub pid: u32,
    pub framework: Option<String>,
    pub hint: Option<&'static str>,
}

pub fn discover() -> Result<Vec<Service>> {
    let candidates: Vec<_> = listeners()?.into_values().take(96).collect();
    let next = AtomicUsize::new(0);
    let found = Mutex::new(Vec::new());
    thread::scope(|scope| {
        for _ in 0..candidates.len().min(12) {
            scope.spawn(|| {
                while let Some(service) = candidates.get(next.fetch_add(1, Ordering::Relaxed)) {
                    if let Some(service) = probe(service.clone()) {
                        found.lock().expect("discovery list").push(service);
                    }
                }
            });
        }
    });
    let mut found = found.into_inner().map_err(|_| "discovery")?;
    found.sort_unstable_by_key(|service| service.port);
    Ok(found)
}

#[cfg(windows)]
#[path = "discovery_windows.rs"]
mod windows;
#[cfg(windows)]
use windows::listeners;

#[cfg(target_os = "linux")]
#[path = "discovery_linux.rs"]
mod linux;
#[cfg(target_os = "linux")]
use linux::listeners;

#[cfg(target_os = "macos")]
fn listeners() -> Result<BTreeMap<u16, Service>> {
    let output = Command::new("/usr/sbin/lsof")
        .args(["-w", "-nP", "-a", "-iTCP", "-sTCP:LISTEN", "-Fpcn"])
        .output()
        .map_err(|_| "discovery")?;
    if !output.status.success() && output.status.code() != Some(1) {
        return Err("discovery");
    }
    Ok(parse_listeners(&String::from_utf8_lossy(&output.stdout)))
}

#[cfg(target_os = "macos")]
fn parse_listeners(output: &str) -> BTreeMap<u16, Service> {
    let mut result = BTreeMap::new();
    let mut pid = None;
    let mut process = "";
    for line in output.lines() {
        if let Some(value) = line.strip_prefix('p') {
            pid = value.parse::<u32>().ok();
            process = "";
        } else if let Some(value) = line.strip_prefix('c') {
            process = value;
        } else if let Some(value) = line.strip_prefix('n') {
            let Some((host, port)) = value.rsplit_once(':') else {
                continue;
            };
            if matches!(
                process,
                "ControlCenter" | "relay-gateway" | "relay-agent" | "cloudflared" | "relay-desktop"
            ) {
                continue;
            }
            if !matches!(host, "127.0.0.1" | "*" | "[::]") {
                continue;
            }
            if let (Ok(port), Some(pid)) = (port.parse::<u16>(), pid) {
                result.entry(port).or_insert_with(|| Service {
                    port,
                    pid,
                    process: process
                        .chars()
                        .filter(|ch| !ch.is_control())
                        .take(72)
                        .collect(),
                    framework: None,
                    hint: None,
                });
            }
        }
    }
    result
}

fn probe(mut service: Service) -> Option<Service> {
    // A cold development route may compile on the first HEAD request.
    let timeout = Duration::from_millis(800);
    let (address, mut stream) = [
        SocketAddr::from((Ipv4Addr::LOCALHOST, service.port)),
        SocketAddr::from((Ipv6Addr::LOCALHOST, service.port)),
    ]
    .into_iter()
    .find_map(|address| {
        TcpStream::connect_timeout(&address, timeout)
            .ok()
            .map(|stream| (address, stream))
    })?;
    stream.set_read_timeout(Some(timeout)).ok()?;
    stream.set_write_timeout(Some(timeout)).ok()?;
    write!(
        stream,
        "HEAD / HTTP/1.1\r\nHost: {address}\r\nConnection: close\r\n\r\n"
    )
    .ok()?;
    let started = std::time::Instant::now();
    let mut read = BufReader::new(stream);
    let mut header = Vec::new();
    // Bound byte count and elapsed time independently of origin behavior.
    while header.len() < 4096 && started.elapsed() < timeout {
        let bytes = match read.fill_buf() {
            Ok(bytes) => bytes,
            Err(_) => break,
        };
        if bytes.is_empty() {
            break;
        }
        let count = bytes.len().min(4096 - header.len());
        header.extend_from_slice(&bytes[..count]);
        read.consume(count);
        if header.windows(4).any(|window| window == b"\r\n\r\n") {
            break;
        }
    }
    let header = String::from_utf8_lossy(&header).to_ascii_lowercase();
    let mut lines = header.lines();
    let mut parts = lines.next()?.split_ascii_whitespace();
    if !matches!(parts.next()?, "http/1.0" | "http/1.1")
        || !(100..=599).contains(&parts.next()?.parse::<u16>().ok()?)
    {
        return None;
    }
    let detected = [
        ("x-powered-by: next.js", "Next.js"),
        ("x-powered-by: express", "Express"),
        ("x-powered-by: nuxt", "Nuxt"),
        ("server: werkzeug", "Werkzeug"),
        ("server: uvicorn", "Uvicorn"),
        ("server: wsgiserver", "WSGIServer"),
        ("server: relay-fixture", "Relay fixture"),
    ]
    .into_iter()
    .find(|(prefix, _)| header.lines().any(|line| line.starts_with(prefix)));
    if let Some((_, framework)) = detected {
        service.framework = Some(framework.into());
        service.hint = Some("header");
    } else {
        let process = service.process.to_ascii_lowercase();
        let guessed = match (process.as_str(), service.port) {
            ("node", 5173 | 4173) => Some("Vite"),
            ("node", 4200) => Some("Angular"),
            ("node", 4321) => Some("Astro"),
            ("node", 3000) => Some("Next.js / Nuxt / React"),
            ("php", 8000) => Some("Laravel / PHP"),
            ("java", 8080) => Some("Spring Boot / Java"),
            _ => None,
        };
        service.framework = guessed.map(str::to_owned);
        service.hint = guessed.map(|_| "heuristic");
    }
    Some(service)
}

#[cfg(all(test, target_os = "macos"))]
mod tests {
    use super::*;

    #[test]
    fn ignores_interfaces_and_ipv6_only() {
        let result = parse_listeners(
            "p42\ncnode\nn*:5173\nn192.168.1.12:8000\nn[::1]:3000\np21\ncPython\nn127.0.0.1:5010\n",
        );
        assert_eq!(result.keys().copied().collect::<Vec<_>>(), [5010, 5173]);
        assert_eq!(result[&5173].pid, 42);
    }
}
