// Helpers for the real, bundled WKWebView. Native commands use a local test fixture.
globalThis.q = {
  has(text) {
    return document.body.innerText.includes(text);
  },
  click(text, root = document.querySelector("dialog[open]") || document) {
    const button = [...root.querySelectorAll("button")].find((item) =>
      !item.disabled && item.getClientRects().length && (
        item.innerText.trim() === text ||
        item.innerText.trim().startsWith(text + "\n") ||
        item.getAttribute("aria-label") === text ||
        item.getAttribute("title") === text
      ),
    );
    if (!button) throw new Error("Missing button " + text);
    button.click();
  },
  set(control, value) {
    if (!control) throw new Error("Missing form control");
    if (control instanceof HTMLSelectElement) {
      const match = [...control.options].find((item) => item.text.trim() === String(value) || item.value === String(value));
      if (!match) throw new Error("Missing select option " + value);
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(control, match.value);
      control.dispatchEvent(new Event("change", { bubbles: true }));
    } else {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(control, String(value));
      control.dispatchEvent(new Event("input", { bubbles: true }));
    }
  },
  field(label, value) {
    const scope = document.querySelector("dialog[open]") || document;
    const owner = [...scope.querySelectorAll("label")].find((item) => item.firstElementChild?.textContent.trim() === label);
    if (!owner) throw new Error("Missing label " + label);
    this.set(owner.querySelector("input,select"), value);
  },
  input(label, value) {
    const scope = document.querySelector("dialog[open]") || document;
    const control = [...scope.querySelectorAll("input")].find((item) => item.getAttribute("aria-label") === label);
    this.set(control, value);
  },
  service(port) {
    const row = [...document.querySelectorAll(".discovered-service")].find((item) => item.querySelector("code")?.textContent.endsWith(":" + port));
    if (!row) throw new Error("Missing local service " + port);
    this.click("Publish tunnel", row);
  },
  key(key) {
    document.activeElement?.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
  },
};
