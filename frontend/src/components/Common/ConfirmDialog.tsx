import React from "react";
import { Loader2, TriangleAlert } from "lucide-react";
import { Modal } from "./Modal";

interface ConfirmDialogProps {
  isOpen: boolean;
  onClose: () => void;
  onConfirm: () => void;
  /** The action, for example "Delete pod". It is also the text of the button that runs it. */
  title: string;
  /** For actions that destroy something */
  danger?: boolean;
  context?: string;
  namespace: string;
  itemName: string;
  /** What will happen, in a sentence or two */
  description: React.ReactNode;
  isSubmitting?: boolean;
  errorMessage?: string | null;
  showForceCheckbox?: boolean;
  isForce?: boolean;
  onToggleForce?: (force: boolean) => void;
  mutationsDisabled?: boolean;
}

export const ConfirmDialog: React.FC<ConfirmDialogProps> = ({
  isOpen,
  onClose,
  onConfirm,
  title,
  danger = false,
  context = "",
  namespace,
  itemName,
  description,
  isSubmitting = false,
  errorMessage,
  showForceCheckbox = false,
  isForce = false,
  onToggleForce,
  mutationsDisabled = false,
}) => {
  if (!isOpen) return null;

  const target = [
    ["Name", itemName],
    ["Namespace", namespace],
    ["Context", context || "current"],
  ];

  return (
    <Modal
      title={title}
      size="sm"
      onClose={onClose}
      locked={isSubmitting}
      bodyClassName="p-5 space-y-4 overflow-y-auto"
      footer={
        <>
          {/* The safe choice gets the focus */}
          <button type="button" autoFocus onClick={onClose} disabled={isSubmitting} className="btn">
            Cancel
          </button>
          <button
            type="button"
            onClick={onConfirm}
            disabled={isSubmitting || mutationsDisabled}
            aria-busy={isSubmitting}
            className={`btn ${danger ? "btn-danger" : "btn-primary"}`}
          >
            {isSubmitting && <Loader2 className="animate-spin" />}
            {title}
          </button>
        </>
      }
    >
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
        {target.map(([label, value]) => (
          <React.Fragment key={label}>
            <dt className="text-slate-400">{label}</dt>
            <dd className="font-mono text-slate-100 break-all select-text">{value}</dd>
          </React.Fragment>
        ))}
      </dl>
      <p className="text-slate-300">{description}</p>

      {showForceCheckbox && (
        <label className="flex items-start gap-2.5 cursor-pointer">
          <input
            type="checkbox"
            checked={isForce}
            onChange={(e) => onToggleForce?.(e.target.checked)}
            className="mt-0.5 w-4 h-4"
          />
          <span>
            Force delete
            <span className="block text-slate-400">Stops the containers at once, without time to shut down cleanly.</span>
          </span>
        </label>
      )}

      {errorMessage && (
        <div role="alert" className="p-3 rounded-lg bg-rose-950 text-rose-300 flex items-start gap-2">
          <TriangleAlert className="w-4 h-4 flex-shrink-0 mt-px" aria-hidden />
          <span className="break-words min-w-0 select-text">{errorMessage}</span>
        </div>
      )}
    </Modal>
  );
};
