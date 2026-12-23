import React from "react";
import { Columns3, RotateCw, Search, X } from "lucide-react";
import { UseTableColumnsReturn } from "../../hooks/useTableColumns";
import { ColumnVisibilityMenu } from "./ColumnVisibilityMenu";
import { menuPointOf } from "./ContextMenu";
import { HistoryInput } from "./HistoryInput";

interface ViewToolbarProps<TKey extends string> {
  title: string;
  /** Rows on screen, and rows before filtering */
  shown: number;
  total: number;
  search: string;
  onSearch: (value: string) => void;
  searchLabel: string;
  searchRef?: React.Ref<HTMLInputElement>;
  historyKey: string;
  onRefresh?: () => void;
  refreshing?: boolean;
  table: UseTableColumnsReturn<TKey>;
  /** A switch between two lists, which then names the view instead of the title */
  tabs?: React.ReactNode;
  /** Filters of this view */
  children?: React.ReactNode;
}

/** The bar above every table: what you are looking at on the left, ways to narrow it on the right */
export function ViewToolbar<TKey extends string>({
  title,
  shown,
  total,
  search,
  onSearch,
  searchLabel,
  searchRef,
  historyKey,
  onRefresh,
  refreshing = false,
  table,
  tabs,
  children,
}: ViewToolbarProps<TKey>) {
  return (
    <div className="px-4 py-3 border-b border-slate-800 flex flex-wrap items-center gap-x-4 gap-y-2 flex-shrink-0">
      <h1 className={tabs ? "sr-only" : "text-sm font-semibold text-slate-100 whitespace-nowrap"}>
        {title}
        <span className="ml-2 text-xs font-normal text-slate-400 tabular-nums">
          {shown === total ? total : `${shown} of ${total}`}
        </span>
      </h1>
      {tabs}
      {children}
      <div className="flex items-center gap-2 ml-auto">
        <div className="relative w-60">
          <Search className="w-4 h-4 text-slate-500 absolute left-2.5 top-2 z-10 pointer-events-none" />
          <HistoryInput
            ref={searchRef}
            historyKey={historyKey}
            placeholder={searchLabel}
            aria-label={searchLabel}
            title="Press / to search"
            value={search}
            onChange={onSearch}
            className="field pl-8 pr-8"
          />
          {search && (
            <button
              type="button"
              onClick={() => onSearch("")}
              aria-label="Clear search"
              title="Clear search"
              className="icon-btn icon-btn-sm absolute right-[3px] top-[3px]"
            >
              <X />
            </button>
          )}
        </div>
        {onRefresh && (
          <button type="button" onClick={onRefresh} aria-label="Refresh" title="Refresh" className="icon-btn">
            <RotateCw className={refreshing ? "animate-spin" : ""} />
          </button>
        )}
        <button
          type="button"
          onClick={(e) => table.setContextMenu(menuPointOf(e))}
          aria-haspopup="dialog"
          aria-expanded={table.contextMenu !== null}
          aria-label="Choose columns"
          title="Choose columns"
          className="icon-btn"
        >
          <Columns3 />
        </button>
      </div>
      <ColumnVisibilityMenu table={table} />
    </div>
  );
}

interface FilterOption<T extends string> {
  value: T;
  label: string;
  count?: number;
  /** Colours the count when it is above zero */
  alert?: boolean;
}

/** A row of choices, with one of them on */
export function SegmentedFilter<T extends string>({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: FilterOption<T>[];
  value: T;
  onChange: (value: T) => void;
}) {
  return (
    <div role="group" aria-label={label} className="segmented">
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          aria-pressed={option.value === value}
          onClick={() => onChange(option.value)}
        >
          {option.label}{" "}
          {option.count !== undefined && (
            <span className={`tabular-nums ${option.alert && option.count > 0 ? "text-rose-400 font-semibold" : "text-slate-500"}`}>
              {option.count}
            </span>
          )}
        </button>
      ))}
    </div>
  );
}
