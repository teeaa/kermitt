import { useEffect, useRef } from "react";

const LOG_AREA = '[data-log-drawer="true"], .log-container';

/**
 * Closes a menu on a press outside it, on Escape, or when something behind it scrolls. Attach the
 * returned ref to the menu's root element. If that also holds the button that opened the menu,
 * marked with aria-expanded, Escape puts the focus back on it.
 */
export function useDismissableMenu(isOpen: boolean, onClose: () => void) {
  const menuRef = useRef<HTMLDivElement>(null);
  const onCloseRef = useRef(onClose);
  onCloseRef.current = onClose;

  useEffect(() => {
    if (!isOpen) return;

    const isInside = (target: EventTarget | null) =>
      target instanceof Node && Boolean(menuRef.current?.contains(target));

    const handlePress = (e: PointerEvent) => {
      if (!isInside(e.target)) onCloseRef.current();
    };
    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape") return;
      // So that a dialog around the menu knows this Escape is used up
      e.preventDefault();
      menuRef.current?.querySelector<HTMLElement>('button[aria-expanded="true"]')?.focus();
      onCloseRef.current();
    };
    const handleScroll = (e: Event) => {
      // A live log scrolls by itself, and must not close menus elsewhere
      const isLog = e.target instanceof Element && e.target.closest(LOG_AREA);
      if (!isLog && !isInside(e.target)) onCloseRef.current();
    };

    document.addEventListener("pointerdown", handlePress);
    document.addEventListener("keydown", handleKeyDown);
    window.addEventListener("scroll", handleScroll, true);
    return () => {
      document.removeEventListener("pointerdown", handlePress);
      document.removeEventListener("keydown", handleKeyDown);
      window.removeEventListener("scroll", handleScroll, true);
    };
  }, [isOpen]);

  return menuRef;
}

/** Where to open a menu of the given size for a right click, so that it stays inside the window */
export function menuPositionAt(e: { clientX: number; clientY: number }, width: number, height: number) {
  const padding = 10;
  return {
    x: Math.max(padding, Math.min(e.clientX, window.innerWidth - width - padding)),
    y: Math.max(padding, Math.min(e.clientY, window.innerHeight - height - padding)),
  };
}
