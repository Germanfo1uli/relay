use gtk::prelude::*;

pub(super) fn native_confirm(
    _window: Option<&tauri::WebviewWindow>,
    port: u16,
    russian: bool,
) -> crate::model::Result<bool> {
    let (title, body, allow, cancel) = if russian {
        (
            "Опубликовать локальный сайт",
            format!(
                "Запрос из CLI или MCP предлагает опубликовать localhost:{port} через Cloudflare Quick Tunnel. Любой, у кого есть ссылка, получит доступ."
            ),
            "Опубликовать",
            "Отмена",
        )
    } else {
        (
            "Publish a local site",
            format!(
                "A CLI or MCP request wants to publish localhost:{port} using Cloudflare Quick Tunnel. Anyone with the link can open it."
            ),
            "Publish",
            "Cancel",
        )
    };

    let dialog = gtk::MessageDialog::new(
        None::<&gtk::Window>,
        gtk::DialogFlags::MODAL,
        gtk::MessageType::Warning,
        gtk::ButtonsType::None,
        title,
    );
    dialog.set_secondary_text(Some(&body));
    dialog.set_position(gtk::WindowPosition::Center);
    dialog.set_keep_above(true);
    dialog.add_button(cancel, gtk::ResponseType::Cancel);
    dialog.add_button(allow, gtk::ResponseType::Accept);
    dialog.set_default_response(gtk::ResponseType::Cancel);

    let response = dialog.run();
    dialog.close();
    unsafe {
        dialog.destroy();
    }
    Ok(response == gtk::ResponseType::Accept)
}
