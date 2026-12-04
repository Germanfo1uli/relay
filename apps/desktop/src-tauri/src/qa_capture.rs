//! Developer-only native snapshots and a local WebView regression scenario.
use block2::RcBlock;
use objc2::runtime::AnyObject;
use objc2_app_kit::NSImage;
use objc2_foundation::{NSError, NSString};
use objc2_web_kit::WKWebView;
use serde::Deserialize;
use std::path::{Path, PathBuf};
use std::sync::{
    atomic::{AtomicU32, Ordering},
    mpsc,
};
use std::time::{Duration, Instant};
use tauri::{
    Manager, WebviewWindow,
    menu::{Menu, MenuItem, SubmenuBuilder},
};
use zeroize::Zeroizing;

#[derive(Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct Fixture {
    server: String,
    ca_file: String,
    tunnels: Vec<FixtureTunnel>,
}

#[derive(Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct FixtureTunnel {
    name: String,
    port: u16,
    token_file: PathBuf,
}

fn fixture() -> Option<Fixture> {
    let path = PathBuf::from(std::env::var_os("RELAY_QA_SCENARIO")?);
    if !path.is_absolute() || std::env::var_os("RELAY_TEST_PROFILE").is_none() {
        return None;
    }
    let bytes = std::fs::read(path).ok()?;
    serde_json::from_slice(&bytes).ok()
}

pub fn fixture_token(server: &str, name: &str) -> Option<Zeroizing<String>> {
    let data = fixture()?;
    if data.server != server || !server.starts_with("https://control.relay-control.test:") {
        return None;
    }
    let target = data.tunnels.iter().find(|tunnel| tunnel.name == name)?;
    let token = Zeroizing::new(std::fs::read_to_string(&target.token_file).ok()?);
    Some(Zeroizing::new(token.trim().to_owned()))
}

pub fn setup(app: &tauri::App) -> tauri::Result<()> {
    let Some(folder) = std::env::var_os("RELAY_QA_CAPTURE_DIR")
        .map(PathBuf::from)
        .filter(|path| path.is_absolute() && path.is_dir())
    else {
        return Ok(());
    };
    let menu = Menu::default(app.handle())?;
    let item = MenuItem::with_id(
        app,
        "qa-capture",
        "Capture Relay window",
        true,
        Some("CmdOrCtrl+Shift+S"),
    )?;
    let submenu = SubmenuBuilder::new(app, "Relay QA").item(&item).build()?;
    menu.append(&submenu)?;
    app.set_menu(menu)?;
    let sequence = AtomicU32::new(0);
    let manual = folder.clone();
    app.on_menu_event(move |app, event| {
        if event.id().as_ref() != "qa-capture" {
            return;
        }
        let Some(window) = app.get_webview_window("main") else {
            return;
        };
        let number = sequence.fetch_add(1, Ordering::Relaxed) + 1;
        let output = manual.join(format!("relay-{number:02}.tiff"));
        std::thread::spawn(move || {
            let _ = capture(&window, output);
        });
    });
    if let Some(window) = app.get_webview_window("main") {
        let data = fixture();
        std::thread::spawn(move || {
            let result = (|| {
                wait(
                    &window,
                    "document.querySelector('.welcome-scene h1, .work-canvas h1')",
                )?;
                std::fs::write(folder.join("ready-ms"), crate::model::now().to_string())
                    .map_err(|error| error.to_string())?;
                if let Some(port) = std::env::var("RELAY_QA_QUICK_PORT")
                    .ok()
                    .and_then(|value| value.parse::<u16>().ok())
                    .filter(|port| *port != 0)
                    && std::env::var_os("RELAY_TEST_PROFILE").is_some()
                {
                    quick_scenario(&window, &folder, port).map(Some)
                } else {
                    data.as_ref()
                        .map(|fixture| scenario(&window, &folder, fixture))
                        .transpose()
                }
            })();
            let report = match result {
                Ok(Some(data)) => data,
                Ok(None) => return,
                Err(error) => serde_json::json!({ "status": "failed", "error": error }),
            };
            let _ = std::fs::write(folder.join("scenario.json"), report.to_string());
        });
    }
    Ok(())
}

fn capture(window: &WebviewWindow, output: PathBuf) -> TestResult<()> {
    let (send, receive) = mpsc::sync_channel(1);
    window
        .with_webview(move |platform| {
            // Tauri supplies the live WKWebView on its owning UI thread.
            let view = unsafe { &*platform.inner().cast::<WKWebView>() };
            let block = RcBlock::new(move |image: *mut NSImage, _: *mut NSError| {
                let saved = unsafe { image.as_ref() }
                    .and_then(NSImage::TIFFRepresentation)
                    .is_some_and(|data| std::fs::write(&output, data.to_vec()).is_ok());
                let _ = send.send(saved);
            });
            unsafe { view.takeSnapshotWithConfiguration_completionHandler(None, &block) };
        })
        .map_err(|error| error.to_string())?;
    if receive
        .recv_timeout(Duration::from_secs(8))
        .unwrap_or(false)
    {
        Ok(())
    } else {
        Err("native snapshot did not complete".into())
    }
}

type TestResult<T> = Result<T, String>;

fn eval(window: &WebviewWindow, js: &str) -> TestResult<String> {
    let source = format!(
        "(() => {{ try {{ return String((() => {{ {js} }})()); }} catch(error) {{ return 'QA error: ' + error.message; }} }})()"
    );
    let (send, receive) = mpsc::sync_channel(1);
    window
        .with_webview(move |platform| {
            let view = unsafe { &*platform.inner().cast::<WKWebView>() };
            let callback = RcBlock::new(move |value: *mut AnyObject, _: *mut NSError| {
                // The test wrapper always returns a JavaScript string.
                let value = unsafe { value.cast::<NSString>().as_ref() }.map(ToString::to_string);
                let _ = send.send(value);
            });
            unsafe {
                view.evaluateJavaScript_completionHandler(
                    &NSString::from_str(&source),
                    Some(&callback),
                )
            };
        })
        .map_err(|error| error.to_string())?;
    let value = receive
        .recv_timeout(Duration::from_secs(6))
        .ok()
        .flatten()
        .ok_or("WebView evaluation timed out")?;
    if value.starts_with("QA error:") {
        Err(value)
    } else {
        Ok(value)
    }
}

fn wait(window: &WebviewWindow, expression: &str) -> TestResult<()> {
    wait_up_to(window, expression, Duration::from_secs(15))
}

fn wait_up_to(window: &WebviewWindow, expression: &str, duration: Duration) -> TestResult<()> {
    let deadline = Instant::now() + duration;
    while Instant::now() < deadline {
        if eval(window, &format!("return !!({expression});")).is_ok_and(|value| value == "true") {
            return Ok(());
        }
        std::thread::sleep(Duration::from_millis(55));
    }
    let screen = eval(
        window,
        "return [document.querySelector('main h1')?.textContent, document.querySelector('dialog[open] h2')?.textContent].filter(Boolean).join(' → ') || location.href",
    )
    .unwrap_or_default();
    Err(format!("waiting for {expression}; screen {screen}"))
}

fn shot(window: &WebviewWindow, folder: &Path, name: &str) -> TestResult<()> {
    if !snapshots_enabled() {
        return Ok(());
    }
    wait(window, "!document.querySelector('.toast')")?;
    // WebKit can throttle animations when the QA window is in the background.
    eval(
        window,
        "
        for (const animation of document.getAnimations()) {
            if (Number.isFinite(animation.effect?.getComputedTiming().endTime)) {
                animation.finish();
            }
        }
    ",
    )?;
    capture(window, folder.join(format!("{name}.tiff")))
}

fn snapshots_enabled() -> bool {
    std::env::var_os("RELAY_QA_NO_SNAPSHOTS").is_none()
}

fn quick_scenario(
    window: &WebviewWindow,
    folder: &Path,
    port: u16,
) -> TestResult<serde_json::Value> {
    wait(window, "document.querySelector('.hosting-intro')")?;
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    shot(window, folder, "00-hosting-home")?;
    eval(window, "q.click('Local Sites');")?;
    wait(window, "document.querySelector('.quick-provider')")?;
    wait(
        window,
        &format!(
            "Array.from(document.querySelectorAll('.discovered-service code')).some(el => el.textContent.includes(':{port}'))"
        ),
    )?;
    eval(
        window,
        &format!("q.set(document.querySelector('.search-field input'), {port});"),
    )?;
    wait(
        window,
        "document.querySelectorAll('.discovered-service').length === 1",
    )?;
    shot(window, folder, "01-local-services")?;
    eval(
        window,
        &format!(
            "Array.from(document.querySelectorAll('.discovered-service')).find(el => el.querySelector('code').textContent.endsWith(':{port}')).querySelector('.button').click();"
        ),
    )?;
    wait(
        window,
        "document.querySelector('dialog[open] [name=quick-port]')",
    )?;
    wait(
        window,
        "document.querySelector('dialog[open] button[type=submit]:not(:disabled)')",
    )?;
    if std::env::var("RELAY_QA_QUICK_PROVIDER").as_deref() == Ok("localhost-run") {
        eval(
            window,
            "q.set(document.querySelector('dialog[open] select'), 'localhost-run');",
        )?;
    }
    shot(window, folder, "02-publish-consent")?;
    wait(
        window,
        "document.querySelector('dialog[open] button[type=submit]:not(:disabled)')",
    )?;
    eval(
        window,
        "document.querySelector('dialog[open] button[type=submit]').click();",
    )?;
    wait(window, "document.querySelector('.quick-publication')")?;
    shot(window, folder, "03-connecting")?;
    wait_up_to(
        window,
        "document.querySelector('.quick-publication .quick-link-row, .quick-publication .banner')",
        Duration::from_secs(75),
    )?;
    let published = eval(
        window,
        "return !!document.querySelector('.quick-publication .quick-link-row');",
    )? == "true";
    shot(
        window,
        folder,
        if published {
            "04-published"
        } else {
            "04-provider-diagnostic"
        },
    )?;
    if eval(
        window,
        "return !!Array.from(document.querySelectorAll('.quick-publication button')).find(el => el.textContent.includes('Stop publishing') && !el.disabled);",
    )? == "true"
    {
        eval(window, "q.click('Stop publishing');")?;
        wait(window, "q.has('Stopped')")?;
        shot(window, folder, "05-stopped")?;
    }
    window
        .set_size(tauri::LogicalSize::new(700.0, 620.0))
        .map_err(|error| error.to_string())?;
    wait(window, "window.innerWidth <= 710")?;
    shot(window, folder, "06-narrow-window")?;
    Ok(
        serde_json::json!({ "status": "passed", "publicRouteVerifiedFromThisMac": published,
        "independentNetworkVerified": false, "localPort": port }),
    )
}

fn scenario(
    window: &WebviewWindow,
    folder: &Path,
    fixture: &Fixture,
) -> TestResult<serde_json::Value> {
    wait(window, "document.querySelector('.quick-provider')")?;
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    eval(window, "q.click('Your Gateway');")?;
    wait(window, "document.querySelector('.welcome-scene h1')")?;
    let a = fixture
        .tunnels
        .first()
        .ok_or("first fixture tunnel missing")?;
    let b = fixture
        .tunnels
        .get(1)
        .ok_or("second fixture tunnel missing")?;
    let server = serde_json::to_string(&fixture.server).map_err(|error| error.to_string())?;
    let ca = serde_json::to_string(&fixture.ca_file).map_err(|error| error.to_string())?;
    shot(window, folder, "01-welcome")?;
    eval(window, "q.click('Get started');")?;
    wait(window, "q.has('Choose your Gateway')")?;
    eval(window, "q.click('Local integration');")?;
    eval(window, "q.click('Continue');")?;
    wait(window, "q.has('Gateway setup')")?;
    shot(window, folder, "02-gateway-setup")?;
    eval(window, &format!("q.field('Gateway address',{server});"))?;
    eval(window, &format!("q.field('Trusted CA file',{ca});"))?;
    eval(window, "q.click('Continue');")?;
    wait(window, "q.has('Secure connection verified')")?;
    eval(window, "q.click('Continue');")?;
    wait(window, "q.has('Register device')")?;
    eval(window, "q.field('Registered name','portfolio');")?;
    eval(window, "q.click('Store device token');")?;
    wait(window, "q.has('Token stored in Keychain')")?;
    shot(window, folder, "03-device-registration")?;
    eval(window, "q.click('Continue');")?;
    wait(window, "q.has('Publish a service')")?;
    eval(window, &format!("q.field('Port',{});", a.port))?;
    let create = Instant::now();
    eval(window, "q.click('Publish tunnel');")?;
    wait(window, "q.has('Your tunnel is live')")?;
    let first_tunnel_ms = create.elapsed().as_millis();
    eval(window, "q.click('Open workspace');")?;
    wait(window, "q.has('Tunnel inspector')")?;
    eval(window, "q.click('Projects');")?;
    wait(window, "q.has('New project')")?;
    eval(window, "q.click('New project');")?;
    wait(window, "document.querySelector('dialog[open]')")?;
    eval(window, "q.field('Project name','Studio');")?;
    eval(window, "q.click('Save');")?;
    wait(window, "q.has('Studio') && q.has('Add service')")?;
    eval(window, "q.click('Add service');")?;
    wait(window, "document.querySelector('dialog[open]')")?;
    eval(window, &format!("q.field('Port',{});", b.port))?;
    eval(window, "q.click('Add');")?;
    wait(window, &format!("q.has('127.0.0.1:{}')", b.port))?;
    shot(window, folder, "06-projects")?;
    eval(window, "q.click('Local Sites');")?;
    wait(window, "q.has('Loopback only')")?;
    eval(
        window,
        "q.input('Find by port or process','Relay fixture');",
    )?;
    wait(
        window,
        "document.querySelectorAll('.discovered-service').length === 2",
    )?;
    shot(window, folder, "05-local-services")?;
    eval(window, &format!("q.service({});", b.port))?;
    wait(window, "document.querySelector('.native-sheet[open]')")?;
    eval(window, "q.field('Display name','API sandbox');")?;
    eval(window, "q.field('Reserved name','api');")?;
    eval(window, "q.field('Project','Studio');")?;
    wait(window, "q.has('Anyone who knows')")?;
    shot(window, folder, "07-create-tunnel")?;
    eval(window, "q.click('Publish tunnel');")?;
    wait(
        window,
        "document.querySelectorAll('.tunnel-row.connected').length === 2 && !document.querySelector('dialog[open]')",
    )?;
    shot(window, folder, "04-tunnels")?;
    eval(
        window,
        "window.dispatchEvent(new KeyboardEvent('keydown', { key:'k', metaKey:true, bubbles:true }));",
    )?;
    wait(window, "document.querySelector('.palette-dialog[open]')")?;
    eval(window, "q.input('Find a command','Copy link');")?;
    wait(
        window,
        "document.querySelectorAll('.palette-results [role=option]').length === 2",
    )?;
    shot(window, folder, "08-command-palette")?;
    eval(window, "q.key('ArrowDown');")?;
    eval(window, "q.key('Enter');")?;
    wait(window, "q.has('Public link copied')")?;
    eval(window, "q.click('Settings');")?;
    wait(window, "q.has('Appearance') && q.has('Keyboard shortcuts')")?;
    shot(window, folder, "09-settings")?;
    eval(window, "q.field('Theme','Light');")?;
    eval(window, "q.field('Language','Русский');")?;
    eval(window, "q.click('Save');")?;
    wait(
        window,
        "document.documentElement.dataset.theme === 'light' && document.documentElement.lang === 'ru'",
    )?;
    eval(window, "q.click('Туннели');")?;
    wait(
        window,
        "document.querySelectorAll('.tunnel-row.connected').length === 2",
    )?;
    shot(window, folder, "10-light-theme")?;

    window
        .set_size(tauri::LogicalSize::new(700.0, 500.0))
        .map_err(|error| error.to_string())?;
    wait(
        window,
        "innerWidth <= 710 && document.querySelector('.route-main').getBoundingClientRect().width > 0",
    )?;
    eval(
        window,
        "q.set(document.querySelector('.search-field input'), 'relay-no-match');",
    )?;
    wait(window, "document.querySelector('.lined-empty')")?;
    eval(
        window,
        "q.set(document.querySelector('.search-field input'), '');",
    )?;
    wait(
        window,
        "document.querySelectorAll('.tunnel-row.connected').length === 2",
    )?;
    Ok(serde_json::json!({
        "status": "passed", "screenshots": if snapshots_enabled() { 10 } else { 0 },
        "first_publish_command_to_webview_connected_ms": first_tunnel_ms,
        "verified": ["wizard", "TLS", "Keychain", "two tunnels", "discovery", "projects", "command palette", "clipboard", "light and dark", "English and Russian", "700px window", "empty filter results"],
    }))
}
