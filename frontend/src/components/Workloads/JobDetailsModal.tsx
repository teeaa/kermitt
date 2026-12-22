import React, { useState, useEffect } from "react";
import {
  X,
  FileCode,
  Activity,
  Copy,
  Check,
  Briefcase,
  CalendarClock,
} from "lucide-react";
import {
  LiveContent,
  ResourceEventList,
  useResourceEvents,
  useResourceYaml,
} from "../Common/ResourceInspector";
import { JobItem, CronJobItem } from "./JobsView";

export interface JobDetailsModalProps {
  item: JobItem | CronJobItem | null;
  itemType: "jobs" | "cronjobs";
  isOpen: boolean;
  initialTab?: "yaml" | "events";
  onClose: () => void;
}

export const JobDetailsModal: React.FC<JobDetailsModalProps> = ({
  item,
  itemType,
  isOpen,
  initialTab = "yaml",
  onClose,
}) => {
  const [activeTab, setActiveTab] = useState<"yaml" | "events">(initialTab);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (isOpen) {
      setActiveTab(initialTab);
    }
  }, [isOpen, initialTab]);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape" && isOpen) {
        onClose();
      }
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [isOpen, onClose]);

  const isJob = itemType === "jobs";
  const kind = isJob ? "Job" : "CronJob";
  const namespace = item?.namespace ?? "";
  const name = item?.name ?? "";
  const canLoad = isOpen && !!item;
  const yaml = useResourceYaml(canLoad, kind, namespace, name);
  const events = useResourceEvents(canLoad, kind, namespace, name);

  if (!isOpen || !item) return null;

  const copyContent =
    activeTab === "yaml" ? yaml.data : events.data && JSON.stringify(events.data, null, 2);

  const handleCopy = () => {
    if (!copyContent) return;
    navigator.clipboard.writeText(copyContent);
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/80 backdrop-blur-xs flex items-center justify-center p-4 animate-in fade-in duration-150"
      onClick={onClose}
    >
      <div
        className="bg-slate-900 border border-slate-700 rounded-xl shadow-2xl w-full max-w-3xl overflow-hidden flex flex-col max-h-[85vh] animate-in zoom-in-95 duration-150"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="px-5 py-4 border-b border-slate-800 flex items-center justify-between bg-slate-950/60">
          <div className="flex items-center space-x-3">
            <div className="w-9 h-9 rounded-lg bg-cyan-950/80 border border-cyan-800/80 flex items-center justify-center text-cyan-400">
              {isJob ? <Briefcase className="w-5 h-5" /> : <CalendarClock className="w-5 h-5" />}
            </div>
            <div>
              <div className="flex items-center space-x-2">
                <h2 className="text-sm font-semibold text-slate-100 font-mono">
                  {item.name}
                </h2>
                <span className="text-[11px] px-2 py-0.5 rounded bg-slate-800 text-slate-400 font-mono">
                  {item.namespace}
                </span>
              </div>
              <p className="text-xs text-slate-400">
                {isJob ? "Kubernetes Batch Job" : "Kubernetes CronJob"}
              </p>
            </div>
          </div>

          <div className="flex items-center space-x-2">
            <button
              type="button"
              onClick={handleCopy}
              disabled={!copyContent}
              className="disabled:opacity-40 p-1.5 rounded-md text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors border border-slate-700/60 flex items-center space-x-1 text-xs"
              title="Copy content"
            >
              {copied ? (
                <>
                  <Check className="w-3.5 h-3.5 text-emerald-400" />
                  <span className="text-emerald-400 font-medium">Copied</span>
                </>
              ) : (
                <>
                  <Copy className="w-3.5 h-3.5" />
                  <span>Copy</span>
                </>
              )}
            </button>

            <button
              type="button"
              onClick={onClose}
              className="p-1.5 rounded-md text-slate-400 hover:text-slate-200 hover:bg-slate-800 transition-colors"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Navigation Tabs */}
        <div className="flex items-center px-5 border-b border-slate-800 bg-slate-950/40 text-xs">
          <button
            type="button"
            onClick={() => setActiveTab("yaml")}
            className={`py-2.5 px-3 border-b-2 font-medium flex items-center space-x-1.5 transition-colors ${
              activeTab === "yaml"
                ? "border-cyan-400 text-cyan-300"
                : "border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <FileCode className="w-3.5 h-3.5" />
            <span>YAML Manifest</span>
          </button>

          <button
            type="button"
            onClick={() => setActiveTab("events")}
            className={`py-2.5 px-3 border-b-2 font-medium flex items-center space-x-1.5 transition-colors ${
              activeTab === "events"
                ? "border-cyan-400 text-cyan-300"
                : "border-transparent text-slate-400 hover:text-slate-200"
            }`}
          >
            <Activity className="w-3.5 h-3.5" />
            <span>Events{events.data ? ` (${events.data.length})` : ""}</span>
          </button>
        </div>

        {/* Tab Content */}
        <div className="p-4 overflow-y-auto flex-1 text-xs font-mono">
          {activeTab === "yaml" ? (
            <LiveContent state={yaml} label="manifest">
              {(content) => (
                <pre className="p-3 bg-slate-950 border border-slate-800/80 rounded-lg text-slate-300 text-[11px] leading-5 overflow-x-auto selection:bg-cyan-950 selection:text-cyan-200">
                  {content}
                </pre>
              )}
            </LiveContent>
          ) : (
            <ResourceEventList state={events} />
          )}
        </div>
      </div>
    </div>
  );
};
