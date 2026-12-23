import { CopyToClipboard } from "../../wailsjs/go/ipc/KubeBridge";

/**
 * Copies text and reports whether it worked. The backend comes first because navigator.clipboard
 * fails in a webview without focus or permission, and the Wails runtime's own clipboard call does
 * not report failures. The other two are for running outside the app.
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    await CopyToClipboard(text);
    return true;
  } catch {
    // Fall through
  }

  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    // Fall through
  }

  try {
    const el = document.createElement("textarea");
    el.value = text;
    el.setAttribute("readonly", "");
    el.style.position = "absolute";
    el.style.left = "-9999px";
    document.body.appendChild(el);
    el.select();
    const success = document.execCommand("copy");
    document.body.removeChild(el);
    return success;
  } catch {
    return false;
  }
}
