import { describe, expect, it } from "vitest";
import { explainError, toUserError } from "./errors";

describe("toUserError", () => {
  it("explains a timeout and keeps the original text as details", () => {
    const original =
      'Failed to list pods in namespace "all": Get "https://127.0.0.1:58303/api/v1/pods": context deadline exceeded';
    const err = toUserError(new Error(`[INTERNAL_ERROR] ${original}`));
    expect(err.message).toMatch(/didn't respond in time/);
    expect(err).toMatchObject({ code: "INTERNAL_ERROR", details: original });
  });

  it("only drops the code from an error it cannot explain", () => {
    expect(toUserError(new Error("[POD_NOT_FOUND] pod ns/api-0 not found"))).toMatchObject({
      message: "pod ns/api-0 not found",
      code: "POD_NOT_FOUND",
    });
    expect(toUserError("plain text")).toMatchObject({ message: "plain text", code: "" });
  });
});

describe("explainError", () => {
  it.each([
    ["dial tcp 127.0.0.1:6443: connect: connection refused", /Can't reach the cluster/],
    ["dial tcp: lookup eks.example.com: no such host", /address couldn't be found/],
    ["x509: certificate signed by unknown authority", /certificate/],
    ['getting credentials: exec plugin "aws" failed: connection refused', /Signing in to the cluster failed/],
    ["getting credentials: authentication is already in progress", /Finish signing in/],
  ])("explains %s", (raw, expected) => {
    expect(explainError(raw)).toMatch(expected);
  });

  it("does not blame the connection for a webhook or node the cluster could not reach", () => {
    const webhook = 'Internal error occurred: failed calling webhook "x": context deadline exceeded';
    const node = 'Get "https://10.0.0.5:10250/containerLogs/ns/api-0/app": dial tcp 10.0.0.5:10250: i/o timeout';
    expect(explainError(webhook)).toBe(webhook);
    expect(explainError(node)).toBe(node);
  });
});
