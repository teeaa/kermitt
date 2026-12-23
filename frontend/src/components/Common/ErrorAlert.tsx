import React, { useState } from "react";
import {
  AlertTriangle,
  ShieldAlert,
  X,
  Copy,
  Check,
  ChevronDown,
  ChevronUp,
  Trash2,
} from "lucide-react";
import { useNotifications, notificationStore, AppNotification } from "../../hooks/useNotificationStore";
import { useCopy } from "../../hooks/useCopy";

export const ErrorAlert: React.FC = () => {
  const notifications = useNotifications();
  const { copiedItem, copy } = useCopy();
  const [expandedDetailsId, setExpandedDetailsId] = useState<string | null>(null);

  if (notifications.length === 0) {
    return null;
  }

  const handleCopy = (item: AppNotification) => {
    const textToCopy = [
      `[${item.title}]`,
      item.message,
      item.details ? `Details: ${item.details}` : "",
      `Time: ${item.timestamp.toISOString()}`,
    ]
      .filter(Boolean)
      .join("\n");

    copy(textToCopy, "", item.id);
  };

  const toggleDetails = (id: string) => {
    setExpandedDetailsId((prev) => (prev === id ? null : id));
  };

  return (
    <aside
      aria-label="Application Notifications"
      className="fixed top-4 right-4 z-50 flex flex-col space-y-2.5 max-w-lg w-[calc(100vw-2rem)] sm:w-[460px] pointer-events-auto"
    >
      {notifications.length > 1 && (
        <div className="flex items-center justify-between px-3.5 py-1.5 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl text-[11px] text-slate-300">
          <span>{notifications.length} problems</span>
          <button
            type="button"
            onClick={() => notificationStore.clear()}
            className="flex items-center space-x-1 text-slate-400 hover:text-slate-200 transition-colors cursor-pointer"
            title="Clear all alerts"
          >
            <Trash2 className="w-3 h-3" />
            <span>Clear all</span>
          </button>
        </div>
      )}

      {notifications.map((item) => {
        const isCopied = copiedItem === item.id;
        const isExpanded = expandedDetailsId === item.id;

        return (
          <div
            key={item.id}
            role="alert"
            className="relative bg-slate-900 border border-slate-700 text-slate-100 rounded-lg p-3.5 shadow-2xl transition-all animate-in fade-in slide-in-from-top-2 duration-150"
          >
            {/* Header: Icon, Title, Actions */}
            <div className="flex items-start justify-between gap-2.5">
              <div className="flex items-start space-x-2.5 min-w-0">
                {item.isForbidden ? (
                  <ShieldAlert className="w-4 h-4 text-amber-400 flex-shrink-0 mt-0.5" />
                ) : (
                  <AlertTriangle className="w-4 h-4 text-rose-400 flex-shrink-0 mt-0.5" />
                )}
                <div className="min-w-0">
                  <h4 className="text-xs font-semibold text-slate-100 break-words select-text cursor-text font-sans">
                    {item.title}
                  </h4>
                  <p className="mt-1 text-xs text-slate-300 leading-relaxed select-text cursor-text break-words">
                    {item.message}
                  </p>
                </div>
              </div>

              {/* Action Buttons: Copy & Dismiss */}
              <div className="flex items-center space-x-1 flex-shrink-0">
                <button
                  type="button"
                  onClick={() => handleCopy(item)}
                  title="Copy full error details"
                  className="p-1 rounded text-slate-400 hover:text-slate-100 hover:bg-slate-800 transition-colors cursor-pointer flex items-center space-x-1 text-[11px]"
                >
                  {isCopied ? (
                    <>
                      <Check className="w-3.5 h-3.5 text-emerald-400" />
                      <span className="text-[10px] text-emerald-400">Copied</span>
                    </>
                  ) : (
                    <Copy className="w-3.5 h-3.5" />
                  )}
                </button>

                <button
                  type="button"
                  onClick={() => notificationStore.dismiss(item.id)}
                  title="Dismiss alert"
                  className="p-1 rounded text-slate-400 hover:text-slate-100 hover:bg-slate-800 transition-colors cursor-pointer"
                >
                  <X className="w-3.5 h-3.5" />
                </button>
              </div>
            </div>

            {/* Original error text, for troubleshooting */}
            {item.details && (
              <div className="mt-2 pl-[26px]">
                <button
                  type="button"
                  onClick={() => toggleDetails(item.id)}
                  className="flex items-center space-x-1 text-[11px] text-slate-400 hover:text-slate-200 transition-colors cursor-pointer"
                  aria-expanded={isExpanded}
                >
                  {isExpanded ? (
                    <>
                      <ChevronUp className="w-3 h-3" />
                      <span>Hide details</span>
                    </>
                  ) : (
                    <>
                      <ChevronDown className="w-3 h-3" />
                      <span>Show details</span>
                    </>
                  )}
                </button>

                {isExpanded && (
                  <pre className="mt-1.5 p-2 bg-slate-950 rounded text-[11px] font-mono text-slate-300 overflow-x-auto select-text cursor-text border border-slate-800 max-h-36 whitespace-pre-wrap break-words">
                    {item.timestamp.toLocaleTimeString()} {item.details}
                  </pre>
                )}
              </div>
            )}
          </div>
        );
      })}
    </aside>
  );
};
