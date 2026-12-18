import React, { useState, useRef, useEffect, useMemo, forwardRef } from "react";
import { Clock, X } from "lucide-react";
import { useInputHistory } from "../../hooks/useInputHistory";

export interface HistoryInputProps
  extends Omit<React.InputHTMLAttributes<HTMLInputElement>, "onChange" | "value"> {
  historyKey: string;
  value: string;
  onChange: (value: string) => void;
  onCommit?: (value: string) => void;
  maxHistoryItems?: number;
  containerClassName?: string;
  dropdownAlign?: "left" | "right";
  dropdownWidthClass?: string;
}

/**
 * Text input that explicitly disables macOS autocorrect / spellcheck while offering
 * previously entered values as clean keyboard-navigable suggestions.
 */
export const HistoryInput = forwardRef<HTMLInputElement, HistoryInputProps>(
  (
    {
      historyKey,
      value,
      onChange,
      onCommit,
      maxHistoryItems = 15,
      containerClassName = "",
      dropdownAlign = "left",
      dropdownWidthClass = "min-w-[200px] w-full",
      onKeyDown,
      onFocus,
      onBlur,
      className = "",
      ...rest
    },
    forwardedRef
  ) => {
    const { entries, addEntry, removeEntry } = useInputHistory(historyKey, maxHistoryItems);
    const [open, setOpen] = useState(false);
    const [highlightedIdx, setHighlightedIdx] = useState(-1);
    const wrapperRef = useRef<HTMLDivElement>(null);

    const suggestions = useMemo(() => {
      const q = value.trim().toLowerCase();
      if (!q) return entries.slice(0, 8);
      return entries
        .filter((item) => item.toLowerCase().includes(q) && item !== value)
        .slice(0, 8);
    }, [entries, value]);

    useEffect(() => {
      const handleOutside = (e: MouseEvent) => {
        if (wrapperRef.current && !wrapperRef.current.contains(e.target as Node)) {
          setOpen(false);
          setHighlightedIdx(-1);
        }
      };
      document.addEventListener("mousedown", handleOutside);
      return () => document.removeEventListener("mousedown", handleOutside);
    }, []);

    const handleSelectSuggestion = (item: string) => {
      onChange(item);
      addEntry(item);
      onCommit?.(item);
      setOpen(false);
      setHighlightedIdx(-1);
    };

    const handleKeyDownInternal = (e: React.KeyboardEvent<HTMLInputElement>) => {
      if (e.key === "ArrowDown" && suggestions.length > 0) {
        if (!open) {
          e.preventDefault();
          setOpen(true);
          setHighlightedIdx(0);
          return;
        }
        e.preventDefault();
        setHighlightedIdx((prev) => (prev + 1) % suggestions.length);
        return;
      }
      if (e.key === "ArrowUp" && open && suggestions.length > 0) {
        e.preventDefault();
        setHighlightedIdx((prev) => (prev <= 0 ? suggestions.length - 1 : prev - 1));
        return;
      }
      if (e.key === "Enter") {
        if (open && highlightedIdx >= 0 && highlightedIdx < suggestions.length) {
          e.preventDefault();
          handleSelectSuggestion(suggestions[highlightedIdx]);
          return;
        }
        if (value.trim().length >= 2) {
          addEntry(value);
        }
        setOpen(false);
        setHighlightedIdx(-1);
      } else if (e.key === "Escape" && open) {
        e.stopPropagation();
        setOpen(false);
        setHighlightedIdx(-1);
        return;
      }

      onKeyDown?.(e);
    };

    return (
      <div ref={wrapperRef} className={`relative ${containerClassName}`}>
        <input
          ref={forwardedRef}
          type="text"
          value={value}
          onChange={(e) => {
            onChange(e.target.value);
            setHighlightedIdx(-1);
            if (!open && entries.length > 0) {
              setOpen(true);
            }
          }}
          onFocus={(e) => {
            if (entries.length > 0) {
              setOpen(true);
            }
            onFocus?.(e);
          }}
          onBlur={(e) => {
            if (value.trim().length >= 2) {
              addEntry(value);
            }
            onBlur?.(e);
          }}
          onKeyDown={handleKeyDownInternal}
          autoComplete="off"
          autoCorrect="off"
          autoCapitalize="off"
          spellCheck={false}
          className={className}
          {...rest}
        />

        {open && suggestions.length > 0 && (
          <div
            className={`absolute top-full mt-1 z-[70] ${
              dropdownAlign === "right" ? "right-0" : "left-0"
            } ${dropdownWidthClass} bg-slate-900 border border-slate-700 rounded-md shadow-2xl py-1 text-xs font-mono max-h-48 overflow-y-auto`}
          >
            <div className="px-2 py-0.5 text-[9px] uppercase tracking-wider text-slate-500 font-sans flex items-center space-x-1 border-b border-slate-800/80 mb-0.5">
              <Clock className="w-2.5 h-2.5" />
              <span>Recent values</span>
            </div>
            {suggestions.map((item, idx) => (
              <div
                key={item}
                onMouseDown={(e) => {
                  e.preventDefault();
                  handleSelectSuggestion(item);
                }}
                className={`px-2 py-1 flex items-center justify-between gap-1.5 cursor-pointer transition-colors ${
                  idx === highlightedIdx
                    ? "bg-cyan-950 text-cyan-200"
                    : "text-slate-300 hover:bg-slate-800 hover:text-slate-100"
                }`}
              >
                <span className="truncate flex-1" title={item}>
                  {item}
                </span>
                <button
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    removeEntry(item);
                  }}
                  title="Remove from history"
                  className="p-0.5 rounded text-slate-500 hover:text-rose-400 hover:bg-slate-700/60 flex-shrink-0"
                >
                  <X className="w-2.5 h-2.5" />
                </button>
              </div>
            ))}
          </div>
        )}
      </div>
    );
  }
);

HistoryInput.displayName = "HistoryInput";
