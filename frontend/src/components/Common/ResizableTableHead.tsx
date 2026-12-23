import { ChevronDown, ChevronUp } from "lucide-react";
import { useTableDensity } from "../../context/TableDensityContext";
import { UseTableColumnsReturn } from "../../hooks/useTableColumns";

interface ResizableTableHeadProps<TKey extends string> {
  table: UseTableColumnsReturn<TKey>;
  onAutoFit: (key: TKey) => void;
}

const ALIGN = {
  left: ["text-left", "justify-start"],
  center: ["text-center", "justify-center"],
  right: ["text-right", "justify-end"],
};

/** Column widths and header row of a table: click to sort, drag or double-click a divider to resize */
export function ResizableTableHead<TKey extends string>({ table, onAutoFit }: ResizableTableHeadProps<TKey>) {
  const { densityClasses } = useTableDensity();
  const { visibleColumns, columnWidths, sortConfig, resizingColKey } = table;

  return (
    <>
      <colgroup>
        {visibleColumns.map((col) => (
          <col
            key={col.key}
            style={{
              width: `${columnWidths[col.key] || col.defaultWidth}px`,
              minWidth: `${col.minWidth}px`,
            }}
          />
        ))}
        {/* The button that opens a row's menu */}
        <col style={{ width: "44px" }} />
      </colgroup>
      <thead
        onContextMenu={table.handleHeaderContextMenu}
        className="bg-slate-900 text-[11px] text-slate-400 sticky top-0 z-10 select-none"
      >
        <tr>
          {visibleColumns.map((col) => {
            const isSorted = sortConfig?.column === col.key;
            const isBeingResized = resizingColKey === col.key;
            const [textAlign, justify] = ALIGN[col.align ?? "left"];

            return (
              <th
                key={col.key}
                scope="col"
                aria-sort={isSorted ? (sortConfig.direction === "asc" ? "ascending" : "descending") : undefined}
                className={`relative p-0 font-medium ${textAlign}`}
              >
                <button
                  type="button"
                  disabled={!col.sortable}
                  onClick={() => table.handleSortClick(col)}
                  className={`w-full flex items-center gap-1 ${densityClasses.headerPadding} ${justify} enabled:cursor-pointer enabled:hover:text-slate-100 focus-visible:-outline-offset-2 ${
                    isSorted || isBeingResized ? "text-slate-100" : ""
                  }`}
                >
                  <span className="truncate">{col.label}</span>
                  {isSorted &&
                    (sortConfig.direction === "asc" ? (
                      <ChevronUp className="w-3.5 h-3.5 flex-shrink-0 text-cyan-400" aria-hidden />
                    ) : (
                      <ChevronDown className="w-3.5 h-3.5 flex-shrink-0 text-cyan-400" aria-hidden />
                    ))}
                </button>

                {col.resizable && (
                  <div
                    onMouseDown={(e) => table.handleResizeStart(e, col)}
                    onDoubleClick={(e) => {
                      e.stopPropagation();
                      onAutoFit(col.key);
                    }}
                    onClick={(e) => e.stopPropagation()}
                    title="Drag to resize. Double-click to fit the content."
                    className="absolute right-0 top-0 bottom-0 w-3 -mr-1.5 flex items-center justify-center cursor-col-resize z-20 group/divider"
                  >
                    <div
                      className={`h-3.5 group-hover/divider:h-full group-hover/divider:bg-cyan-400 ${
                        isBeingResized ? "!h-full w-0.5 bg-cyan-400" : "w-px bg-slate-700"
                      }`}
                    />
                  </div>
                )}
              </th>
            );
          })}
          <th scope="col" className="sticky right-0 p-0 bg-slate-900">
            <span className="sr-only">Actions</span>
          </th>
        </tr>
      </thead>
    </>
  );
}
