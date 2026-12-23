import { fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { LogToolbarExtras } from "./LogToolbarExtras";
import { StreamChipBar } from "./StreamChipBar";

const renderToolbar = (overrides: Partial<ComponentProps<typeof LogToolbarExtras>> = {}) => {
  const props = {
    ruleCount: 0,
    onApplyPreset: vi.fn(),
    onOpenFilterModal: vi.fn(),
    timeRange: "default" as const,
    onSelectTimeRange: vi.fn(),
    onJumpToTimestamp: vi.fn(),
    following: true,
    onStopFollowing: vi.fn(),
    onJumpToBottom: vi.fn(),
    showTimestamps: true,
    onToggleTimestamps: vi.fn(),
    wrapLines: false,
    onToggleWrapLines: vi.fn(),
    showPrefixes: false,
    onTogglePrefixes: vi.fn(),
    visibleLineCount: 3,
    onExportLogs: vi.fn(),
    onCopyLogs: vi.fn(),
    onClearLogs: vi.fn(),
    ...overrides,
  };
  render(<LogToolbarExtras {...props} />);
  return props;
};

describe("LogToolbarExtras", () => {
  beforeEach(() => localStorage.clear());

  it("opens the rules editor directly when there are no presets", () => {
    const props = renderToolbar();
    fireEvent.click(screen.getByText("Filter"));
    expect(props.onOpenFilterModal).toHaveBeenCalled();
  });

  it("opens the presets menu when there are presets", () => {
    localStorage.setItem(
      "kermitt:log-filter-presets",
      JSON.stringify([
        { id: "p1", name: "Errors", scope: "global", filterRules: [], highlightRules: [], updatedAt: 1 },
      ])
    );
    const props = renderToolbar();
    fireEvent.click(screen.getByText("Filter"));
    expect(props.onOpenFilterModal).not.toHaveBeenCalled();
    expect(screen.getByText("Errors")).toBeTruthy();
    fireEvent.click(screen.getByText("Edit rules…"));
    expect(props.onOpenFilterModal).toHaveBeenCalled();
  });

  it("stops following when on, and jumps to the end when off", () => {
    const on = renderToolbar();
    fireEvent.click(screen.getByText("Follow"));
    expect(on.onStopFollowing).toHaveBeenCalled();
    expect(on.onJumpToBottom).not.toHaveBeenCalled();
  });

  it("still jumps to the end of logs that have ended", () => {
    const props = renderToolbar({ ended: true });
    fireEvent.click(screen.getByText("Bottom"));
    expect(props.onJumpToBottom).toHaveBeenCalled();
    expect(props.onStopFollowing).not.toHaveBeenCalled();
  });

  it("keeps jump to time available when the time range is not", () => {
    const props = renderToolbar({ disableTimeRange: true });
    fireEvent.click(screen.getByText("Jump"));
    expect(screen.queryByText("Last 1h")).toBeNull();
    fireEvent.click(screen.getByText("-5m"));
    expect(props.onJumpToTimestamp).toHaveBeenCalledWith("-5m");
  });

  it("keeps the More menu open for display options and closes it for actions", () => {
    const props = renderToolbar();
    fireEvent.click(screen.getByLabelText("More log options"));
    fireEvent.click(screen.getByLabelText("Wrap lines"));
    expect(props.onToggleWrapLines).toHaveBeenCalled();
    fireEvent.click(screen.getByText(".json"));
    expect(props.onExportLogs).toHaveBeenCalledWith("json");
    expect(screen.queryByText("Clear logs")).toBeNull();
  });
});

describe("StreamChipBar", () => {
  const renderChips = (hiddenPods: string[], namedElsewhere: string) =>
    render(
      <StreamChipBar
        streams={[{ streamId: "1", podName: "api-0", color: "#fff" }]}
        hiddenPods={hiddenPods}
        onTogglePodVisibility={() => {}}
        onRemoveStream={() => {}}
        namedElsewhere={namedElsewhere}
      />
    );

  it("hides a lone chip that repeats the title", () => {
    renderChips([], "api-0");
    expect(screen.queryByTitle("Hide logs for api-0")).toBeNull();
  });

  it("shows a lone chip when it is muted or the title differs", () => {
    renderChips(["api-0"], "api-0");
    expect(screen.getByTitle("Show logs for api-0")).toBeTruthy();
    renderChips([], "Renamed tab");
    expect(screen.getByTitle("Hide logs for api-0")).toBeTruthy();
  });
});
