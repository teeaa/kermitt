import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { menuPositionAt, useDismissableMenu } from "./useDismissableMenu";

const onClose = vi.fn();

function Menu({ isOpen = true }: { isOpen?: boolean }) {
  const ref = useDismissableMenu(isOpen, onClose);
  return (
    <>
      <div ref={ref}><p>item</p></div>
      <p>outside</p>
      <div className="log-container"><p>log</p></div>
    </>
  );
}

it("closes on an outside press, Escape and scrolling, but not for the menu itself or a log", () => {
  const { rerender } = render(<Menu />);
  fireEvent.pointerDown(screen.getByText("item"));
  fireEvent.scroll(screen.getByText("item"));
  fireEvent.scroll(screen.getByText("log"));
  expect(onClose).not.toHaveBeenCalled();

  fireEvent.pointerDown(screen.getByText("outside"));
  fireEvent.keyDown(document, { key: "Escape" });
  fireEvent.scroll(screen.getByText("outside"));
  expect(onClose).toHaveBeenCalledTimes(3);

  rerender(<Menu isOpen={false} />);
  fireEvent.keyDown(document, { key: "Escape" });
  expect(onClose).toHaveBeenCalledTimes(3);
});

it("keeps a menu inside the window", () => {
  const corner = { clientX: window.innerWidth, clientY: window.innerHeight };
  expect(menuPositionAt(corner, 200, 100)).toEqual({ x: window.innerWidth - 210, y: window.innerHeight - 110 });
  expect(menuPositionAt({ clientX: 50, clientY: 60 }, 200, 100)).toEqual({ x: 50, y: 60 });
});
