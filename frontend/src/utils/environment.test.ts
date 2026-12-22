import { describe, expect, it } from "vitest";
import { classifyEnvironment } from "./environment";

describe("classifyEnvironment", () => {
  it.each([
    ["gke_acme_europe-west1_prod", "production", "PROD"],
    ["arn:aws:eks:eu-west-1:1234:cluster/PRD-core", "production", "PROD"],
    ["shop-live", "production", "LIVE"],
    ["acme-staging", "staging", "STAGE"],
    ["qa-cluster", "staging", "QA"],
    ["minikube", "local", "LOCAL"],
    ["kind-kind", "local", "LOCAL"],
    ["team-dev", "dev", "DEV"],
    ["acme-eu-1", "default", null],
    ["", "default", null],
  ])("classifies %j as %s", (name, envType, badgeLabel) => {
    expect(classifyEnvironment(name)).toMatchObject({
      envType,
      badgeLabel,
      isProd: envType === "production",
    });
  });

  it.each(["prod-test", "staging-main", "dev-prod-copy"])(
    "does not flag %j as production",
    (name) => {
      expect(classifyEnvironment(name).isProd).toBe(false);
    }
  );

  // Known bug. `it.fails` passes while the bug exists and fails once it is fixed; then change it to `it`.
  // Tiers are matched anywhere in the name: "latest" contains "test", and "delivery" contains "live".
  it.fails("matches tier names as whole words", () => {
    expect(classifyEnvironment("prod-latest").envType).toBe("production");
    expect(classifyEnvironment("delivery-eu").envType).toBe("default");
  });
});
