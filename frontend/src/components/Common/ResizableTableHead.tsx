import { ArrowUpDown, ChevronDown, ChevronUp } from "lucide-react";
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
      </colgroup>
      <thead
        onContextMenu={table.handleHeaderContextMenu}
        className="bg-slate-900/95 text-[11px] font-semibold text-slate-400 uppercase tracking-wider sticky top-0 z-10 border-b border-slate-800 shadow-xs"
      >
        <tr>
          {visibleColumns.map((col) => {
            const isSorted = sortConfig?.column === col.key;
            const isBeingResized = resizingColKey === col.key;
            const [textAlign, justify] = ALIGN[col.align ?? "left"];

            return (
              <th
                key={col.key}
                onClick={() => table.handleSortClick(col)}
                className={`${densityClasses.headerPadding} relative group/th select-none ${
                  col.sortable ? "cursor-pointer hover:text-slate-200 hover:bg-slate-800/60" : ""
                } ${textAlign} ${
                  isBeingResized ? "bg-slate-800 text-cyan-300" : ""
                } transition-colors`}
              >
                <div
                  className={`flex items-center space-x-1.5 min-w-0 ${justify}`}
                >
                  <span className="truncate">{col.label}</span>
                  {col.sortable && (
                    <span className="inline-flex items-center flex-shrink-0">
                      {!isSorted ? (
                        <ArrowUpDown className="w-3 h-3 text-slate-500 opacity-0 group-hover/th:opacity-60 transition-opacity" />
                      ) : sortConfig.direction === "asc" ? (
                        <ChevronUp className="w-3.5 h-3.5 text-cyan-400" />
                      ) : (
                        <ChevronDown className="w-3.5 h-3.5 text-cyan-400" />
                      )}
                    </span>
                  )}
                </div>

                {col.resizable && (
                  <div
                    onMouseDown={(e) => table.handleResizeStart(e, col)}
                    onDoubleClick={(e) => {
                      e.stopPropagation();
                      onAutoFit(col.key);
                    }}
                    onClick={(e) => e.stopPropagation()}
                    title="Drag to resize column (Double-click to auto-fit)"
                    className="absolute right-0 top-0 bottom-0 w-3 -mr-1.5 flex items-center justify-center cursor-col-resize z-20 group/divider"
                  >
                    <div
                      className={`h-4/5 w-[1px] transition-colors ${
                        isBeingResized
                          ? "bg-cyan-400 w-[2px]"
                          : "bg-slate-700/70 group-hover/divider:bg-sky-400 group-hover/divider:w-[2px]"
                      }`}
                    />
                  </div>
                )}
              </th>
            );
          })}
        </tr>
      </thead>
    </>
  );
}
