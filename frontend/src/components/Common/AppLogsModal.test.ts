import { describe, expect, it } from "vitest";
import { parseAppLogLine } from "./AppLogsModal";

describe("parseAppLogLine", () => {
  it("splits a Go slog line into its parts", () => {
    expect(
      parseAppLogLine('time=2026-01-15T14:00:00Z level=WARN msg="slow list" resource=pods ms=900', 0)
    ).toMatchObject({ level: "WARN", message: "slow list", attributes: "resource=pods ms=900" });
  });

  it("handles unquoted messages", () => {
    expect(parseAppLogLine("level=ERROR msg=failed code=1", 0)).toMatchObject({
      level: "ERROR",
      message: "failed",
      attributes: "code=1",
    });
  });

  it("shows unstructured lines whole", () => {
    expect(parseAppLogLine("just text", 0)).toMatchObject({ level: "INFO", message: "just text" });
  });

  it("reads a message containing escaped quotes in full", () => {
    expect(parseAppLogLine(String.raw`level=ERROR msg="pod \"api\" gone" code=1`, 0)).toMatchObject({
      message: 'pod "api" gone',
      attributes: "code=1",
    });
  });

  it("decodes other escapes without mistaking an escaped backslash for one", () => {
    expect(parseAppLogLine(String.raw`msg="C:\\new\tline\u00a0" code=1`, 0)).toMatchObject({
      message: "C:\\new\tline\u00a0",
      attributes: "code=1",
    });
  });
});
