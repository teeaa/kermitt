import React from "react";
import { Check, CircleDashed, LucideIcon, Pause, TriangleAlert, X } from "lucide-react";

export type StatusTone = "ok" | "busy" | "warn" | "bad" | "idle";

const TONES: Record<StatusTone, [LucideIcon, string]> = {
  // What works stays quiet, so that what does not stands out
  ok: [Check, "text-slate-400 [&>svg]:text-emerald-400"],
  idle: [Pause, "text-slate-400"],
  busy: [CircleDashed, "text-sky-400"],
  warn: [TriangleAlert, "px-2 bg-amber-950 text-amber-400"],
  bad: [X, "px-2 bg-rose-950 text-rose-400 font-medium"],
};

/** A status as an icon and a word, never as a colour alone */
export const StatusBadge: React.FC<{ tone: StatusTone; title?: string; children: React.ReactNode }> = ({
  tone,
  title,
  children,
}) => {
  const [Icon, classes] = TONES[tone];
  return (
    <span title={title} className={`inline-flex items-center gap-1.5 max-w-full h-5 rounded-full ${classes}`}>
      <Icon className="w-3.5 h-3.5 flex-shrink-0" strokeWidth={2.5} aria-hidden />
      <span className="truncate">{children}</span>
    </span>
  );
};
