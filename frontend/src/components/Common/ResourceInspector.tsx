import React, { useCallback, useEffect, useState } from "react";
import { AlertCircle, CheckCircle2, Clock, Loader2 } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";

export interface Loadable<T> {
  data: T | null;
  loading: boolean;
  error: string | null;
}

const EMPTY = { data: null, loading: false, error: null };

/**
 * Loads live data for an inspector tab. Results that arrive after the target changes or the
 * tab closes are ignored, so one resource's data can never appear under another's name.
 */
export function useLiveResource<T>(enabled: boolean, load: () => Promise<T>): Loadable<T> {
  const [state, setState] = useState<Loadable<T>>(EMPTY);

  useEffect(() => {
    if (!enabled) {
      setState(EMPTY);
      return;
    }
    let active = true;
    setState({ data: null, loading: true, error: null });
    load()
      .then((data) => active && setState({ data, loading: false, error: null }))
      .catch((err: any) => {
        if (!active) return;
        setState({ data: null, loading: false, error: err?.message || String(err) });
      });
    return () => {
      active = false;
    };
  }, [enabled, load]);

  return state;
}

export function useResourceYaml(enabled: boolean, kind: string, namespace: string, name: string) {
  const load = useCallback(
    () => kubeApi.getResourceYAML(kind, namespace, name),
    [kind, namespace, name]
  );
  return useLiveResource<string>(enabled, load);
}

export function useResourceEvents(enabled: boolean, kind: string, namespace: string, name: string) {
  const load = useCallback(
    () => kubeApi.getResourceEvents(kind, namespace, name),
    [kind, namespace, name]
  );
  return useLiveResource<ipc.ResourceEvent[]>(enabled, load);
}

export function useResourceMetadata(
  enabled: boolean,
  kind: string,
  namespace: string,
  name: string
) {
  const load = useCallback(
    () => kubeApi.getResourceMetadata(kind, namespace, name),
    [kind, namespace, name]
  );
  return useLiveResource<ipc.ResourceMetadata>(enabled, load);
}

/** Renders loading and error states, and its children only once live data is available. */
export function LiveContent<T>({
  state,
  label,
  children,
}: {
  state: Loadable<T>;
  label: string;
  children: (data: T) => React.ReactNode;
}) {
  if (state.error) {
    return (
      <div className="p-3 rounded-lg bg-rose-950/40 border border-rose-800/80 text-rose-300 text-xs flex items-start space-x-2.5 font-sans">
        <AlertCircle className="w-4 h-4 text-rose-400 flex-shrink-0 mt-0.5" />
        <div className="min-w-0">
          <p className="font-semibold">Could not load {label}</p>
          <p className="text-rose-400 mt-0.5 break-words">{state.error}</p>
        </div>
      </div>
    );
  }
  if (state.loading || state.data === null) {
    return (
      <div className="py-8 flex items-center justify-center space-x-2 text-slate-500 text-xs font-sans">
        <Loader2 className="w-4 h-4 animate-spin text-cyan-400" />
        <span>Loading {label} from cluster...</span>
      </div>
    );
  }
  return <>{children(state.data)}</>;
}

export const ResourceEventList: React.FC<{ state: Loadable<ipc.ResourceEvent[]> }> = ({ state }) => (
  <LiveContent state={state} label="events">
    {(events) =>
      events.length === 0 ? (
        <div className="py-8 text-center text-slate-500 text-xs font-sans">
          No recent events. Clusters usually keep events for about an hour.
        </div>
      ) : (
        <div className="space-y-2">
          {events.map((evt, idx) => {
            const isWarning = evt.type === "Warning";
            return (
              <div
                key={`${evt.lastSeen}-${evt.reason}-${idx}`}
                className={`p-3 rounded-lg border flex items-start space-x-3 ${
                  isWarning ? "bg-rose-950/20 border-rose-900/40" : "bg-slate-950/60 border-slate-800"
                }`}
              >
                {isWarning ? (
                  <AlertCircle className="w-4 h-4 text-rose-400 flex-shrink-0 mt-0.5" />
                ) : (
                  <CheckCircle2 className="w-4 h-4 text-emerald-400 flex-shrink-0 mt-0.5" />
                )}
                <div className="flex-1 min-w-0">
                  <div className="flex items-center justify-between mb-1 font-sans">
                    <span className="font-semibold text-slate-200 text-xs">{evt.reason}</span>
                    <span className="text-[10px] text-slate-500 flex items-center space-x-1 flex-shrink-0 ml-2">
                      <Clock className="w-3 h-3" />
                      <span>
                        {evt.age} ago{evt.count > 1 ? ` (x${evt.count})` : ""}
                      </span>
                    </span>
                  </div>
                  <p
                    className={`text-[11px] leading-relaxed break-words ${
                      isWarning ? "text-rose-300" : "text-slate-400"
                    }`}
                  >
                    {evt.message}
                  </p>
                  {evt.source && (
                    <p className="text-[10px] text-slate-600 mt-1 font-sans">{evt.source}</p>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )
    }
  </LiveContent>
);
