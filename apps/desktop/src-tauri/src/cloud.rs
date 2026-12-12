use crate::{
    Desktop, changed,
    model::{Result, TunnelInput},
    native_token, process, save_token, secrets, start,
};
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
        ..Default::default()
    })
}

#[tauri::command]
pub async fn managed_sign_in(app: AppHandle, default_cloud: Option<bool>) -> Result<bool> {
    let settings = app.state::<Desktop>().lock()?.store.settings()?;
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
        let session = process::managed(&gateway, "cloud-enroll", &invitation, "")?;
        let session = Zeroizing::new(session.session.ok_or("managedUnavailable")?);
        let state = app.state::<Desktop>();
        let mut inner = state.lock()?;
        let mut settings = inner.store.settings()?;
        if settings.gateway != original || inner.quitting {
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
    let _operation = ALLOCATE.lock().map_err(|_| "managedUnavailable")?;
    let state = app.state::<Desktop>();
    let (gateway, existing) = {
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
                *credential && row.port == port && row.name.starts_with(&name)
            })
            .map(|(row, _)| row);
        (settings.gateway.validated()?, existing)
    };
    if let Some(tunnel) = existing {
        if !address.is_empty() {
            let session =
                secrets::read(&gateway.server, SESSION).map_err(|_| "managedUnauthorized")?;
            process::change_tunnel_address(&gateway, &session, &tunnel.name, address)?;
        }
        // The gateway reconnects active agents when their address changes.
        if !state.lock()?.active(tunnel.id) {
            start(app, tunnel.id)?;
        }
        return Ok(tunnel.id);
    }
    let session = secrets::read(&gateway.server, SESSION).map_err(|_| "managedUnauthorized")?;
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
        if inner.store.settings()?.gateway != gateway || inner.quitting {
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
    if let Err(error) = save_token(app, Some(id), &gateway.server, &name, &token) {
        if let Ok(mut inner) = state.lock() {
            let _ = inner.store.delete_tunnel(id);
        }
        let _ = process::managed(&gateway, "cloud-revoke", &session, &name);
        return Err(error);
    }
    start(app, id)?;
    Ok(id)
}
