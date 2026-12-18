import { kubeApi } from "../services/kubeApi";

/**
 * Mirrors localStorage writes for `kermitt*` keys into the backend Go `settings.json`
 * store so all user preferences reliably survive app restarts even if WKWebView clears
 * web storage. Also hydrates localStorage from backend on startup.
 */

export const SETTINGS_HYDRATED_EVENT = "kermitt:settings-hydrated";

const PERSISTED_KEY_PREFIXES = ["kermitt:", "kermitt_"];

function isPersistedKey(key: string): boolean {
  return PERSISTED_KEY_PREFIXES.some((prefix) => key.startsWith(prefix));
}

let pendingPatch: Record<string, string> = {};
let flushTimer: ReturnType<typeof setTimeout> | null = null;
let installed = false;
let isHydrating = false;

function scheduleFlush() {
  if (flushTimer) {
    clearTimeout(flushTimer);
  }
  flushTimer = setTimeout(() => {
    flushTimer = null;
    const toSend = pendingPatch;
    pendingPatch = {};
    if (Object.keys(toSend).length > 0) {
      kubeApi.patchAppPreferences(toSend).catch((err) => {
        console.warn("[SETTINGS] Failed flushing preferences to disk:", err);
      });
    }
  }, 150);
}

/**
 * Wraps window.localStorage setItem/removeItem once at startup so every kermitt*
 * preference is automatically persisted to backend settings.json.
 */
export function installPersistentStorageBridge(): void {
  if (installed || typeof window === "undefined" || !window.localStorage) {
    return;
  }
  installed = true;

  const storageProto = Object.getPrototypeOf(window.localStorage);
  if (!storageProto || typeof storageProto.setItem !== "function") {
    return;
  }

  const origSetItem = storageProto.setItem;
  const origRemoveItem = storageProto.removeItem;

  storageProto.setItem = function (key: string, value: string) {
    origSetItem.call(this, key, value);
    if (!isHydrating && this === window.localStorage && isPersistedKey(key)) {
      pendingPatch[key] = String(value);
      scheduleFlush();
    }
  };

  storageProto.removeItem = function (key: string) {
    origRemoveItem.call(this, key);
    if (!isHydrating && this === window.localStorage && isPersistedKey(key)) {
      delete pendingPatch[key];
      kubeApi.deleteAppPreference(key).catch(() => {});
    }
  };
}

/**
 * Hydrates localStorage from backend settings.json on app launch.
 * Returns the full AppSettingsDTO (including contextNamespaces & preferences).
 */
export async function hydrateSettingsFromBackend() {
  const settings = await kubeApi.getAppSettings();
  const prefs = settings?.preferences || {};
  const entries = Object.entries(prefs);

  if (entries.length > 0 && typeof window !== "undefined" && window.localStorage) {
    let anyChanged = false;
    isHydrating = true;
    try {
      for (const [key, val] of entries) {
        if (!isPersistedKey(key) || typeof val !== "string") continue;
        const current = window.localStorage.getItem(key);
        if (current !== val) {
          window.localStorage.setItem(key, val);
          anyChanged = true;
        }
      }
    } finally {
      isHydrating = false;
    }

    if (anyChanged) {
      window.dispatchEvent(new CustomEvent(SETTINGS_HYDRATED_EVENT, { detail: prefs }));
    }
  } else if (typeof window !== "undefined" && window.localStorage) {
    // First-time migration: push existing localStorage kermitt* settings to backend settings.json
    const seed: Record<string, string> = {};
    for (let i = 0; i < window.localStorage.length; i++) {
      const k = window.localStorage.key(i);
      if (k && isPersistedKey(k)) {
        const v = window.localStorage.getItem(k);
        if (v !== null) seed[k] = v;
      }
    }
    if (Object.keys(seed).length > 0) {
      kubeApi.patchAppPreferences(seed).catch(() => {});
    }
  }

  return settings;
}
