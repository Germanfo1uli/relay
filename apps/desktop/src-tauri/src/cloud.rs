use crate::{
    Desktop, changed,
    model::{Result, TunnelInput},
    native_token, process, save_token, secrets, start,
};
use std::sync::Mutex;
use tauri::{AppHandle, Manager};
use zeroize::Zeroizing;

const SESSION: &str = "@managed-session";
static ALLOCATE: Mutex<()> = Mutex::new(());

#[tauri::command]
pub async fn managed_sign_in(app: AppHandle) -> Result<bool> {
    let settings = app.state::<Desktop>().lock()?.store.settings()?;
    let gateway = settings.gateway.validated()?;
    let Some(invitation) = native_token(&app, settings.language, SESSION.into()).await? else {
        return Ok(false);
    };
    tauri::async_runtime::spawn_blocking(move || {
        let session = process::managed(&gateway, "cloud-enroll", &invitation, "")?;
        let session = Zeroizing::new(session.session.ok_or("managedUnavailable")?);
        save_token(&app, None, &gateway.server, SESSION, &session)?;
        let state = app.state::<Desktop>();
        let inner = state.lock()?;
        let mut settings = inner.store.settings()?;
        if settings.gateway != gateway {
            return Err("invalidServer");
        }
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
pub async fn managed_publish(app: AppHandle, port: u16, consent: bool) -> Result<i64> {
    if !consent {
        return Err("consentRequired");
    }
    if port == 0 {
        return Err("invalidTunnel");
    }
    tauri::async_runtime::spawn_blocking(move || publish(&app, port))
        .await
        .map_err(|_| "managedUnavailable")?
}

fn publish(app: &AppHandle, port: u16) -> Result<i64> {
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
            .map(|(row, _)| row.id);
        (settings.gateway.validated()?, existing)
    };
    if let Some(id) = existing {
        start(app, id)?;
        return Ok(id);
    }
    let session = secrets::read(&gateway.server, SESSION).map_err(|_| "managedUnauthorized")?;
    let reply = process::managed(
        &gateway,
        "cloud-allocate",
        &session,
        &format!("site-{port}"),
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
