use crate::model::Result;
#[cfg(target_os = "macos")]
use zeroize::Zeroizing;

#[cfg(not(feature = "qa-capture"))]
const SERVICE: &str = "dev.relay.desktop.device";
#[cfg(feature = "qa-capture")]
const SERVICE: &str = "dev.relay.desktop.qa.device";

#[cfg(target_os = "macos")]
fn account(server: &str, name: &str) -> String {
    format!("{server}|{name}")
}

#[cfg(target_os = "macos")]
pub fn read(server: &str, name: &str) -> Result<Zeroizing<String>> {
    let password = security_framework::passwords::generic_password(
        security_framework::passwords::PasswordOptions::new_generic_password(
            SERVICE,
            &account(server, name),
        ),
    )
    .map_err(|error| {
        if error.code() == -25300 {
            "tokenRequired"
        } else {
            "keychainUnavailable"
        }
    })?;
    let token = Zeroizing::new(String::from_utf8(password).map_err(|_| "invalidToken")?);
    if !valid_token(&token) {
        return Err("invalidToken");
    }
    Ok(token)
}

#[cfg(target_os = "macos")]
pub fn save(server: &str, name: &str, token: &str) -> Result<()> {
    validate(token)?;
    security_framework::passwords::set_generic_password(
        SERVICE,
        &account(server, name),
        token.as_bytes(),
    )
    .map_err(|_| "keychainUnavailable")
}

#[cfg(target_os = "macos")]
pub fn remove(server: &str, name: &str) -> Result<()> {
    match security_framework::passwords::delete_generic_password(SERVICE, &account(server, name)) {
        Ok(()) => Ok(()),
        Err(error) if error.code() == -25300 => Ok(()),
        Err(_) => Err("keychainUnavailable"),
    }
}

pub fn validate(token: &str) -> Result<()> {
    if valid_token(token) {
        Ok(())
    } else {
        Err("invalidToken")
    }
}

fn valid_token(token: &str) -> bool {
    token.len() == 43
        && token
            .bytes()
            .all(|byte| byte.is_ascii_alphanumeric() || matches!(byte, b'-' | b'_'))
        && token
            .bytes()
            .last()
            .is_some_and(|byte| b"AEIMQUYcgkosw048".contains(&byte))
}

#[cfg(target_os = "macos")]
pub fn prompt(
    _window: Option<&tauri::WebviewWindow>,
    language: &str,
    name: &str,
) -> Result<Option<Zeroizing<String>>> {
    use objc2::MainThreadMarker;
    use objc2_app_kit::{NSAlert, NSAlertFirstButtonReturn, NSSecureTextField};
    use objc2_foundation::{NSPoint, NSRect, NSSize, NSString};

    let mtm = MainThreadMarker::new().ok_or("nativeDialog")?;
    let russian = language == "ru";
    let invitation = name == "@managed-session";
    let alert = NSAlert::new(mtm);
    alert.setMessageText(&NSString::from_str(match (russian, invitation) {
        (true, true) => "Код приглашения",
        (false, true) => "Invitation code",
        (true, false) => "Токен устройства",
        (false, false) => "Device token",
    }));
    let description = if invitation {
        if russian {
            "Введите одноразовый код, полученный у владельца Gateway."
        } else {
            "Enter the one-time invitation from the Gateway operator."
        }
        .to_owned()
    } else if russian {
        format!(
            "Введите токен Relay для туннеля «{name}». Токен будет сохранён в Связке ключей macOS."
        )
    } else {
        format!("Enter the Relay device token for “{name}”. It will be stored in macOS Keychain.")
    };
    alert.setInformativeText(&NSString::from_str(&description));
    let field = NSSecureTextField::initWithFrame(
        mtm.alloc(),
        NSRect::new(NSPoint::new(0.0, 0.0), NSSize::new(320.0, 26.0)),
    );
    field.setPlaceholderString(Some(&NSString::from_str(if russian {
        "Токен Relay"
    } else {
        "Relay token"
    })));
    alert.setAccessoryView(Some(&field));
    alert.addButtonWithTitle(&NSString::from_str(if russian {
        "Сохранить"
    } else {
        "Save to Keychain"
    }));
    alert.addButtonWithTitle(&NSString::from_str(if russian {
        "Отмена"
    } else {
        "Cancel"
    }));
    alert.window().setInitialFirstResponder(Some(&field));
    let accepted = alert.runModal() == NSAlertFirstButtonReturn;
    let token = accepted.then(|| Zeroizing::new(field.stringValue().to_string()));
    field.setStringValue(&NSString::from_str(""));
    Ok(token)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn only_a_canonical_device_token_is_accepted() {
        assert!(valid_token(&"A".repeat(43)));
        assert!(!valid_token(&format!("{}B", "A".repeat(42))));
        assert!(!valid_token(&"A".repeat(42)));
        assert!(!valid_token(&format!("{}=", "A".repeat(42))));
    }
}

#[cfg(windows)]
#[path = "secrets_windows.rs"]
mod windows;
#[cfg(windows)]
pub use windows::{prompt, read, remove, save};

#[cfg(target_os = "linux")]
#[path = "secrets_linux.rs"]
mod linux;
#[cfg(target_os = "linux")]
pub use linux::{prompt, read, remove, save};
