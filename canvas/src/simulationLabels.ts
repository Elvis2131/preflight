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
export const SCENARIO_CHANGED = "This scenario has changed since it was run. Run it again.";
export const SCENARIO_DELETED = "This scenario has been deleted.";
export const RATES_ADD_UP = "Where journeys share a component, their peak rates add up. A peak rate of 0 means the journey's traffic is already counted in another journey.";

const TRAFFIC = new Map<unknown, ResultLabel>([
  ["all_journeys_flow", { text: "Traffic still flows on every journey.", tone: "ok" }],
  // Also the answer when a journey only works through its fallback path; the reason says which.
  ["some_journeys_broken", { text: "The fault breaks or weakens some journeys.", tone: "warn" }],
  ["all_journeys_broken", { text: "The fault breaks every journey.", tone: "bad" }],
]);

export function trafficLabel(traffic: AssessmentEnvelope | null | undefined): ResultLabel {
  if (!traffic) return { text: "No traffic result: the server did not say whether journeys survive the fault.", tone: "unknown" };
  if (traffic.state !== "assessed") return { text: "Could not check whether traffic survives the fault.", tone: "unknown", reason: traffic.reason };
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

// Where a request stopped and why, in the drawing's names. The server's line starts with the place, "Blocked at
// <component>: " or "Could not be checked at <component>: "; when it does not, the place is `at`. An undecided
// request was not blocked, so it reads "stopped at", or gives its reason alone.
export function stopText(reason: string | undefined, at: string | undefined, unchecked: boolean | undefined, labelForNode: (id: string) => string): string {
  const [, place, why] = /^(?:Blocked|Could not be checked) at (.+?): ([\s\S]*)$/.exec(reason ?? "") ?? [undefined, undefined, reason];
  if (unchecked && why && !place) return namesIn(why, labelForNode);
  return `${unchecked ? "stopped" : "blocked"} at ${labelForNode(place ?? at ?? "")}${why ? `: ${namesIn(why, labelForNode)}` : ""}`;
}

// stopText at the start of a sentence. A reason that starts with a component's name is left as it is.
export const sentence = (text: string) => text.replace(/^(?:stopped|blocked) at /, (start) => start[0].toUpperCase() + start.slice(1));

// One flow's answer in words. Undecided is its own answer: neither a pass nor a block.
export function flowLabel(flow: JourneyFlowResult, labelForNode: (id: string) => string): ResultLabel {
  if (flow.Flows) return { text: "Flows end to end.", tone: "ok" };
  if (flow.NotAssessable) return { text: `Could not check: ${stopText(flow.BlockedReason, flow.BlockedAt, true, labelForNode)}`, tone: "unknown" };
  return { text: `Does not flow: ${stopText(flow.BlockedReason, flow.BlockedAt, false, labelForNode)}`, tone: "bad" };
}

// What the server could not give for a component's load, or nothing when it gave a utilisation.
export function loadNote(load: ComponentLoad | undefined): string | undefined {
  if (!load || load.Utilization !== null) return undefined;
  if (load.Capacity !== null) return "Load could not be checked";
  // With no traffic known to arrive, the missing capacity may not be the only gap. The reason says what is.
  return load.OfferedRPS > 0 ? "Capacity unknown" : "Utilization could not be checked";
}

// The names on the drawing, looked up by component id. The server's text writes a journey's id in quotes, because
// it may be an ordinary word ("data"), so only an id in quotes is looked up among the journeys.
export function drawingNames(nodes: { id: string; data: { label?: string } }[], journeys: { id: string; name?: string }[]): (id: string) => string {
  return (id) => {
    if (id === "internet") return "Internet clients";
    const journey = id.startsWith('"') ? journeys.find((j) => `"${j.id}"` === id)?.name : undefined;
    return journey ? `"${journey}"` : nodes.find((n) => n.id === id)?.data.label || id;
  };
}

// The server's text names a component by its id. Swap in its name, but only where the id is a whole word: "app"
// must not change "app_node_rps" or "app.web". The word "internet" is left as it is written.
export function namesIn(text: string, labelForNode: (id: string) => string): string {
  return text.replace(/"[^"]+"|\w(?:[\w.-]*\w)?/g, (word) => {
    if (word === "internet") return word;
    const name = labelForNode(word);
    return name === word && word.startsWith('"') ? `"${namesIn(word.slice(1, -1), labelForNode)}"` : name;
  });
}
