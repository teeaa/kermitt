import React, { useState } from "react";
import { ChevronDown, ChevronUp, ShieldAlert, TriangleAlert, X } from "lucide-react";
import { useNotifications, notificationStore, AppNotification } from "../../hooks/useNotificationStore";
import { CopyButton } from "./CopyButton";

const textOf = (item: AppNotification) =>
  [`[${item.title}]`, item.message, item.details ? `Details: ${item.details}` : "", `Time: ${item.timestamp.toISOString()}`]
    .filter(Boolean)
    .join("\n");

export const ErrorAlert: React.FC = () => {
  const notifications = useNotifications();
  const [expandedId, setExpandedId] = useState<string | null>(null);

  if (notifications.length === 0) return null;

  return (
    // Above dialogs: an action confirmed in a dialog reports its failure here. Below the top bar, to leave it usable.
    <aside aria-label="Problems" className="fixed top-14 right-4 z-[60] flex flex-col gap-2 w-[440px] max-w-[calc(100vw-2rem)]">
      {notifications.length > 1 && (
        <button type="button" onClick={() => notificationStore.clear()} className="btn btn-sm self-end shadow-lg">
          Dismiss all {notifications.length}
        </button>
      )}

      {notifications.map((item) => {
        const isExpanded = expandedId === item.id;
        const Icon = item.isForbidden ? ShieldAlert : TriangleAlert;
        return (
          <div
            key={item.id}
            role="alert"
            className="bg-slate-900 border border-rose-400 rounded-lg p-3 shadow-2xl text-xs flex items-start gap-2.5"
          >
            <Icon className="w-4 h-4 mt-px flex-shrink-0 text-rose-400" aria-hidden />
            <div className="flex-1 min-w-0">
              <p className="font-semibold text-slate-100 break-words select-text">{item.title}</p>
              <p className="mt-0.5 text-slate-300 break-words select-text">{item.message}</p>
              {/* The original error, for troubleshooting */}
              {item.details && (
                <button
                  type="button"
                  onClick={() => setExpandedId(isExpanded ? null : item.id)}
                  aria-expanded={isExpanded}
                  className="btn btn-sm btn-quiet -ml-2 mt-1"
                >
                  {isExpanded ? <ChevronUp /> : <ChevronDown />}
                  {isExpanded ? "Hide details" : "Show details"}
                </button>
              )}
              {isExpanded && (
                <pre className="mt-1 p-2 bg-slate-950 rounded font-mono text-[11px] text-slate-300 select-text max-h-36 overflow-y-auto whitespace-pre-wrap break-words">
                  {item.timestamp.toLocaleTimeString()} {item.details}
                </pre>
              )}
            </div>
            <div className="flex -mt-1 -mr-1">
              <CopyButton text={textOf(item)} label="Copy error" iconOnly />
              <button
                type="button"
                onClick={() => notificationStore.dismiss(item.id)}
                aria-label="Dismiss"
                title="Dismiss"
                className="icon-btn icon-btn-sm"
              >
                <X />
              </button>
            </div>
          </div>
        );
      })}
    </aside>
  );
};
