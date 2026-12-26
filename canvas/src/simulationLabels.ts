import type { AssessmentEnvelope, ComponentLoad, Journey, JourneyFlowResult, SimulateResponse } from "./api";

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

const TRAFFIC = new Map<unknown, ResultLabel>([
  ["all_journeys_flow", { text: "Every traffic path still gets through.", tone: "ok" }],
  // Also the answer when a journey only works through its fallback path; the reason says which.
  ["some_journeys_broken", { text: "The fault breaks or weakens some traffic paths.", tone: "warn" }],
  ["all_journeys_broken", { text: "The fault breaks every traffic path.", tone: "bad" }],
]);

export function trafficLabel(traffic: AssessmentEnvelope | null | undefined): ResultLabel {
  if (!traffic) return { text: "No answer: the server did not say whether traffic still gets through.", tone: "unknown" };
  if (traffic.state !== "assessed") return { text: "Couldn't check whether traffic still gets through.", tone: "unknown", reason: traffic.reason };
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

export const alreadyBlocked = (result: SimulateResponse) => result.baseline?.summary.state === "assessed" && result.baseline.summary.value === "some_declared_journeys_blocked";
// The one line that says what the fault does to traffic. The page also reads it out when a run ends.
export function faultHeadline(result: SimulateResponse): ResultLabel {
  // The already-blocked journeys are listed with their reasons, so this line does not repeat them.
  return alreadyBlocked(result) && result.traffic?.state !== "assessed"
    ? { text: "No answer for this fault: some traffic did not get through even before it.", tone: "unknown" }
    : trafficLabel(result.traffic);
}

export function connectionLabel(verdict: AssessmentEnvelope): ResultLabel {
  if (verdict.state !== "assessed") return { text: "Couldn't check.", tone: "unknown", reason: verdict.reason };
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

// The server starts a reason with its answer and the place: "Blocked at <component>: ", "No documented way to
// <component>: ", "Not supported: " or "Couldn't check <component>: ". An older one says "Could not be checked at".
const START = /^(Blocked at|No documented way to|Not supported|Couldn't check|Could not be checked at)(?: (.+?))?: ([\s\S]*)$/;
export function splitReason(reason = ""): { start?: string; place?: string; why: string } {
  const [, start, place, why] = START.exec(reason) ?? [];
  return { start, place, why: why ?? reason };
}

// Where a request stopped and why, in the drawing's names. When the server's line does not start with the place, it is
// `at`. An undecided request was not blocked: only the check stopped there, or its reason stands alone.
export function stopText(reason: string | undefined, at: string | undefined, unchecked: boolean | undefined, labelForNode: (id: string) => string): string {
  const { start, place, why } = splitReason(reason);
  if (unchecked && why && !place) return plainNames(why, labelForNode);
  const name = labelForNode(place ?? at ?? "");
  const stopped = unchecked ? `the check stopped at ${name}` : start === "No documented way to" ? `no documented way to ${name}` : start === "Not supported" ? "not supported" : `blocked at ${name}`;
  return `${stopped}${why ? `: ${plainNames(why, labelForNode)}` : ""}`;
}

// stopText at the start of a sentence. A reason that starts with a component's name is left as it is.
export const sentence = (text: string) => text.replace(/^(?:the check stopped at |blocked at |no documented way to |not supported:)/, (start) => start[0].toUpperCase() + start.slice(1));

// One flow's answer in words. Undecided is its own answer: neither a pass nor a block.
export function flowLabel(flow: JourneyFlowResult, labelForNode: (id: string) => string): ResultLabel {
  if (flow.Flows) return { text: "Works from end to end.", tone: "ok" };
  if (flow.NotAssessable) return { text: `Couldn't check: ${stopText(flow.BlockedReason, flow.BlockedAt, true, labelForNode)}`, tone: "unknown" };
  return { text: sentence(stopText(flow.BlockedReason, flow.BlockedAt, false, labelForNode)), tone: splitReason(flow.BlockedReason).start === "No documented way to" ? "warn" : "bad" };
}

// What the server could not give for a component's load, or nothing when it gave a utilisation.
export function loadNote(load: ComponentLoad | undefined): string | undefined {
  if (!load || load.Utilization !== null) return undefined;
  if (load.Capacity !== null) return "Load not known";
  // With no traffic known to arrive, the missing capacity may not be the only gap. The reason says what is.
  return load.OfferedRPS > 0 ? "Capacity not known" : "Load not known";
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

// The same names, and for what is gone from the drawing the name it had. A journey keeps its name under its id in
// quotes, the way the server writes it: its id can be the word a service or a sentence uses too.
export function namesKept(now: (id: string) => string, seen: Record<string, string>): (id: string) => string {
  return (id) => {
    const name = now(id);
    if (name !== id) return name;
    const bare = id.replace(/^"(.*)"$/, "$1");
    return seen[id] ? (bare === id ? seen[id] : `"${seen[id]}"`) : bare !== id && seen[bare] ? `"${seen[bare]}"` : id;
  };
}

// The server's text names a component by its id. Swap in its name, but only where the id is a whole word: "app"
// must not change "app_node_rps" or "app.web". The word "internet" is left as it is written, and so is an id that is an
// ordinary word where the sentence uses that word: "in a subnet".
const AFTER_ARTICLE = /(?:\b(?:an?|the|one|each|every|its|their|no|any|this|another|same)|'s) $/i;
export function namesIn(text: string, labelForNode: (id: string) => string): string {
  return text.replace(/"[^"]+"|\w(?:[\w./-]*\w)?/g, (word, at: number) => {
    if (word === "internet" || (/^[a-z]+$/.test(word) && AFTER_ARTICLE.test(text.slice(0, at)))) return word;
    const name = labelForNode(word);
    if (name !== word || !word.startsWith('"')) return name;
    // What else stands in quotes is somebody's own name for something. Only all of it can be an id.
    const id = word.slice(1, -1);
    return `"${labelForNode(id)}"`;
  });
}

// The server's sentences carry the date of a check. Only that date is rewritten: a name can hold one too.
export const plainDates = (text: string) => text.replace(/\(checked (\d{4}-\d\d-\d\d)\)/g, (_, date: string) => `(checked ${plainDate(date)})`);

export function plainDate(date: string): string {
  const parsed = new Date(date);
  return Number.isNaN(parsed.getTime()) ? date : parsed.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}

// The server says "journey" for what the workload form and the results call a traffic path. A name in quotes stays. What
// only the server's own data or its authors use is left out: a code in brackets, the number of a ticket or a decision. What
// it calls a component is a service on the screen, but not inside an id.
const EVERY_OF_ITS_KIND = /: declare one for this component, or "\w+"(?: or "\w+")* for every component of its kind/g;
export const plainWords = (text: string) => plainDates(text).replace(EVERY_OF_ITS_KIND, ". State it in the settings of the service, or in Traffic and limits for all of its kind").split(/("[^"]*")/).map((part) => part.startsWith('"') ? part
  : part.replace(/\bjourney's path\b/g, "traffic path").replace(/(?<![\w./-])(?:declared )?journey/g, "traffic path").replace(/(?<![\w./-])Journey/g, "Traffic path")
    .replace(/ \((?:[a-z]+(?:_[a-z]+)+|(?:PC|ADR)-\d+[^)]*)\)/g, "").replace(/ — cost_unknown(?:, never a default)?/g, "").replace(/\bcapacity_unknown: /g, "")
    .replace(/\brpo_seconds\b/g, "RPO").replace(/\brto_seconds\b/g, "RTO").replace(/\bworkload\.yaml\b/g, "Traffic and limits").replace(/\bNACLs\b/g, "network ACLs").replace(/ -> /g, " → ").replace(/\bin this fault\b/g, "in this failure")
    .replace(/(?<![\w./-]|system )([Cc])omponent(?=s?(?![\w/-]|\.\w))/g, (_, c: string) => (c === "C" ? "Service" : "service"))
    .replace(/\b(?:cache_node|load_balancer|instance)_(?:type|class)\b/g, (field) => field.replaceAll("_", " "))
    .replace(/\b(\d+) (\w+)\(s\)/g, (_, n: string, what: string) => `${n} ${what}${n === "1" ? "" : "s"}`)).join("");

// A sentence of the server for the screen. The names come last: a service may be called "Journey component".
export const plainNames = (text: string, labelForNode: (id: string) => string) => namesIn(plainWords(text), labelForNode);
