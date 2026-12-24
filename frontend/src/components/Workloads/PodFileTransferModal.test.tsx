import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { kubeApi } from "../../services/kubeApi";
import { PodFileTransferModal } from "./PodFileTransferModal";

vi.mock("../../services/kubeApi", () => ({ kubeApi: { copyFileToPod: vi.fn() } }));

it("uploads to the cluster on the screen, and says when links were left out", async () => {
  vi.mocked(kubeApi.copyFileToPod).mockResolvedValue({
    localPath: "/me/site", remotePath: "/tmp/", bytesTransferred: 10, filesCount: 1, skippedLinks: 2, durationMs: 1,
  });
  const onToast = vi.fn();
  render(
    <PodFileTransferModal
      contextName="staging"
      target={{ namespace: "shop", podName: "web-1", containers: ["app"] }}
      onClose={() => {}}
      onToast={onToast}
    />
  );
  fireEvent.click(screen.getByText("Upload to pod"));
  fireEvent.change(screen.getByLabelText("File or folder on this computer"), { target: { value: "/me/site" } });
  fireEvent.click(screen.getByRole("button", { name: "Upload" }));

  expect(await screen.findByText(/2 links skipped/)).toBeTruthy();
  expect(onToast).toHaveBeenCalledWith("Uploaded 1 file (10 B) to web-1, 2 links skipped");
  expect(vi.mocked(kubeApi.copyFileToPod).mock.calls[0][0].contextName).toBe("staging");
});
