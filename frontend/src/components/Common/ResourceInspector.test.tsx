import { act, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { kubeApi } from "../../services/kubeApi";
import { LiveContent, useResourceYaml } from "./ResourceInspector";

vi.mock("../../services/kubeApi", () => ({ kubeApi: { getResourceYAML: vi.fn() } }));

function Yaml({ name, open = true }: { name: string; open?: boolean }) {
  const state = useResourceYaml(open, "Deployment", "ns", name);
  return (
    <LiveContent state={state} label="YAML">
      {(yaml) => <pre>{yaml}</pre>}
    </LiveContent>
  );
}

/** Makes each request wait until the test answers it by resource name. */
function manualRequests() {
  const pending: Record<string, { resolve: (yaml: string) => void; reject: (err: Error) => void }> = {};
  vi.mocked(kubeApi.getResourceYAML).mockImplementation(
    (_kind, _ns, name) => new Promise((resolve, reject) => (pending[name] = { resolve, reject }))
  );
  return pending;
}

describe("live resource loading", () => {
  it("never shows one resource's late response under another's name", async () => {
    const pending = manualRequests();
    const { rerender } = render(<Yaml name="api" />);
    rerender(<Yaml name="web" />);

    await act(async () => pending.web.resolve("name: web"));
    await act(async () => pending.api.resolve("name: api"));
    expect(screen.getByText("name: web")).toBeTruthy();
    expect(screen.queryByText("name: api")).toBeNull();
  });

  it("clears the old content while the next resource loads", async () => {
    const pending = manualRequests();
    const { rerender } = render(<Yaml name="api" />);
    await act(async () => pending.api.resolve("name: api"));
    rerender(<Yaml name="web" />);
    expect(screen.queryByText("name: api")).toBeNull();
    expect(screen.getByText(/Loading YAML/)).toBeTruthy();
  });

  it("shows why loading failed", async () => {
    const pending = manualRequests();
    render(<Yaml name="api" />);
    await act(async () => pending.api.reject(new Error("deployments is forbidden")));
    expect(screen.getByText("Could not load YAML")).toBeTruthy();
    expect(screen.getByText("deployments is forbidden")).toBeTruthy();
  });

  it("makes no request while the tab is closed", () => {
    manualRequests();
    vi.mocked(kubeApi.getResourceYAML).mockClear();
    render(<Yaml name="api" open={false} />);
    expect(kubeApi.getResourceYAML).not.toHaveBeenCalled();
  });
});
