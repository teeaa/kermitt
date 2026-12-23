import React, { useState } from "react";
import {
  Facts,
  KeyValues,
  LiveContent,
  Manifest,
  ResourceEventList,
  useResourceEvents,
  useResourceMetadata,
  useResourceYaml,
} from "../Common/ResourceInspector";
import { CopyButton } from "../Common/CopyButton";
import { Modal } from "../Common/Modal";
import { TabPanel, Tabs } from "../Common/Tabs";
import { DeploymentItem } from "./DeploymentsView";
import { StatefulSetItem } from "./StatefulSetsView";
import { WorkloadItem } from "./WorkloadContextMenu";

const TABS = [
  { value: "details", label: "Details" },
  { value: "events", label: "Events" },
  { value: "yaml", label: "YAML" },
] as const;

export type WorkloadDetailsTab = (typeof TABS)[number]["value"];

export interface WorkloadDetailsModalProps {
  item: WorkloadItem;
  kind: "Deployment" | "StatefulSet";
  initialTab?: WorkloadDetailsTab;
  onClose: () => void;
}

export const WorkloadDetailsModal: React.FC<WorkloadDetailsModalProps> = ({
  item,
  kind,
  initialTab = "details",
  onClose,
}) => {
  const [activeTab, setActiveTab] = useState<WorkloadDetailsTab>(initialTab);
  const { namespace, name } = item;
  const yaml = useResourceYaml(activeTab === "yaml", kind, namespace, name);
  const metadata = useResourceMetadata(activeTab === "details", kind, namespace, name);
  const events = useResourceEvents(activeTab === "events", kind, namespace, name);

  const facts: [string, React.ReactNode][] =
    kind === "Deployment"
      ? [
          ["Up to date", (item as DeploymentItem).upToDate],
          ["Conditions", (item as DeploymentItem).conditions],
        ]
      : [["Service", (item as StatefulSetItem).serviceName]];

  return (
    <Modal
      title={name}
      subtitle={`${kind} in ${namespace}`}
      size="lg"
      onClose={onClose}
      className="h-[80vh]"
      actions={activeTab === "yaml" && <CopyButton text={yaml.data ?? ""} label="Copy YAML" />}
      toolbar={
        <Tabs label={`${kind} details`} className="px-5" tabs={[...TABS]} value={activeTab} onChange={setActiveTab} />
      }
      bodyClassName="overflow-auto p-5"
    >
      <TabPanel label={TABS.find((tab) => tab.value === activeTab)!.label}>
        {activeTab === "yaml" ? (
          <LiveContent state={yaml} label="YAML">
            {(content) => <Manifest>{content}</Manifest>}
          </LiveContent>
        ) : activeTab === "events" ? (
          <ResourceEventList state={events} />
        ) : (
          <div className="space-y-6">
            <Facts items={[["Status", item.status], ["Ready pods", item.ready], ["Age", item.age], ...facts]} />
            <LiveContent state={metadata} label="labels">
              {(meta) => (
                <div className="space-y-6">
                  {meta.selector && (
                    <Facts items={[["Pod selector", <span key="selector" className="font-mono">{meta.selector}</span>]]} />
                  )}
                  <KeyValues title="Labels" values={meta.labels} />
                </div>
              )}
            </LiveContent>
          </div>
        )}
      </TabPanel>
    </Modal>
  );
};
