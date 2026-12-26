import type { CheckedConnection, CheckedPath, CheckedPort, DerivedConnection, DesignTestResponse, HopStatus, JourneyFlowResult, JourneyHopFlow, NetworkAnswer } from "./api";
import { connectionWords, type ConnectionWords } from "./connectionWords";
import { namesIn, plainWords, splitReason, type Tone } from "./simulationLabels";
import { providerOf } from "./sourcePages";

// Words and order for the answers of POST /sessions/{id}/test. The server decided every one of them; this only puts
// them in plain sentences, in the drawing's names. What is not known is said to be not known.

type Names = (id: string) => string;

// Worst first, the order the server ranks them in.
export const WORST_FIRST: readonly HopStatus[] = ["not_supported", "no_documented_way", "blocked", "could_not_check", "makes_sense_network_not_checked", "works"];

const place = (status: HopStatus) => { const at = WORST_FIRST.indexOf(status); return at < 0 ? WORST_FIRST.indexOf("could_not_check") : at; };

// The same answers, with what is accepted now. Accepting changes no answer: a warning stays one.
export const withAccepted = (r: DesignTestResponse, drawn: Map<string, DerivedConnection>): DesignTestResponse =>
  ({ ...r, connections: r.connections.map((c) => drawn.has(c.edge_id) ? { ...c, accepted: drawn.get(c.edge_id)!.accepted } : c) });

// The server lists connections by edge, so equal answers keep that order.
export const worstFirst = (connections: CheckedConnection[]) => [...connections].sort((a, b) => place(a.status) - place(b.status));

// Where traffic is known to stop, as against where nobody knows.
const STOPS: readonly HopStatus[] = ["blocked", "no_documented_way", "not_supported"];

const NETWORK: Record<NetworkAnswer, ConnectionWords> = {
  open: { text: "Yes, open", tone: "ok" },
  blocked: connectionWords("blocked"),
  could_not_check: connectionWords("could_not_check"),
  not_reached: { text: "Not checked", tone: "neutral" },
};

export function networkWords(answer: string | undefined): ConnectionWords {
  return Object.hasOwn(NETWORK, answer ?? "") ? NETWORK[answer as NetworkAnswer] : connectionWords("could_not_check");
}

// An id at the start, of a service that is not on the drawing, stays as it is written.
const asSentence = (text: string) => {
  const t = text.trim();
  return t ? `${/^\w+[._]\w/.test(t) ? t[0] : t[0].toUpperCase()}${t.slice(1)}${/[.!?]$/.test(t) ? "" : "."}` : "";
};

// The server's own words as a sentence, in the names on the drawing.
export const serverText = (text: string, names: Names) => asSentence(plainWords(namesIn(text, names)));

// The server starts a reason with the answer and the place, which the page already shows.
const withoutPlace = (reason: string) => splitReason(reason).why;

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// "1 connection has no documented way." The first sentence says what is counted, the rest only count.
function countSentence(status: HopStatus, n: number, first: boolean, accepted: number): string {
  const what = (one: string, many: string) => first ? count(n, `connection ${one}`, `connections ${many}`) : count(n, one, many);
  switch (status) {
    case "not_supported": return `${what("is not supported", "are not supported")}.`;
    case "no_documented_way": return `${what("has no documented way", "have no documented way")}${!accepted ? "" : accepted === n ? " (accepted)" : ` (${accepted} accepted)`}.`;
    case "blocked": return `${what("is blocked", "are blocked")}.`;
    case "works": return `${what("works", "work")}.`;
    case "makes_sense_network_not_checked": return `${what("makes sense, but its network was not checked", "make sense, but their network was not checked")}.`;
    default: return `${what("couldn't be checked", "couldn't be checked")}.`;
  }
}

// Problems, then what works, then what is not known.
const HEADLINE_ORDER: readonly HopStatus[] = ["not_supported", "no_documented_way", "blocked", "works", "makes_sense_network_not_checked", "could_not_check"];

export interface Headline { text: string; tone: Tone }

export function headline(r: DesignTestResponse): Headline {
  const total = r.connections.length;
  if (r.status === "all_connections_work") return { text: total === 1 ? "The connection works." : `All ${total} connections work.`, tone: "ok" };
  const fallbacks = r.journey_fallbacks ?? [], described = [...r.journeys, ...fallbacks];
  const stops = described.filter((j) => !j.Flows && !j.NotAssessable), stopped = stops.length;
  const unsure = (fallback: boolean) => (j: JourneyFlowResult) => j.NotAssessable || !!lookupNote(r, j, fallback);
  const unknown = r.journeys.filter(unsure(false)).length + fallbacks.filter(unsure(true)).length;
  // A missing document is a warning. Red is for what the network or AWS refuses.
  const tone: Tone = r.status !== "problems_found" ? "unknown" : r.counts.blocked + r.counts.not_supported > 0 || stops.some((j) => journeyWords(j).tone === "bad") ? "bad" : "warn";
  if (total === 0) return { text: `No connection to test.${arrowsNotChecked(r)}`, tone };
  const accepted = r.connections.filter((c) => c.accepted).length;
  // An answer this page does not know is counted as not checked.
  const known = HEADLINE_ORDER.reduce((n, s) => n + (r.counts[s] ?? 0), 0);
  const counts = { ...r.counts, could_not_check: (r.counts.could_not_check ?? 0) + Math.max(0, total - known) };
  const parts = HEADLINE_ORDER.filter((s) => counts[s] > 0).map((s, i) => countSentence(s, counts[s], i === 0, accepted));

  // Only when the connections do not already say that something is wrong, or not known.
  const allWork = r.counts.works === total;
  if (stopped > 0) parts.push(`${count(stopped, "traffic path you described doesn't", "traffic paths you described don't")} get through.`);
  if (allWork && unknown > 0) parts.push(`${count(unknown, "traffic path you described", "traffic paths you described")} couldn't be checked.`);
  if (allWork && stopped + unknown === 0) {
    const paths = r.paths.filter((p) => p.stopped_at).length;
    if (paths > 0) parts.push(`${count(paths, "path", "paths")} couldn't be checked from start to end.`);
    else if (r.not_checked_as_traffic.length > 0) parts.push(arrowsNotChecked(r).trim());
    else parts.push("Not everything could be checked.");
  }
  return { text: parts.join(" "), tone };
}

function arrowsNotChecked(r: DesignTestResponse): string {
  const n = r.not_checked_as_traffic.length;
  return n === 0 ? "" : ` ${count(n, "arrow does not say", "arrows do not say")} that traffic flows.`;
}

// Why a connection has its answer, in one or two sentences. When the two services do not go together, or nobody knows
// whether they do, that is the reason; otherwise it is the network.
export function connectionReason(c: CheckedConnection, names: Names): string {
  const verdict = c.check?.verdict;
  if (c.check && verdict !== "possible" && (verdict !== "not_traffic" || c.network.step === "port")) return serverText(c.check.reason, names);
  if (openerIsMissing(c)) return "The network answer depends on what this connection is for, and the design does not say.";
  // The server asks for the port in a sentence of its own, with the provider's usual ones when it has them.
  if (portIsMissing(c)) return c.network.reason.startsWith("Which port?") ? serverText(c.network.reason, names) : "Preflight does not know which port this uses, so the network was not checked.";
  if (!c.check) return serverText(withoutPlace(c.reason), names);
  return serverText(c.network.reason, names);
}

// The one thing that is missing is the port, so the page can ask for it. A part of the network, like a transit gateway,
// has no port of its own to ask for.
export const portIsMissing = (c: CheckedConnection) => c.port?.source === "unknown" && c.network.step === "port" && c.check?.verdict !== "not_traffic";

// The connection can be used in more than one way, and they do not all get the same answer from the network.
export const openerIsMissing = (c: CheckedConnection) => c.network.step === "connection_opener";

// "5432, from the traffic path App to database" or "3306, AWS default, assumed".
export function portText(port: CheckedPort): string {
  if (!port.number) return "Not known";
  const number = `${port.number}${port.protocol === "udp" ? " (UDP)" : ""}`;
  if (port.source === "assumed") return `${number}, ${providerOf(port.evidence?.[0]?.url ?? "") ?? "documented"} default, assumed`;
  const from = /journey ("[^"]+")/.exec(port.provenance.reason ?? "")?.[1];
  return from ? `${number}, from the traffic path ${from.slice(1, -1)}` : number;
}

export const pathName = (nodes: string[], names: Names) => nodes.map((id) => names(id)).join(" → ");

// The connection a path stops at, when that connection has the same answer.
export const stopOf = (p: CheckedPath, connections: CheckedConnection[]) => p.stopped_at
  ? connections.find((c) => c.from === p.nodes[p.nodes.indexOf(p.stopped_at!) - 1] && c.to === p.stopped_at && c.status === p.status) : undefined;

// Where a path stops. The reason follows only when the connection it stops at does not already give it.
export function pathReason(p: CheckedPath, connections: CheckedConnection[], names: Names): string {
  if (!p.stopped_at) return "";
  const before = p.nodes[p.nodes.indexOf(p.stopped_at) - 1];
  const at = STOPS.includes(p.status) || !before ? `Stops at ${names(p.stopped_at)}.` : `Checked as far as ${names(before)}.`;
  return stopOf(p, connections) ? at : `${at} ${serverText(withoutPlace(p.reason ?? ""), names)}`.trim();
}

export function journeyReason(f: JourneyFlowResult, names: Names): string {
  if (f.Flows) return "";
  // The word next to it says whether traffic is stopped there or nobody knows.
  const { place, why } = splitReason(f.BlockedReason);
  const at = place ?? (f.NotAssessable && why ? undefined : f.BlockedAt);
  return asSentence(plainWords([at && `At ${names(at)}`, why && namesIn(why, names)].filter(Boolean).join(": ")));
}

// What the server says of a path that only gets as far as looking up a name. Nothing was sent, so it is no pass.
export const lookupNote = (r: DesignTestResponse, f: JourneyFlowResult, fallback: boolean): string | undefined =>
  f.Flows || f.Hops?.at(-1)?.Step === "name_lookup" ? r.journey_notes?.find((n) => n.journey_id === f.JourneyID && !!n.fallback === fallback)?.reason : undefined;

// A described traffic path has the words of the connections. What stops one is either that the two services do not go
// together, and then the server's answer about them says so, or the network.
export function journeyWords(f: JourneyFlowResult): ConnectionWords {
  if (f.Flows) return connectionWords("works");
  if (f.NotAssessable) return connectionWords("could_not_check");
  const pair = connectionWords(f.Hops?.find((h) => !h.Allowed && h.Reason === f.BlockedReason)?.Connection?.verdict);
  return pair.tone === "warn" || pair.tone === "bad" ? pair : connectionWords("blocked");
}

// A path as the replay plays it: one step for each connection, with the server's answer for it. The step the server
// says the path stops at has the path's own answer, and nothing after a known stop is played.
export function pathReplay(id: string, p: CheckedPath, connections: CheckedConnection[]): JourneyFlowResult {
  const hops: JourneyHopFlow[] = [];
  for (let i = 1; i < p.nodes.length; i++) {
    const [from, to] = [p.nodes[i - 1], p.nodes[i]];
    const drawn = connections.filter((c) => c.from === from && c.to === to);
    const c = worstFirst(drawn).at(-1);
    const here = p.stopped_at === to;
    if (!c && !here) continue; // a name is looked up there, and no traffic is sent to it
    const status = here ? p.status : c!.status;
    const passes = status === "works";
    hops.push({ From: from, To: to, GroupIndex: i, Allowed: passes, Reason: (here ? p.reason : c!.network.reason) ?? "",
      ...(passes || STOPS.includes(status) ? {} : { NotAssessable: true }),
      ...(c ? { Connection: c.check, Network: c.network.answer, NetworkReason: c.network.reason } : {}) });
    if (here && STOPS.includes(status)) break;
  }
  const passes = p.status === "works";
  return { JourneyID: id, Flows: passes, Hops: hops, ReachedByGroup: [], BlockedAt: p.stopped_at ?? "", BlockedReason: p.reason ?? "",
    ...(passes || STOPS.includes(p.status) ? {} : { NotAssessable: true }) };
}
