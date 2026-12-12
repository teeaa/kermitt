import { useEffect, useRef } from "react";
import { ipc } from "../../wailsjs/go/models";
import * as AppService from "../../bindings/github.com/teeaa/kermitt/app";
import { loadAlertSettings } from "./useAlertSettings";
import { playNotificationChime } from "../utils/sound";
import { EventsOn } from "../../wailsjs/runtime/runtime";

interface PodStateTracker {
  restarts: number;
  status: string;
  seenAt: number;
}

export function usePodAlertMonitor(pods: ipc.PodSummary[], activeNamespace: string) {
  const previousPodsRef = useRef<Map<string, PodStateTracker>>(new Map());
  const initialLoadRef = useRef(true);

  // Subscribe to backend-triggered audio chime event
  useEffect(() => {
    const unsub = EventsOn("app:play-notification-sound", () => {
      playNotificationChime();
    });
    return unsub;
  }, []);

  useEffect(() => {
    if (!pods || pods.length === 0) {
      return;
    }

    const settings = loadAlertSettings();
    if (!settings.enabled) {
      // Still update cache so we don't spam if enabled later
      const nextMap = new Map<string, PodStateTracker>();
      for (const p of pods) {
        nextMap.set(`${p.namespace}/${p.name}`, {
          restarts: p.restartCount || 0,
          status: String(p.status || "Unknown"),
          seenAt: Date.now(),
        });
      }
      previousPodsRef.current = nextMap;
      return;
    }

    // Skip alerts during initial cold start hydration
    if (initialLoadRef.current) {
      initialLoadRef.current = false;
      const initialMap = new Map<string, PodStateTracker>();
      for (const p of pods) {
        initialMap.set(`${p.namespace}/${p.name}`, {
          restarts: p.restartCount || 0,
          status: String(p.status || "Unknown"),
          seenAt: Date.now(),
        });
      }
      previousPodsRef.current = initialMap;
      return;
    }

    const prevMap = previousPodsRef.current;
    const nextMap = new Map<string, PodStateTracker>();

    for (const p of pods) {
      const key = `${p.namespace}/${p.name}`;
      const currentRestarts = p.restartCount || 0;
      const currentStatus = String(p.status || "Unknown");
      const prev = prevMap.get(key);

      nextMap.set(key, {
        restarts: currentRestarts,
        status: currentStatus,
        seenAt: Date.now(),
      });

      if (!prev) {
        // Pod is newly seen (recreated / added)
        if (settings.onPodRecreated) {
          triggerAlert(
            "Pod Recreated / Added",
            `Pod ${p.name} was created in namespace ${p.namespace}`,
            settings
          );
        }
      } else {
        // Pod existed before: check for restart count increment
        if (settings.onPodRestarted && currentRestarts > prev.restarts) {
          const delta = currentRestarts - prev.restarts;
          triggerAlert(
            "Pod Restarted",
            `Pod ${p.name} restarted in namespace ${p.namespace} (+${delta}, total: ${currentRestarts})`,
            settings
          );
        } else if (
          settings.onPodFailed &&
          currentStatus !== prev.status &&
          (currentStatus.includes("Failed") ||
            currentStatus.includes("CrashLoop") ||
            currentStatus.includes("Error") ||
            currentStatus.includes("OOMKilled"))
        ) {
          triggerAlert(
            "Pod Status Alert",
            `Pod ${p.name} transitioned to ${currentStatus} in namespace ${p.namespace}`,
            settings
          );
        }
      }
    }

    previousPodsRef.current = nextMap;
  }, [pods, activeNamespace]);
}

let lastAlertTime = 0;
const DEBOUNCE_MS = 1500;

async function triggerAlert(
  title: string,
  message: string,
  settings: {
    actionFocusWindow: boolean;
    actionNativeNotification: boolean;
    actionSound: boolean;
  }
) {
  const now = Date.now();
  if (now - lastAlertTime < DEBOUNCE_MS) {
    // Avoid firing multiple alert storms concurrently
    return;
  }
  lastAlertTime = now;

  console.info(`[ALERT] ${title}: ${message}`);

  // 1. Audio Chime
  if (settings.actionSound) {
    playNotificationChime();
  }

  // 2. Native OS Notification
  if (settings.actionNativeNotification) {
    try {
      await AppService.SendNotification(title, message, false);
    } catch (err) {
      console.warn("[ALERT] Native notification failed:", err);
    }
  }

  // 3. Focus Window
  if (settings.actionFocusWindow) {
    try {
      await AppService.FocusWindow("main");
    } catch (err) {
      console.warn("[ALERT] Focus window failed:", err);
    }
  }
}
