use super::{SERVICE, validate};
use crate::{control::wide, model::Result};
use std::ffi::c_void;
use std::ptr::{null, null_mut};
use windows::Security::Credentials::{PasswordCredential, PasswordVault};
use windows::core::{HRESULT, HSTRING};
use windows_sys::Win32::Foundation::{ERROR_CANCELLED, ERROR_NOT_FOUND, HWND};
use windows_sys::Win32::Security::Credentials::{
    CREDUI_INFOW, CREDUIWIN_GENERIC, CredPackAuthenticationBufferW,
    CredUIPromptForWindowsCredentialsW, CredUnPackAuthenticationBufferW,
};
use windows_sys::Win32::System::Com::CoTaskMemFree;
use zeroize::{Zeroize, Zeroizing};

fn resource() -> HSTRING {
    HSTRING::from(SERVICE)
}

fn account(server: &str, name: &str) -> HSTRING {
    HSTRING::from(format!("{server}|{name}"))
}

fn is_not_found(error: &windows::core::Error) -> bool {
    error.code() == HRESULT::from_win32(ERROR_NOT_FOUND)
}

pub fn read(server: &str, name: &str) -> Result<Zeroizing<String>> {
    let vault = PasswordVault::new().map_err(|_| "keychainUnavailable")?;
    let credential = vault
        .Retrieve(&resource(), &account(server, name))
        .map_err(|error| {
            if is_not_found(&error) {
                "tokenRequired"
            } else {
                "keychainUnavailable"
            }
        })?;
    let _ = credential.RetrievePassword();
    let raw = credential.Password().map_err(|_| "keychainUnavailable")?;
    let token = Zeroizing::new(String::from_utf16(raw.as_wide()).map_err(|_| "invalidToken")?);
    validate(&token)?;
    Ok(token)
}

pub fn save(server: &str, name: &str, token: &str) -> Result<()> {
    validate(token)?;
    let vault = PasswordVault::new().map_err(|_| "keychainUnavailable")?;
    let secret = HSTRING::from(token);
    let credential =
        PasswordCredential::CreatePasswordCredential(&resource(), &account(server, name), &secret)
            .map_err(|_| "keychainUnavailable")?;
    vault.Add(&credential).map_err(|_| "keychainUnavailable")
}

pub fn remove(server: &str, name: &str) -> Result<()> {
    let vault = PasswordVault::new().map_err(|_| "keychainUnavailable")?;
    match vault.Retrieve(&resource(), &account(server, name)) {
        Ok(credential) => match vault.Remove(&credential) {
            Ok(()) => Ok(()),
            Err(error) if is_not_found(&error) => Ok(()),
            Err(_) => Err("keychainUnavailable"),
        },
        Err(error) if is_not_found(&error) => Ok(()),
        Err(_) => Err("keychainUnavailable"),
    }
}

pub fn prompt(
    window: Option<&tauri::WebviewWindow>,
    language: &str,
    name: &str,
) -> Result<Option<Zeroizing<String>>> {
    let (title, message) = match (language == "ru", name == "@managed-session") {
        (true, true) => (
            "Код приглашения",
            "Введите одноразовый код в поле пароля.".to_owned(),
        ),
        (false, true) => (
            "Invitation code",
            "Enter the one-time invitation in the password field.".to_owned(),
        ),
        (true, false) => (
            "Токен устройства",
            format!(
                "Введите токен для «{name}» в поле пароля. Relay сохранит его в Диспетчере учётных данных Windows."
            ),
        ),
        (false, false) => (
            "Device token",
            format!(
                "Enter the Relay device token for “{name}” in the password field. Relay stores it in Windows Credential Manager."
            ),
        ),
    };
    let parent: HWND = window
        .and_then(|win| win.hwnd().ok())
        .map_or(null_mut(), |hwnd| hwnd.0);
    let title = wide(title);
    let message = wide(&message);
    let ui = CREDUI_INFOW {
        cbSize: size_of::<CREDUI_INFOW>() as u32,
        hwndParent: parent,
        pszMessageText: message.as_ptr(),
        pszCaptionText: title.as_ptr(),
        hbmBanner: null_mut(),
    };

    let prefilled_user = wide("Relay");
    let empty_password = wide("");
    let mut in_size = 0u32;
    unsafe {
        CredPackAuthenticationBufferW(
            0,
            prefilled_user.as_ptr(),
            empty_password.as_ptr(),
            null_mut(),
            &mut in_size,
        );
    }
    let mut in_buf = vec![0u8; in_size as usize];
    let has_in = in_size > 0
        && unsafe {
            CredPackAuthenticationBufferW(
                0,
                prefilled_user.as_ptr(),
                empty_password.as_ptr(),
                in_buf.as_mut_ptr(),
                &mut in_size,
            ) != 0
        };

    let mut auth_package = 0u32;
    let mut out_buf: *mut c_void = null_mut();
    let mut out_size = 0u32;
    let mut save_flag = 0;
    let status = unsafe {
        CredUIPromptForWindowsCredentialsW(
            &ui,
            0,
            &mut auth_package,
            if has_in {
                in_buf.as_ptr().cast()
            } else {
                null()
            },
            if has_in { in_size } else { 0 },
            &mut out_buf,
            &mut out_size,
            &mut save_flag,
            CREDUIWIN_GENERIC,
        )
    };
    if status == ERROR_CANCELLED {
        if !out_buf.is_null() {
            unsafe {
                std::slice::from_raw_parts_mut(out_buf.cast::<u8>(), out_size as usize).zeroize();
                CoTaskMemFree(out_buf);
            }
        }
        return Ok(None);
    }
    if status != 0 || out_buf.is_null() {
        if !out_buf.is_null() {
            unsafe {
                std::slice::from_raw_parts_mut(out_buf.cast::<u8>(), out_size as usize).zeroize();
                CoTaskMemFree(out_buf);
            }
        }
        return Err("nativeDialog");
    }

    let mut user = Zeroizing::new([0u16; 257]);
    let mut domain = Zeroizing::new([0u16; 257]);
    let mut password = Zeroizing::new([0u16; 257]);
    let mut user_len = user.len() as u32;
    let mut domain_len = domain.len() as u32;
    let mut password_len = password.len() as u32;
    let unpacked = unsafe {
        let ok = CredUnPackAuthenticationBufferW(
            0,
            out_buf,
            out_size,
            user.as_mut_ptr(),
            &mut user_len,
            domain.as_mut_ptr(),
            &mut domain_len,
            password.as_mut_ptr(),
            &mut password_len,
        );
        std::slice::from_raw_parts_mut(out_buf.cast::<u8>(), out_size as usize).zeroize();
        CoTaskMemFree(out_buf);
        ok != 0
    };
    if !unpacked {
        return Err("nativeDialog");
    }
    let end = password
        .iter()
        .position(|&item| item == 0)
        .ok_or("invalidToken")?;
    Ok(Some(Zeroizing::new(
        String::from_utf16(&password[..end]).map_err(|_| "invalidToken")?,
    )))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    #[ignore]
    fn password_vault_round_trip() {
        let server = "https://relay-ci.invalid";
        let name = "ci-test";
        let token = "A".repeat(43);

        save(server, name, &token).expect("save token");
        let loaded = read(server, name).expect("read token");
        assert_eq!(loaded.as_str(), token);

        remove(server, name).expect("remove token");
        assert_eq!(read(server, name).unwrap_err(), "tokenRequired");
        remove(server, name).expect("remove missing token is ok");
    }
}
