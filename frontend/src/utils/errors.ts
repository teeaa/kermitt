/** Causes a user can act on, by the Go/Kubernetes text that reveals them. Sign-in comes first: its failures can wrap network ones. */
const CAUSES: [RegExp, string][] = [
  [/authentication is already in progress/i, "Finish signing in in your browser, then refresh."],
  [/authentication is paused/i, "Sign-in is paused. Bring Kermitt to the front and refresh to try again."],
  [
    /getting credentials|\bUnauthorized\b|must be logged in/,
    "Signing in to the cluster failed. Your session may have expired, or the sign-in tool set in your kubeconfig isn't working.",
  ],
  [
    /context deadline exceeded|i\/o timeout|Client\.Timeout|TLS handshake timeout/,
    "The cluster didn't respond in time. Check that it's running and that your network or VPN is connected.",
  ],
  [
    /connection refused|connection reset|no route to host|network is unreachable|host is down/,
    "Can't reach the cluster. Check that it's running and that your network or VPN is connected.",
  ],
  [/no such host/, "The cluster's address couldn't be found. Check your network or VPN, and the server address in your kubeconfig."],
  [/x509:/, "The cluster's certificate isn't trusted or has expired. Check the certificate settings in your kubeconfig."],
];

// The cluster answered, and is reporting a problem of its own with a webhook or a node
const REPORTED_BY_CLUSTER = /Internal error occurred|:10250\//;

/** Replaces a well-known technical error with a plain explanation; anything else is returned as it is. */
export function explainError(raw: string): string {
  if (REPORTED_BY_CLUSTER.test(raw)) return raw;
  return CAUSES.find(([pattern]) => pattern.test(raw))?.[1] ?? raw;
}

/**
 * Turns a failed backend call into an error whose message can be shown to the user.
 * Wails flattens a Go AppError to "[CODE] message: details"; the original text stays in `details`.
 */
export function toUserError(err: any): Error & { code: string; details: string } {
  const text: string = typeof err === "string" ? err : err?.message || String(err);
  const [, code = "", details = text] = /^\[([A-Z_]+)\] ([\s\S]*)$/.exec(text) ?? [];
  return Object.assign(new Error(explainError(details)), { code, details });
}
