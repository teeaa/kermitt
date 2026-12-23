import React, { useState, useEffect } from "react";
import { Minus, Plus, TriangleAlert } from "lucide-react";
import { Modal } from "./Modal";

// Kubernetes stores the count as a 32-bit integer
const MAX_REPLICAS = 2 ** 31 - 1;

export interface ScaleReplicasModalProps {
  isOpen: boolean;
  onClose: () => void;
  onScale: (newReplicas: number) => void;
  itemName: string;
  resourceType: "deployment" | "statefulset";
  namespace: string;
  currentReplicas: number;
  mutationsDisabled?: boolean;
}

export const ScaleReplicasModal: React.FC<ScaleReplicasModalProps> = ({
  isOpen,
  onClose,
  onScale,
  itemName,
  resourceType,
  namespace,
  currentReplicas,
  mutationsDisabled = false,
}) => {
  const [replicas, setReplicas] = useState<number>(currentReplicas);

  useEffect(() => {
    if (isOpen) setReplicas(currentReplicas);
  }, [isOpen, currentReplicas]);

  if (!isOpen) return null;

  const setClamped = (value: number) => setReplicas(Math.max(0, Math.min(MAX_REPLICAS, value || 0)));

  return (
    <Modal
      title={`Scale ${itemName}`}
      subtitle={`${resourceType === "deployment" ? "Deployment" : "StatefulSet"} in ${namespace}`}
      size="sm"
      onClose={onClose}
      bodyClassName="p-5 space-y-4 overflow-y-auto"
      footer={
        <>
          <button type="button" onClick={onClose} className="btn">
            Cancel
          </button>
          <button
            type="submit"
            form="scale-replicas"
            disabled={mutationsDisabled || replicas === currentReplicas}
            className="btn btn-primary"
          >
            Scale to {replicas} {replicas === 1 ? "replica" : "replicas"}
          </button>
        </>
      }
    >
      <form
        id="scale-replicas"
        onSubmit={(e) => {
          e.preventDefault();
          onScale(replicas);
          onClose();
        }}
        className="space-y-3"
      >
        <label htmlFor="scale-replicas-count" className="block font-medium">
          Replicas <span className="font-normal text-slate-400">(now {currentReplicas})</span>
        </label>
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={replicas <= 0}
            onClick={() => setClamped(replicas - 1)}
            aria-label="One less"
            className="btn !px-2"
          >
            <Minus />
          </button>
          <input
            id="scale-replicas-count"
            type="number"
            min={0}
            autoFocus
            value={replicas}
            onChange={(e) => setClamped(parseInt(e.target.value, 10))}
            className="field !w-32 text-center tabular-nums"
          />
          <button type="button" onClick={() => setClamped(replicas + 1)} aria-label="One more" className="btn !px-2">
            <Plus />
          </button>
        </div>
        <div role="group" aria-label="Common counts" className="segmented">
          {[0, 1, 2, 3, 5, 10].map((preset) => (
            <button key={preset} type="button" aria-pressed={replicas === preset} onClick={() => setReplicas(preset)}>
              {preset}
            </button>
          ))}
        </div>
      </form>

      {replicas === 0 && (
        <div role="status" className="p-3 rounded-lg bg-amber-950 text-amber-300 flex items-start gap-2">
          <TriangleAlert className="w-4 h-4 flex-shrink-0 mt-px" aria-hidden />
          <span>Scaling to 0 stops every pod of this workload.</span>
        </div>
      )}
    </Modal>
  );
};
