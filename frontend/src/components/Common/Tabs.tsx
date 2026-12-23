import React from "react";

export interface TabOption<T extends string> {
  value: T;
  label: React.ReactNode;
}

interface TabsProps<T extends string> {
  label: string;
  tabs: TabOption<T>[];
  value: T;
  onChange: (value: T) => void;
  className?: string;
}

/** Tabs of a dialog or view. Arrow keys move between them. Put the content in a `TabPanel`. */
export function Tabs<T extends string>({ label, tabs, value, onChange, className = "" }: TabsProps<T>) {
  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
    if (!step) return;
    e.preventDefault();
    const at = tabs.findIndex((tab) => tab.value === value);
    const next = (at + step + tabs.length) % tabs.length;
    onChange(tabs[next].value);
    e.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')[next]?.focus();
  };

  return (
    <div role="tablist" aria-label={label} onKeyDown={handleKeyDown} className={`flex gap-1 overflow-x-auto flex-shrink-0 ${className}`}>
      {tabs.map((tab) => {
        const selected = tab.value === value;
        return (
          <button
            key={tab.value}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            onClick={() => onChange(tab.value)}
            className={`h-9 px-3 border-b-2 whitespace-nowrap focus-visible:-outline-offset-2 ${
              selected
                ? "border-cyan-400 text-slate-100 font-medium"
                : "border-transparent text-slate-400 hover:text-slate-100"
            }`}
          >
            {tab.label}
          </button>
        );
      })}
    </div>
  );
}

export const TabPanel: React.FC<React.HTMLAttributes<HTMLDivElement> & { label: string }> = ({ label, ...rest }) => (
  <div role="tabpanel" aria-label={label} {...rest} />
);
