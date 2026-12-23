import { act, renderHook } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { useTheme } from "./useTheme";

const applied = () => document.documentElement.style.getPropertyValue("--contrast");

describe("useTheme contrast", () => {
  it("is applied to the document and remembered across restarts", () => {
    const first = renderHook(() => useTheme());
    expect(applied()).toBe("0%");
    act(() => first.result.current.setContrast(25));
    expect(applied()).toBe("25%");
    first.unmount();

    expect(renderHook(() => useTheme()).result.current.contrast).toBe(25);
  });

  it.each(["abc", "-5", "400"])("ignores the invalid stored value %j", (stored) => {
    localStorage.setItem("kermitt_theme_contrast", stored);
    expect(renderHook(() => useTheme()).result.current.contrast).toBe(0);
  });
});
