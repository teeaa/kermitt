import React from "react";
import { Check, Copy } from "lucide-react";
import { useCopy } from "../../hooks/useCopy";

interface CopyButtonProps {
  text: string;
  /** What the button does, for example "Copy YAML" */
  label: string;
  /** Shows only the icon, and names the button with the label */
  iconOnly?: boolean;
  onToast?: (msg: string) => void;
  className?: string;
  tabIndex?: number;
}

export const CopyButton: React.FC<CopyButtonProps> = ({
  text,
  label,
  iconOnly = false,
  onToast,
  className = iconOnly ? "icon-btn icon-btn-sm" : "btn btn-sm",
  tabIndex,
}) => {
  const { copiedItem, copy } = useCopy(onToast);
  const name = copiedItem === null ? label : "Copied";
  return (
    <button
      type="button"
      tabIndex={tabIndex}
      disabled={!text}
      onClick={(e) => {
        e.stopPropagation();
        copy(text);
      }}
      aria-label={iconOnly ? name : undefined}
      title={iconOnly ? name : undefined}
      className={className}
    >
      {copiedItem === null ? <Copy /> : <Check className="text-emerald-400" />}
      {!iconOnly && <span>{name}</span>}
    </button>
  );
};
