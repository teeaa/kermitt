import { describe, expect, it } from "vitest";
import { classifyEnvironment } from "./environment";

describe("classifyEnvironment", () => {
  it.each([
    ["gke_acme_europe-west1_prod", "production", "PROD"],
    ["arn:aws:eks:eu-west-1:1234:cluster/PRD-core", "production", "PROD"],
    ["shop-live", "production", "LIVE"],
    ["acme-staging", "staging", "STAGE"],
    ["qa-cluster", "staging", "QA"],
    ["non-prod", "staging", "STAGE"],
    ["acme-non-prod-eu", "staging", "STAGE"],
    ["acmeNonProd", "staging", "STAGE"],
    ["nonprod2", "staging", "STAGE"],
    ["pre-prod", "staging", "STAGE"],
    ["preprod", "staging", "STAGE"],
    ["shop-pre", "staging", "STAGE"],
    ["uat", "staging", "STAGE"],
    ["nonprod-dev", "dev", "DEV"],
    ["prod-non-pci", "production", "PROD"],
    ["minikube", "local", "LOCAL"],
    ["kind-kind", "local", "LOCAL"],
    ["team-dev", "dev", "DEV"],
    ["prod2-eu", "production", "PROD"],
    ["acmeProd", "production", "PROD"],
    ["dev01", "dev", "DEV"],
    ["k3d-demo", "local", "LOCAL"],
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

  // "latest" contains "test", and "delivery" contains "live".
  it("matches tier names as whole words", () => {
    expect(classifyEnvironment("prod-latest").envType).toBe("production");
    expect(classifyEnvironment("delivery-eu").envType).toBe("default");
  });
});
