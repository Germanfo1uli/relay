const platform = typeof navigator !== "undefined" ? navigator.platform : "";
export const windowsDesktop = /^Win/.test(platform);
export const linuxDesktop = /Linux/.test(platform);
export const macDesktop = /^Mac/.test(platform);
export const shortcutModifier = macDesktop ? "⌘" : "Ctrl";
