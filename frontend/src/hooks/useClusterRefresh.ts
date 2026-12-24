import { useEffect } from "react";
import { kubeApi } from "../services/kubeApi";

const WATCH_REFRESH_INTERVAL_MS = 30_000;
const HIDDEN_REFRESH_INTERVAL_MS = 5_000;

/**
 * Keeps the main window up to date with the cluster. The pods follow every change, more slowly while the
 * window is hidden: nobody sees them then, but the pod alerts are raised from them.
 * Pass callbacks that only change with the context or namespace.
 */
export function useClusterRefresh(
  enabled: boolean,
  refreshPods: (fromWatch: boolean) => void,
  refreshAllButPods: () => void,
  refreshNamespaces: () => void
): void {
  useEffect(() => {
    if (!enabled) return;

    // Everything but the pods is only behind badges and pickers, and takes a dozen cluster-wide
    // lists. Pods change all the time in a busy cluster, so those changes reload it only this often.
    let lastRefresh = Date.now();
    let refreshTimer: ReturnType<typeof setTimeout> | undefined;
    let hiddenTimer: ReturnType<typeof setTimeout> | undefined;
    let missedFullRefresh = false;

    const refreshRest = () => {
      clearTimeout(refreshTimer);
      refreshTimer = undefined;
      lastRefresh = Date.now();
      refreshAllButPods();
    };

    const refresh = (fromWatch: boolean) => {
      if (document.hidden) {
        missedFullRefresh ||= !fromWatch;
        hiddenTimer ??= setTimeout(() => {
          hiddenTimer = undefined;
          refreshPods(true);
        }, HIDDEN_REFRESH_INTERVAL_MS);
        return;
      }
      refreshPods(fromWatch);
      if (!fromWatch) {
        refreshRest();
      } else {
        refreshTimer ??= setTimeout(refreshRest, Math.max(0, lastRefresh + WATCH_REFRESH_INTERVAL_MS - Date.now()));
      }
    };

    const handleVisibilityChange = () => {
      if (document.hidden) return;
      clearTimeout(hiddenTimer);
      hiddenTimer = undefined;
      const fromWatch = !missedFullRefresh;
      missedFullRefresh = false;
      refresh(fromWatch);
    };

    const unsubRefresh = kubeApi.subscribeToClusterRefresh(refresh);
    const unsubResource = kubeApi.subscribeToResourceChanges((event) => {
      if (!document.hidden && event.resourceType === "namespace") refreshNamespaces();
    });
    document.addEventListener("visibilitychange", handleVisibilityChange);

    return () => {
      clearTimeout(refreshTimer);
      clearTimeout(hiddenTimer);
      unsubRefresh();
      unsubResource();
      document.removeEventListener("visibilitychange", handleVisibilityChange);
    };
  }, [enabled, refreshPods, refreshAllButPods, refreshNamespaces]);
}
