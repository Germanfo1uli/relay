use super::{SERVICE, validate};
use crate::{control::wide, model::Result};
use std::ptr::{null, null_mut};
use windows_sys::Win32::Foundation::{ERROR_CANCELLED, ERROR_NOT_FOUND, GetLastError};
use windows_sys::Win32::Security::Credentials::*;
use zeroize::{Zeroize, Zeroizing};

fn target(server: &str, name: &str) -> Vec<u16> {
    wide(&format!("{SERVICE}|{server}|{name}"))
}

pub fn read(server: &str, name: &str) -> Result<Zeroizing<String>> {
    unsafe {
        let mut credential: *mut CREDENTIALW = null_mut();
        if CredReadW(
            target(server, name).as_ptr(),
            CRED_TYPE_GENERIC,
            0,
            &mut credential,
        ) == 0
        {
            return Err(if GetLastError() == ERROR_NOT_FOUND {
                "tokenRequired"
            } else {
                "keychainUnavailable"
            });
        }
        let blob = (*credential).CredentialBlob;
        let size = (*credential).CredentialBlobSize as usize;
        let token = if size == 43 && !blob.is_null() {
            let buffer = std::slice::from_raw_parts_mut(blob, size);
            let token = std::str::from_utf8(buffer).map(|value| Zeroizing::new(value.to_owned()));
            buffer.zeroize();
            token.map_err(|_| "invalidToken")
        } else {
            Err("invalidToken")
        };
        CredFree(credential.cast());
        let token = token?;
        validate(&token)?;
        Ok(token)
    }
}

pub fn save(server: &str, name: &str, token: &str) -> Result<()> {
    validate(token)?;
    let blob = Zeroizing::new(token.as_bytes().to_vec());
    let mut target = target(server, name);
    let mut user = wide("Relay");
    let credential = CREDENTIALW {
        Type: CRED_TYPE_GENERIC,
        TargetName: target.as_mut_ptr(),
        CredentialBlob: blob.as_ptr().cast_mut(),
        CredentialBlobSize: blob.len() as u32,
        Persist: CRED_PERSIST_LOCAL_MACHINE,
        UserName: user.as_mut_ptr(),
        ..Default::default()
    };
    if unsafe { CredWriteW(&credential, 0) } == 0 {
        return Err("keychainUnavailable");
    }
    Ok(())
}

pub fn remove(server: &str, name: &str) -> Result<()> {
    unsafe {
        if CredDeleteW(target(server, name).as_ptr(), CRED_TYPE_GENERIC, 0) != 0
            || GetLastError() == ERROR_NOT_FOUND
        {
            Ok(())
        } else {
            Err("keychainUnavailable")
        }
    }
}

pub fn prompt(language: &str, name: &str) -> Result<Option<Zeroizing<String>>> {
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
    let title = wide(title);
    let message = wide(&message);
    let ui = CREDUI_INFOW {
        cbSize: size_of::<CREDUI_INFOW>() as u32,
        pszMessageText: message.as_ptr(),
        pszCaptionText: title.as_ptr(),
        ..Default::default()
    };
    let mut user = [0; 257];
    user[..5].copy_from_slice(&wide("Relay")[..5]);
    let mut password = Zeroizing::new([0u16; 257]);
    let mut save = 0;
    let status = unsafe {
        CredUIPromptForCredentialsW(
            &ui,
            wide(SERVICE).as_ptr(),
            null(),
            0,
            user.as_mut_ptr(),
            user.len() as u32,
            password.as_mut_ptr(),
            password.len() as u32,
            &mut save,
            CREDUI_FLAGS_GENERIC_CREDENTIALS
                | CREDUI_FLAGS_ALWAYS_SHOW_UI
                | CREDUI_FLAGS_DO_NOT_PERSIST,
        )
    };
    match status {
        0 => {
            let end = password
                .iter()
                .position(|&item| item == 0)
                .ok_or("invalidToken")?;
            Ok(Some(Zeroizing::new(
                String::from_utf16(&password[..end]).map_err(|_| "invalidToken")?,
            )))
        }
        ERROR_CANCELLED => Ok(None),
        _ => Err("nativeDialog"),
    }
}
