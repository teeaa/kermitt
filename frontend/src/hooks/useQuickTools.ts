import { useState, useEffect, useCallback } from "react";
import {
  FileText,
  Info,
  SquareTerminal,
  RotateCw,
  Trash2,
  LucideIcon,
} from "lucide-react";

export type QuickToolId = "logs" | "details" | "exec" | "restart" | "kill";

export interface QuickToolItem {
  id: QuickToolId;
  label: string;
  description: string;
  icon: LucideIcon;
  isDestructive: boolean;
}

export const ALL_QUICK_TOOLS: QuickToolItem[] = [
  {
    id: "logs",
    label: "View logs",
    description: "Follow the logs of its containers.",
    icon: FileText,
    isDestructive: false,
  },
  {
    id: "details",
    label: "View details",
    description: "Containers, limits, labels, events and YAML.",
    icon: Info,
    isDestructive: false,
  },
  {
    id: "exec",
    label: "Open shell",
    description: "A terminal inside the container.",
    icon: SquareTerminal,
    isDestructive: false,
  },
  {
    id: "restart",
    label: "Restart pod",
    description: "Stops the pod so that its controller starts a new one. Asks first.",
    icon: RotateCw,
    isDestructive: true,
  },
  {
    id: "kill",
    label: "Delete pod",
    description: "Asks first.",
    icon: Trash2,
    isDestructive: true,
  },
];

const DEFAULT_ENABLED_TOOLS: QuickToolId[] = [
  "logs",
  "details",
  "exec",
  "restart",
  "kill",
];

const STORAGE_KEY = "kermitt_quick_tools";

export function useQuickTools() {
  const [enabledToolIds, setEnabledToolIds] = useState<QuickToolId[]>(() => {
    try {
      const raw = localStorage.getItem(STORAGE_KEY);
      if (raw) {
        const parsed = JSON.parse(raw);
        if (Array.isArray(parsed) && parsed.length > 0) {
          // Filter to known valid tool IDs
          const valid = parsed.filter((id) =>
            ALL_QUICK_TOOLS.some((t) => t.id === id)
          );
          if (valid.length > 0) return valid;
        }
      }
    } catch {}
    return DEFAULT_ENABLED_TOOLS;
  });

  useEffect(() => {
    try {
      localStorage.setItem(STORAGE_KEY, JSON.stringify(enabledToolIds));
    } catch {}
  }, [enabledToolIds]);

  const toggleTool = useCallback((toolId: QuickToolId) => {
    setEnabledToolIds((prev) => {
      if (prev.includes(toolId)) {
        // Prevent disabling all tools (keep at least 1)
        if (prev.length <= 1) return prev;
        return prev.filter((id) => id !== toolId);
      } else {
        // Append
        return [...prev, toolId];
      }
    });
  }, []);

  const moveTool = useCallback((toolId: QuickToolId, direction: "up" | "down") => {
    setEnabledToolIds((prev) => {
      const idx = prev.indexOf(toolId);
      if (idx === -1) return prev;
      const targetIdx = direction === "up" ? idx - 1 : idx + 1;
      if (targetIdx < 0 || targetIdx >= prev.length) return prev;
      const copy = [...prev];
      const [item] = copy.splice(idx, 1);
      copy.splice(targetIdx, 0, item);
      return copy;
    });
  }, []);

  const resetTools = useCallback(() => {
    setEnabledToolIds(DEFAULT_ENABLED_TOOLS);
  }, []);

  const enabledTools = enabledToolIds
    .map((id) => ALL_QUICK_TOOLS.find((t) => t.id === id))
    .filter((t): t is QuickToolItem => Boolean(t));

  return {
    allTools: ALL_QUICK_TOOLS,
    enabledToolIds,
    enabledTools,
    toggleTool,
    moveTool,
    resetTools,
  };
}
