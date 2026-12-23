import React, { useState, useRef, useEffect, useId, useMemo, forwardRef } from "react";
import { X } from "lucide-react";
import { useInputHistory } from "../../hooks/useInputHistory";

export interface HistoryInputProps
  extends Omit<React.InputHTMLAttributes<HTMLInputElement>, "onChange" | "value"> {
  historyKey: string;
  value: string;
  onChange: (value: string) => void;
  onCommit?: (value: string) => void;
  maxHistoryItems?: number;
  containerClassName?: string;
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
    const listId = useId();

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

    const showsList = open && suggestions.length > 0;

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
      } else if (e.key === "Escape" && showsList) {
        // Closes only the list, not the dialog around it
        e.preventDefault();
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
          role="combobox"
          aria-expanded={showsList}
          aria-controls={showsList ? listId : undefined}
          aria-activedescendant={showsList && highlightedIdx >= 0 ? `${listId}-${highlightedIdx}` : undefined}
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
            setOpen(false);
            setHighlightedIdx(-1);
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

        {showsList && (
          <div className="absolute left-0 top-full mt-1 z-[70] w-full min-w-52 bg-slate-900 border border-slate-700 rounded-lg shadow-xl p-1 text-xs">
            <div className="px-2 py-1 text-[11px] text-slate-400">Used before</div>
            <div id={listId} role="listbox" aria-label="Used before" className="max-h-48 overflow-y-auto">
              {suggestions.map((item, idx) => (
                <div
                  key={item}
                  id={`${listId}-${idx}`}
                  role="option"
                  aria-selected={idx === highlightedIdx}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    handleSelectSuggestion(item);
                  }}
                  className={`pl-2 rounded-md flex items-center justify-between gap-1.5 cursor-pointer text-slate-200 ${
                    idx === highlightedIdx ? "bg-slate-800" : "hover:bg-slate-800"
                  }`}
                >
                  <span className="truncate" title={item}>
                    {item}
                  </span>
                  <button
                    type="button"
                    tabIndex={-1}
                    onMouseDown={(e) => {
                      e.preventDefault();
                      e.stopPropagation();
                      removeEntry(item);
                    }}
                    aria-label={`Forget ${item}`}
                    title="Forget"
                    className="icon-btn icon-btn-sm"
                  >
                    <X />
                  </button>
                </div>
              ))}
            </div>
          </div>
        )}
      </div>
    );
  }
);

HistoryInput.displayName = "HistoryInput";
