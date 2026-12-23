import { act, render } from "@testing-library/react";
import { useRef } from "react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { useVirtualRows } from "./useVirtualRows";

const VIEW = 400;
const ESTIMATE = 20;
// Every tenth row is an opened one
const heightOf = (index: number) => (index % 10 === 0 ? 200 : ESTIMATE);

let rows: ReturnType<typeof useVirtualRows>;

function List({ count, stick }: { count: number; stick?: boolean }) {
  const containerRef = useRef<HTMLDivElement>(null);
  // oxlint-disable-next-line react/globals -- the fake layout below reads it while React commits
  rows = useVirtualRows({
    containerRef,
    keys: Array.from({ length: count }, (_, i) => i),
    estimate: ESTIMATE,
    stickToBottom: stick,
  });
  return (
    <div ref={containerRef} data-testid="list">
      {Array.from({ length: rows.end - rows.start }, (_, i) => (
        <p key={rows.start + i} data-row-index={rows.start + i} />
      ))}
    </div>
  );
}

// jsdom has no layout: give the rows their heights, and the list what follows from them
beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockImplementation(function (this: HTMLElement) {
    return heightOf(Number(this.dataset.rowIndex));
  });
  vi.spyOn(Element.prototype, "clientHeight", "get").mockReturnValue(VIEW);
  vi.spyOn(Element.prototype, "scrollHeight", "get").mockImplementation(function (this: Element) {
    let height = rows.padTop + rows.padBottom;
    for (let i = rows.start; i < rows.end; i++) height += heightOf(i);
    return height;
  });
});
afterEach(() => vi.restoreAllMocks());

/** Where a drawn row starts, seen from the top of the visible part */
function topOf(index: number, list: HTMLElement) {
  let top = rows.padTop - list.scrollTop;
  for (let i = rows.start; i < index; i++) top += heightOf(i);
  return top;
}

it("draws a few rows of a long list with tall rows in it", () => {
  const { getByTestId } = render(<List count={10_000} />);
  expect(rows.start).toBe(0);
  expect(getByTestId("list").childElementCount).toBeLessThan(100);
});

it("puts a row that was never drawn in the middle", () => {
  const { getByTestId } = render(<List count={10_000} />);
  act(() => rows.scrollToIndex(5_005));
  expect(topOf(5_005, getByTestId("list"))).toBe((VIEW - ESTIMATE) / 2);
});

it("stays at the end while rows are added", () => {
  const { getByTestId, rerender } = render(<List count={10_000} stick />);
  rerender(<List count={10_050} stick />);
  const list = getByTestId("list");
  expect(rows.end).toBe(10_050);
  // The browser limits scrollTop to this, jsdom does not
  list.scrollTop = Math.min(list.scrollTop, list.scrollHeight - VIEW);
  expect(topOf(10_049, list) + heightOf(10_049)).toBe(VIEW);
});
