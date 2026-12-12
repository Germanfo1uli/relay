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

#[derive(Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
struct HostingFixture {
    server: String,
    ca_file: String,
    invitation_file: PathBuf,
    port: u16,
    output: PathBuf,
    update: PathBuf,
}

fn hosting_fixture() -> Option<HostingFixture> {
    let path = PathBuf::from(std::env::var_os("RELAY_QA_HOSTING_SCENARIO")?);
    if !path.is_absolute() || std::env::var_os("RELAY_TEST_PROFILE").is_none() {
        return None;
    }
    let data: HostingFixture = serde_json::from_slice(&std::fs::read(path).ok()?).ok()?;
    data.server
        .starts_with("https://control.relay-control.test:")
        .then_some(data)
}

pub fn hosting_gateway() -> Option<crate::model::Gateway> {
    let data = hosting_fixture()?;
    Some(crate::model::Gateway {
        server: data.server,
        ca_file: data.ca_file,
        resolve_loopback: true,
    })
}

pub fn hosting_invitation() -> Option<Zeroizing<String>> {
    let data = hosting_fixture()?;
    let token = Zeroizing::new(std::fs::read_to_string(data.invitation_file).ok()?);
    Some(Zeroizing::new(token.trim().to_owned()))
}

pub fn hosting_folder() -> Option<Option<String>> {
    static SELECTION: AtomicU32 = AtomicU32::new(0);
    let data = hosting_fixture()?;
    let path = match SELECTION.fetch_add(1, Ordering::Relaxed) {
        0 => return Some(None),
        1 => data.output,
        _ => data.update,
    };
    Some(path.into_os_string().into_string().ok())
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
                    "document.querySelector('.account-screen h1, .welcome-scene h1, .work-canvas h1')",
                )?;
                std::fs::write(folder.join("ready-ms"), crate::model::now().to_string())
                    .map_err(|error| error.to_string())?;
                if let Some(credentials) = std::env::var_os("RELAY_QA_ACCOUNTS")
                    && std::env::var_os("RELAY_TEST_PROFILE").is_some()
                {
                    account_scenario(&window, &PathBuf::from(credentials)).map(Some)
                } else if let Some(fixture) = hosting_fixture() {
                    hosting_scenario(&window, &folder, &fixture).map(Some)
                } else if let Some(port) = std::env::var("RELAY_QA_QUICK_PORT")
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

fn account_scenario(window: &WebviewWindow, credentials: &Path) -> TestResult<serde_json::Value> {
    let accounts =
        Zeroizing::new(std::fs::read_to_string(credentials).map_err(|error| error.to_string())?);
    let enter = |login: &str, password: &str| {
        let login = serde_json::to_string(login).map_err(|error| error.to_string())?;
        let password =
            Zeroizing::new(serde_json::to_string(password).map_err(|error| error.to_string())?);
        let source = Zeroizing::new(format!(
            "const form = document.querySelector('.account-screen form'); q.set(form.elements.login,{login}); q.set(form.elements.password,{}); form.requestSubmit();",
            *password
        ));
        eval(window, &source)
    };
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    wait(
        window,
        "document.querySelector('.account-screen') && !document.querySelector('nav')",
    )?;
    eval(window, "localStorage.clear();")?;
    enter("german-admin", "incorrect-qa-password")?;
    wait(
        window,
        "document.querySelector('.account-screen .alert')?.textContent.includes('Проверьте логин и пароль') || document.querySelector('.account-screen')?.textContent.includes('Проверьте логин и пароль')",
    )?;
    let mut verified = 0;
    for line in accounts.lines() {
        let (login, password) = line.split_once('\t').ok_or("invalid account fixture")?;
        enter(login, password)?;
        let signed_in = wait(
            window,
            "document.querySelector('.hosting-intro h1') && !document.querySelector('.account-screen')",
        );
        if let Err(error) = signed_in {
            let failure = eval(
                window,
                "return document.querySelector('.account-screen [role=alert]')?.textContent ?? '';",
            )?;
            return Err(format!("{error}; {failure}"));
        }
        wait(window, "document.querySelector('.welcome-content')")?;
        eval(window, "q.click('Пропустить обучение');")?;
        eval(
            window,
            "document.querySelector('.rail-bottom button[aria-label=Профиль]').click();",
        )?;
        let role = if login.ends_with("-admin") {
            "Администратор"
        } else {
            "Пользователь"
        };
        wait(
            window,
            &format!("document.querySelector('.account-profile')?.textContent.includes('{role}')"),
        )?;
        eval(
            window,
            "document.querySelector('.account-profile .button').click();",
        )?;
        wait(
            window,
            "document.querySelector('.account-screen') && !document.querySelector('nav')",
        )?;
        verified += 1;
    }
    if verified != 2 {
        return Err("expected two test accounts".into());
    }
    Ok(
        serde_json::json!({"status":"passed","engine":"WKWebView","accounts":verified,"logout":true,"invalidPassword":true}),
    )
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

fn hosting_scenario(
    window: &WebviewWindow,
    folder: &Path,
    fixture: &HostingFixture,
) -> TestResult<serde_json::Value> {
    eval(
        window,
        "localStorage.removeItem('relay-hosting-onboarding'); window.setTimeout(() => location.reload(), 10);",
    )?;
    wait(
        window,
        "document.querySelector('dialog[open] [class*=hosting-spotlight]')",
    )?;
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    wait(
        window,
        "document.documentElement.lang === 'ru' && document.documentElement.dataset.theme === 'dark' && q.has('Добро пожаловать в Relay')",
    )?;
    shot(window, folder, "00-welcome-dark-ru")?;
    eval(window, "q.click('Пропустить обучение');")?;
    wait(window, "!document.querySelector('dialog[open]')")?;
    eval(window, "document.querySelector('.side-settings').click();")?;
    wait(window, "q.has('Справочник')")?;
    eval(window, "q.click('Справочник');")?;
    wait(window, "document.activeElement?.id === 'handbook-title'")?;
    eval(
        window,
        "document.querySelector('.handbook details').open = true;",
    )?;
    shot(window, folder, "00a-handbook-dark-ru")?;
    eval(
        window,
        "document.querySelector('.main-pane').scrollTop = 0;",
    )?;
    eval(
        window,
        "q.field('Тема','Светлая'); q.field('Язык','English'); q.click('Сохранить');",
    )?;
    wait(
        window,
        "document.documentElement.lang === 'en' && document.documentElement.dataset.theme === 'light'",
    )?;
    eval(
        window,
        "localStorage.removeItem('relay-hosting-onboarding'); window.setTimeout(() => location.reload(), 10);",
    )?;
    wait(window, "document.querySelector('.welcome-content')")?;
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    wait(window, "q.has('Welcome to Relay')")?;
    shot(window, folder, "01-welcome")?;
    eval(window, "q.click('Get started');")?;
    wait(
        window,
        "document.querySelector('nav [aria-current=page]')?.textContent.includes('Local Sites')",
    )?;
    eval(
        window,
        "q.click('Overview', document.querySelector('nav'));",
    )?;
    wait(window, "document.querySelector('.hosting-intro')")?;
    shot(window, folder, "01a-overview")?;
    eval(window, "q.click('Hints');")?;
    wait(window, "q.has('Resume guide')")?;
    eval(window, "q.click('Hints');")?;
    wait(
        window,
        "document.querySelector('.hosting-coach [role=progressbar] svg')",
    )?;
    eval(window, "q.click('Optimized Preview');")?;
    wait(
        window,
        "document.querySelector('dialog[open] .hosting-controls')",
    )?;
    eval(window, "q.click('Choose folder');")?;
    wait(
        window,
        "document.querySelector('.hosting-controls[aria-busy=false]') && !document.querySelector('dialog[open] .banner')",
    )?;
    shot(window, folder, "01b-folder-cancelled")?;
    eval(window, "q.click('Close');")?;
    wait(window, "!document.querySelector('dialog[open]')")?;
    eval(window, "q.click('New publication');")?;
    wait(window, "document.querySelector('.publication-wizard')")?;
    shot(window, folder, "01c-publication-wizard")?;
    eval(window, "q.click('Close');")?;
    wait(window, "!document.querySelector('dialog[open]')")?;
    eval(
        window,
        "q.click('Local Sites', document.querySelector('nav'));",
    )?;
    wait(
        window,
        &format!(
            "Array.from(document.querySelectorAll('.discovered-service code')).some(el => el.textContent.endsWith(':{0}'))",
            fixture.port,
        ),
    )?;
    shot(window, folder, "02-local-sites")?;
    eval(window, &format!("q.service({});", fixture.port))?;
    wait(
        window,
        "q.has('invitation') && document.querySelector('dialog[open]')",
    )?;
    shot(window, folder, "03-invitation")?;
    eval(window, "q.click('Connect Relay Cloud');")?;
    wait(
        window,
        "document.querySelector('dialog[open] .site-address input')",
    )?;
    eval(
        window,
        "q.set(document.querySelector('dialog[open] .site-address input'), 'native-live');",
    )?;
    wait(
        window,
        "q.has('Address is available') && document.querySelector('dialog[open] button[type=submit]:not(:disabled)')",
    )?;
    shot(window, folder, "04-live-address")?;
    eval(window, "q.click('Publish tunnel');")?;
    wait(
        window,
        "q.has('native-live.relay-tunnels.test') && document.querySelector('.tunnel-row.connected')",
    )?;
    shot(window, folder, "05-live-published")?;
    eval(
        window,
        "q.click('Open website', document.querySelector('.publication-result.live'));",
    )?;
    wait(window, "q.has('Use Published Sites')")?;
    std::fs::write(folder.join("live-ready"), "").map_err(|error| error.to_string())?;
    let deadline = Instant::now() + Duration::from_secs(90);
    while !folder.join("live-verified").exists() {
        if Instant::now() >= deadline {
            return Err("The browser did not verify the live HMR route".into());
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    eval(
        window,
        "q.click('Published Sites', document.querySelector('nav'));",
    )?;
    wait(
        window,
        "document.querySelector('.tunnel-row.connected [role=switch]') && q.has('Use Published Sites')",
    )?;
    eval(
        window,
        "document.querySelector('.tunnel-row.connected [role=switch]').click();",
    )?;
    wait(window, "!document.querySelector('.tunnel-row.connected')")?;
    shot(window, folder, "06-live-stopped")?;
    eval(window, "q.click('Next');")?;
    wait(window, "q.has('Open Permanent Hosting')")?;
    eval(window, "q.click('Open Permanent Hosting');")?;
    wait(
        window,
        "document.querySelector('dialog[open] .hosting-controls')",
    )?;
    eval(window, "q.click('Choose folder');")?;
    wait(window, "q.has('Build passed validation')")?;
    eval(
        window,
        "q.set(document.querySelector('dialog[open] .site-address input'), 'native-permanent');",
    )?;
    wait(
        window,
        "q.has('Address is available') && document.querySelector('dialog[open] button[type=submit]:not(:disabled)')",
    )?;
    shot(window, folder, "07-static-validation")?;
    eval(window, "q.click('Publish');")?;
    wait(
        window,
        "q.has('The home page responds over HTTPS') && q.has('native-permanent.relay-tunnels.test')",
    )?;
    shot(window, folder, "08-static-published")?;
    eval(window, "q.click('Close');")?;
    wait(window, "!document.querySelector('dialog[open]')")?;
    eval(
        window,
        "q.click('Overview', document.querySelector('nav'));",
    )?;
    wait(
        window,
        "document.querySelector('.overview .website-row') && q.has('native-permanent.relay-tunnels.test')",
    )?;
    shot(window, folder, "08a-overview-published")?;
    eval(window, "q.click('Permanent Hosting');")?;
    wait(
        window,
        "document.querySelector('dialog[open] .quick-publication')",
    )?;
    eval(window, "q.click('Domains');")?;
    wait(
        window,
        "document.querySelector('dialog[open] .quick-publication .site-address input')",
    )?;
    eval(
        window,
        "q.set(document.querySelector('dialog[open] .quick-publication .site-address input'), 'native-renamed');",
    )?;
    wait(
        window,
        "q.has('Address is available') && document.querySelector('.quick-publication button[type=submit]:not(:disabled)')",
    )?;
    shot(window, folder, "09-domains")?;
    eval(window, "q.click('Change address');")?;
    wait(window, "q.has('native-renamed.relay-tunnels.test')")?;
    eval(window, "q.click('Update'); q.click('Choose folder');")?;
    wait(
        window,
        "q.has('Build passed validation') && document.querySelector('.hosting-controls form button[type=submit]:not(:disabled)')",
    )?;
    eval(
        window,
        "document.querySelector('.hosting-controls form button[type=submit]').click();",
    )?;
    wait(
        window,
        "document.querySelector('.quick-publication select')",
    )?;
    eval(
        window,
        "const select = document.querySelector('.quick-publication select'); q.set(select, select.options[1].value); q.click('Roll back');",
    )?;
    wait(
        window,
        "!document.querySelector('.hosting-controls[aria-busy=true]')",
    )?;
    shot(window, folder, "10-static-rollback")?;
    eval(window, "q.click('Delete');")?;
    wait(
        window,
        "document.querySelector('.quick-publication [role=group]')",
    )?;
    eval(
        window,
        "q.click('Delete', document.querySelector('.quick-publication [role=group]'));",
    )?;
    wait(window, "q.has('No static sites published yet.')")?;
    eval(window, "q.click('Close');")?;
    wait(window, "!document.querySelector('dialog[open]')")?;
    eval(window, "document.querySelector('.side-settings').click();")?;
    wait(window, "q.has('Appearance')")?;
    shot(window, folder, "11-settings-light")?;
    eval(
        window,
        "q.click('Projects', document.querySelector('nav'));",
    )?;
    wait(
        window,
        "document.querySelector('main h1')?.textContent === 'Projects'",
    )?;
    shot(window, folder, "12-projects")?;
    eval(
        window,
        "q.click('Diagnostics', document.querySelector('nav'));",
    )?;
    wait(
        window,
        "document.querySelector('nav [aria-current=page]')?.getAttribute('aria-label') === 'Diagnostics'",
    )?;
    shot(window, folder, "13-diagnostics")?;
    eval(window, "document.querySelector('.side-settings').click();")?;
    wait(window, "q.has('Appearance')")?;
    eval(
        window,
        "q.field('Theme','Dark'); q.field('Language','Русский'); q.click('Save');",
    )?;
    wait(
        window,
        "document.documentElement.dataset.theme === 'dark' && document.documentElement.lang === 'ru'",
    )?;
    eval(window, "q.click('Обзор', document.querySelector('nav'));")?;
    wait(window, "document.querySelector('.overview')")?;
    for (width, height) in [(900, 650), (1024, 768), (1280, 800), (1440, 900)] {
        window
            .set_size(tauri::LogicalSize::new(f64::from(width), f64::from(height)))
            .map_err(|error| error.to_string())?;
        wait(
            window,
            &format!("Math.abs(window.innerWidth - {width}) <= 4"),
        )?;
        wait(
            window,
            "document.querySelector('.main-pane').scrollWidth <= document.querySelector('.main-pane').clientWidth + 1",
        )?;
        shot(
            window,
            folder,
            &format!("14-overview-dark-{width}x{height}"),
        )?;
    }
    window
        .set_fullscreen(true)
        .map_err(|error| error.to_string())?;
    let deadline = Instant::now() + Duration::from_secs(8);
    while !window.is_fullscreen().map_err(|error| error.to_string())? {
        if Instant::now() > deadline {
            return Err("the native window did not enter fullscreen".into());
        }
        std::thread::sleep(Duration::from_millis(100));
    }
    shot(window, folder, "15-overview-fullscreen")?;
    window
        .set_fullscreen(false)
        .map_err(|error| error.to_string())?;
    Ok(
        serde_json::json!({ "status": "passed", "engine": "WKWebView", "managed": true, "openAction": true,
        "static": {"publish": true, "rename": true, "update": true, "rollback": true, "delete": true},
        "localizations": ["en", "ru"], "themes": ["dark", "light"],
        "viewports": ["900x650", "1024x768", "1280x800", "1440x900", "fullscreen"] }),
    )
}

fn quick_scenario(
    window: &WebviewWindow,
    folder: &Path,
    port: u16,
) -> TestResult<serde_json::Value> {
    wait(window, "document.querySelector('.hosting-intro')")?;
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    shot(window, folder, "00-hosting-home")?;
    eval(
        window,
        "q.click('Skip the guide'); q.click('Settings'); document.querySelector('details').open = true;",
    )?;
    eval(window, "q.click('Quick Publish');")?;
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
    eval(
        window,
        "const ipc = window.__TAURI_INTERNALS__; ipc.invoke('snapshot').then(({settings}) => {
            return ipc.invoke('save_settings', {settings: {...settings, language: 'en'}});
        }).then(() => {
            localStorage.removeItem('relay-hosting-onboarding');
            location.reload();
        });",
    )?;
    wait(
        window,
        "document.documentElement.lang === 'en' && document.querySelector('.welcome-content')",
    )?;
    eval(window, include_str!("../../tests/native-scenario.js"))?;
    wait(window, "q.has('Welcome to Relay')")?;
    eval(
        window,
        "q.click('Skip the guide'); document.querySelector('nav button[aria-label=Diagnostics]').click();",
    )?;
    wait(window, "q.has('Set up Gateway')")?;
    eval(window, "q.click('Set up Gateway');")?;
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
    eval(window, "q.click('Опубликованные сайты');")?;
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
