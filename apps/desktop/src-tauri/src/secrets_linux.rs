use super::{SERVICE, validate};
use crate::model::Result;
use gtk::prelude::*;
use zeroize::Zeroizing;

fn account(server: &str, name: &str) -> String {
    format!("{server}|{name}")
}

fn entry(server: &str, name: &str) -> Result<keyring::Entry> {
    keyring::Entry::new(SERVICE, &account(server, name)).map_err(|_| "keychainUnavailable")
}

pub fn read(server: &str, name: &str) -> Result<Zeroizing<String>> {
    let password = match entry(server, name)?.get_password() {
        Ok(value) => Zeroizing::new(value),
        Err(keyring::Error::NoEntry) => return Err("tokenRequired"),
        Err(_) => return Err("keychainUnavailable"),
    };
    validate(&password)?;
    Ok(password)
}

pub fn save(server: &str, name: &str, token: &str) -> Result<()> {
    validate(token)?;
    entry(server, name)?
        .set_password(token)
        .map_err(|_| "keychainUnavailable")
}

pub fn remove(server: &str, name: &str) -> Result<()> {
    match entry(server, name)?.delete_credential() {
        Ok(()) | Err(keyring::Error::NoEntry) => Ok(()),
        Err(_) => Err("keychainUnavailable"),
    }
}

pub fn prompt(
    window: Option<&tauri::WebviewWindow>,
    language: &str,
    name: &str,
) -> Result<Option<Zeroizing<String>>> {
    let russian = language == "ru";
    let invitation = name == "@managed-session";
    let title = match (russian, invitation) {
        (true, true) => "Код приглашения",
        (false, true) => "Invitation code",
        (true, false) => "Токен устройства",
        (false, false) => "Device token",
    };
    let description = if invitation {
        if russian {
            "Введите одноразовый код, полученный у владельца Gateway."
        } else {
            "Enter the one-time invitation from the Gateway operator."
        }
        .to_owned()
    } else if russian {
        format!(
            "Введите токен Relay для туннеля «{name}». Токен будет сохранён в системной связке ключей (Secret Service)."
        )
    } else {
        format!(
            "Enter the Relay device token for “{name}”. It will be stored in the system keyring (Secret Service)."
        )
    };
    let placeholder = if russian {
        "Токен Relay"
    } else {
        "Relay token"
    };
    let save_label = if russian {
        "Сохранить"
    } else {
        "Save"
    };
    let cancel_label = if russian { "Отмена" } else { "Cancel" };

    let parent = window.and_then(|win| win.gtk_window().ok());
    let dialog = gtk::Dialog::with_buttons(
        Some(title),
        parent.as_ref(),
        gtk::DialogFlags::MODAL,
        &[
            (cancel_label, gtk::ResponseType::Cancel),
            (save_label, gtk::ResponseType::Accept),
        ],
    );
    dialog.set_position(if parent.is_some() {
        gtk::WindowPosition::CenterOnParent
    } else {
        gtk::WindowPosition::Center
    });
    dialog.set_keep_above(true);
    dialog.set_resizable(false);
    dialog.set_default_response(gtk::ResponseType::Accept);

    let container = gtk::Box::new(gtk::Orientation::Vertical, 10);
    container.set_margin_top(14);
    container.set_margin_bottom(14);
    container.set_margin_start(16);
    container.set_margin_end(16);

    let label = gtk::Label::new(Some(&description));
    label.set_line_wrap(true);
    label.set_max_width_chars(48);
    label.set_xalign(0.0);
    container.pack_start(&label, false, false, 0);

    let field = gtk::Entry::new();
    field.set_visibility(false);
    field.set_input_purpose(gtk::InputPurpose::Password);
    field.set_activates_default(true);
    field.set_placeholder_text(Some(placeholder));
    field.set_width_chars(44);
    container.pack_start(&field, false, false, 0);

    dialog.content_area().pack_start(&container, true, true, 0);
    dialog.show_all();
    field.grab_focus();

    let accepted = dialog.run() == gtk::ResponseType::Accept;
    let token = accepted.then(|| Zeroizing::new(field.text().to_string()));
    field.set_text("");
    dialog.close();
    unsafe {
        dialog.destroy();
    }
    Ok(token)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    #[ignore]
    fn secret_service_round_trip() {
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
