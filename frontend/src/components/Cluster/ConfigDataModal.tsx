import React, { useCallback, useState } from "react";
import { Eye, EyeOff } from "lucide-react";
import { kubeApi } from "../../services/kubeApi";
import { ipc } from "../../../wailsjs/go/models";
import { CopyButton } from "../Common/CopyButton";
import { Modal } from "../Common/Modal";
import { LiveContent, Manifest, useLiveResource, useResourceYaml } from "../Common/ResourceInspector";
import { TabPanel, Tabs } from "../Common/Tabs";

interface ConfigDataModalProps {
  onClose: () => void;
  kind: "configmap" | "secret";
  namespace: string;
  name: string;
}

export const ConfigDataModal: React.FC<ConfigDataModalProps> = ({ onClose, kind, namespace, name }) => {
  const isSecret = kind === "secret";
  const [activeTab, setActiveTab] = useState<"data" | "yaml">("data");
  const [revealAll, setRevealAll] = useState(false);
  const [revealed, setRevealed] = useState<Record<string, boolean>>({});
  const [searchQuery, setSearchQuery] = useState("");

  const loadData = useCallback(
    async () => {
      const loaded = await (isSecret ? kubeApi.getSecretData(namespace, name) : kubeApi.getConfigMapData(namespace, name));
      if (!loaded) throw new Error("The cluster returned no data");
      return loaded;
    },
    [isSecret, namespace, name]
  );
  const data = useLiveResource<ipc.ConfigData>(true, loadData);
  const yaml = useResourceYaml(activeTab === "yaml", kind, namespace, name);
  const entries = Object.entries(data.data?.values ?? {}).map(([key, value]) => [key, value ?? ""] as const);

  const q = searchQuery.trim().toLowerCase();
  const shown = entries.filter(
    // A secret's values are not searched: a match would tell what is in a hidden one
    ([key, value]) => key.toLowerCase().includes(q) || (!isSecret && value.toLowerCase().includes(q))
  );

  return (
    <Modal
      title={name}
      subtitle={`${isSecret ? "Secret" : "ConfigMap"} in ${namespace}`}
      size="lg"
      onClose={onClose}
      className="h-[80vh]"
      actions={activeTab === "yaml" && <CopyButton text={yaml.data ?? ""} label="Copy YAML" />}
      toolbar={
        <Tabs
          label={isSecret ? "Secret" : "ConfigMap"}
          className="px-5"
          tabs={[
            { value: "data", label: data.data ? `Data (${entries.length})` : "Data" },
            { value: "yaml", label: "YAML" },
          ]}
          value={activeTab}
          onChange={setActiveTab}
        />
      }
      bodyClassName="overflow-auto p-5"
    >
      {activeTab === "yaml" ? (
        <TabPanel label="YAML">
          <LiveContent state={yaml} label="YAML">
            {(content) => <Manifest>{content}</Manifest>}
          </LiveContent>
        </TabPanel>
      ) : (
        <TabPanel label="Data">
          <LiveContent state={data} label={isSecret ? "secret" : "ConfigMap"}>
            {({ binaryKeys }) =>
              entries.length === 0 ? (
                <p className="py-8 text-center text-slate-400">It has no data.</p>
              ) : (
                <>
                  <div className="flex items-center gap-2 mb-4">
                    <input
                      type="search"
                      aria-label={isSecret ? "Search keys" : "Search keys and values"}
                      placeholder={isSecret ? "Search keys" : "Search keys and values"}
                      value={searchQuery}
                      onChange={(e) => setSearchQuery(e.target.value)}
                      className="field max-w-xs"
                    />
                    {isSecret && (
                      <button type="button" aria-pressed={revealAll} onClick={() => setRevealAll(!revealAll)} className="btn ml-auto">
                        {revealAll ? <EyeOff /> : <Eye />}
                        {revealAll ? "Hide all values" : "Show all values"}
                      </button>
                    )}
                  </div>
                  {shown.length === 0 && (
                    <p className="py-8 text-center text-slate-400">Nothing matches "{searchQuery.trim()}"</p>
                  )}
                  <div className="space-y-4">
                    {shown.map(([key, value]) => {
                      const visible = !isSecret || revealAll || revealed[key];
                      return (
                        <section key={key}>
                          <div className="flex items-center gap-2 mb-1">
                            <h3 className="font-mono font-medium text-slate-100 break-all">{key}</h3>
                            <span className="text-slate-400 whitespace-nowrap">
                              {binaryKeys?.includes(key)
                                ? "Binary, shown as base64"
                                : `${new TextEncoder().encode(value).length} bytes`}
                            </span>
                            <div className="flex items-center gap-1 ml-auto">
                              {isSecret && !revealAll && (
                                <button
                                  type="button"
                                  onClick={() => setRevealed((prev) => ({ ...prev, [key]: !prev[key] }))}
                                  aria-label={`${visible ? "Hide" : "Show"} ${key}`}
                                  title={visible ? "Hide value" : "Show value"}
                                  className="icon-btn icon-btn-sm"
                                >
                                  {visible ? <EyeOff /> : <Eye />}
                                </button>
                              )}
                              <CopyButton text={value} label={`Copy ${key}`} iconOnly />
                            </div>
                          </div>
                          {visible ? (
                            <pre
                              tabIndex={0}
                              className="p-3 rounded-lg bg-slate-950 font-mono text-[12px] leading-relaxed whitespace-pre-wrap break-all max-h-60 overflow-y-auto select-text"
                            >
                              {value || <span className="text-slate-400 font-sans">Empty</span>}
                            </pre>
                          ) : (
                            <p className="p-3 rounded-lg bg-slate-950 text-slate-400">Hidden</p>
                          )}
                        </section>
                      );
                    })}
                  </div>
                </>
              )
            }
          </LiveContent>
        </TabPanel>
      )}
    </Modal>
  );
};
