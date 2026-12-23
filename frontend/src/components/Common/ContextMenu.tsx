import React, { createContext, useContext, useEffect, useLayoutEffect, useState } from "react";
import { createPortal } from "react-dom";
import { LucideIcon } from "lucide-react";
import { menuPositionAt, useDismissableMenu } from "../../hooks/useDismissableMenu";

const CloseContext = createContext<() => void>(() => {});

const itemsOf = (menu: HTMLElement) => [
  ...menu.querySelectorAll<HTMLElement>('[role^="menuitem"]:not(:disabled)'),
];

interface ContextMenuProps {
  /** Where to open it, from `menuPointOf` */
  position: { x: number; y: number };
  /** What the menu acts on, shown at its top */
  label: string;
  onClose: () => void;
  children: React.ReactNode;
}

/** A menu for one row, worked with the mouse or with the arrow keys, Home, End, Enter and Escape */
export const ContextMenu: React.FC<ContextMenuProps> = ({ position, label, onClose, children }) => {
  const menuRef = useDismissableMenu(true, onClose);
  const [opener] = useState(() => document.activeElement);
  const [place, setPlace] = useState(position);

  useLayoutEffect(() => {
    const menu = menuRef.current;
    if (menu) setPlace(menuPositionAt({ clientX: position.x, clientY: position.y }, menu.offsetWidth, menu.offsetHeight));
  }, [menuRef, position.x, position.y]);

  const returnFocus = () => {
    if (opener instanceof HTMLElement && opener.isConnected) opener.focus({ preventScroll: true });
  };

  useEffect(() => {
    const menu = menuRef.current;
    if (menu) itemsOf(menu)[0]?.focus({ preventScroll: true });
    return () => {
      // The menu is gone by now, and the focus with it, unless the user moved it elsewhere
      if (document.activeElement === document.body) returnFocus();
    };
    // oxlint-disable-next-line react-hooks/exhaustive-deps -- once per opened menu
  }, []);

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    const items = itemsOf(e.currentTarget);
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = {
      ArrowDown: (at + 1) % items.length,
      ArrowUp: (at <= 0 ? items.length : at) - 1,
      Home: 0,
      End: items.length - 1,
    }[e.key];
    if (e.key === "Tab") onClose();
    if (next === undefined) return;
    e.preventDefault();
    // The table behind the menu listens for the arrow keys too
    e.stopPropagation();
    items[next]?.focus();
  };

  // Before the action runs, so that a dialog it opens can give the focus back to the row
  const close = () => {
    returnFocus();
    onClose();
  };

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      aria-label={label}
      style={{ left: place.x, top: place.y }}
      onClick={(e) => e.stopPropagation()}
      onKeyDown={handleKeyDown}
      className="fixed z-50 w-60 max-h-[calc(100vh-20px)] overflow-y-auto bg-slate-900 border border-slate-700 rounded-lg shadow-xl p-1 text-xs text-slate-200 select-none"
    >
      <div className="px-2 py-1.5 text-[11px] text-slate-400 truncate" title={label}>
        {label}
      </div>
      <CloseContext.Provider value={close}>{children}</CloseContext.Provider>
    </div>,
    document.body
  );
};

interface MenuItemProps {
  icon: LucideIcon;
  onSelect: () => void;
  danger?: boolean;
  disabled?: boolean;
  title?: string;
  children: React.ReactNode;
}

export const MenuItem: React.FC<MenuItemProps> = ({ icon: Icon, onSelect, danger, disabled, title, children }) => {
  const close = useContext(CloseContext);
  return (
    <button
      type="button"
      role="menuitem"
      tabIndex={-1}
      disabled={disabled}
      title={title}
      onClick={() => {
        close();
        onSelect();
      }}
      className={`w-full min-h-7 px-2 py-1 rounded-md text-left flex items-center gap-2.5 disabled:opacity-50 disabled:cursor-not-allowed ${
        danger
          ? "text-rose-400 enabled:hover:bg-rose-950 focus-visible:bg-rose-950"
          : "enabled:hover:bg-slate-800 focus-visible:bg-slate-800"
      }`}
    >
      <Icon className={`w-4 h-4 flex-shrink-0 ${danger ? "" : "text-slate-400"}`} />
      <span className="min-w-0 truncate">{children}</span>
    </button>
  );
};

export const MenuSeparator = () => <div role="separator" className="h-px bg-slate-800 my-1" />;

/** Where to open a menu: at the pointer for a right click, under the button for a press on one */
export function menuPointOf(e: React.MouseEvent) {
  if (e.type === "contextmenu") return { x: e.clientX, y: e.clientY };
  const rect = e.currentTarget.getBoundingClientRect();
  return { x: rect.left, y: rect.bottom + 4 };
}
