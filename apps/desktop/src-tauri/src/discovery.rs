use crate::model::Result;
use serde::Serialize;
use std::collections::{BTreeMap, BTreeSet};
use std::io::{BufRead, BufReader, Write};
use std::net::{Ipv4Addr, Ipv6Addr, SocketAddr, TcpStream};
#[cfg(target_os = "macos")]
use std::process::Command;
use std::sync::Mutex;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::thread;
use std::time::{Duration, Instant};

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
    let candidates: Vec<_> = listeners()?
        .into_values()
        .filter(|service| !excluded_process(&service.process))
        .take(96)
        .collect();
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
        .args([
            "-w",
            "-nP",
            "+c",
            "0",
            "-a",
            "-iTCP",
            "-sTCP:LISTEN",
            "-Fpcn",
        ])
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

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct OriginHealth {
    pub port: u16,
    pub status: Option<u16>,
    pub response_ms: Option<u64>,
    pub checked_at: u64,
}

pub fn check_origins(ports: BTreeSet<u16>) -> Vec<OriginHealth> {
    thread::scope(|scope| {
        let probes: Vec<_> = ports
            .into_iter()
            .map(|port| {
                scope.spawn(move || {
                    let result = probe_http(port);
                    OriginHealth {
                        port,
                        status: result.as_ref().map(|reply| reply.status),
                        response_ms: result.map(|reply| reply.response_ms),
                        checked_at: crate::model::now(),
                    }
                })
            })
            .collect();
        probes
            .into_iter()
            .filter_map(|probe| probe.join().ok())
            .collect()
    })
}

struct HttpProbe {
    header: String,
    status: u16,
    response_ms: u64,
}

fn probe_http(port: u16) -> Option<HttpProbe> {
    probe_request(port, "HEAD", "/", Duration::from_millis(800))
}

fn probe_request(port: u16, method: &str, target: &str, timeout: Duration) -> Option<HttpProbe> {
    let started = Instant::now();
    let (address, mut stream) = [
        SocketAddr::from((Ipv4Addr::LOCALHOST, port)),
        SocketAddr::from((Ipv6Addr::LOCALHOST, port)),
    ]
    .into_iter()
    .find_map(|address| {
        let remaining = timeout.checked_sub(started.elapsed())?;
        TcpStream::connect_timeout(&address, remaining)
            .ok()
            .map(|stream| (address, stream))
    })?;
    stream
        .set_write_timeout(Some(timeout.checked_sub(started.elapsed())?))
        .ok()?;
    write!(
        stream,
        "{method} {target} HTTP/1.1\r\nHost: {address}\r\nConnection: close\r\n\r\n"
    )
    .ok()?;
    let mut read = BufReader::new(stream);
    let mut header = Vec::new();
    while header.len() < 4096 {
        let Some(remaining) = timeout.checked_sub(started.elapsed()) else {
            break;
        };
        if read.get_ref().set_read_timeout(Some(remaining)).is_err() {
            break;
        }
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
    let response_ms = started.elapsed().as_millis() as u64;
    let header = String::from_utf8_lossy(&header).into_owned();
    let mut parts = header.lines().next()?.split_ascii_whitespace();
    if !matches!(parts.next()?, "HTTP/1.0" | "HTTP/1.1") {
        return None;
    }
    let status = parts.next()?.parse::<u16>().ok()?;
    if !(100..=599).contains(&status) {
        return None;
    }
    Some(HttpProbe {
        header,
        status,
        response_ms,
    })
}

impl HttpProbe {
    fn header(&self, name: &str) -> Option<&str> {
        self.header
            .lines()
            .skip(1)
            .take_while(|line| !line.is_empty())
            .filter_map(|line| line.split_once(':'))
            .find_map(|(key, value)| key.eq_ignore_ascii_case(name).then(|| value.trim()))
    }

    fn is_website(&self) -> bool {
        if !(200..300).contains(&self.status) && !matches!(self.status, 401 | 403) {
            return false;
        }
        let media = self
            .header("content-type")
            .and_then(|value| value.split(';').next());
        media.is_some_and(|value| {
            value.trim().eq_ignore_ascii_case("text/html")
                || value.trim().eq_ignore_ascii_case("application/xhtml+xml")
        })
    }
}

fn excluded_process(name: &str) -> bool {
    let lower = name.trim().to_ascii_lowercase();
    let name = lower.strip_suffix(".exe").unwrap_or(&lower);
    matches!(
        name,
        "discord" | "discordcanary" | "discordptb" | "discorddevelopment" | "ollama"
    ) || name.starts_with("discord ")
        || name.starts_with("ollama ")
        || name.starts_with("com.ollama.")
}

pub fn require_website(port: u16) -> Result<()> {
    if port == 0
        || listeners()
            .ok()
            .and_then(|mut items| items.remove(&port))
            .is_some_and(|service| excluded_process(&service.process))
    {
        return Err("websiteRequired");
    }
    probe_website(port, Duration::from_millis(2500))
        .map(|_| ())
        .ok_or("websiteRequired")
}

fn probe_website(port: u16, timeout: Duration) -> Option<HttpProbe> {
    let started = Instant::now();
    let mut url = url::Url::parse(&format!("http://127.0.0.1:{port}/")).ok()?;
    let mut method = "HEAD";
    // Redirects stay on the selected HTTP loopback port. A HEAD-less
    // server can be checked with GET, keeping only response headers.
    for _ in 0..4 {
        let target = &url[url::Position::BeforePath..url::Position::AfterQuery];
        let reply = probe_request(
            port,
            method,
            target,
            timeout.checked_sub(started.elapsed())?,
        )?;
        if reply.is_website() {
            return Some(reply);
        }
        if matches!(reply.status, 301 | 302 | 303 | 307 | 308) {
            let next = url.join(reply.header("location")?).ok()?;
            if !local_redirect(&next, port) {
                return None;
            }
            url = next;
        } else if method == "HEAD"
            && (matches!(reply.status, 405 | 501)
                || ((200..300).contains(&reply.status) && reply.header("content-type").is_none()))
        {
            method = "GET";
        } else {
            return None;
        }
    }
    None
}

fn local_redirect(url: &url::Url, port: u16) -> bool {
    url.scheme() == "http"
        && matches!(url.host_str(), Some("127.0.0.1" | "[::1]" | "localhost"))
        && url.port_or_known_default() == Some(port)
        && url.username().is_empty()
        && url.password().is_none()
}

fn probe(mut service: Service) -> Option<Service> {
    let header = probe_website(service.port, Duration::from_millis(800))?
        .header
        .to_ascii_lowercase();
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

#[cfg(test)]
mod health_tests {
    use super::*;
    use std::net::TcpListener;

    #[test]
    fn checks_http_errors_and_unavailable_ports() {
        let service = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
        let port = service.local_addr().unwrap().port();
        let closed = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
        let closed_port = closed.local_addr().unwrap().port();
        drop(closed);
        let server = thread::spawn(move || {
            let (mut client, _) = service.accept().unwrap();
            read_request(&client, "HEAD / HTTP/1.1\r\n");
            client
                .write_all(b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\n\r\n")
                .unwrap();
        });
        let result = check_origins(BTreeSet::from([port, closed_port]));
        server.join().unwrap();
        let response = result.iter().find(|item| item.port == port).unwrap();
        assert_eq!(response.status, Some(503));
        assert!(response.response_ms.is_some());
        assert_eq!(
            result
                .iter()
                .find(|item| item.port == closed_port)
                .unwrap()
                .status,
            None
        );
    }

    #[test]
    fn only_hosts_website_responses() {
        for (content_type, expected) in [
            ("text/html; charset=utf-8", Ok(())),
            ("application/xhtml+xml", Ok(())),
            ("application/json", Err("websiteRequired")),
            ("text/plain", Err("websiteRequired")),
        ] {
            let service = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
            let port = service.local_addr().unwrap().port();
            let server = thread::spawn(move || {
                let (mut client, _) = service.accept().unwrap();
                read_request(&client, "HEAD / HTTP/1.1\r\n");
                write!(
                    client,
                    "HTTP/1.1 200 OK\r\nContent-Type: {content_type}\r\nContent-Length: 0\r\n\r\n"
                )
                .unwrap();
            });
            assert_eq!(require_website(port), expected, "{content_type}");
            server.join().unwrap();
        }
    }

    #[test]
    fn handles_local_redirects_and_servers_without_head() {
        let service = TcpListener::bind((Ipv4Addr::LOCALHOST, 0)).unwrap();
        let port = service.local_addr().unwrap().port();
        let server = thread::spawn(move || {
            for (method, response) in [
                (
                    "HEAD / HTTP/1.1\r\n",
                    "HTTP/1.1 307 Temporary Redirect\r\nLocation: /Login?q=NextJs\r\nContent-Length: 0\r\n\r\n",
                ),
                (
                    "HEAD /Login?q=NextJs HTTP/1.1\r\n",
                    "HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\n\r\n",
                ),
                (
                    "GET /Login?q=NextJs HTTP/1.1\r\n",
                    "HTTP/1.1 200 OK\r\nContent-Type: text/html\r\nContent-Length: 0\r\n\r\n",
                ),
            ] {
                let (mut client, _) = service.accept().unwrap();
                read_request(&client, method);
                client.write_all(response.as_bytes()).unwrap();
            }
        });
        assert!(probe_website(port, Duration::from_secs(2)).is_some());
        server.join().unwrap();
    }

    #[test]
    fn skips_desktop_clients_and_redirects_outside_the_selected_origin() {
        for name in [
            "Discord.exe",
            "Discord Helper",
            "DiscordCanary",
            "ollama",
            "Ollama App.exe",
        ] {
            assert!(excluded_process(name), "{name}");
        }
        for name in ["node", "python3", "nginx", "ollama-dashboard"] {
            assert!(!excluded_process(name), "{name}");
        }
        for redirect in [
            "http://example.test:3000/",
            "http://127.0.0.1:8080/",
            "https://127.0.0.1:3000/",
            "http://name@127.0.0.1:3000/",
        ] {
            assert!(!local_redirect(&url::Url::parse(redirect).unwrap(), 3000));
        }
    }

    fn read_request(client: &TcpStream, expected: &str) {
        let mut reader = BufReader::new(client);
        let mut line = String::new();
        reader.read_line(&mut line).unwrap();
        assert_eq!(line, expected);
        loop {
            line.clear();
            if reader.read_line(&mut line).unwrap() == 0 || line == "\r\n" {
                break;
            }
        }
    }
}
