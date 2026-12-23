import { RefObject, useCallback, useLayoutEffect, useReducer, useRef, useState } from "react";

const OVERSCAN = 20;
// Short lists are drawn whole; the saving is not worth the scroll handling
const DRAW_ALL_UP_TO = 200;

interface VirtualRowsOptions {
  containerRef: RefObject<HTMLElement | null>;
  /** A stable key for each row, in order */
  keys: (string | number)[];
  /** Usual row height in px, used until a row has been drawn and measured */
  estimate: number;
  /** Keeps the view at the end while rows are added or change height */
  stickToBottom?: boolean;
}

/**
 * Draws only the rows near the visible part of a long scrolling list. Rows may have different
 * heights. Draw rows `start` to `end` with `data-row-index` set to their index, between two
 * spacers of `padTop` and `padBottom` px.
 */
export function useVirtualRows({ containerRef, keys, estimate, stickToBottom = false }: VirtualRowsOptions) {
  const heights = useRef(new Map<string | number, number>());
  const scrollTarget = useRef<number | null>(null);
  const [, remeasure] = useReducer((n: number) => n + 1, 0);
  // The position is rounded down to `step`, so that most scroll events cause no render
  const step = estimate * 10;
  const [view, setView] = useState({ top: 0, height: 0 });

  const moveView = useCallback(
    (scrollTop: number, height: number) => {
      const top = Math.max(0, Math.floor(scrollTop / step) * step);
      setView((prev) => (prev.top === top && prev.height === height ? prev : { top, height }));
    },
    [step]
  );

  const count = keys.length;
  const offsets = [0];
  let first = 0;
  let last = count;
  for (let i = 0; i < count; i++) {
    offsets[i + 1] = offsets[i] + (heights.current.get(keys[i]) ?? estimate);
    if (offsets[i + 1] <= view.top) first = i + 1;
    if (last === count && offsets[i] > view.top + step + view.height) last = i;
  }
  const drawAll = count <= DRAW_ALL_UP_TO;
  // `first` can be past the end for a moment, when the list became shorter
  const start = drawAll ? 0 : Math.max(0, Math.min(first, count - 1) - OVERSCAN);
  const end = drawAll ? count : Math.min(count, last + OVERSCAN);

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const onScroll = () => moveView(el.scrollTop, el.clientHeight);
    onScroll();
    // The browser's own correction would add to the one below
    el.style.setProperty("overflow-anchor", "none");
    el.addEventListener("scroll", onScroll, { passive: true });
    const observer =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(() => {
            onScroll();
            remeasure();
          });
    observer?.observe(el);
    return () => {
      el.removeEventListener("scroll", onScroll);
      observer?.disconnect();
    };
  }, [containerRef, moveView]);

  // After every render: measure what was drawn, and correct the scroll position before painting
  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    let changed = false;
    let grownAbove = 0;
    el.querySelectorAll<HTMLElement>("[data-row-index]").forEach((row) => {
      const index = Number(row.dataset.rowIndex);
      const known = offsets[index + 1] - offsets[index];
      const height = row.offsetHeight;
      if (!height || height === known) return;
      heights.current.set(keys[index], height);
      changed = true;
      if (offsets[index + 1] <= el.scrollTop) grownAbove += height - known;
    });
    if (heights.current.size > count * 2 + 1000) {
      const current = new Set(keys);
      heights.current.forEach((_, key) => {
        if (!current.has(key)) heights.current.delete(key);
      });
    }

    const target = scrollTarget.current;
    if (target !== null && target < count) {
      const rowHeight = offsets[target + 1] - offsets[target];
      el.scrollTop = offsets[target] - (el.clientHeight - rowHeight) / 2;
      if (!changed) scrollTarget.current = null;
    } else if (stickToBottom) {
      el.scrollTop = el.scrollHeight;
    } else if (grownAbove && !drawAll) {
      el.scrollTop += grownAbove;
    }
    if (changed && !drawAll) remeasure();
    // Not only on the scroll event, which comes after painting
    moveView(el.scrollTop, el.clientHeight);
  });

  /** Scrolls so that a row is in the middle of the view */
  const scrollToIndex = (index: number) => {
    const el = containerRef.current;
    if (!el || index < 0 || index >= count) return;
    scrollTarget.current = index;
    moveView(offsets[index] - el.clientHeight / 2, el.clientHeight);
    remeasure();
  };

  return { start, end, padTop: offsets[start], padBottom: offsets[count] - offsets[end], scrollToIndex };
}
