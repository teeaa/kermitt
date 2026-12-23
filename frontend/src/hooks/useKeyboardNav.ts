import { useState, useEffect, useCallback, RefObject } from "react";

export interface UseKeyboardNavOptions<T> {
  items: T[];
  onFocusChange?: (item: T, index: number) => void;
  onEnter?: (item: T, index: number) => void;
  onOpenLogs?: (item: T, index: number) => void;
  onInspect?: (item: T, index: number) => void;
  onEscape?: () => void;
  searchInputRef?: RefObject<HTMLInputElement | null>;
  containerRef?: RefObject<HTMLElement | null>;
  /** Scrolls to a row that is not in the document because the list draws only the visible ones */
  scrollToIndex?: (index: number) => void;
  disabled?: boolean;
}

export interface UseKeyboardNavReturn {
  focusedIndex: number;
  setFocusedIndex: (index: number | ((prev: number) => number)) => void;
  clearFocus: () => void;
}

export function useKeyboardNav<T>({
  items,
  onFocusChange,
  onEnter,
  onOpenLogs,
  onInspect,
  onEscape,
  searchInputRef,
  containerRef,
  scrollToIndex,
  disabled = false,
}: UseKeyboardNavOptions<T>): UseKeyboardNavReturn {
  const [focusedIndex, setFocusedIndex] = useState<number>(-1);

  // Keep focusedIndex bounded when items change
  useEffect(() => {
    if (items.length === 0) {
      setFocusedIndex(-1);
    } else if (focusedIndex >= items.length) {
      setFocusedIndex(items.length - 1);
    }
  }, [items.length, focusedIndex]);

  const scrollToRow = useCallback(
    (index: number) => {
      if (!containerRef?.current || index < 0) return;
      const row = containerRef.current.querySelector<HTMLElement>(`[data-row-index="${index}"]`);
      if (row) {
        // Real focus, so that a screen reader follows and Tab continues from the row
        row.focus({ preventScroll: true });
        row.scrollIntoView({ block: "nearest" });
      } else {
        scrollToIndex?.(index);
      }
    },
    [containerRef, scrollToIndex]
  );

  const clearFocus = useCallback(() => {
    setFocusedIndex(-1);
  }, []);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (disabled) return;

      // First, so that a dialog or menu gets its own Escape and arrow keys
      if (document.querySelector('[role="dialog"], [role="menu"]') !== null) return;

      const target = e.target as HTMLElement | null;
      const tagName = (target?.tagName || "").toLowerCase();
      const isInputActive =
        tagName === "input" ||
        tagName === "textarea" ||
        tagName === "select" ||
        target?.isContentEditable;

      // When search input or another input is focused, Escape blurs it
      if (isInputActive) {
        if (e.key === "Escape") {
          e.preventDefault();
          target?.blur();
          onEscape?.();
        }
        return;
      }

      const hasModifiers = e.metaKey || e.ctrlKey || e.altKey;

      // 1. "/" focuses the search bar
      if (e.key === "/" && !hasModifiers) {
        e.preventDefault();
        if (searchInputRef?.current) {
          searchInputRef.current.focus();
          searchInputRef.current.select();
        }
        return;
      }

      // 2. "Escape" clears focus and selection
      if (e.key === "Escape" && !hasModifiers) {
        e.preventDefault();
        setFocusedIndex(-1);
        onEscape?.();
        return;
      }

      if (items.length === 0) return;

      // Not inside a state updater: focusing the row sets the index too, and would move it twice
      const moveTo = (index: number) => {
        setFocusedIndex(index);
        scrollToRow(index);
        onFocusChange?.(items[index], index);
      };

      // 3. "j" or "ArrowDown": Move visual row focus down ONLY (no log streaming side effect)
      if ((e.key === "j" || e.key === "ArrowDown") && !hasModifiers) {
        e.preventDefault();
        moveTo(Math.min(focusedIndex + 1, items.length - 1));
        return;
      }

      // 4. "k" or "ArrowUp": Move visual row focus up ONLY (no log streaming side effect)
      if ((e.key === "k" || e.key === "ArrowUp") && !hasModifiers) {
        e.preventDefault();
        moveTo(Math.max(focusedIndex - 1, 0));
        return;
      }

      // 5. "Enter": Open log drawer and connect stream for focused item. On a button, Enter presses that button.
      if (e.key === "Enter" && !hasModifiers) {
        if (target?.closest?.("button, a, [role='button']")) return;
        if (focusedIndex >= 0 && focusedIndex < items.length) {
          e.preventDefault();
          if (onEnter) {
            onEnter(items[focusedIndex], focusedIndex);
          } else if (onOpenLogs) {
            onOpenLogs(items[focusedIndex], focusedIndex);
          }
        }
        return;
      }

      // 6. "l" or "L": Secondary shortcut to open log drawer
      if ((e.key === "l" || e.key === "L") && !hasModifiers) {
        if (focusedIndex >= 0 && focusedIndex < items.length) {
          e.preventDefault();
          if (onOpenLogs) {
            onOpenLogs(items[focusedIndex], focusedIndex);
          } else if (onEnter) {
            onEnter(items[focusedIndex], focusedIndex);
          }
        }
        return;
      }

      // 7. "i" or "I": Inspect details for focused item
      if ((e.key === "i" || e.key === "I") && !hasModifiers) {
        if (focusedIndex >= 0 && focusedIndex < items.length) {
          e.preventDefault();
          onInspect?.(items[focusedIndex], focusedIndex);
        }
        return;
      }
    };

    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [
    disabled,
    items,
    focusedIndex,
    onFocusChange,
    onEnter,
    onOpenLogs,
    onInspect,
    onEscape,
    searchInputRef,
    containerRef,
    scrollToRow,
  ]);

  return {
    focusedIndex,
    setFocusedIndex,
    clearFocus,
  };
}
