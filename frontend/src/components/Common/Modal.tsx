import React, { useEffect, useId, useRef, useState } from "react";
import { X } from "lucide-react";

const FOCUSABLE =
  'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), [tabindex]:not([tabindex="-1"])';

const SIZES = { sm: "max-w-md", md: "max-w-2xl", lg: "max-w-4xl" };

interface ModalProps {
  title: React.ReactNode;
  /** One line under the title, for what the title does not say, such as the namespace */
  subtitle?: React.ReactNode;
  onClose: () => void;
  size?: keyof typeof SIZES;
  /** Buttons beside the close button */
  actions?: React.ReactNode;
  /** Tabs or filters that stay in place while the body scrolls */
  toolbar?: React.ReactNode;
  footer?: React.ReactNode;
  bodyClassName?: string;
  /** Extra classes for the panel, for example a fixed height */
  className?: string;
  /** Keeps the dialog open while work that must not be interrupted runs */
  locked?: boolean;
  children: React.ReactNode;
}

/** A dialog that keeps keyboard focus inside while it is open and gives it back when it closes */
export const Modal: React.FC<ModalProps> = ({
  title,
  subtitle,
  onClose,
  size = "md",
  actions,
  toolbar,
  footer,
  bodyClassName = "p-5 overflow-y-auto",
  className = "",
  locked = false,
  children,
}) => {
  const titleId = useId();
  const panelRef = useRef<HTMLDivElement>(null);
  // Read while rendering: an autoFocus field takes the focus before effects run
  const [opener] = useState(() => document.activeElement);

  useEffect(() => {
    const panel = panelRef.current;
    if (panel && !panel.contains(document.activeElement)) panel.focus();
    return () => {
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus();
    };
  }, [opener]);

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      // defaultPrevented: a menu inside the dialog used this Escape to close itself
      if (e.key === "Escape" && !locked && !e.defaultPrevented) onClose();
    };
    window.addEventListener("keydown", handleKeyDown);
    return () => window.removeEventListener("keydown", handleKeyDown);
  }, [onClose, locked]);

  const keepFocusInside = (e: React.KeyboardEvent) => {
    if (e.key !== "Tab" || !panelRef.current) return;
    const stops = panelRef.current.querySelectorAll<HTMLElement>(FOCUSABLE);
    const first = stops[0];
    const last = stops[stops.length - 1];
    const current = document.activeElement;
    if (e.shiftKey && (current === first || current === panelRef.current)) {
      e.preventDefault();
      last?.focus();
    } else if (!e.shiftKey && current === last) {
      e.preventDefault();
      first?.focus();
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 bg-black/60 flex items-center justify-center p-4"
      onMouseDown={(e) => {
        // On press, not click: selecting text and letting go outside must not close it
        if (e.target === e.currentTarget && !locked) onClose();
      }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        onKeyDown={keepFocusInside}
        className={`bg-slate-900 text-slate-200 text-xs border border-slate-700 rounded-xl shadow-2xl w-full ${SIZES[size]} max-h-[88vh] overflow-hidden flex flex-col ${className}`}
      >
        <div className="pl-5 pr-3 py-3 flex items-center justify-between gap-4 flex-shrink-0">
          <div className="min-w-0">
            <h2 id={titleId} className="text-sm font-semibold text-slate-100 break-words">
              {title}
            </h2>
            {subtitle && <div className="text-slate-400 break-words">{subtitle}</div>}
          </div>
          <div className="flex items-center gap-2 flex-shrink-0">
            {actions}
            <button type="button" onClick={onClose} disabled={locked} aria-label="Close" title="Close" className="icon-btn">
              <X />
            </button>
          </div>
        </div>
        {toolbar}
        <div className={`flex-1 min-h-0 border-t border-slate-800 ${bodyClassName}`}>{children}</div>
        {footer && (
          <div className="px-5 py-3 border-t border-slate-800 flex items-center justify-end gap-2 flex-shrink-0">
            {footer}
          </div>
        )}
      </div>
    </div>
  );
};
