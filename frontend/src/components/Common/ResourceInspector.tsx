import React, { useCallback, useEffect, useState } from "react";
import { AlertCircle, Loader2 } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import { StatusBadge } from "./StatusBadge";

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
      <div role="alert" className="p-3 rounded-lg bg-rose-950 text-rose-300 text-xs flex items-start gap-2 font-sans">
        <AlertCircle className="w-4 h-4 flex-shrink-0 mt-px" aria-hidden />
        <div className="min-w-0">
          <p className="font-medium">Could not load {label}</p>
          <p className="break-words select-text">{state.error}</p>
        </div>
      </div>
    );
  }
  if (state.loading || state.data === null) {
    return (
      <div role="status" className="py-8 flex items-center justify-center gap-2 text-slate-400 text-xs font-sans">
        <Loader2 className="w-4 h-4 animate-spin text-cyan-400" aria-hidden />
        <span>Loading {label}…</span>
      </div>
    );
  }
  return <>{children(state.data)}</>;
}

export const ResourceEventList: React.FC<{ state: Loadable<ipc.ResourceEvent[]> }> = ({ state }) => (
  <LiveContent state={state} label="events">
    {(events) =>
      events.length === 0 ? (
        <div className="py-8 text-center text-slate-400 text-xs font-sans">
          No recent events. Clusters usually keep events for about an hour.
        </div>
      ) : (
        <ul className="divide-y divide-slate-800 -my-3">
          {events.map((evt, idx) => (
            <li key={`${evt.lastSeen}-${evt.reason}-${idx}`} className="py-3 select-text">
              <div className="flex items-baseline justify-between gap-4">
                {evt.type === "Warning" ? (
                  <StatusBadge tone="bad">{evt.reason}</StatusBadge>
                ) : (
                  <span className="font-medium text-slate-200">{evt.reason}</span>
                )}
                <span className="text-slate-400 tabular-nums whitespace-nowrap">
                  {evt.age} ago{evt.count > 1 ? `, ${evt.count} times` : ""}
                </span>
              </div>
              <p className="mt-1 text-slate-300 break-words">{evt.message}</p>
              {evt.source && <p className="text-slate-500">{evt.source}</p>}
            </li>
          ))}
        </ul>
      )
    }
  </LiveContent>
);

/** Names with their values, as in a details tab. Values that are missing show a dash. */
export const Facts: React.FC<{ items: [label: string, value: React.ReactNode][] }> = ({ items }) => (
  <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1.5">
    {items.map(([label, value]) => (
      <React.Fragment key={label}>
        <dt className="text-slate-400">{label}</dt>
        <dd className="text-slate-100 break-words min-w-0 tabular-nums select-text">{value || "–"}</dd>
      </React.Fragment>
    ))}
  </dl>
);

/** Labels or annotations */
export const KeyValues: React.FC<{ title: string; values: Record<string, string | undefined> | null | undefined }> = ({ title, values }) => {
  const entries = Object.entries(values || {});
  return (
    <section className="space-y-1.5">
      <h3 className="font-medium text-slate-100">{title}</h3>
      {entries.length === 0 ? (
        <p className="text-slate-400">None</p>
      ) : (
        <dl className="font-mono text-[12px] divide-y divide-slate-800 border-y border-slate-800 select-text">
          {entries.map(([key, value]) => (
            <div key={key} className="py-1.5 grid grid-cols-2 gap-4">
              <dt className="text-slate-400 break-all">{key}</dt>
              <dd className="text-slate-100 break-all">{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </section>
  );
};

/** A manifest that can be selected, and scrolled with the keyboard */
export const Manifest: React.FC<{ children: string }> = ({ children }) => (
  <pre tabIndex={0} className="font-mono text-[12px] leading-relaxed text-slate-300 select-text w-max min-w-full">
    {children}
  </pre>
);
