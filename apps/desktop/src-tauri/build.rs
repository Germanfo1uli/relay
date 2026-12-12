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
    "quick_start",
    "quick_preflight",
    "quick_stop",
    "quick_check",
    "quick_link",
    "quick_recording",
    "managed_sign_in",
    "managed_publish",
    "hosting_action",
    "hosting_folder",
    "hosting_prepare",
    "hosting_link",
    "preview_plan",
    "preview_run",
    "preview_stop",
    "preview_status",
];

fn main() {
    let attributes = tauri_build::Attributes::new()
        .app_manifest(tauri_build::AppManifest::new().commands(COMMANDS));
    tauri_build::try_build(attributes).expect("Relay Tauri configuration");
}
