import React, { useState } from "react";
import { Box, Check, ChevronDown, ChevronUp, Plus, Search, X } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { useDismissableMenu } from "../../hooks/useDismissableMenu";
import { HistoryInput } from "../Common/HistoryInput";
import { AddStreamPopover, AddStreamPopoverProps } from "./AddStreamPopover";
import { logToolbarButtonClass } from "./LogToolbarExtras";
import { LogView } from "./useLogView";

// Toolbar pieces shared by the log drawer and the log windows

export const LogToast: React.FC<{ message: string | null }> = ({ message }) =>
  message && (
    <div className="absolute top-12 right-6 z-50 px-3 py-1.5 rounded-md bg-slate-900/95 border border-cyan-500/50 text-cyan-300 text-xs shadow-xl flex items-center space-x-2 animate-in fade-in zoom-in-95 duration-150 pointer-events-none">
      <Check className="w-3.5 h-3.5 text-emerald-400 flex-shrink-0" />
      <span className="font-medium">{message}</span>
    </div>
  );

interface ContainerSelectProps {
  containers: ipc.ContainerDetail[];
  selected: string;
  onSelect: (containerName: string) => void;
}

export const ContainerSelect: React.FC<ContainerSelectProps> = ({ containers, selected, onSelect }) => {
  const [isOpen, setIsOpen] = useState(false);
  const menuRef = useDismissableMenu(isOpen, () => setIsOpen(false));

  return (
    <div className="relative flex-shrink-0" ref={menuRef}>
      <button
        type="button"
        onClick={() => setIsOpen((prev) => !prev)}
        className={`${logToolbarButtonClass()} font-mono`}
        title="Select container"
      >
        <Box className="w-3 h-3 text-cyan-400 flex-shrink-0" />
        <span className="font-medium text-cyan-300">{selected || "Select..."}</span>
        <ChevronDown className="w-3 h-3 text-slate-400" />
      </button>

      {isOpen && (
        <div className="absolute top-full left-0 mt-1 bg-slate-900 border border-slate-700 rounded shadow-xl z-50 py-1 min-w-[160px]">
          <div className="px-2 py-1 text-[10px] text-slate-400 uppercase font-semibold border-b border-slate-800">
            Containers ({containers.length})
          </div>
          {containers.map((c) => (
            <button
              key={c.name}
              type="button"
              onClick={() => {
                onSelect(c.name);
                setIsOpen(false);
              }}
              className={`w-full text-left px-2.5 py-1.5 text-xs flex items-center justify-between hover:bg-slate-800 font-mono cursor-pointer ${
                c.name === selected ? "bg-cyan-950 text-cyan-300 font-medium" : "text-slate-300"
              }`}
            >
              <span className="truncate">{c.name}</span>
              <span
                className={`w-1.5 h-1.5 rounded-full flex-shrink-0 ${
                  c.ready || c.state?.status === "running" ? "bg-emerald-400" : "bg-amber-400"
                }`}
              />
            </button>
          ))}
        </div>
      )}
    </div>
  );
};

export const AddStreamButton: React.FC<Omit<AddStreamPopoverProps, "isOpen" | "onClose">> = ({
  onSelectPod,
  ...popover
}) => {
  const [isOpen, setIsOpen] = useState(false);
  return (
    <div className="relative flex-shrink-0">
      <button
        type="button"
        onClick={(e) => {
          e.stopPropagation();
          setIsOpen((prev) => !prev);
        }}
        className={logToolbarButtonClass()}
        title="Add another pod stream"
      >
        <Plus className="w-3 h-3" />
        <span>Stream</span>
      </button>
      <AddStreamPopover
        {...popover}
        isOpen={isOpen}
        onClose={() => setIsOpen(false)}
        onSelectPod={(pod) => {
          setIsOpen(false);
          onSelectPod(pod);
        }}
      />
    </div>
  );
};

export const LogSearch: React.FC<{ view: LogView }> = ({ view }) => {
  if (!view.isSearchOpen) {
    return (
      <button
        type="button"
        onClick={view.openSearch}
        title="Search logs (Ctrl+F)"
        className={logToolbarButtonClass()}
      >
        <Search className="w-3.5 h-3.5" />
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
  const stepClass =
    "p-0.5 text-slate-400 hover:text-slate-100 disabled:opacity-30 rounded hover:bg-slate-800";

  return (
    <div className="flex items-center bg-slate-950 border border-cyan-500/70 rounded px-2 py-0.5 text-xs space-x-1 shadow-sm">
      <Search className="w-3 h-3 text-cyan-400 flex-shrink-0" />
      <HistoryInput
        ref={view.searchInputRef}
        historyKey="log-search"
        value={view.searchInput}
        onChange={view.changeSearch}
        onKeyDown={handleKeyDown}
        placeholder="Find in logs..."
        className="bg-transparent text-xs text-slate-100 placeholder-slate-500 focus:outline-none w-28 sm:w-40 font-mono"
      />
      <span className="text-[10px] font-mono text-slate-400 px-1 select-none flex-shrink-0">
        {view.searchInput.trim() === ""
          ? ""
          : noMatches
          ? "No matches"
          : `${view.activeMatch + 1}/${view.matchCount}`}
      </span>
      <button
        type="button"
        onClick={() => view.moveMatch(-1)}
        disabled={noMatches}
        title="Previous match (Shift + Enter)"
        className={stepClass}
      >
        <ChevronUp className="w-3 h-3" />
      </button>
      <button
        type="button"
        onClick={() => view.moveMatch(1)}
        disabled={noMatches}
        title="Next match (Enter)"
        className={stepClass}
      >
        <ChevronDown className="w-3 h-3" />
      </button>
      <button
        type="button"
        onClick={view.closeSearch}
        title="Close search (Esc)"
        className="p-0.5 text-slate-400 hover:text-rose-400 rounded hover:bg-slate-800"
      >
        <X className="w-3 h-3" />
      </button>
    </div>
  );
};

/** Line and match counts for the footer */
export const LogCounts: React.FC<{ view: LogView }> = ({ view }) => (
  <>
    <div>
      <span>Lines: </span>
      <span className="text-slate-200 font-mono">{view.visibleLines.length}</span>
      {view.lines.length !== view.visibleLines.length && (
        <span className="text-slate-500"> (filtered from {view.lines.length})</span>
      )}
    </div>
    {view.isSearchOpen && view.searchInput.trim() !== "" && (
      <div className="text-cyan-400">
        Matches: <span className="font-mono">{view.matchCount}</span>
      </div>
    )}
  </>
);
