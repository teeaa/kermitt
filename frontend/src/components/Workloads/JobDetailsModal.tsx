import React, { useState } from "react";
import { LiveContent, Manifest, ResourceEventList, useResourceEvents, useResourceYaml } from "../Common/ResourceInspector";
import { CopyButton } from "../Common/CopyButton";
import { Modal } from "../Common/Modal";
import { TabPanel, Tabs } from "../Common/Tabs";
import { JobItem, CronJobItem } from "./JobsView";

export interface JobDetailsModalProps {
  item: JobItem | CronJobItem;
  kind: "Job" | "CronJob";
  initialTab?: "yaml" | "events";
  onClose: () => void;
}

export const JobDetailsModal: React.FC<JobDetailsModalProps> = ({ item, kind, initialTab = "yaml", onClose }) => {
  const [activeTab, setActiveTab] = useState(initialTab);
  const yaml = useResourceYaml(true, kind, item.namespace, item.name);
  const events = useResourceEvents(true, kind, item.namespace, item.name);

  return (
    <Modal
      title={item.name}
      subtitle={`${kind} in ${item.namespace}`}
      size="lg"
      onClose={onClose}
      className="h-[80vh]"
      actions={activeTab === "yaml" && <CopyButton text={yaml.data ?? ""} label="Copy YAML" />}
      toolbar={
        <Tabs
          label={`${kind} details`}
          className="px-5"
          tabs={[
            { value: "yaml", label: "YAML" },
            { value: "events", label: events.data ? `Events (${events.data.length})` : "Events" },
          ]}
          value={activeTab}
          onChange={setActiveTab}
        />
      }
      bodyClassName="overflow-auto p-5"
    >
      <TabPanel label={activeTab === "yaml" ? "YAML" : "Events"}>
        {activeTab === "yaml" ? (
          <LiveContent state={yaml} label="YAML">
            {(content) => <Manifest>{content}</Manifest>}
          </LiveContent>
        ) : (
          <ResourceEventList state={events} />
        )}
      </TabPanel>
    </Modal>
  );
};
