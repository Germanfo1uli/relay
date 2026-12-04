const COMMANDS: &[&str] = &[
    "snapshot",
    "save_settings",
    "check_gateway",
    "save_tunnel",
    "prompt_token",
    "delete_tunnel",
    "start_tunnel",
    "stop_tunnel",
    "link_action",
    "local_services",
    "save_project",
    "delete_project",
    "set_membership",
    "clear_local_data",
    "register_device",
    "open_local",
    "set_layout",
];

fn main() {
    let attributes = tauri_build::Attributes::new()
        .app_manifest(tauri_build::AppManifest::new().commands(COMMANDS));
    tauri_build::try_build(attributes).expect("Relay Tauri configuration");
}
