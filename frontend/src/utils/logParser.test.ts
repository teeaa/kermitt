import { describe, expect, it } from "vitest";
import {
  createProcessedLogLine,
  extractJsonPayload,
  parseLogLevel,
  tokenizeJson,
} from "./logParser";

describe("parseLogLevel", () => {
  it.each([
    ['{"level":"error","msg":"boom"}', "ERROR"],
    ['{"severity": "WARNING"}', "WARN"],
    ['{"lvl":"trace"}', "DEBUG"],
    ["ts=1 level=warn msg=slow", "WARN"],
    ['level="info" msg=ok', "INFO"],
    ["[fatal] cannot bind port", "ERROR"],
    ["2026-01-01 INFO server started", "INFO"],
    ["PANIC: nil pointer", "ERROR"],
    ["plain output", "DEFAULT"],
    ["", "DEFAULT"],
  ])("reads %j as %s", (line, level) => {
    expect(parseLogLevel(line)).toBe(level);
  });

  it("trusts the structured level over words in the message", () => {
    expect(parseLogLevel('{"level":"info","msg":"recovered from ERROR"}')).toBe("INFO");
    expect(parseLogLevel('level=debug msg="ERROR budget ok"')).toBe("DEBUG");
  });

  it("does not treat lowercase prose or longer words as a level", () => {
    expect(parseLogLevel("finished without error")).toBe("DEFAULT");
    expect(parseLogLevel("ERRORS_TOTAL 0")).toBe("DEFAULT");
  });
});

describe("extractJsonPayload", () => {
  it("parses a pure JSON line", () => {
    expect(extractJsonPayload('{"a":1}')).toEqual({
      prefix: "",
      jsonStr: '{"a":1}',
      suffix: "",
      parsed: { a: 1 },
    });
  });

  it("splits text around an embedded payload", () => {
    expect(extractJsonPayload('INFO got {"a":{"b":2}} in 3ms')).toEqual({
      prefix: "INFO got ",
      jsonStr: '{"a":{"b":2}}',
      suffix: " in 3ms",
      parsed: { a: { b: 2 } },
    });
  });

  it("ignores braces and escaped quotes inside strings when finding the end", () => {
    const result = extractJsonPayload(String.raw`x {"m":"a } \" {"} then {oops}`);
    expect(result?.parsed).toEqual({ m: 'a } " {' });
    expect(result?.suffix).toBe(" then {oops}");
  });

  it.each(["", "no braces", "} reversed {", "{not json}", '{"cut":"off'])(
    "returns null for %j",
    (line) => {
      expect(extractJsonPayload(line)).toBeNull();
    }
  );
});

describe("tokenizeJson", () => {
  it("classifies each kind of token", () => {
    const tokens = tokenizeJson('{"k": "v", "n": -1.5e3, "b": true, "z": null}').filter(
      (t) => t.type !== "whitespace" && t.type !== "punctuation"
    );
    expect(tokens).toEqual([
      { type: "key", value: '"k"' },
      { type: "string", value: '"v"' },
      { type: "key", value: '"n"' },
      { type: "number", value: "-1.5e3" },
      { type: "key", value: '"b"' },
      { type: "boolean", value: "true" },
      { type: "key", value: '"z"' },
      { type: "null", value: "null" },
    ]);
  });

  it("loses no characters, so the rendered line matches the original", () => {
    const json = JSON.stringify({ a: 'q"uo:te', b: [1, { c: false }], d: "ünï" }, null, 2);
    expect(tokenizeJson(json).map((t) => t.value).join("")).toBe(json);
  });
});

describe("createProcessedLogLine", () => {
  const base = {
    streamId: "s1",
    namespace: "default",
    podName: "api-0",
    containerName: "api",
    isStderr: false,
    color: "#fff",
  };

  it("precomputes the fields that filtering and rendering rely on", () => {
    const line = createProcessedLogLine({ ...base, line: 'WARN Got {"A":1}' });
    expect(line).toMatchObject({
      raw: 'WARN Got {"A":1}',
      lower: 'warn got {"a":1}',
      level: "WARN",
      isJson: true,
    });
  });

  it("shows stderr output as an error", () => {
    expect(createProcessedLogLine({ ...base, line: "INFO hi", isStderr: true }).level).toBe("ERROR");
  });

  it("gives identical lines distinct ids", () => {
    const a = createProcessedLogLine({ ...base, line: "same" });
    const b = createProcessedLogLine({ ...base, line: "same" });
    expect(a.id).not.toBe(b.id);
  });
});
