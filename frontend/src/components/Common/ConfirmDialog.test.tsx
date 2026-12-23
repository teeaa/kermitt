import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ConfirmDialog } from "./ConfirmDialog";

const onClose = vi.fn();
const onConfirm = vi.fn();

const dialog = (extra: Partial<React.ComponentProps<typeof ConfirmDialog>> = {}) => (
  <ConfirmDialog
    isOpen
    title="Delete pod"
    danger
    context="prod-eu"
    namespace="payments"
    itemName="api-0"
    description="This cannot be undone."
    onClose={onClose}
    onConfirm={onConfirm}
    {...extra}
  />
);

beforeEach(() => {
  onClose.mockReset();
  onConfirm.mockReset();
});

describe("ConfirmDialog", () => {
  it("names the exact target and warns that deletion is final", () => {
    render(dialog());
    for (const text of ["prod-eu", "payments", "api-0", /cannot be undone/]) {
      expect(screen.getByText(text)).toBeTruthy();
    }
  });

  it("confirms only through the confirm button", () => {
    render(dialog());
    fireEvent.click(screen.getByText("Cancel"));
    fireEvent.keyDown(window, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(2);
    expect(onConfirm).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Delete pod" }));
    expect(onConfirm).toHaveBeenCalledOnce();
  });

  it("can be cancelled but not confirmed while mutations are disabled", () => {
    render(dialog({ mutationsDisabled: true }));
    fireEvent.click(screen.getByRole("button", { name: "Delete pod" }));
    expect(onConfirm).not.toHaveBeenCalled();
    fireEvent.click(screen.getByText("Cancel"));
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("cannot be dismissed or confirmed twice while the action is running", () => {
    render(dialog({ isSubmitting: true }));
    fireEvent.keyDown(window, { key: "Escape" });
    screen.getAllByRole("button").forEach((button) => fireEvent.click(button));
    expect(onClose).not.toHaveBeenCalled();
    expect(onConfirm).not.toHaveBeenCalled();
  });

  it("shows a failure from the cluster", () => {
    render(dialog({ errorMessage: "pods is forbidden" }));
    expect(screen.getByText("pods is forbidden")).toBeTruthy();
  });
});
