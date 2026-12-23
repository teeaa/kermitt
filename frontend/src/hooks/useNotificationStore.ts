import { useSyncExternalStore } from "react";

export interface AppNotification {
  id: string;
  title: string;
  message: string;
  details?: string;
  timestamp: Date;
  isForbidden?: boolean;
}

let notifications: AppNotification[] = [];
const listeners = new Set<() => void>();

function notifyListeners() {
  listeners.forEach((listener) => listener());
}

export const notificationStore = {
  getNotifications(): AppNotification[] {
    return notifications;
  },

  subscribe(listener: () => void): () => void {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },

  /** Shows an error, replacing an earlier one with the same id or the same cause, so one outage is one alert */
  addError(notification: Omit<AppNotification, "timestamp">) {
    const existing = notifications.find((n) => n.id === notification.id);
    if (existing?.message === notification.message) return;

    // Permission errors differ per resource even when they read the same, so each keeps its alert
    const others = notifications.filter(
      (n) => n !== existing && (n.isForbidden || n.message !== notification.message)
    );
    notifications = [{ ...notification, timestamp: new Date() }, ...others.slice(0, 4)]; // Keep at most 5 active errors
    notifyListeners();
  },

  dismiss(id: string) {
    notifications = notifications.filter((n) => n.id !== id);
    notifyListeners();
  },

  clear() {
    notifications = [];
    notifyListeners();
  },
};

/**
 * React hook to access active error notifications.
 */
export function useNotifications() {
  return useSyncExternalStore(notificationStore.subscribe, notificationStore.getNotifications);
}

/**
 * Shows an API error under the title "Could not <action>", for example "load pods".
 * There is one alert per action: a new failure replaces it, and clearApiError removes it.
 */
export function reportApiError(err: any, action: string, namespace?: string) {
  const text: string = typeof err === "string" ? err : err?.message || String(err);
  const details: string = err?.details || text;
  const isForbidden = err?.code === "FORBIDDEN" || /forbidden|access denied/i.test(text);

  let message = text;
  if (isForbidden && namespace === "all") {
    message = "You don't have permission to do this across all namespaces. Try selecting a single namespace.";
  } else if (isForbidden) {
    message = `You don't have permission to do this${namespace ? ` in namespace "${namespace}"` : ""}.`;
  }

  notificationStore.addError({
    id: action,
    title: `Could not ${action}`,
    message,
    details: details !== message ? details : undefined,
    isForbidden,
  });
}

/** Removes the alert of an action that has since succeeded. */
export const clearApiError = (action: string) => notificationStore.dismiss(action);
