import React, { useRef } from "react";
import { Loader2, MoreHorizontal } from "lucide-react";
import { useTableDensity } from "../../context/TableDensityContext";
import { useKeyboardNav } from "../../hooks/useKeyboardNav";
import { UseTableColumnsReturn } from "../../hooks/useTableColumns";
import { menuPointOf } from "./ContextMenu";
import { CopyButton } from "./CopyButton";
import { ResizableTableHead } from "./ResizableTableHead";

interface ResourceTableProps<T, TKey extends string> {
  label: string;
  table: UseTableColumnsReturn<TKey>;
  items: T[];
  getKey: (item: T) => string;
  getName: (item: T) => string;
  renderCell: (key: TKey, item: T) => React.ReactNode;
  /** Text of a cell, to fit the column to it, when it is not the field with the column's name */
  cellText?: (item: T, key: TKey) => string;
  loading: boolean;
  /** Shown in place of rows when there are none */
  empty: React.ReactNode;
  onOpen: (item: T) => void;
  onMenu: (item: T, position: { x: number; y: number }) => void;
  searchRef?: React.RefObject<HTMLInputElement | null>;
}

/**
 * A table of cluster resources. A double click or Enter opens a row; a right click or its "More actions" button opens
 * its menu. Only one row at a time is a Tab stop, and the arrow keys move between them.
 */
export function ResourceTable<T, TKey extends string>({
  label,
  table,
  items,
  getKey,
  getName,
  renderCell,
  cellText,
  loading,
  empty,
  onOpen,
  onMenu,
  searchRef,
}: ResourceTableProps<T, TKey>) {
  const { densityClasses } = useTableDensity();
  const { visibleColumns } = table;
  const containerRef = useRef<HTMLDivElement>(null);
  const { focusedIndex, setFocusedIndex } = useKeyboardNav({
    items,
    onEnter: onOpen,
    onInspect: onOpen,
    searchInputRef: searchRef,
    containerRef,
  });
  const tabStop = Math.max(0, focusedIndex);

  return (
    <div ref={containerRef} className="flex-1 overflow-auto">
      <table aria-label={label} aria-busy={loading} className="w-full text-left border-collapse table-fixed">
        <ResizableTableHead table={table} onAutoFit={(key) => table.handleAutoFitColumn(key, items, cellText)} />
        <tbody className="divide-y divide-slate-800">
          {loading || items.length === 0 ? (
            <tr>
              <td colSpan={visibleColumns.length + 1} className="py-16 text-center">
                {loading ? (
                  <TableMessage icon={<Loader2 className="w-6 h-6 text-cyan-400 animate-spin" />} title={`Loading ${label.toLowerCase()}…`} />
                ) : (
                  empty
                )}
              </td>
            </tr>
          ) : (
            items.map((item, i) => (
              <tr
                key={getKey(item)}
                data-row-index={i}
                tabIndex={i === tabStop ? 0 : -1}
                onFocus={() => setFocusedIndex(i)}
                onDoubleClick={() => onOpen(item)}
                onContextMenu={(e) => {
                  e.preventDefault();
                  onMenu(item, menuPointOf(e));
                }}
                className={`group select-none hover:bg-slate-900 focus:bg-slate-900 ${densityClasses.rowHeight}`}
              >
                {visibleColumns.map((col) => (
                  <td
                    key={col.key}
                    className={`${densityClasses.cellPadding} ${densityClasses.textSize} truncate tabular-nums text-slate-400 ${
                      col.align === "center" ? "text-center" : col.align === "right" ? "text-right" : ""
                    }`}
                  >
                    {renderCell(col.key, item)}
                  </td>
                ))}
                <RowMenuCell name={getName(item)} tabStop={i === tabStop} onOpen={(position) => onMenu(item, position)} />
              </tr>
            ))
          )}
        </tbody>
      </table>
    </div>
  );
}

/** The last cell of a row. It stays in view when the table is wider than the window. */
export function RowMenuCell({
  name,
  tabStop,
  selected = false,
  onOpen,
}: {
  name: string;
  tabStop: boolean;
  selected?: boolean;
  onOpen: (position: { x: number; y: number }) => void;
}) {
  return (
    <td
      className={`sticky right-0 p-0 text-center ${
        selected ? "bg-cyan-950" : "bg-slate-950 group-hover:bg-slate-900 group-focus:bg-slate-900"
      }`}
    >
      <button
        type="button"
        tabIndex={tabStop ? 0 : -1}
        onClick={(e) => {
          e.stopPropagation();
          onOpen(menuPointOf(e));
        }}
        onDoubleClick={(e) => e.stopPropagation()}
        aria-haspopup="menu"
        aria-label={`More actions for ${name}`}
        title="More actions"
        className="icon-btn icon-btn-sm"
      >
        <MoreHorizontal />
      </button>
    </td>
  );
}

/**
 * A resource's name, which opens it, and a copy button that appears on hover and when the row has the focus. Neither
 * is a Tab stop: Enter on the row and its menu do the same.
 */
export function NameCell({
  name,
  onOpen,
  onToast,
}: {
  name: string;
  /** Leave out where a click on the row already opens it */
  onOpen?: () => void;
  onToast?: (msg: string) => void;
}) {
  return (
    <div className="flex items-center gap-1">
      {onOpen ? (
        <button
          type="button"
          tabIndex={-1}
          onClick={onOpen}
          onDoubleClick={(e) => e.stopPropagation()}
          title={name}
          className="min-w-0 truncate font-mono text-slate-100 hover:underline underline-offset-2 cursor-pointer"
        >
          {name}
        </button>
      ) : (
        <span title={name} className="min-w-0 truncate font-mono text-slate-100">
          {name}
        </span>
      )}
      <CopyButton
        text={name}
        label="Copy name"
        iconOnly
        tabIndex={-1}
        onToast={onToast}
        className="icon-btn icon-btn-sm !h-5 !w-5 [&>svg]:!w-3.5 opacity-0 group-hover:opacity-100 group-focus:opacity-100 focus-visible:opacity-100"
      />
    </div>
  );
}

/** What a table says when it has no rows to show, with a way out */
export function TableMessage({
  icon,
  title,
  children,
}: {
  icon?: React.ReactNode;
  title: string;
  children?: React.ReactNode;
}) {
  return (
    <div className="table-message space-y-3" role="status">
      {icon}
      <p className="text-slate-200 font-medium">{title}</p>
      {children}
    </div>
  );
}

/** The `TableMessage` for the usual reasons a list is empty */
export function EmptyList({
  what,
  failed,
  search,
  onClearSearch,
  onRetry,
  namespace,
}: {
  /** The plural, for example "services" */
  what: string;
  failed: boolean;
  search: string;
  onClearSearch: () => void;
  onRetry: () => void;
  namespace?: string;
}) {
  if (failed) {
    return (
      <TableMessage title={`Could not load ${what}`}>
        <button type="button" onClick={onRetry} className="btn">
          Try again
        </button>
      </TableMessage>
    );
  }
  if (search.trim()) {
    return (
      <TableMessage title={`No ${what} match "${search.trim()}"`}>
        <button type="button" onClick={onClearSearch} className="btn">
          Clear search
        </button>
      </TableMessage>
    );
  }
  return (
    <TableMessage title={namespace && namespace !== "all" ? `No ${what} in ${namespace}` : `No ${what} in this cluster`}>
      {namespace && namespace !== "all" && (
        <p className="text-slate-400">Choose another namespace at the top to look elsewhere.</p>
      )}
    </TableMessage>
  );
}
