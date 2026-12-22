import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { useKeyboardNav } from "./useKeyboardNav";

const onEnter = vi.fn();
const onInspect = vi.fn();

function List({ items, dialog = false }: { items: string[]; dialog?: boolean }) {
  const { focusedIndex } = useKeyboardNav({ items, onEnter, onInspect });
  return (
    <>
      <input aria-label="search" />
      <output>{focusedIndex}</output>
      {dialog && <div role="dialog" />}
    </>
  );
}

const press = (...keys: string[]) => keys.forEach((key) => fireEvent.keyDown(document.body, { key }));
const focused = () => Number(screen.getByRole("status").textContent);

describe("useKeyboardNav", () => {
  it("moves with j/k and the arrows, stopping at both ends", () => {
    render(<List items={["a", "b"]} />);
    press("j");
    expect(focused()).toBe(0);
    press("ArrowDown", "j", "j");
    expect(focused()).toBe(1);
    press("k", "ArrowUp", "k");
    expect(focused()).toBe(0);
  });

  it("acts on the focused row, and only when there is one", () => {
    onEnter.mockReset();
    onInspect.mockReset();
    render(<List items={["a", "b"]} />);
    press("Enter", "i");
    expect(onEnter).not.toHaveBeenCalled();
    press("j", "j", "Enter", "i");
    expect(onEnter).toHaveBeenCalledExactlyOnceWith("b", 1);
    expect(onInspect).toHaveBeenCalledExactlyOnceWith("b", 1);
  });

  it("leaves keys alone while typing or while a dialog is open", () => {
    const { rerender } = render(<List items={["a"]} />);
    fireEvent.keyDown(screen.getByLabelText("search"), { key: "j" });
    expect(focused()).toBe(-1);
    rerender(<List items={["a"]} dialog />);
    press("j");
    expect(focused()).toBe(-1);
  });

  it("keeps the focus in range when the list shrinks", () => {
    const { rerender } = render(<List items={["a", "b", "c"]} />);
    press("j", "j", "j");
    rerender(<List items={["a"]} />);
    expect(focused()).toBe(0);
    rerender(<List items={[]} />);
    expect(focused()).toBe(-1);
  });
});
