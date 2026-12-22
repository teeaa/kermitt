import { useEffect, useRef } from "react";
import { kubeApi } from "../services/kubeApi";

// Slightly longer than the backend's 3s workload cache, so the read that follows a cluster
// change is guaranteed to be live.
const REFRESH_DELAY_MS = 3500;

/**
 * Re-reads a workload list after cluster activity, so scaling, rollouts, and job progress become
 * visible. Bursts of events collapse into a single refresh.
 */
export function useWorkloadRefresh(refresh: () => void): void {
  const refreshRef = useRef(refresh);
  refreshRef.current = refresh;

  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | null = null;
    const unsubscribe = kubeApi.subscribeToClusterRefresh(() => {
      if (timer) return;
      timer = setTimeout(() => {
        timer = null;
        refreshRef.current();
      }, REFRESH_DELAY_MS);
    });
    return () => {
      if (timer) clearTimeout(timer);
      unsubscribe();
    };
  }, []);
}
