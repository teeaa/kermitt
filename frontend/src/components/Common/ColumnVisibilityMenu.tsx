import { createPortal } from "react-dom";
import { UseTableColumnsReturn } from "../../hooks/useTableColumns";

/** Checkboxes for the columns of a table, opened from its toolbar or by a right click on its header */
export function ColumnVisibilityMenu<TKey extends string>({ table }: { table: UseTableColumnsReturn<TKey> }) {
  if (!table.contextMenu) return null;

  return createPortal(
    <div
      ref={table.contextMenuRef}
      role="dialog"
      aria-label="Columns"
      style={{ left: table.contextMenu.x, top: table.contextMenu.y }}
      className="fixed z-50 w-56 bg-slate-900 border border-slate-700 rounded-lg shadow-xl p-1 text-xs text-slate-200 select-none"
    >
      <div className="max-h-72 overflow-y-auto">
        {table.columns.map((col, i) => {
          const required = col.required || col.key === "name";
          return (
            <label
              key={col.key}
              title={required ? "This column is always shown" : undefined}
              className={`min-h-7 px-2 rounded-md flex items-center gap-2.5 ${
                required ? "text-slate-500" : "hover:bg-slate-800 cursor-pointer"
              }`}
            >
              <input
                type="checkbox"
                autoFocus={i === 0}
                checked={table.columnVisibility[col.key] ?? true}
                // Not `disabled`, which would skip the only item that has the focus
                aria-disabled={required}
                onChange={() => table.toggleColumnVisibility(col.key)}
              />
              <span className="truncate">{col.label}</span>
            </label>
          );
        })}
      </div>
      <button
        type="button"
        onClick={() => {
          table.resetToDefaults();
          table.closeContextMenu();
        }}
        className="w-full min-h-7 px-2 mt-1 rounded-md text-left text-slate-400 hover:bg-slate-800 hover:text-slate-100"
      >
        Reset columns
      </button>
    </div>,
    document.body
  );
}
