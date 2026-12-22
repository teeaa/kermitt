import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { compileHighlightRules } from "../../hooks/useLogFilters";
import { formatErrorMessage, renderSearchHighlighted } from "./LogLineItem";

const marks = (container: HTMLElement) =>
  [...container.querySelectorAll("mark")].map((mark) => mark.textContent);

describe("renderSearchHighlighted", () => {
  it("marks every match, ignoring case, without altering the text", () => {
    const { container } = render(<>{renderSearchHighlighted("Error: an error", "", "error")}</>);
    expect(marks(container)).toEqual(["Error", "error"]);
    expect(container.textContent).toBe("Error: an error");
  });

  it("emphasises only the match the user has navigated to", () => {
    const tracker = { current: 0, activeTarget: 1 };
    const { container } = render(<>{renderSearchHighlighted("a b a b", "", "a", tracker)}</>);
    const active = [...container.querySelectorAll("mark")].map((m) => m.className.includes("ring-2"));
    expect(active).toEqual([false, true]);
    expect(tracker.current).toBe(2);
  });

  it("applies highlight rules around search matches, marking only the captured part", () => {
    const rules = compileHighlightRules([
      { id: "1", pattern: "id=(\\w+)", isRegex: true, color: "cyan", active: true },
    ]);
    const { container } = render(<>{renderSearchHighlighted("id=abc failed", "", "failed", undefined, rules)}</>);
    expect(marks(container)).toEqual(["abc", "failed"]);
    expect(container.textContent).toBe("id=abc failed");
  });
});

describe("formatErrorMessage", () => {
  it("drops the wrapper the backend adds", () => {
    expect(formatErrorMessage("failed to open log stream for pod api-0: container not found")).toBe(
      "container not found"
    );
  });

  it("has a fallback when there is no message", () => {
    expect(formatErrorMessage()).toMatch(/unexpected error/i);
  });
});
