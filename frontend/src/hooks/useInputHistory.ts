import { useState, useCallback, useEffect } from "react";

const STORAGE_KEY = "kermitt:input-history";
const HISTORY_UPDATED_EVENT = "kermitt:input-history-updated";

type HistoryStoreMap = Record<string, string[]>;

function readStore(): HistoryStoreMap {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
        return parsed as HistoryStoreMap;
      }
    }
  } catch {}
  return {};
}

function writeStore(map: HistoryStoreMap): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(map));
    if (typeof window !== "undefined") {
      window.dispatchEvent(new CustomEvent(HISTORY_UPDATED_EVENT));
    }
  } catch {}
}

export function recordInputHistoryValue(
  historyKey: string,
  value: string,
  maxItems = 15
): void {
  const trimmed = value.trim();
  if (!historyKey || trimmed.length < 2) return;

  const store = readStore();
  const prev = Array.isArray(store[historyKey]) ? store[historyKey] : [];
  const next = [trimmed, ...prev.filter((item) => item !== trimmed)].slice(0, maxItems);
  store[historyKey] = next;
  writeStore(store);
}

export function useInputHistory(historyKey: string, maxItems = 15) {
  const [entries, setEntries] = useState<string[]>(() => {
    const store = readStore();
    return Array.isArray(store[historyKey]) ? store[historyKey] : [];
  });

  useEffect(() => {
    const sync = () => {
      const store = readStore();
      setEntries(Array.isArray(store[historyKey]) ? store[historyKey] : []);
    };
    sync();
    window.addEventListener(HISTORY_UPDATED_EVENT, sync);
    return () => window.removeEventListener(HISTORY_UPDATED_EVENT, sync);
  }, [historyKey]);

  const addEntry = useCallback(
    (value: string) => {
      recordInputHistoryValue(historyKey, value, maxItems);
    },
    [historyKey, maxItems]
  );

  const removeEntry = useCallback(
    (value: string) => {
      const store = readStore();
      const prev = Array.isArray(store[historyKey]) ? store[historyKey] : [];
      store[historyKey] = prev.filter((item) => item !== value);
      writeStore(store);
    },
    [historyKey]
  );

  const clearHistory = useCallback(() => {
    const store = readStore();
    delete store[historyKey];
    writeStore(store);
  }, [historyKey]);

  return {
    entries,
    addEntry,
    removeEntry,
    clearHistory,
  };
}
