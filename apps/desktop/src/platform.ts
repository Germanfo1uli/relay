export const windowsDesktop = typeof navigator !== "undefined" && /^Win/.test(navigator.platform);
export const shortcutModifier = windowsDesktop ? "Ctrl" : "⌘";
