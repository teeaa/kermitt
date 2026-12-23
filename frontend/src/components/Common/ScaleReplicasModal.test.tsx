import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ScaleReplicasModal } from "./ScaleReplicasModal";

const onClose = vi.fn();
const onScale = vi.fn();

const modal = (extra: Partial<React.ComponentProps<typeof ScaleReplicasModal>> = {}) => (
  <ScaleReplicasModal
    isOpen
    itemName="api"
    resourceType="deployment"
    namespace="ns"
    currentReplicas={3}
    onClose={onClose}
    onScale={onScale}
    {...extra}
  />
);

const input = () => screen.getByRole<HTMLInputElement>("spinbutton");
const submit = () => screen.getByRole<HTMLButtonElement>("button", { name: /^Scale to/ });
const type = (value: string) => fireEvent.change(input(), { target: { value } });

beforeEach(() => {
  onClose.mockReset();
  onScale.mockReset();
});

describe("ScaleReplicasModal", () => {
  it("scales to the chosen count and closes", () => {
    render(modal());
    fireEvent.click(screen.getByRole("button", { name: "One more" }));
    fireEvent.click(submit());
    expect(onScale).toHaveBeenCalledExactlyOnceWith(4);
    expect(onClose).toHaveBeenCalledOnce();
  });

  it("cannot submit an unchanged count", () => {
    render(modal());
    expect(submit().disabled).toBe(true);
  });

  it("cannot submit while mutations are disabled", () => {
    render(modal({ mutationsDisabled: true }));
    type("5");
    fireEvent.click(submit());
    expect(onScale).not.toHaveBeenCalled();
  });

  it("accepts more than 100 replicas, up to what Kubernetes can store", () => {
    render(modal());
    type("5000");
    expect(input().value).toBe("5000");
    type("99999999999");
    expect(input().value).toBe("2147483647");
    type("-4");
    expect(input().value).toBe("0");
  });

  it("warns before scaling to zero", () => {
    render(modal());
    expect(screen.queryByText(/Scaling to 0/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "0" }));
    expect(screen.getByText(/Scaling to 0 stops/)).toBeTruthy();
  });

  it("forgets an abandoned choice when reopened", () => {
    const { rerender } = render(modal());
    type("50");
    rerender(modal({ isOpen: false }));
    rerender(modal());
    expect(input().value).toBe("3");
  });
});
