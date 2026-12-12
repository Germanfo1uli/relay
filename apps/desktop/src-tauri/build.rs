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
    "local_origin_health",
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
    "account_register",
    "account_register_verify",
    "account_register_resend",
    "account_login",
    "account_login_verify",
    "account_password_reset_request",
    "account_password_reset_confirm",
    "account_sign_out",
    "account_tunnels",
    "account_link",
    "admin_domains",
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
    println!("cargo:rerun-if-env-changed=RELAY_CLOUD_URL");
    println!("cargo:rerun-if-env-changed=RELAY_CLOUD_CA_FILE");
    let test_cloud = std::env::var_os("CARGO_FEATURE_QA_CAPTURE").is_some()
        || std::env::var_os("CARGO_FEATURE_LOCAL_TEST_CLOUD").is_some();
    let test_url = std::env::var("RELAY_CLOUD_URL")
        .is_ok_and(|url| url.starts_with("https://accounts.relay.test:"));
    assert!(
        test_cloud || (!test_url && std::env::var_os("RELAY_CLOUD_CA_FILE").is_none()),
        "Local Relay Cloud configuration requires the local-test-cloud or qa-capture feature."
    );
    let attributes = tauri_build::Attributes::new()
        .app_manifest(tauri_build::AppManifest::new().commands(COMMANDS));
    tauri_build::try_build(attributes).expect("Relay Tauri configuration");
}
