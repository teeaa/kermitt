import React from "react";
import {
  Box,
  Boxes,
  Briefcase,
  CalendarClock,
  Database,
  FileCog,
  LucideIcon,
  Network,
  PanelLeftClose,
  Pencil,
  Plus,
  Server,
  X,
} from "lucide-react";
import appIcon from "../../assets/images/appicon.png";
import { PinnedItem, pinBackground } from "../../hooks/usePinnedItems";

export type ResourceViewKey =
  | "pods"
  | "deployments"
  | "statefulsets"
  | "jobs"
  | "cronjobs"
  | "nodes"
  | "services"
  | "configmaps";

const NAVIGATION: { title: string; items: { key: ResourceViewKey; label: string; icon: LucideIcon }[] }[] = [
  {
    title: "Workloads",
    items: [
      { key: "pods", label: "Pods", icon: Box },
      { key: "jobs", label: "Jobs", icon: Briefcase },
      { key: "cronjobs", label: "CronJobs", icon: CalendarClock },
      { key: "deployments", label: "Deployments", icon: Boxes },
      { key: "statefulsets", label: "StatefulSets", icon: Database },
    ],
  },
  {
    title: "Cluster and config",
    items: [
      { key: "nodes", label: "Nodes", icon: Server },
      { key: "services", label: "Services and ingresses", icon: Network },
      { key: "configmaps", label: "ConfigMaps and secrets", icon: FileCog },
    ],
  },
];

interface SidebarProps {
  onClose: () => void;
  activeContext: string;
  activeNamespace: string;
  pinnedItems: PinnedItem[];
  onSelectPin: (pin: PinnedItem) => void;
  onEditPin: (pin: PinnedItem) => void;
  onDeletePin: (id: string) => void;
  onCreatePin: () => void;
  activeResource: ResourceViewKey;
  onSelectResource: (resource: ResourceViewKey) => void;
  counts: Record<ResourceViewKey, number>;
}

export const Sidebar: React.FC<SidebarProps> = ({
  onClose,
  activeContext,
  activeNamespace,
  pinnedItems,
  onSelectPin,
  onEditPin,
  onDeletePin,
  onCreatePin,
  activeResource,
  onSelectResource,
  counts,
}) => (
  <aside
    aria-label="Sidebar"
    className="w-60 bg-slate-900 border-r border-slate-800 flex flex-col h-full select-none flex-shrink-0 text-xs"
  >
    <div className="h-12 pl-4 pr-2 flex items-center gap-2 flex-shrink-0">
      <img src={appIcon} alt="" className="w-6 h-6 object-contain" />
      <span className="text-sm font-semibold text-slate-100">Kermitt</span>
      <button
        type="button"
        onClick={onClose}
        aria-label="Hide sidebar"
        title="Hide sidebar (Ctrl+B)"
        className="icon-btn ml-auto"
      >
        <PanelLeftClose />
      </button>
    </div>

    <div className="flex-1 overflow-y-auto px-2 pb-4 space-y-4">
      <section aria-labelledby="pinned-title">
        <div className="pl-2 h-8 flex items-center justify-between">
          <h2 id="pinned-title" className="text-[11px] text-slate-400">
            Pinned
          </h2>
          <button type="button" onClick={onCreatePin} aria-label="New pin" title="New pin" className="icon-btn icon-btn-sm">
            <Plus />
          </button>
        </div>
        {pinnedItems.length === 0 ? (
          <p className="px-2 text-slate-400">Pin a pod from its menu to get back to it from here.</p>
        ) : (
          <ul className="space-y-1">
            {pinnedItems.map((pin) => (
              <li
                key={pin.id}
                style={{ backgroundColor: pinBackground(pin.color) }}
                className="group relative rounded-md"
              >
                <button
                  type="button"
                  onClick={() => onSelectPin(pin)}
                  aria-current={activeContext === pin.context && activeNamespace === pin.namespace ? "true" : undefined}
                  title={`${pin.podPattern || "*"} in ${pin.namespace}, ${pin.context}`}
                  className="w-full px-2 py-1.5 rounded-md text-left flex items-center gap-2.5 cursor-pointer aria-[current]:ring-1 aria-[current]:ring-slate-500 focus-visible:-outline-offset-2"
                >
                  <span aria-hidden>{pin.emoji || "📦"}</span>
                  <span className="min-w-0">
                    <span className="block truncate font-medium text-slate-100">{pin.label}</span>
                    <span className="block truncate text-[11px] text-slate-300">{pin.namespace}</span>
                  </span>
                </button>
                {/* On its own background, because it covers the end of a long name */}
                <span className="absolute right-1 top-1/2 -translate-y-1/2 flex rounded-md bg-slate-900 opacity-0 group-hover:opacity-100 group-focus-within:opacity-100">
                  <button
                    type="button"
                    onClick={() => onEditPin(pin)}
                    aria-label={`Edit pin ${pin.label}`}
                    title="Edit pin"
                    className="icon-btn icon-btn-sm"
                  >
                    <Pencil />
                  </button>
                  <button
                    type="button"
                    onClick={() => onDeletePin(pin.id)}
                    aria-label={`Delete pin ${pin.label}`}
                    title="Delete pin"
                    className="icon-btn icon-btn-sm"
                  >
                    <X />
                  </button>
                </span>
              </li>
            ))}
          </ul>
        )}
      </section>

      {NAVIGATION.map((group) => (
        <nav key={group.title} aria-label={group.title}>
          <h2 className="px-2 h-7 flex items-center text-[11px] text-slate-400">{group.title}</h2>
          {group.items.map(({ key, label, icon: Icon }) => {
            const isActive = activeResource === key;
            return (
              <button
                key={key}
                type="button"
                onClick={() => onSelectResource(key)}
                aria-current={isActive ? "page" : undefined}
                className={`w-full h-8 px-2 rounded-md flex items-center gap-2.5 cursor-pointer focus-visible:-outline-offset-2 ${
                  isActive
                    ? "bg-slate-800 text-slate-100 font-medium"
                    : "text-slate-400 hover:text-slate-100 hover:bg-slate-800"
                }`}
              >
                <Icon className={`w-4 h-4 flex-shrink-0 ${isActive ? "text-cyan-400" : ""}`} aria-hidden />
                <span className="truncate">{label}</span>{" "}
                <span className="ml-auto tabular-nums font-normal text-slate-400">{counts[key]}</span>
              </button>
            );
          })}
        </nav>
      ))}
    </div>
  </aside>
);
