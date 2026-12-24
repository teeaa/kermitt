export type EnvironmentType = "production" | "staging" | "dev" | "local" | "default";

export interface EnvironmentInfo {
  isProd: boolean;
  envType: EnvironmentType;
  badgeLabel: string | null;
  badgeStyle: string;
}

// Matches whole words only, so "latest" is not "test" and "delivery" is not "live".
// Anything but a letter ends a word, so "prod2" and "eu_prod" still match.
const words = (alternatives: string) => new RegExp(`(?:^|[^a-z])(?:${alternatives})(?![a-z])`);

const PROD_REGEX = words("prod|production|live|main|prd");
const NOT_PROD = "(?:non|pre)[-_. ]?(?:prod|production|prd|live)"; // "non" alone is not enough: "prod-non-pci"
const NON_PROD_QUALIFIERS = words(
  `test|testing|qa|uat|dev|development|staging|stage|local|localhost|mock|sandbox|demo|${NOT_PROD}`
);
const STAGING_REGEX = words("staging|stage|qa|uat|pre|preprod|preproduction");
const NOT_PROD_REGEX = words(NOT_PROD);
const LOCAL_REGEX = words("local|localhost|kind|minikube|k3d|docker-desktop");
const DEV_REGEX = words("dev|development|test|testing");
const LIVE_REGEX = words("live");
const QA_REGEX = words("qa");

/**
 * Classifies a Kubernetes context name into an environment tier (Production, Staging, Dev, Local, Default)
 * and returns the label and colours of its badge.
 */
export function classifyEnvironment(contextName: string): EnvironmentInfo {
  if (!contextName) {
    return {
      isProd: false,
      envType: "default",
      badgeLabel: null,
      badgeStyle: "",
    };
  }

  const cleanName = contextName
    .trim()
    .replace(/([a-z])([A-Z])/g, "$1-$2") // "acmeProd" -> "acme-Prod"
    .toLowerCase();

  // Check if context name matches production patterns
  const matchesProd = PROD_REGEX.test(cleanName);
  const hasNonProdQualifier = NON_PROD_QUALIFIERS.test(cleanName);

  // If it contains "prod" or "live", ensure it's not explicitly qualified like "prod-test", "test-prod", "dev-prod"
  const isProd = matchesProd && !hasNonProdQualifier;

  if (isProd) {
    const isLive = LIVE_REGEX.test(cleanName);
    return {
      isProd: true,
      envType: "production",
      badgeLabel: isLive ? "LIVE" : "PROD",
      badgeStyle: "bg-[#b4163f] text-white",
    };
  }

  // Check non-production tiers
  const isLocal = LOCAL_REGEX.test(cleanName);
  const isDev = DEV_REGEX.test(cleanName);
  // "nonprod" only says what it is not, so in "nonprod-dev" the other word decides
  if (STAGING_REGEX.test(cleanName) || (NOT_PROD_REGEX.test(cleanName) && !isLocal && !isDev)) {
    const isQa = QA_REGEX.test(cleanName);
    return {
      isProd: false,
      envType: "staging",
      badgeLabel: isQa ? "QA" : "STAGE",
      badgeStyle: "bg-amber-950 text-amber-400",
    };
  }

  if (isLocal) {
    return {
      isProd: false,
      envType: "local",
      badgeLabel: "LOCAL",
      badgeStyle: "bg-cyan-950 text-cyan-400",
    };
  }

  if (isDev) {
    return {
      isProd: false,
      envType: "dev",
      badgeLabel: "DEV",
      badgeStyle: "bg-emerald-950 text-emerald-400",
    };
  }

  return {
    isProd: false,
    envType: "default",
    badgeLabel: null,
    badgeStyle: "",
  };
}
