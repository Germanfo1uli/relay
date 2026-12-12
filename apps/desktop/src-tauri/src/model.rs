use serde::{Deserialize, Serialize};
use std::time::{SystemTime, UNIX_EPOCH};
use url::Url;

pub type Result<T> = std::result::Result<T, &'static str>;

#[derive(Clone, Debug, Default, PartialEq, Eq, Deserialize, Serialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Gateway {
    pub server: String,
    pub ca_file: String,
    pub resolve_loopback: bool,
}

impl Gateway {
    pub fn validated(mut self) -> Result<Self> {
        let url = Url::parse(self.server.trim()).map_err(|_| "invalidServer")?;
        let host = url.domain().ok_or("invalidServer")?;
        if url.scheme() != "https"
            || !url.username().is_empty()
            || url.password().is_some()
            || url.path() != "/"
            || url.query().is_some()
            || url.fragment().is_some()
            || !host.contains('.')
            || host.split('.').any(|label| !valid_label(label))
        {
            return Err("invalidServer");
        }
        self.server = url.origin().ascii_serialization();
        self.ca_file = self.ca_file.trim().to_owned();
        if self.ca_file.len() > 4096
            || (!self.ca_file.is_empty()
                && !std::fs::metadata(&self.ca_file)
                    .is_ok_and(|info| info.is_file() && info.len() <= 512 * 1024))
        {
            return Err("certificate");
        }
        if self.resolve_loopback && (!host.ends_with(".test") || self.ca_file.is_empty()) {
            return Err("invalidLoopback");
        }
        Ok(self)
    }
}

#[derive(Clone, Debug, Deserialize, Serialize, PartialEq, Eq)]
#[serde(rename_all = "camelCase")]
pub struct Account {
    #[serde(default, alias = "login")]
    pub username: String,
    #[serde(default)]
    pub email: String,
    pub role: String,
    pub max_live: Option<u16>,
}

impl Account {
    pub fn owner_key(&self) -> &str {
        if !self.email.is_empty() {
            &self.email
        } else {
            &self.username
        }
    }
}

#[derive(Clone, Deserialize, Serialize)]
#[serde(default, rename_all = "camelCase")]
pub struct Settings {
    pub gateway: Gateway,
    pub managed_gateway: bool,
    pub account: Option<Account>,
    pub account_gateway: bool,
    pub theme: String,
    pub language: String,
    pub palette_key: String,
    pub keep_running: bool,
    pub notifications: bool,
    pub discover_on_open: bool,
}

impl Default for Settings {
    fn default() -> Self {
        Self {
            gateway: Gateway::default(),
            managed_gateway: false,
            account: None,
            account_gateway: false,
            theme: "dark".into(),
            language: "ru".into(),
            palette_key: "k".into(),
            keep_running: true,
            notifications: true,
            discover_on_open: true,
        }
    }
}

impl Settings {
    pub fn validate(mut self) -> Result<Self> {
        if !matches!(self.theme.as_str(), "system" | "dark" | "light")
            || !matches!(self.language.as_str(), "en" | "ru")
            || !matches!(self.palette_key.as_str(), "k" | "p")
        {
            return Err("invalidConfiguration");
        }
        if !self.gateway.server.trim().is_empty() {
            self.gateway = self.gateway.validated()?;
        } else {
            self.gateway = Gateway::default();
        }
        Ok(self)
    }
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Tunnel {
    pub id: i64,
    pub server: String,
    pub name: String,
    pub label: String,
    pub port: u16,
    pub project_id: Option<i64>,
    pub published: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct TunnelInput {
    pub id: Option<i64>,
    pub name: String,
    pub label: String,
    pub port: u16,
    pub project_id: Option<i64>,
}

impl TunnelInput {
    pub fn validate(mut self) -> Result<Self> {
        self.name = self.name.trim().to_owned();
        self.label = self.label.trim().to_owned();
        if !valid_label(&self.name) || self.port == 0 || !valid_title(&self.label) {
            return Err("invalidTunnel");
        }
        Ok(self)
    }
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Project {
    pub id: i64,
    pub name: String,
    pub ports: Vec<u16>,
}

#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize)]
#[serde(rename_all = "camelCase")]
pub enum Phase {
    #[default]
    Stopped,
    Connecting,
    Connected,
    Reconnecting,
    Stopping,
    Error,
}

#[derive(Clone, Debug, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Status {
    pub phase: Phase,
    pub public_url: Option<String>,
    pub code: Option<String>,
    pub connected_at: Option<u64>,
}

#[derive(Clone, Debug, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct AgentEvent {
    pub status: String,
    pub public_url: Option<String>,
    pub code: Option<String>,
}

#[derive(Clone, Debug, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Activity {
    pub tunnel: String,
    pub phase: Phase,
    pub at: u64,
    pub code: Option<String>,
}

#[derive(Clone, Default, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Health {
    pub state: &'static str,
    pub code: Option<String>,
    pub checked_at: Option<u64>,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub struct TunnelView {
    #[serde(flatten)]
    pub tunnel: Tunnel,
    pub status: Status,
    pub has_token: bool,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Snapshot {
    pub account_required: bool,
    pub settings: Settings,
    pub tunnels: Vec<TunnelView>,
    pub projects: Vec<Project>,
    pub activity: Vec<Activity>,
    pub health: Health,
    pub started_at: u64,
    pub quick: Vec<crate::quick::QuickView>,
}

pub fn now() -> u64 {
    SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_millis() as u64
}

pub fn valid_title(value: &str) -> bool {
    !value.is_empty() && value.chars().count() <= 64 && !value.chars().any(char::is_control)
}

pub fn valid_label(value: &str) -> bool {
    let edge = |byte: u8| byte.is_ascii_lowercase() || byte.is_ascii_digit();
    (1..=63).contains(&value.len())
        && value.bytes().next().is_some_and(edge)
        && value.bytes().last().is_some_and(edge)
        && value.bytes().all(|byte| edge(byte) || byte == b'-')
}

#[cfg(test)]
pub fn public_link(value: &str, name: &str) -> bool {
    publication_link(value, name, false)
}

pub fn local_publication_url(url: &Url) -> bool {
    cfg!(any(feature = "local-test-cloud", feature = "qa-capture"))
        && url.scheme() == "http"
        && url.port().is_some_and(|port| port >= 1024)
        && url
            .domain()
            .and_then(|host| host.strip_suffix(".relay.localhost"))
            .is_some_and(valid_label)
}

pub fn publication_link(value: &str, name: &str, managed: bool) -> bool {
    Url::parse(value).is_ok_and(|url| {
        (url.scheme() == "https" || (managed && local_publication_url(&url)))
            && url.username().is_empty()
            && url.password().is_none()
            && url.path() == "/"
            && url.query().is_none()
            && url.fragment().is_none()
            && url
                .domain()
                .and_then(|host| host.split_once('.'))
                .is_some_and(|(first, suffix)| suffix.contains('.') && (first == name || managed))
    })
}

pub fn safe_code(value: Option<&str>) -> Option<String> {
    match value {
        Some(
            code @ ("unauthorized"
            | "nameInUse"
            | "busy"
            | "hostLimit"
            | "certificate"
            | "invalidConfiguration"
            | "unreachable"),
        ) => Some(code.to_owned()),
        _ => None,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn gateway_requires_https_dns_origin() {
        for server in [
            "http://control.relay.test",
            "https://127.0.0.1",
            "https://user:pass@control.relay.test",
            "https://control.relay.test/settings",
            "https://control.relay.test/?probe=1",
        ] {
            assert!(
                Gateway {
                    server: server.into(),
                    ..Gateway::default()
                }
                .validated()
                .is_err()
            );
        }
        let gateway = Gateway {
            server: "https://CONTROL.relay.test:8443/".into(),
            ..Gateway::default()
        };
        assert_eq!(
            gateway.validated().unwrap().server,
            "https://control.relay.test:8443"
        );
    }

    #[test]
    fn link_uses_a_confirmed_tunnel_host() {
        assert!(public_link("https://site.tunnels.example:8443", "site"));
        assert!(!public_link("https://other.tunnels.example", "site"));
        assert!(!public_link("https://site.tunnels.example/path", "site"));
        assert!(!public_link("https://user@site.tunnels.example", "site"));
    }
}
