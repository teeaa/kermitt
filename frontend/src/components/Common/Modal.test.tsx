import { useState } from "react";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { Modal } from "./Modal";

function Page({ locked = false, onClose = () => {} }: { locked?: boolean; onClose?: () => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <button onClick={() => setOpen(true)}>Open</button>
      {open && (
        <Modal
          title="Delete pod"
          locked={locked}
          onClose={() => {
            setOpen(false);
            onClose();
          }}
        >
          <button>Last</button>
        </Modal>
      )}
    </>
  );
}

const open = () => {
  const opener = screen.getByText("Open");
  opener.focus();
  fireEvent.click(opener);
  return opener;
};

it("takes the focus, keeps Tab inside, and gives the focus back", () => {
  render(<Page />);
  const opener = open();
  const dialog = screen.getByRole("dialog", { name: "Delete pod" });
  expect(document.activeElement).toBe(dialog);

  screen.getByText("Last").focus();
  fireEvent.keyDown(screen.getByText("Last"), { key: "Tab" });
  expect(document.activeElement).toBe(screen.getByLabelText("Close"));
  fireEvent.keyDown(screen.getByLabelText("Close"), { key: "Tab", shiftKey: true });
  expect(document.activeElement).toBe(screen.getByText("Last"));

  fireEvent.keyDown(window, { key: "Escape" });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(document.activeElement).toBe(opener);
});

it("stays open while locked", () => {
  const onClose = vi.fn();
  render(<Page locked onClose={onClose} />);
  open();
  fireEvent.keyDown(window, { key: "Escape" });
  fireEvent.click(screen.getByLabelText("Close"));
  expect(onClose).not.toHaveBeenCalled();
});
