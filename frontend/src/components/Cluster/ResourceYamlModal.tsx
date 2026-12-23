import React from "react";
import { CopyButton } from "../Common/CopyButton";
import { Modal } from "../Common/Modal";
import { LiveContent, Manifest, useResourceYaml } from "../Common/ResourceInspector";

const KIND_LABELS = { node: "Node", service: "Service", ingress: "Ingress", configmap: "ConfigMap", secret: "Secret" };

interface ResourceYamlModalProps {
  onClose: () => void;
  kind: keyof typeof KIND_LABELS;
  namespace?: string;
  name: string;
}

export const ResourceYamlModal: React.FC<ResourceYamlModalProps> = ({ onClose, kind, namespace = "", name }) => {
  const yaml = useResourceYaml(true, kind, namespace, name);

  return (
    <Modal
      title={name}
      subtitle={namespace ? `${KIND_LABELS[kind]} in ${namespace}` : KIND_LABELS[kind]}
      size="lg"
      onClose={onClose}
      actions={<CopyButton text={yaml.data ?? ""} label="Copy YAML" />}
      bodyClassName="overflow-auto p-5 bg-slate-950"
    >
      <LiveContent state={yaml} label="YAML">
        {(content) => <Manifest>{content}</Manifest>}
      </LiveContent>
    </Modal>
  );
};
