import { useEffect, useRef } from "react";
import { ipc } from "../../wailsjs/go/models";
import * as AppService from "../../bindings/github.com/teeaa/kermitt/app";
import { AlertSettings, loadAlertSettings } from "./useAlertSettings";

interface PodState {
  restarts: number;
  status: string;
}

interface PodAlert {
  title: string;
  message: string;
}

const FAILED_STATUS = /Failed|CrashLoop|Error|OOMKilled/;
const MAX_LISTED_ALERTS = 5;

/** Compares each pod list with the previous one and raises one alert per update. */
export function usePodAlertMonitor(
  pods: ipc.PodSummary[],
  activeContext: string,
  activeNamespace: string
) {
  const scope = `${activeContext}/${activeNamespace}`;
  const scopeRef = useRef(scope);
  // The previous pod list, or null when there is nothing comparable yet
  const previousRef = useRef<Map<string, PodState> | null>(null);

  useEffect(() => {
    // Right after a switch, `pods` still holds the old list: wait for the next one
    if (scopeRef.current !== scope) {
      scopeRef.current = scope;
      previousRef.current = null;
      return;
    }
    if (!pods || pods.length === 0) {
      previousRef.current = null;
      return;
    }

    const previous = previousRef.current;
    const current = new Map<string, PodState>();
    for (const p of pods) {
      current.set(`${p.namespace}/${p.name}`, {
        restarts: p.restartCount || 0,
        status: String(p.status || "Unknown"),
      });
    }
    previousRef.current = current;

    const settings = loadAlertSettings();
    if (!previous || !settings.enabled) return;

    const failed: PodAlert[] = [];
    const restarted: PodAlert[] = [];
    const created: PodAlert[] = [];
    for (const p of pods) {
      const key = `${p.namespace}/${p.name}`;
      const { restarts, status } = current.get(key)!;
      const prev = previous.get(key);

      if (settings.onPodRestarted && prev && restarts > prev.restarts) {
        restarted.push({
          title: "Pod Restarted",
          message: `Pod ${p.name} restarted in namespace ${p.namespace} (+${restarts - prev.restarts}, total: ${restarts})`,
        });
      } else if (settings.onPodFailed && status !== prev?.status && FAILED_STATUS.test(status)) {
        failed.push({
          title: "Pod Status Alert",
          message: `Pod ${p.name} transitioned to ${status} in namespace ${p.namespace}`,
        });
      } else if (settings.onPodRecreated && !prev) {
        created.push({
          title: "Pod Recreated / Added",
          message: `Pod ${p.name} was created in namespace ${p.namespace}`,
        });
      }
    }
    sendAlert([...failed, ...restarted, ...created], settings);
  }, [pods, scope]);
}

async function sendAlert(alerts: PodAlert[], settings: AlertSettings) {
  if (alerts.length === 0) return;

  const title = alerts.length === 1 ? alerts[0].title : `${alerts.length} Pod Alerts`;
  const listed = alerts.slice(0, MAX_LISTED_ALERTS).map((a) => a.message);
  if (alerts.length > listed.length) listed.push(`and ${alerts.length - listed.length} more`);
  const message = listed.join("\n");

  console.info(`[ALERT] ${title}: ${message}`);

  // Note: Audio beeps are intentionally NOT played from general workload alerts;
  // they only occur in active log view when one of the streamed containers goes away.

  if (settings.actionNativeNotification) {
    try {
      await AppService.SendNotification(title, message, false);
    } catch (err) {
      console.warn("[ALERT] Native notification failed:", err);
    }
  }

  if (settings.actionFocusWindow) {
    try {
      await AppService.FocusWindow("main");
    } catch (err) {
      console.warn("[ALERT] Focus window failed:", err);
    }
  }
}
