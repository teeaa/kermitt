import { useState, useEffect, useCallback } from "react";
import * as AppService from "../../bindings/github.com/teeaa/kermitt/app";
import { playNotificationChime } from "../utils/sound";

export interface AlertSettings {
  enabled: boolean;
  onPodRestarted: boolean;
  onPodRecreated: boolean;
  onPodFailed: boolean;
  actionFocusWindow: boolean;
  actionNativeNotification: boolean;
  actionSound: boolean;
}

export const DEFAULT_ALERT_SETTINGS: AlertSettings = {
  enabled: true,
  onPodRestarted: true,
  onPodRecreated: true,
  onPodFailed: true,
  actionFocusWindow: false,
  actionNativeNotification: true,
  actionSound: true,
};

const STORAGE_KEY = "kermitt:alert-settings";

export function loadAlertSettings(): AlertSettings {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw) {
      return { ...DEFAULT_ALERT_SETTINGS, ...JSON.parse(raw) };
    }
  } catch (err) {
    console.warn("[ALERT-SETTINGS] Failed to read from localStorage:", err);
  }
  return DEFAULT_ALERT_SETTINGS;
}

export function saveAlertSettings(settings: AlertSettings): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(settings));
  } catch (err) {
    console.warn("[ALERT-SETTINGS] Failed to write to localStorage:", err);
  }
}

export function useAlertSettings() {
  const [settings, setSettings] = useState<AlertSettings>(loadAlertSettings);

  const updateSettings = useCallback((updater: Partial<AlertSettings> | ((prev: AlertSettings) => AlertSettings)) => {
    setSettings((prev) => {
      const next = typeof updater === "function" ? updater(prev) : { ...prev, ...updater };
      saveAlertSettings(next);
      return next;
    });
  }, []);

  const resetSettings = useCallback(() => {
    setSettings(DEFAULT_ALERT_SETTINGS);
    saveAlertSettings(DEFAULT_ALERT_SETTINGS);
  }, []);

  const testAlert = useCallback(async () => {
    if (settings.actionSound) {
      playNotificationChime();
    }
    if (settings.actionNativeNotification) {
      try {
        await AppService.SendNotification("Kermitt Alert Test", "Test alert triggered successfully.", false);
      } catch (err) {
        console.warn("[ALERT-TEST] SendNotification failed:", err);
      }
    }
    if (settings.actionFocusWindow) {
      try {
        await AppService.FocusWindow("main");
      } catch (err) {
        console.warn("[ALERT-TEST] FocusWindow failed:", err);
      }
    }
  }, [settings]);

  return {
    settings,
    updateSettings,
    resetSettings,
    testAlert,
  };
}
