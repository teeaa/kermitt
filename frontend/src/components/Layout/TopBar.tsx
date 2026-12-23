import React, { useEffect, useId, useRef, useState } from "react";
import { Check, ChevronDown, Loader2, PanelLeftOpen, RotateCw, Settings, TriangleAlert } from "lucide-react";
import { ipc } from "../../../wailsjs/go/models";
import { useDismissableMenu } from "../../hooks/useDismissableMenu";
import { classifyEnvironment } from "../../utils/environment";

interface PickerOption {
  value: string;
  label: string;
  detail?: string;
  badge?: React.ReactNode;
}

interface PickerProps {
  /** What is chosen, for example "namespace" */
  what: string;
  options: PickerOption[];
  value: string;
  onSelect: (value: string) => void;
  onRefresh?: () => void;
  refreshing?: boolean;
  disabled?: boolean;
  buttonClassName?: string;
  /** Shown under the list */
  footer?: React.ReactNode;
  /** Content of the button */
  children: React.ReactNode;
}

/** A button that opens a searchable list. The focus stays in the search field, and the arrow keys move in the list. */
const Picker: React.FC<PickerProps> = ({
  what,
  options,
  value,
  onSelect,
  onRefresh,
  refreshing = false,
  disabled,
  buttonClassName = "",
  footer,
  children,
}) => {
  const [isOpen, setIsOpen] = useState(false);
  const [search, setSearch] = useState("");
  const [highlighted, setHighlighted] = useState(0);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const listId = useId();
  const close = () => setIsOpen(false);
  const wrapperRef = useDismissableMenu(isOpen, close);

  const q = search.trim().toLowerCase();
  const matches = options.filter((option) => `${option.label} ${option.detail ?? ""}`.toLowerCase().includes(q));
  const at = Math.min(highlighted, matches.length - 1);

  useEffect(() => {
    if (isOpen) listRef.current?.querySelector('[data-highlighted="true"]')?.scrollIntoView({ block: "nearest" });
  }, [isOpen, at]);

  const open = () => {
    setSearch("");
    setHighlighted(Math.max(0, options.findIndex((option) => option.value === value)));
    setIsOpen(true);
    onRefresh?.();
  };

  const choose = (option: PickerOption | undefined) => {
    if (!option) return;
    buttonRef.current?.focus();
    close();
    if (option.value !== value) onSelect(option.value);
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter") {
      e.preventDefault();
      choose(matches[at]);
    }
    const step = { ArrowDown: 1, ArrowUp: -1 }[e.key];
    if (!step || matches.length === 0) return;
    e.preventDefault();
    setHighlighted((at + step + matches.length) % matches.length);
  };

  return (
    <div ref={wrapperRef} className="relative min-w-0">
      <button
        ref={buttonRef}
        type="button"
        onClick={() => (isOpen ? close() : open())}
        disabled={disabled}
        aria-haspopup="dialog"
        aria-expanded={isOpen}
        className={`btn max-w-full !font-normal ${buttonClassName}`}
      >
        <span className="sr-only">{`Choose ${what}: `}</span>
        {children}
        <ChevronDown aria-hidden />
      </button>

      {isOpen && (
        <div
          role="dialog"
          aria-label={`Choose ${what}`}
          className="absolute left-0 top-full mt-1 w-80 bg-slate-900 border border-slate-700 rounded-lg shadow-2xl z-50 text-xs text-slate-200"
        >
          <div className="p-2 flex items-center gap-1">
            <input
              type="text"
              role="combobox"
              aria-expanded="true"
              aria-controls={listId}
              aria-activedescendant={matches.length > 0 ? `${listId}-${at}` : undefined}
              aria-label={`Search ${what}s`}
              placeholder={`Search ${what}s`}
              autoFocus
              value={search}
              onChange={(e) => {
                setSearch(e.target.value);
                setHighlighted(0);
              }}
              onKeyDown={handleKeyDown}
              className="field"
            />
            {onRefresh && (
              <button
                type="button"
                onClick={onRefresh}
                disabled={refreshing}
                aria-label={`Reload ${what}s`}
                title={`Reload ${what}s`}
                className="icon-btn"
              >
                <RotateCw className={refreshing ? "animate-spin" : ""} />
              </button>
            )}
          </div>

          <div ref={listRef} id={listId} role="listbox" aria-label={`${what}s`} className="max-h-72 overflow-y-auto px-1 pb-1">
            {matches.map((option, i) => {
              const isCurrent = option.value === value;
              return (
                <div
                  key={option.value}
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={isCurrent}
                  data-highlighted={i === at}
                  onMouseMove={() => setHighlighted(i)}
                  onClick={() => choose(option)}
                  className={`px-2 py-1.5 rounded-md flex items-center gap-2 cursor-pointer ${
                    i === at ? "bg-slate-800 text-slate-100" : ""
                  }`}
                >
                  <Check className={`w-4 h-4 flex-shrink-0 text-cyan-400 ${isCurrent ? "" : "invisible"}`} aria-hidden />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate" title={option.label}>
                      {option.label}
                    </span>
                    {option.detail && option.detail !== option.label && (
                      <span className="block truncate text-[11px] text-slate-400">{option.detail}</span>
                    )}
                  </span>
                  {option.badge}
                </div>
              );
            })}
          </div>
          {matches.length === 0 && (
            <p role="status" className="px-3 pb-3 text-slate-400">
              {refreshing && options.length === 0 ? `Loading ${what}s…` : q ? `No ${what} matches "${search.trim()}"` : `No ${what}s`}
            </p>
          )}
          {footer}
        </div>
      )}
    </div>
  );
};

const EnvironmentBadge: React.FC<{ contextName: string }> = ({ contextName }) => {
  const { badgeLabel, badgeStyle } = classifyEnvironment(contextName);
  return badgeLabel ? (
    <span className={`px-1.5 rounded text-[11px] leading-4 font-semibold flex-shrink-0 ${badgeStyle}`}>{badgeLabel}</span>
  ) : null;
};

export interface TopBarProps {
  sidebarOpen: boolean;
  onOpenSidebar: () => void;
  contexts: ipc.KubeContext[];
  activeContext: string;
  onSwitchContext: (contextName: string) => Promise<unknown>;
  namespaces: ipc.Namespace[];
  activeNamespace: string;
  onSelectNamespace: (namespace: string) => void;
  onRefreshContexts?: () => void;
  onRefreshNamespaces?: () => void;
  clusterOverview: ipc.ClusterOverview | null;
  clusterHealthInfo: ipc.ClusterHealthInfo | null;
  loadingContext?: boolean;
  isContextsLoading?: boolean;
  isNamespacesLoading?: boolean;
  /** Shows the failing pods of the whole cluster */
  onShowFailingPods: () => void;
  onOpenSettings: () => void;
}

export const TopBar: React.FC<TopBarProps> = ({
  sidebarOpen,
  onOpenSidebar,
  contexts,
  activeContext,
  onSwitchContext,
  namespaces,
  activeNamespace,
  onSelectNamespace,
  onRefreshContexts,
  onRefreshNamespaces,
  clusterOverview,
  clusterHealthInfo,
  loadingContext = false,
  isContextsLoading = false,
  isNamespacesLoading = false,
  onShowFailingPods,
  onOpenSettings,
}) => {
  const isDisconnected = !loadingContext && (!activeContext || clusterHealthInfo?.status === "disconnected");
  const { isProd } = classifyEnvironment(activeContext);
  const failing = clusterOverview?.failedPods ?? 0;

  const connection: [string, string | undefined][] = [
    ["API server", clusterHealthInfo?.endpoint],
    ["Version", clusterHealthInfo?.serverVersion],
    ["Response time", clusterHealthInfo?.latencyMs ? `${clusterHealthInfo.latencyMs} ms` : undefined],
    ["Signed in as", clusterHealthInfo?.authIdentity],
  ];

  return (
    // Production tints the whole bar, so that it is seen from any view before anything is changed there
    <header
      className={`h-12 border-b border-slate-800 px-4 flex items-center gap-2 flex-shrink-0 z-30 select-none ${
        isProd ? "bg-rose-950" : "bg-slate-900"
      }`}
    >
      {!sidebarOpen && (
        <button
          type="button"
          onClick={onOpenSidebar}
          aria-label="Show sidebar"
          title="Show sidebar (Ctrl+B)"
          className="icon-btn -ml-2"
        >
          <PanelLeftOpen />
        </button>
      )}

      <Picker
        what="context"
        options={contexts.map((ctx) => ({
          value: ctx.name,
          label: ctx.name,
          detail: ctx.clusterName,
          badge: <EnvironmentBadge contextName={ctx.name} />,
        }))}
        value={activeContext}
        onSelect={onSwitchContext}
        onRefresh={onRefreshContexts}
        refreshing={isContextsLoading}
        disabled={loadingContext}
        buttonClassName={isProd ? "!border-rose-400" : ""}
        footer={
          activeContext && (
            <dl className="border-t border-slate-800 p-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
              {connection.map(([label, detail]) => (
                <React.Fragment key={label}>
                  <dt className="text-slate-400">{label}</dt>
                  <dd className="truncate select-text" title={detail}>
                    {detail || "Unknown"}
                  </dd>
                </React.Fragment>
              ))}
              {clusterHealthInfo?.error && (
                <dd className="col-span-2 text-rose-400 break-words select-text">{clusterHealthInfo.error}</dd>
              )}
            </dl>
          )
        }
      >
        <EnvironmentBadge contextName={activeContext} />
        <span className="truncate font-medium max-w-72" title={activeContext}>
          {activeContext || "Choose a context"}
        </span>
      </Picker>

      <Picker
        what="namespace"
        options={[
          { value: "all", label: "All namespaces" },
          ...namespaces.map((ns) => ({ value: ns.name, label: ns.name })),
        ]}
        value={activeNamespace || "all"}
        onSelect={onSelectNamespace}
        onRefresh={onRefreshNamespaces}
        refreshing={isNamespacesLoading}
      >
        <span className="truncate max-w-56">
          {activeNamespace === "all" || !activeNamespace ? "All namespaces" : activeNamespace}
        </span>
      </Picker>

      <span role="status" className="flex items-center gap-1.5 text-xs whitespace-nowrap">
        {loadingContext ? (
          <>
            <Loader2 className="w-4 h-4 animate-spin text-cyan-400" aria-hidden />
            Connecting…
          </>
        ) : isDisconnected && activeContext ? (
          <>
            <TriangleAlert className="w-4 h-4 text-rose-400" aria-hidden />
            Not connected
          </>
        ) : null}
      </span>

      <div className="ml-auto flex items-center gap-2">
        {failing > 0 && (
          <button type="button" onClick={onShowFailingPods} className="btn btn-quiet !text-rose-400">
            <TriangleAlert />
            {failing} failing {failing === 1 ? "pod" : "pods"}
          </button>
        )}
        <button type="button" onClick={onOpenSettings} aria-label="Settings" title="Settings (Cmd+,)" className="icon-btn -mr-2">
          <Settings />
        </button>
      </div>
    </header>
  );
};
