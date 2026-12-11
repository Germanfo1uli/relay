use super::{BTreeMap, Result, Service};
use std::io;
use std::ptr::null_mut;
use windows_sys::Win32::Foundation::{
    CloseHandle, ERROR_INSUFFICIENT_BUFFER, INVALID_HANDLE_VALUE,
};
use windows_sys::Win32::NetworkManagement::IpHelper::{
    GetExtendedTcpTable, MIB_TCP6ROW_OWNER_PID, MIB_TCPROW_OWNER_PID, TCP_TABLE_OWNER_PID_LISTENER,
};
use windows_sys::Win32::Networking::WinSock::{AF_INET, AF_INET6};
use windows_sys::Win32::System::Diagnostics::ToolHelp::{
    CreateToolhelp32Snapshot, PROCESSENTRY32W, Process32FirstW, Process32NextW, TH32CS_SNAPPROCESS,
};

pub(super) fn listeners() -> Result<BTreeMap<u16, Service>> {
    let names = process_names();
    let mut result = BTreeMap::new();
    let mut add = |pid, network_port: u32| {
        let port = u16::from_be(network_port as u16);
        let process = names.get(&pid).map(String::as_str).unwrap_or("HTTP");
        if port == 0
            || pid <= 4
            || matches!(
                process.to_ascii_lowercase().as_str(),
                "system"
                    | "svchost"
                    | "services"
                    | "lsass"
                    | "wininit"
                    | "relay-desktop"
                    | "relay-agent"
                    | "relay-gateway"
                    | "cloudflared"
            )
        {
            return;
        }
        result.entry(port).or_insert_with(|| Service {
            port,
            pid,
            process: process.to_owned(),
            framework: None,
            hint: None,
        });
    };
    for row in table::<MIB_TCPROW_OWNER_PID>(AF_INET as u32).map_err(|_| "discovery")? {
        let host = std::net::Ipv4Addr::from(row.dwLocalAddr.to_ne_bytes());
        if host.is_loopback() || host.is_unspecified() {
            add(row.dwOwningPid, row.dwLocalPort);
        }
    }
    for row in table::<MIB_TCP6ROW_OWNER_PID>(AF_INET6 as u32).unwrap_or_default() {
        let host = std::net::Ipv6Addr::from(row.ucLocalAddr);
        if host.is_loopback() || host.is_unspecified() {
            add(row.dwOwningPid, row.dwLocalPort);
        }
    }
    Ok(result)
}

fn table<Row: Copy>(family: u32) -> io::Result<Vec<Row>> {
    let mut size = 0;
    unsafe {
        GetExtendedTcpTable(
            null_mut(),
            &mut size,
            0,
            family,
            TCP_TABLE_OWNER_PID_LISTENER,
            0,
        );
    }
    for _ in 0..3 {
        if !(4..=8 << 20).contains(&size) {
            break;
        }
        let mut data = vec![0u32; (size as usize).div_ceil(4)];
        let status = unsafe {
            GetExtendedTcpTable(
                data.as_mut_ptr().cast(),
                &mut size,
                0,
                family,
                TCP_TABLE_OWNER_PID_LISTENER,
                0,
            )
        };
        if status == ERROR_INSUFFICIENT_BUFFER {
            continue;
        }
        if status != 0 {
            return Err(io::Error::from_raw_os_error(status as i32));
        }
        let count = data[0] as usize;
        if count > (data.len() * 4 - 4) / size_of::<Row>() {
            break;
        }
        // Both Win32 owner-PID tables start with one DWORD and POD rows.
        let first = unsafe { data.as_ptr().add(1).cast::<Row>() };
        return Ok((0..count)
            .map(|index| unsafe { first.add(index).read_unaligned() })
            .collect());
    }
    Err(io::Error::new(
        io::ErrorKind::InvalidData,
        "invalid TCP listener table",
    ))
}

fn process_names() -> BTreeMap<u32, String> {
    let mut names = BTreeMap::new();
    unsafe {
        let snapshot = CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0);
        if snapshot == INVALID_HANDLE_VALUE {
            return names;
        }
        let mut row = PROCESSENTRY32W {
            dwSize: size_of::<PROCESSENTRY32W>() as u32,
            ..Default::default()
        };
        let mut next = Process32FirstW(snapshot, &mut row);
        while next != 0 {
            let end = row
                .szExeFile
                .iter()
                .position(|&item| item == 0)
                .unwrap_or(row.szExeFile.len());
            let name = String::from_utf16_lossy(&row.szExeFile[..end]);
            let stem = name.strip_suffix(".exe").unwrap_or(&name);
            names.insert(
                row.th32ProcessID,
                stem.chars()
                    .filter(|ch| !ch.is_control())
                    .take(72)
                    .collect(),
            );
            next = Process32NextW(snapshot, &mut row);
        }
        CloseHandle(snapshot);
    }
    names
}
