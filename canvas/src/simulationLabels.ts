import type { AssessmentEnvelope, ComponentLoad, Journey, JourneyFlowResult } from "./api";

// Plain words for answers the server already gave. Nothing here decides an outcome. An answer that is
// missing or not recognised reads as unknown, never as a success.
export type Tone = "ok" | "warn" | "bad" | "unknown";

export interface ResultLabel {
  text: string;
  tone: Tone;
  reason?: string;
}

export const DESIGN_CHANGED = "Design changed. Test again.";

const TRAFFIC = new Map<unknown, ResultLabel>([
  ["all_journeys_flow", { text: "Traffic still flows on every journey.", tone: "ok" }],
  // Also the answer when a journey only works through its fallback path; the reason says which.
  ["some_journeys_broken", { text: "The fault breaks or weakens some journeys.", tone: "warn" }],
  ["all_journeys_broken", { text: "The fault breaks every journey.", tone: "bad" }],
]);

export function trafficLabel(traffic: AssessmentEnvelope | null | undefined): ResultLabel {
  if (!traffic) return { text: "No traffic result: the server did not say whether journeys survive the fault.", tone: "unknown" };
  if (traffic.state !== "assessed") return { text: "Could not check whether traffic survives the fault.", tone: "unknown", reason: traffic.reason && uncheckedReason(traffic.reason) };
  const label = TRAFFIC.get(traffic.value) ?? { text: `Traffic result not recognised: ${String(traffic.value)}`, tone: "unknown" };
  return traffic.reason ? { ...label, reason: traffic.reason } : label;
}

// The structural verdict looks at which services are still joined up, not at whether traffic can use the
// connection. Show it only under the words "Connections only"; it is never a pass.
const CONNECTIONS = new Map<unknown, ResultLabel>([
  ["unaffected", { text: "No data store loses its connection.", tone: "unknown" }],
  ["degraded", { text: "Some data stores lose their connection.", tone: "warn" }],
  ["total_outage", { text: "No entry point is left, or every data store is cut off.", tone: "bad" }],
]);

export function connectionLabel(verdict: AssessmentEnvelope): ResultLabel {
  if (verdict.state !== "assessed") return { text: "Could not be checked.", tone: "unknown", reason: verdict.reason };
  return CONNECTIONS.get(verdict.value) ?? { text: `Result not recognised: ${String(verdict.value)}`, tone: "unknown" };
}

export interface DestinationGroups {
  connected: string[];
  lost: string[];
  neverConnected: string[];
  notChecked: string[];
  // Pairs with no status (an older server) or one this page does not know. "survives" alone is not shown as
  // surviving: before "status" existed it was also true for a store nothing was connected to.
  notReported: string[];
}

// Groups the server's (entry point, destination) pairs by destination: a destination is listed as connected
// while any entry point still reaches it, as lost only when none of the others may still reach it, and as
// never connected only when none ever did.
export function groupDestinations(journeys: Journey[] | null): DestinationGroups {
  const byTarget = new Map<string, Set<string>>();
  for (const j of journeys ?? []) {
    const statuses = byTarget.get(j.target) ?? new Set();
    byTarget.set(j.target, statuses.add(j.status ?? ""));
  }
  const groups: DestinationGroups = { connected: [], lost: [], neverConnected: [], notChecked: [], notReported: [] };
  for (const [target, statuses] of byTarget) {
    if (statuses.has("survives")) groups.connected.push(target);
    else if (statuses.has("not_assessable")) groups.notChecked.push(target);
    else if (statuses.has("lost")) groups.lost.push(target);
    else if (statuses.size === 1 && statuses.has("never_connected")) groups.neverConnected.push(target);
    else groups.notReported.push(target);
  }
  return groups;
}

// The server's one-line reason says "Blocked at ..." for every hop that was not allowed, sometimes inside a
// longer sentence. In an answer it could not decide that would be wrong, so it reads "stopped at", which is
// true either way. Nothing else in the reason changes.
export const uncheckedReason = (reason = "") => reason.replace(/\bBlocked at /g, "stopped at ");

// One flow's answer in words. Undecided is its own answer: neither a pass nor a block.
export function flowLabel(flow: JourneyFlowResult, labelForNode: (id: string) => string): ResultLabel {
  if (flow.Flows) return { text: "Flows end to end.", tone: "ok" };
  if (flow.NotAssessable) return { text: `Could not check: ${uncheckedReason(flow.BlockedReason) || `stopped at ${labelForNode(flow.BlockedAt)}`}`, tone: "unknown" };
  return { text: `Does not flow: ${flow.BlockedReason || `blocked at ${labelForNode(flow.BlockedAt)}`}`, tone: "bad" };
}

// What the server could not give for a component's load, or nothing when it gave a utilisation.
export function loadNote(load: ComponentLoad | undefined): string | undefined {
  if (!load || load.Utilization !== null) return undefined;
  return load.Capacity === null ? "Capacity unknown" : "Load could not be checked";
}

// The server's text names a component by its id. Swap in its name, but only where the id is a whole word: "app"
// must not change "app_node_rps" or "app.web". The word "internet" is left as it is written.
export function namesIn(text: string, labelForNode: (id: string) => string): string {
  return text.replace(/\w(?:[\w.-]*\w)?/g, (word) => word === "internet" ? word : labelForNode(word));
}
