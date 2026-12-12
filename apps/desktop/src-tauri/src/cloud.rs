use crate::{
    Desktop, changed,
    model::{Result, TunnelInput},
    native_token, process, save_token, secrets, start,
};
use serde::Serialize;
use std::sync::Mutex;
use tauri::{AppHandle, Manager};
use zeroize::Zeroizing;

pub(crate) const SESSION: &str = "@managed-session";
static ALLOCATE: Mutex<()> = Mutex::new(());

fn default_gateway() -> Result<crate::model::Gateway> {
    #[cfg(all(target_os = "macos", feature = "qa-capture"))]
    if let Some(gateway) = crate::qa_capture::hosting_gateway() {
        return Ok(gateway);
    }
    Ok(crate::model::Gateway {
        server: option_env!("RELAY_CLOUD_URL")
            .ok_or("managedNotEnabled")?
            .into(),
        ca_file: option_env!("RELAY_CLOUD_CA_FILE")
            .unwrap_or_default()
            .into(),
        resolve_loopback: option_env!("RELAY_CLOUD_CA_FILE").is_some(),
    })
}

#[tauri::command]
pub async fn managed_sign_in(app: AppHandle, default_cloud: Option<bool>) -> Result<bool> {
    let settings = app.state::<Desktop>().lock()?.store.settings()?;
    if settings.account.is_some() {
        return Err("signOutBeforeGateway");
    }
    let original = settings.gateway.clone();
    let gateway = if default_cloud == Some(true) {
        default_gateway()?.validated()?
    } else {
        original.clone().validated()?
    };
    if gateway != original && app.state::<Desktop>().lock()?.any_active() {
        return Err("stopBeforeChange");
    }
    let Some(invitation) = native_token(&app, settings.language, SESSION.into()).await? else {
        return Ok(false);
    };
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let session = process::managed(&gateway, "cloud-enroll", &invitation, "")?;
        let session = Zeroizing::new(session.session.ok_or("managedUnavailable")?);
        let state = app.state::<Desktop>();
        let mut inner = state.lock()?;
        let mut settings = inner.store.settings()?;
        if settings.gateway != original || settings.account.is_some() || inner.quitting {
            return Err("invalidServer");
        }
        if gateway != original && inner.any_active() {
            return Err("stopBeforeChange");
        }
        secrets::validate(&session)?;
        let tracked = inner
            .store
            .credentials()?
            .iter()
            .any(|(server, name)| server == &gateway.server && name == SESSION);
        if !tracked {
            inner.store.save_credential(&gateway.server, SESSION)?;
        }
        if let Err(error) = secrets::save(&gateway.server, SESSION, &session) {
            if !tracked {
                let _ = inner.store.forget_credential(&gateway.server, SESSION);
            }
            return Err(error);
        }
        settings.gateway = gateway;
        settings.managed_gateway = true;
        inner.store.save_settings(&settings)?;
        drop(inner);
        changed(&app);
        Ok(true)
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn managed_publish(
    app: AppHandle,
    port: u16,
    consent: bool,
    address: Option<String>,
) -> Result<i64> {
    if !consent {
        return Err("consentRequired");
    }
    if port == 0 {
        return Err("invalidTunnel");
    }
    tauri::async_runtime::spawn_blocking(move || {
        publish(&app, port, address.as_deref().unwrap_or_default())
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

fn publish(app: &AppHandle, port: u16, address: &str) -> Result<i64> {
    crate::discovery::require_website(port)?;
    let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
    let state = app.state::<Desktop>();
    let (gateway, mut existing, account) = {
        let inner = state.lock()?;
        let settings = inner.store.settings()?;
        if !settings.managed_gateway {
            return Err("managedUnauthorized");
        }
        let name = format!("site-{port}-");
        let existing = inner
            .store
            .tunnels(Some(&settings.gateway.server))?
            .into_iter()
            .find(|(row, credential)| {
                (settings.account.is_some() || *credential)
                    && row.port == port
                    && row.name.starts_with(&name)
            })
            .map(|(row, _)| row);
        (settings.gateway.validated()?, existing, settings.account)
    };
    let session = secrets::read(&gateway.server, SESSION).map_err(|_| "managedUnauthorized")?;
    if account.is_some()
        && let Some(local) = &existing
    {
        let cloud = process::managed(&gateway, "cloud-tunnels", &session, "")?;
        if !cloud.tunnels.iter().any(|tunnel| tunnel.name == local.name) {
            let mut inner = state.lock()?;
            inner.stop(local.id);
            inner.store.delete_tunnel(local.id)?;
            existing = None;
        }
    }
    if let Some(tunnel) = existing {
        if !address.is_empty() {
            process::change_tunnel_address(&gateway, &session, &tunnel.name, address)?;
        }
        // The gateway reconnects active agents when their address changes.
        if !state.lock()?.active(tunnel.id) {
            start(app, tunnel.id, Some(port))?;
        }
        return Ok(tunnel.id);
    }
    let reply = process::managed_address(
        &gateway,
        "cloud-allocate",
        &session,
        &format!("site-{port}"),
        address,
    )?;
    let name = reply.name.ok_or("managedUnavailable")?;
    let token = Zeroizing::new(reply.token.ok_or("managedUnavailable")?);
    let id = (|| {
        let inner = state.lock()?;
        let current = inner.store.settings()?;
        if current.gateway != gateway
            || current.account != account
            || !current.managed_gateway
            || inner.quitting
        {
            return Err("invalidServer");
        }
        inner.store.save_tunnel(
            &gateway.server,
            TunnelInput {
                id: None,
                name: name.clone(),
                label: format!("localhost:{port}"),
                port,
                project_id: None,
            },
        )
    })();
    let id = match id {
        Ok(id) => id,
        Err(error) => {
            let _ = process::managed(&gateway, "cloud-revoke", &session, &name);
            return Err(error);
        }
    };
    if account.is_none()
        && let Err(error) = save_token(app, Some(id), &gateway.server, &name, &token)
    {
        if let Ok(mut inner) = state.lock() {
            let _ = inner.store.delete_tunnel(id);
        }
        let _ = process::managed(&gateway, "cloud-revoke", &session, &name);
        return Err(error);
    }
    start(app, id, Some(port))?;
    Ok(id)
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub struct AuthCooldown {
    pub cooldown_seconds: u16,
}

#[derive(Serialize)]
#[serde(rename_all = "camelCase")]
pub struct LoginChallenge {
    pub challenge_token: String,
    pub cooldown_seconds: u16,
}

fn resolve_account_gateway(
    state: &Desktop,
) -> Result<(crate::model::Gateway, crate::model::Gateway)> {
    let original = {
        let inner = state.lock()?;
        if inner.any_active() || inner.quick.active() {
            return Err("stopBeforeChange");
        }
        let settings = inner.store.settings()?;
        if settings.account.is_some() {
            return Err("signOutBeforeGateway");
        }
        settings.gateway
    };
    let gateway = if original.server.is_empty() {
        default_gateway()?.validated()?
    } else {
        original.clone().validated()?
    };
    Ok((original, gateway))
}

fn complete_account_session(
    app: &AppHandle,
    original: &crate::model::Gateway,
    gateway: &crate::model::Gateway,
    session: Zeroizing<String>,
) -> Result<()> {
    let state = app.state::<Desktop>();
    let result = (|| {
        let profile = process::managed(gateway, "cloud-profile", &session, "")?
            .profile
            .ok_or("managedUnavailable")?;
        if !matches!(profile.role.as_str(), "user" | "admin") {
            return Err("managedUnavailable");
        }
        let tunnels = process::managed(gateway, "cloud-tunnels", &session, "")?.tunnels;
        let mut inner = state.lock()?;
        let mut settings = inner.store.settings()?;
        if settings.gateway != *original || settings.account.is_some() || inner.quitting {
            return Err("invalidServer");
        }
        if inner.any_active() || inner.quick.active() {
            return Err("stopBeforeChange");
        }
        let old = secrets::read(&gateway.server, SESSION).ok();
        inner.store.adopt_account_tunnels(
            &gateway.server,
            profile.owner_key(),
            &tunnels
                .into_iter()
                .map(|tunnel| tunnel.name)
                .collect::<Vec<_>>(),
        )?;
        inner.store.save_credential(&gateway.server, SESSION)?;
        secrets::save(&gateway.server, SESSION, &session)?;
        settings.gateway = gateway.clone();
        settings.managed_gateway = true;
        settings.account = Some(profile);
        settings.account_gateway = true;
        if let Err(error) = inner.store.save_settings(&settings) {
            if let Some(old) = old {
                let _ = secrets::save(&gateway.server, SESSION, &old);
            } else {
                let _ = secrets::remove(&gateway.server, SESSION);
            }
            return Err(error);
        }
        inner.activity.clear();
        inner.runs.clear();
        inner.quick = Default::default();
        drop(inner);
        changed(app);
        Ok(())
    })();
    if result.is_err() {
        let _ = process::managed(gateway, "cloud-signout", &session, "");
    }
    result
}

#[tauri::command]
pub async fn account_register(
    app: AppHandle,
    email: String,
    username: String,
    password: String,
) -> Result<AuthCooldown> {
    let password = Zeroizing::new(password);
    if email.len() > 254 || username.chars().count() > 32 || password.len() > 256 {
        return Err("invalidCredentials");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (_, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        let reply = process::managed_auth(
            &gateway,
            "cloud-register",
            email.trim(),
            username.trim(),
            &password,
            "",
            "",
        )?;
        Ok(AuthCooldown {
            cooldown_seconds: reply.cooldown_seconds.unwrap_or(60),
        })
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_register_verify(
    app: AppHandle,
    email: String,
    code: String,
) -> Result<()> {
    if email.len() > 254 || code.trim().len() != 6 {
        return Err("invalidCode");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (original, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        let reply = process::managed_auth(
            &gateway,
            "cloud-register-verify",
            email.trim(),
            "",
            "",
            code.trim(),
            "",
        )?;
        let session = Zeroizing::new(reply.session.ok_or("managedUnavailable")?);
        complete_account_session(&app, &original, &gateway, session)
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_register_resend(app: AppHandle, email: String) -> Result<AuthCooldown> {
    if email.len() > 254 {
        return Err("invalidCredentials");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (_, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        let reply = process::managed_auth(
            &gateway,
            "cloud-register-resend",
            email.trim(),
            "",
            "",
            "",
            "",
        )?;
        Ok(AuthCooldown {
            cooldown_seconds: reply.cooldown_seconds.unwrap_or(60),
        })
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_login(
    app: AppHandle,
    email: String,
    password: String,
) -> Result<LoginChallenge> {
    let password = Zeroizing::new(password);
    if email.len() > 254 || password.len() > 256 {
        return Err("invalidCredentials");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (_, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        let reply = process::managed_auth(
            &gateway,
            "cloud-login",
            email.trim(),
            "",
            &password,
            "",
            "",
        )?;
        let challenge_token = reply.challenge_token.ok_or("managedUnavailable")?;
        Ok(LoginChallenge {
            challenge_token,
            cooldown_seconds: reply.cooldown_seconds.unwrap_or(60),
        })
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_login_verify(
    app: AppHandle,
    challenge_token: String,
    code: String,
) -> Result<()> {
    if challenge_token.len() > 128 || code.trim().len() != 6 {
        return Err("invalidCode");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (original, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        let reply = process::managed_auth(
            &gateway,
            "cloud-login-verify",
            "",
            "",
            "",
            code.trim(),
            challenge_token.trim(),
        )?;
        let session = Zeroizing::new(reply.session.ok_or("managedUnavailable")?);
        complete_account_session(&app, &original, &gateway, session)
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_password_reset_request(
    app: AppHandle,
    email: String,
) -> Result<AuthCooldown> {
    if email.len() > 254 {
        return Err("invalidCredentials");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (_, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        let reply = process::managed_auth(
            &gateway,
            "cloud-password-reset-request",
            email.trim(),
            "",
            "",
            "",
            "",
        )?;
        Ok(AuthCooldown {
            cooldown_seconds: reply.cooldown_seconds.unwrap_or(60),
        })
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_password_reset_confirm(
    app: AppHandle,
    email: String,
    code: String,
    new_password: String,
) -> Result<()> {
    let new_password = Zeroizing::new(new_password);
    if email.len() > 254 || new_password.len() > 256 {
        return Err("invalidCredentials");
    }
    if code.trim().len() != 6 {
        return Err("invalidCode");
    }
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let (_, gateway) = resolve_account_gateway(&app.state::<Desktop>())?;
        process::managed_auth(
            &gateway,
            "cloud-password-reset-confirm",
            email.trim(),
            "",
            &new_password,
            code.trim(),
            "",
        )?;
        Ok(())
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_sign_out(app: AppHandle) -> Result<()> {
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let state = app.state::<Desktop>();
        let mut settings = state.lock()?.store.settings()?;
        if !settings.managed_gateway {
            return Ok(());
        }
        match secrets::read(&settings.gateway.server, SESSION) {
            Ok(session) => {
                process::managed(&settings.gateway, "cloud-signout", &session, "")?;
            }
            Err("tokenRequired") => {}
            Err(error) => return Err(error),
        }
        let mut inner = state.lock()?;
        if inner.store.settings()?.gateway != settings.gateway {
            return Err("invalidServer");
        }
        let ids = inner.runs.keys().copied().collect::<Vec<_>>();
        for id in ids {
            inner.stop(id);
        }
        inner.activity.clear();
        settings.managed_gateway = false;
        settings.account = None;
        inner.store.save_settings(&settings)?;
        // SQLite is already signed out, even if the system secret has disappeared.
        let _ = secrets::remove(&settings.gateway.server, SESSION);
        inner
            .store
            .forget_credential(&settings.gateway.server, SESSION)?;
        drop(inner);
        changed(&app);
        Ok(())
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_tunnels(app: AppHandle) -> Result<Vec<process::AccountTunnel>> {
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let settings = app.state::<Desktop>().lock()?.store.settings()?;
        if settings.account.is_none() {
            return Err("managedUnauthorized");
        }
        let gateway = settings.gateway.validated()?;
        let session = secrets::read(&gateway.server, SESSION)?;
        Ok(process::managed(&gateway, "cloud-tunnels", &session, "")?.tunnels)
    })
    .await
    .map_err(|_| "managedUnavailable")?
}

#[tauri::command]
pub async fn account_link(app: AppHandle, name: String, action: String) -> Result<()> {
    let tunnel = account_tunnels(app.clone())
        .await?
        .into_iter()
        .find(|tunnel| {
            tunnel.name == name
                && (tunnel.published || tunnel.active)
                && (action == "copy" || !tunnel.disabled)
        })
        .ok_or("linkUnavailable")?;
    if !crate::model::publication_link(&tunnel.url, &name, true) {
        return Err("linkUnavailable");
    }
    match action.as_str() {
        "copy" => crate::clipboard(&tunnel.url),
        "open" => {
            use tauri_plugin_opener::OpenerExt;
            app.opener()
                .open_url(tunnel.url, None::<&str>)
                .map_err(|_| "linkUnavailable")
        }
        _ => Err("invalidConfiguration"),
    }
}

#[tauri::command]
pub async fn admin_domains(
    app: AppHandle,
    action: String,
    kind: Option<String>,
    name: Option<String>,
) -> Result<Vec<process::AdminDomain>> {
    tauri::async_runtime::spawn_blocking(move || {
        let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
        let settings = app.state::<Desktop>().lock()?.store.settings()?;
        if !settings
            .account
            .as_ref()
            .is_some_and(|profile| profile.role == "admin")
        {
            return Err("adminRequired");
        }
        let gateway = settings.gateway.validated()?;
        let session = secrets::read(&gateway.server, SESSION)?;
        let command = match action.as_str() {
            "list" => "cloud-admin-list",
            "disable" => "cloud-admin-disable",
            "enable" => "cloud-admin-enable",
            "delete" => "cloud-admin-delete",
            _ => return Err("invalidConfiguration"),
        };
        let resource = if action == "list" {
            String::new()
        } else {
            let (kind, name) = (kind.ok_or("invalidTunnel")?, name.ok_or("invalidTunnel")?);
            if !matches!(kind.as_str(), "live" | "static") || !crate::model::valid_label(&name) {
                return Err("invalidTunnel");
            }
            format!("{kind}/{name}")
        };
        let reply = process::managed(&gateway, command, &session, &resource)?;
        if command == "cloud-admin-delete"
            && let Some(("live", name)) = resource.split_once('/')
        {
            let state = app.state::<Desktop>();
            let mut inner = state.lock()?;
            if let Some((tunnel, _)) = inner
                .store
                .tunnels(Some(&gateway.server))?
                .into_iter()
                .find(|(tunnel, _)| tunnel.name == name)
            {
                inner.stop(tunnel.id);
                inner.store.delete_tunnel(tunnel.id)?;
            }
        }
        Ok(reply.domains)
    })
    .await
    .map_err(|_| "managedUnavailable")?
}
