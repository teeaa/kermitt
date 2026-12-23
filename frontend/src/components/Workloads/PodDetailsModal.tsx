import React, { useCallback, useState } from "react";
import { ipc } from "../../../wailsjs/go/models";
import { kubeApi } from "../../services/kubeApi";
import {
  Facts,
  KeyValues,
  LiveContent,
  Manifest,
  ResourceEventList,
  useLiveResource,
  useResourceEvents,
  useResourceMetadata,
  useResourceYaml,
} from "../Common/ResourceInspector";
import { CopyButton } from "../Common/CopyButton";
import { Modal } from "../Common/Modal";
import { StatusBadge } from "../Common/StatusBadge";
import { TabPanel, Tabs } from "../Common/Tabs";

const TABS = [
  { value: "containers", label: "Containers" },
  { value: "resources", label: "Resources" },
  { value: "metadata", label: "Labels" },
  { value: "events", label: "Events" },
  { value: "yaml", label: "YAML" },
] as const;

type PodDetailsTab = (typeof TABS)[number]["value"];

interface PodDetailsModalProps {
  pod: ipc.PodSummary;
  onClose: () => void;
  initialTab?: PodDetailsTab;
}

export const PodDetailsModal: React.FC<PodDetailsModalProps> = ({ pod, onClose, initialTab = "containers" }) => {
  const [activeTab, setActiveTab] = useState<PodDetailsTab>(initialTab);
  const { namespace, name } = pod;
  const loadContainers = useCallback(() => kubeApi.getContainerDetails(namespace, name), [namespace, name]);
  const containers = useLiveResource<ipc.ContainerDetail[]>(true, loadContainers);
  const yaml = useResourceYaml(activeTab === "yaml", "Pod", namespace, name);
  const metadata = useResourceMetadata(activeTab === "metadata", "Pod", namespace, name);
  const events = useResourceEvents(activeTab === "events", "Pod", namespace, name);

  return (
    <Modal
      title={name}
      subtitle={`Pod in ${namespace}`}
      size="lg"
      onClose={onClose}
      className="h-[80vh]"
      actions={activeTab === "yaml" && <CopyButton text={yaml.data ?? ""} label="Copy YAML" />}
      toolbar={<Tabs label="Pod details" className="px-5" tabs={[...TABS]} value={activeTab} onChange={setActiveTab} />}
      bodyClassName="overflow-auto p-5"
    >
      <TabPanel label={TABS.find((tab) => tab.value === activeTab)!.label}>
        {activeTab === "containers" && (
          <LiveContent state={containers} label="containers">
            {(items) => (
              <ul className="divide-y divide-slate-800 -my-4">
                {items.map((c) => (
                  <li key={c.name} className="py-4 space-y-2">
                    <div className="flex items-center justify-between gap-4">
                      <h3 className="font-mono font-medium text-slate-100 break-all">{c.name}</h3>
                      <StatusBadge tone={c.ready ? "ok" : "warn"}>{c.ready ? "Ready" : "Not ready"}</StatusBadge>
                    </div>
                    <Facts
                      items={[
                        ["State", c.state?.status || "Unknown"],
                        ["Restarts", String(c.restartCount)],
                        ["Ports", c.ports?.join(", ")],
                        [
                          "Image",
                          <span key="image" className="flex items-start gap-1">
                            <span className="font-mono break-all">{c.image}</span>
                            <CopyButton text={c.image} label="Copy image" iconOnly className="icon-btn icon-btn-sm !h-5" />
                          </span>,
                        ],
                      ]}
                    />
                  </li>
                ))}
              </ul>
            )}
          </LiveContent>
        )}

        {activeTab === "resources" && (
          <Facts
            items={[
              ["Status", pod.status],
              ["Node", pod.nodeName || "Not scheduled yet"],
              ["IP", pod.ip],
              ["Age", pod.age],
              ["CPU request", pod.cpuRequest || "Not set"],
              ["CPU limit", pod.cpuLimit || "Not set"],
              ["Memory request", pod.memoryRequest || "Not set"],
              ["Memory limit", pod.memoryLimit || "Not set"],
            ]}
          />
        )}

        {activeTab === "metadata" && (
          <LiveContent state={metadata} label="labels">
            {(meta) => (
              <div className="space-y-6">
                <KeyValues title="Labels" values={meta.labels} />
                <KeyValues title="Annotations" values={meta.annotations} />
              </div>
            )}
          </LiveContent>
        )}

        {activeTab === "events" && <ResourceEventList state={events} />}

        {activeTab === "yaml" && (
          <LiveContent state={yaml} label="YAML">
            {(content) => <Manifest>{content}</Manifest>}
          </LiveContent>
        )}
      </TabPanel>
    </Modal>
  );
};
