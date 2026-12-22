import { act, fireEvent, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ColumnDefinition, parseAgeToSeconds, useTableColumns } from "./useTableColumns";

type Key = "name" | "age" | "node";

const columns: ColumnDefinition<Key>[] = [
  { key: "name", label: "Name", defaultWidth: 200, minWidth: 100, sortable: true },
  { key: "age", label: "Age", defaultWidth: 80, minWidth: 50, sortable: true },
  { key: "node", label: "Node", defaultWidth: 120, minWidth: 60 },
];

const renderColumns = () => renderHook(() => useTableColumns<Key>({ resourceKey: "pods", columns }));
const visibleKeys = (r: { current: { visibleColumns: ColumnDefinition<Key>[] } }) =>
  r.current.visibleColumns.map((c) => c.key);

describe("parseAgeToSeconds", () => {
  it.each([
    ["45s", 45],
    ["5m", 300],
    ["3h", 10800],
    ["2d", 172800],
    ["1h30m", 5400],
    ["Unknown", 0],
    ["", 0],
  ])("converts %j", (age, seconds) => {
    expect(parseAgeToSeconds(age)).toBe(seconds);
  });
});

describe("useTableColumns", () => {
  it("remembers hidden columns across restarts, until reset", () => {
    const first = renderColumns();
    act(() => first.result.current.toggleColumnVisibility("node"));
    first.unmount();

    const { result } = renderColumns();
    expect(visibleKeys(result)).toEqual(["name", "age"]);
    act(() => result.current.resetToDefaults());
    expect(visibleKeys(result)).toEqual(["name", "age", "node"]);
  });

  it("never hides the name column, even if saved settings say so", () => {
    localStorage.setItem("kermitt_cols_pods", JSON.stringify({ visibility: { name: false, age: false } }));
    const { result } = renderColumns();
    expect(visibleKeys(result)).toEqual(["name", "node"]);
    act(() => result.current.toggleColumnVisibility("name"));
    expect(visibleKeys(result)).toEqual(["name", "node"]);
  });

  it("uses defaults for columns added since the settings were saved", () => {
    localStorage.setItem(
      "kermitt_cols_pods",
      JSON.stringify({ widths: { name: 300 }, visibility: { name: true, age: true } })
    );
    const { result } = renderColumns();
    expect(result.current.columnWidths).toEqual({ name: 300, age: 80, node: 120 });
    expect(visibleKeys(result)).toContain("node");
  });

  it("sorts ascending first, then flips, and ignores unsortable columns", () => {
    const { result } = renderColumns();
    act(() => result.current.handleSortClick(columns[1]));
    expect(result.current.sortConfig).toEqual({ column: "age", direction: "asc" });
    act(() => result.current.handleSortClick(columns[1]));
    expect(result.current.sortConfig).toEqual({ column: "age", direction: "desc" });
    act(() => result.current.handleSortClick(columns[2]));
    expect(result.current.sortConfig).toEqual({ column: "age", direction: "desc" });
  });

  it("resizes by dragging, but not below the minimum width", () => {
    const { result } = renderColumns();
    const start = { clientX: 100, preventDefault() {}, stopPropagation() {} } as React.MouseEvent;
    act(() => result.current.handleResizeStart(start, columns[0]));
    fireEvent.mouseMove(document, { clientX: 150 });
    expect(result.current.columnWidths.name).toBe(250);
    fireEvent.mouseMove(document, { clientX: -500 });
    expect(result.current.columnWidths.name).toBe(100);

    fireEvent.mouseUp(document);
    fireEvent.mouseMove(document, { clientX: 400 });
    expect(result.current.columnWidths.name).toBe(100);
  });
});
