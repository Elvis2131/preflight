// Wording and small checks for live journey runs (PC-172). The server decides every status and
// every comparison; this only phrases them and catches slips before a request is sent.
import type { HopComparison, LiveHop, LiveRequest } from "./api";

export const HOP_STATUS_LABEL: Record<LiveHop["status"], string> = {
  passed: "Passed",
  failed: "Failed",
  cant_test_locally: "Can't test locally",
};

export const VERDICT_LABEL: Record<HopComparison["verdict"], string> = {
  agree: "Design and running app agree",
  mismatch: "Disagreement",
  not_compared: "Not compared",
};

export function staticLabel(h: HopComparison): string {
  if (!h.static.evaluated) return "Not evaluated";
  if (h.static.notAssessable) return "Could not be decided";
  return h.static.allowed ? "Flows" : "Blocked";
}

export function timing(ms: number | undefined): string {
  return ms === undefined ? "" : `${ms} ms`;
}

const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"];
export { METHODS };

// requestHint says what is wrong with a request, if something obviously is. The server decides.
export function requestHint(r: { method: string; path: string; port: string }): string {
  if (!METHODS.includes(r.method)) return "Pick a method.";
  if (!r.path.startsWith("/")) return "The path starts with /, like /orders.";
  if (/\s/.test(r.path)) return "The path cannot contain spaces.";
  const port = Number(r.port);
  if (!Number.isInteger(port) || port < 1 || port > 65535) return "The port is the one your app listens on inside its container, like 8080.";
  return "";
}

export function toRequest(r: { method: string; path: string; body: string; port: string }): LiveRequest {
  return { method: r.method, path: r.path, port: Number(r.port), ...(r.body.trim() ? { body: r.body } : {}) };
}
