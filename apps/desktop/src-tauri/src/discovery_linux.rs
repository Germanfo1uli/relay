use super::{BTreeMap, Result, Service};
use std::collections::HashMap;
use std::fs;
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};
use std::path::Path;

const OWN_PROCESSES: &[&str] = &[
    "relay-desktop",
    "relay-agent",
    "relay-gateway",
    "cloudflared",
    "relay-cloudflared",
];

pub(super) fn listeners() -> Result<BTreeMap<u16, Service>> {
    let tcp4 = fs::read_to_string("/proc/net/tcp").map_err(|_| "discovery")?;
    let mut sockets = parse_proc_net(&tcp4, false);
    if let Ok(tcp6) = fs::read_to_string("/proc/net/tcp6") {
        sockets.extend(parse_proc_net(&tcp6, true));
    }

    let inodes = inode_owners();
    let mut result = BTreeMap::new();
    for (addr, port, inode) in sockets {
        if port == 0 || !is_local_bind(addr) {
            continue;
        }
        let Some((pid, process)) = inodes.get(&inode) else {
            continue;
        };
        if ours(process) {
            continue;
        }
        result.entry(port).or_insert_with(|| Service {
            port,
            pid: *pid,
            process: process.clone(),
            framework: None,
            hint: None,
        });
    }
    Ok(result)
}

fn is_local_bind(addr: IpAddr) -> bool {
    match addr {
        IpAddr::V4(v4) => v4.is_loopback() || v4.is_unspecified(),
        IpAddr::V6(v6) => {
            v6.is_loopback()
                || v6.is_unspecified()
                || v6
                    .to_ipv4_mapped()
                    .is_some_and(|v4| v4.is_loopback() || v4.is_unspecified())
        }
    }
}

fn ours(comm: &str) -> bool {
    let lower = comm.to_ascii_lowercase();
    OWN_PROCESSES.iter().any(|name| {
        lower == *name
            || (lower.len() == 15 && name.starts_with(lower.as_str()))
            || lower.starts_with(&format!("{name}-"))
    })
}

fn parse_proc_net(text: &str, v6: bool) -> Vec<(IpAddr, u16, u64)> {
    let mut out = Vec::new();
    for line in text.lines().skip(1) {
        let mut fields = line.split_ascii_whitespace();
        let _sl = fields.next();
        let Some(local) = fields.next() else {
            continue;
        };
        let _remote = fields.next();
        let Some(state) = fields.next() else {
            continue;
        };
        if state != "0A" {
            continue;
        }
        // Skip tx/rx, tr/tm, retrnsmt, uid, timeout (5 fields) to reach inode (10th field, index 9).
        let Some(inode_str) = fields.nth(5) else {
            continue;
        };
        let Ok(inode) = inode_str.parse::<u64>() else {
            continue;
        };
        if inode == 0 {
            continue;
        }
        let Some((addr_hex, port_hex)) = local.split_once(':') else {
            continue;
        };
        let Ok(port) = u16::from_str_radix(port_hex, 16) else {
            continue;
        };
        let Some(addr) = parse_addr(addr_hex, v6) else {
            continue;
        };
        out.push((addr, port, inode));
    }
    out
}

fn parse_addr(hex: &str, v6: bool) -> Option<IpAddr> {
    if !v6 {
        if hex.len() != 8 {
            return None;
        }
        let raw = u32::from_str_radix(hex, 16).ok()?;
        return Some(IpAddr::V4(Ipv4Addr::from(raw.to_ne_bytes())));
    }
    if hex.len() != 32 {
        return None;
    }
    let mut bytes = [0u8; 16];
    for i in 0..4 {
        let chunk = u32::from_str_radix(&hex[i * 8..(i + 1) * 8], 16).ok()?;
        bytes[i * 4..(i + 1) * 4].copy_from_slice(&chunk.to_ne_bytes());
    }
    Some(IpAddr::V6(Ipv6Addr::from(bytes)))
}

fn inode_owners() -> HashMap<u64, (u32, String)> {
    let mut map = HashMap::new();
    let Ok(proc_entries) = fs::read_dir("/proc") else {
        return map;
    };
    for entry in proc_entries.flatten() {
        let name = entry.file_name();
        let Some(pid) = name.to_str().and_then(|s| s.parse::<u32>().ok()) else {
            continue;
        };
        let proc_dir = entry.path();
        let Ok(fd_entries) = fs::read_dir(proc_dir.join("fd")) else {
            continue;
        };
        let mut comm: Option<String> = None;
        for fd in fd_entries.flatten() {
            let Ok(target) = fs::read_link(fd.path()) else {
                continue;
            };
            let Some(inode) = target
                .to_str()
                .and_then(|s| s.strip_prefix("socket:["))
                .and_then(|s| s.strip_suffix(']'))
                .and_then(|s| s.parse::<u64>().ok())
            else {
                continue;
            };
            let process = comm.get_or_insert_with(|| read_comm(&proc_dir)).clone();
            map.entry(inode).or_insert((pid, process));
        }
    }
    map
}

fn read_comm(proc_dir: &Path) -> String {
    let raw = fs::read_to_string(proc_dir.join("comm")).unwrap_or_default();
    let cleaned: String = raw
        .trim()
        .chars()
        .filter(|ch| !ch.is_control())
        .take(72)
        .collect();
    if cleaned.is_empty() {
        "HTTP".to_owned()
    } else {
        cleaned
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::net::TcpListener;

    #[test]
    fn parses_proc_net_tcp_listen_entries() {
        let sample = "\
  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 12345 1 00000000 100 0 0 10 0
   1: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 23456 1 00000000 100 0 0 10 0
   2: 0100007F:1388 0100007F:9C40 01 00000000:00000000 00:00000000 00000000  1000        0 34567 1 00000000 100 0 0 10 0
   3: 0C01A8C0:2328 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 45678 1 00000000 100 0 0 10 0
";
        let rows = parse_proc_net(sample, false);
        assert_eq!(rows.len(), 3);
        assert_eq!(
            rows[0],
            (IpAddr::V4(Ipv4Addr::new(127, 0, 0, 1)), 3000, 12345)
        );
        assert_eq!(
            rows[1],
            (IpAddr::V4(Ipv4Addr::new(0, 0, 0, 0)), 8080, 23456)
        );
        assert!(is_local_bind(rows[0].0));
        assert!(is_local_bind(rows[1].0));
        assert!(!is_local_bind(rows[2].0));
    }

    #[test]
    fn parses_proc_net_tcp6_loopback_and_unspecified() {
        let sample = "\
  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000001000000:1435 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 55555 1 00000000 100 0 0 10 0
   1: 00000000000000000000000000000000:1389 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 66666 1 00000000 100 0 0 10 0
";
        let rows = parse_proc_net(sample, true);
        assert_eq!(rows.len(), 2);
        assert_eq!(rows[0], (IpAddr::V6(Ipv6Addr::LOCALHOST), 5173, 55555));
        assert_eq!(rows[1], (IpAddr::V6(Ipv6Addr::UNSPECIFIED), 5001, 66666));
        assert!(is_local_bind(rows[0].0));
        assert!(is_local_bind(rows[1].0));
    }

    #[test]
    fn filters_own_processes_including_truncated_comm() {
        assert!(ours("relay-desktop"));
        assert!(ours("relay-agent"));
        assert!(ours("relay-agent-x86"));
        assert!(ours("relay-cloudflar")); // 15-char truncation of relay-cloudflared
        assert!(ours("cloudflared"));
        assert!(!ours("node"));
        assert!(!ours("python3"));
    }

    #[test]
    fn discovers_live_loopback_listener() {
        let listener = TcpListener::bind("127.0.0.1:0").expect("bind loopback");
        let port = listener.local_addr().expect("local addr").port();
        let found = listeners().expect("listeners");
        let service = found.get(&port).expect("listener port present");
        assert_eq!(service.pid, std::process::id());
        drop(listener);
    }
}
