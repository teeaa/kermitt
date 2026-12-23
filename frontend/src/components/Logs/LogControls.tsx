import React, { useState } from "react";
import { ChevronDown, ChevronUp, Plus, Search, X } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { useDismissableMenu } from "../../hooks/useDismissableMenu";
import { HistoryInput } from "../Common/HistoryInput";
import { StatusBadge, StatusTone } from "../Common/StatusBadge";
import { AddStreamPopover, AddStreamPopoverProps } from "./AddStreamPopover";
import { logToolbarButtonClass } from "./LogToolbarExtras";
import { LogView } from "./useLogView";

// Toolbar pieces shared by the log drawer and the log windows

const STATES = {
  error: ["bad", "Failed"],
  terminated: ["idle", "Terminated"],
  previous: ["warn", "Previous logs"],
  live: ["ok", "Live"],
  connecting: ["busy", "Connecting…"],
  ended: ["idle", "Ended"],
} satisfies Record<string, [StatusTone, string]>;

export const LogStatus: React.FC<{ state: keyof typeof STATES }> = ({ state }) => {
  const [tone, label] = STATES[state];
  return (
    <span role="status" className="flex-shrink-0 flex text-xs">
      <StatusBadge tone={tone}>{label}</StatusBadge>
    </span>
  );
};

interface ContainerSelectProps {
  containers: ipc.ContainerDetail[];
  selected: string;
  onSelect: (containerName: string) => void;
}

export const ContainerSelect: React.FC<ContainerSelectProps> = ({ containers, selected, onSelect }) => (
  <select
    aria-label="Container"
    title="Container"
    value={selected}
    onChange={(e) => onSelect(e.target.value)}
    className="field !h-[26px] !w-auto max-w-56 flex-shrink-0"
  >
    {containers.map((c) => (
      <option key={c.name} value={c.name}>
        {c.ready || c.state?.status === "running" ? c.name : `${c.name} (not ready)`}
      </option>
    ))}
  </select>
);

export const AddStreamButton: React.FC<AddStreamPopoverProps> = ({ onSelectPod, ...popover }) => {
  const [isOpen, setIsOpen] = useState(false);
  const wrapperRef = useDismissableMenu(isOpen, () => setIsOpen(false));
  return (
    <div ref={wrapperRef} className="relative flex-shrink-0">
      <button
        type="button"
        onClick={() => setIsOpen((prev) => !prev)}
        aria-haspopup="dialog"
        aria-expanded={isOpen}
        title="Show the logs of another pod here too"
        className={logToolbarButtonClass()}
      >
        <Plus />
        Add pod
      </button>
      {isOpen && (
        <AddStreamPopover
          {...popover}
          onSelectPod={(pod) => {
            setIsOpen(false);
            onSelectPod(pod);
          }}
        />
      )}
    </div>
  );
};

export const LogSearch: React.FC<{ view: LogView }> = ({ view }) => {
  if (!view.isSearchOpen) {
    return (
      <button
        type="button"
        onClick={view.openSearch}
        aria-label="Search logs"
        title="Search logs (Ctrl+F)"
        className="icon-btn icon-btn-sm"
      >
        <Search />
      </button>
    );
  }

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === "Enter") {
      e.preventDefault();
      view.moveMatch(e.shiftKey ? -1 : 1);
    } else if (e.key === "Escape") {
      view.closeSearch();
    }
  };
  const noMatches = view.matchCount === 0;

  return (
    <div role="search" className="flex items-center gap-0.5 text-xs">
      <HistoryInput
        ref={view.searchInputRef}
        historyKey="log-search"
        value={view.searchInput}
        onChange={view.changeSearch}
        onKeyDown={handleKeyDown}
        aria-label="Search logs"
        placeholder="Search logs"
        className="field !h-[26px] !w-48"
      />
      <span role="status" className="min-w-16 px-1.5 text-slate-400 tabular-nums whitespace-nowrap">
        {view.searchInput.trim() === ""
          ? ""
          : noMatches
          ? "No matches"
          : `${view.activeMatch + 1} of ${view.matchCount}`}
      </span>
      <button
        type="button"
        onClick={() => view.moveMatch(-1)}
        disabled={noMatches}
        aria-label="Previous match"
        title="Previous match (Shift+Enter)"
        className="icon-btn icon-btn-sm"
      >
        <ChevronUp />
      </button>
      <button
        type="button"
        onClick={() => view.moveMatch(1)}
        disabled={noMatches}
        aria-label="Next match"
        title="Next match (Enter)"
        className="icon-btn icon-btn-sm"
      >
        <ChevronDown />
      </button>
      <button
        type="button"
        onClick={view.closeSearch}
        aria-label="Close search"
        title="Close search (Esc)"
        className="icon-btn icon-btn-sm"
      >
        <X />
      </button>
    </div>
  );
};

/** Line count for the footer */
export const LogCounts: React.FC<{ view: LogView }> = ({ view }) => (
  <span className="tabular-nums">
    {view.lines.length !== view.visibleLines.length && `${view.visibleLines.length.toLocaleString()} of `}
    {view.lines.length.toLocaleString()} {view.lines.length === 1 ? "line" : "lines"}
  </span>
);
