import type { CheckedConnection, DesignFix, DesignProblem, DesignTestResponse, HopStatus, JourneyFlowResult, MissingSetting } from "./api";
import { connectionWords, type ConnectionWords } from "./connectionWords";
import { connectionReason, endsOf, joins, journeyWords, serverText, worstFirst } from "./designTest";
import { splitReason, type Tone } from "./simulationLabels";
import type { DeclaredJourney } from "./workloadTypes";

// What there is to do after a test, one line for each thing, the most important first. The server found every one of
// them and worked out every repair; this puts them in order, each once, with the one button that puts it right.

type Names = (id: string) => string;

export type Repair =
  // The server's own repair.
  | { kind: "fix"; fix: DesignFix }
  // Only a person knows the answer, and it can be given in the line itself.
  | { kind: "port"; connections: CheckedConnection[]; suggested?: number }
  | { kind: "setting"; node: string; setting: MissingSetting }
  // It is put right somewhere else: in the settings of a part, on an arrow, or in the described traffic.
  | { kind: "part"; id: string }
  | { kind: "arrow"; id: string }
  | { kind: "traffic" };

export interface ToFix {
  id: string;
  tone: Tone;
  title: string;
  why: string;
  button: string;
  repair: Repair;
  // The arrows it is about.
  arrows: string[];
  problem?: DesignProblem;
}

// The gaps a person can close. For the rest nothing in the design would change the answer.
const undecided = (c: CheckedConnection) => connectionWords(c.status).tone === "unknown";
const open = (c: CheckedConnection) => undecided(c) && !!c.gap && c.gap.kind !== "preflight";

// One short word for an arrow. The reason is in the panel.
export const NOT_CHECKED: ConnectionWords = { text: "Not checked", tone: "unknown" };
const SHORT: Partial<Record<ConnectionWords["tone"], string>> = { warn: "Undocumented", unknown: NOT_CHECKED.text };
export function shortWords(c: CheckedConnection): ConnectionWords {
  if (open(c)) return { text: "To fix", tone: "warn" };
  const words = connectionWords(c.status);
  return { ...words, text: c.accepted && words.tone === "warn" ? "Accepted" : SHORT[words.tone] ?? words.text };
}

// Two arrows that are about one call: at least one of them is drawn to a private endpoint, or from it.
const sameCall = (a: CheckedConnection, b: CheckedConnection) => !!(a.call ?? b.call) && endsOf(a).from === endsOf(b).from && endsOf(a).to === endsOf(b).to;

const asks = (setting: string) => /^[a-z]/i.test(setting) ? setting.charAt(0).toLowerCase() + setting.slice(1) : setting;

export function toFix(r: DesignTestResponse, names: Names, journeys: DeclaredJourney[] = []): ToFix[] {
  const problems = (r.problems ?? []).filter((p) => p.level === "must_fix");
  const rows: ToFix[] = problems.map((p) => {
    const [fix] = p.fixes;
    return { id: `problem-${p.id}`, tone: "bad", title: serverText(p.title, names).replace(/\.$/, ""), why: serverText(p.why, names), arrows: p.arrows, problem: p,
      ...(fix ? { button: fix.label, repair: { kind: "fix", fix } } : { button: `Open ${names(p.about[0])}`, repair: { kind: "part", id: p.about[0] } }) };
  });
  // An arrow whose problem is in the list already is not in it twice.
  const said = new Set(problems.flatMap((p) => p.arrows));
  const left = worstFirst(r.connections).filter((c) => !said.has(c.edge_id) && !c.accepted);
  const refusals: ToFix[] = [];
  for (const c of left) {
    // A call that is drawn as several arrows is one thing to fix.
    const same = left.find((o) => o.status === c.status && sameCall(o, c));
    const row = same !== c && same && refusals.find((r) => r.arrows.includes(same.edge_id));
    if (row) row.arrows.push(c.edge_id); else refusals.push(...refused(c, names));
  }
  rows.push(...refusals.filter((row) => row.tone === "bad"), ...refusals.filter((row) => row.tone !== "bad"));

  // A question is asked once, for all the arrows its answer decides.
  const asked = new Map<string, ToFix>();
  for (const c of left.filter(open)) {
    for (const row of questions(c, names)) {
      const same = asked.get(row.id);
      if (!same) asked.set(row.id, row);
      else {
        same.arrows.push(c.edge_id);
        if (same.repair.kind === "port" && !same.repair.connections.some((o) => sameCall(o, c))) same.repair.connections.push(c);
      }
    }
  }
  const order: Repair["kind"][] = ["part", "setting", "port", "arrow"];
  rows.push(...[...asked.values()].sort((a, b) => order.indexOf(a.repair.kind) - order.indexOf(b.repair.kind)));

  // A described path that stops for a reason of its own, such as its port. When an arrow on the way says it already, that
  // is enough.
  const listed = new Set(rows.flatMap((row) => row.arrows)), stops = (flow: JourneyFlowResult) => !flow.Flows && !flow.NotAssessable;
  const add = (flow: JourneyFlowResult, fallback: boolean) => {
    const journey = journeys.find((j) => j.id === flow.JourneyID), path = (fallback ? journey?.fallback?.path : journey?.path) ?? [];
    if (r.connections.some((c) => (listed.has(c.edge_id) || c.accepted) && path.some((step, i) => i > 0 && joins(c, path[i - 1], step)))) return;
    const { place, why } = splitReason(flow.BlockedReason);
    rows.push({ id: `path-${flow.JourneyID}${fallback ? "-fallback" : ""}`, tone: journeyWords(flow).tone as Tone, title: `${journey?.name || "A traffic path"}${fallback ? ", its fallback," : ""} stops at ${names(place ?? flow.BlockedAt)}`,
      why: serverText(why, names), button: "Change this path", repair: { kind: "traffic" }, arrows: [] });
  };
  r.journeys.filter(stops).forEach((flow) => add(flow, false));
  r.journey_fallbacks?.filter(stops).forEach((flow) => add(flow, true));
  return rows;
}

const REFUSED = new Map<HopStatus, string>([["not_supported", "is not supported"], ["blocked", "is blocked"], ["no_documented_way", "is undocumented"]]);

function refused(c: CheckedConnection, names: Names): ToFix[] {
  const says = REFUSED.get(c.status);
  if (!says) return [];
  const inNetwork = c.network.answer === "blocked", at = c.network.at ?? c.to, { from, to } = endsOf(c);
  return [{ id: `arrow-${c.edge_id}`, tone: connectionWords(c.status).tone as Tone, title: `${names(from)} → ${names(to)} ${says}`, arrows: [c.edge_id],
    why: [connectionReason(c, names), c.check?.fix && serverText(c.check.fix, names)].filter(Boolean).join(" "),
    ...(inNetwork ? { button: `Open ${names(at)}`, repair: { kind: "part", id: at } } : { button: "Change this arrow", repair: { kind: "arrow", id: c.edge_id } }) }];
}

function questions(c: CheckedConnection, names: Names): ToFix[] {
  const gap = c.gap!, why = serverText(gap.reason, names), [first = c.to] = gap.about, { from, to } = endsOf(c);
  const row = (id: string, title: string, button: string, repair: Repair, because = why): ToFix => ({ id, tone: "warn", title, why: because, button, repair, arrows: [c.edge_id] });
  switch (gap.kind) {
    case "place":
      return gap.about.map((id) => row(`place-${id}`, `${names(id)} is in no subnet`, `Put ${names(id)} in a subnet`, { kind: "part", id }, "Which way its traffic goes depends on where it stands."));
    case "setting": {
      const missing = [...c.check?.missing_settings ?? [], ...c.port?.missing_settings ?? []];
      if (missing.length > 0) return missing.map((setting) => {
        const node = setting.end === "source" ? from : to;
        return row(`setting-${node}-${setting.key}`, `Which ${asks(setting.label)} does ${names(node)} use?`, "Use this", { kind: "setting", node, setting });
      });
      break;
    }
    case "port": {
      const likely = c.port?.suggestions?.[0], usual = likely?.provenance.reason;
      return [row(`port-${first}`, `Which port does ${names(first)} use?`, "Use this port", { kind: "port", connections: [c], suggested: likely?.number }, usual ? serverText(usual, names) : why)];
    }
    case "purpose":
      return [row(`purpose-${c.call ? `${from}-${to}` : c.edge_id}`, `What is ${names(from)} → ${names(to)} for?`, "Say what it is for", { kind: "arrow", id: c.edge_id })];
  }
  return [row(`look-${first}-${gap.reason}`, `${names(first)} needs a look`, `Open ${names(first)}`, { kind: "part", id: first })];
}

export interface NotCheckable { reason: string; connections: CheckedConnection[] }

// What Preflight can't check, once for each reason. That is no fault of the design.
export function notCheckable(r: DesignTestResponse, names: Names): NotCheckable[] {
  const by = new Map<string, NotCheckable>();
  for (const c of r.connections.filter((c) => undecided(c) && !open(c))) {
    const reason = c.gap ? serverText(c.gap.reason, names) : connectionReason(c, names);
    const group = by.get(reason) ?? { reason, connections: [] };
    group.connections.push(c);
    by.set(reason, group);
  }
  return [...by.values()].sort((a, b) => b.connections.length - a.connections.length);
}

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

export interface Outcome { text: string; tone: Tone }

// The one sentence at the top. It is green only when the server says that everything works.
export function outcome(r: DesignTestResponse, rows: ToFix[]): Outcome {
  if (rows.length > 0) return { text: count(rows.length, "thing to fix", "things to fix"), tone: rows.some((row) => row.tone === "bad") ? "bad" : "warn" };
  if (r.connections.length === 0) return { text: r.not_checked_as_traffic.length > 0 ? "No arrow carries traffic yet" : "Nothing is connected yet", tone: "unknown" };
  if (r.status === "all_connections_work") return { text: "Everything works", tone: "ok" };
  const accepted = r.connections.filter((c) => c.accepted).length;
  if (accepted > 0) return { text: `Works, with ${count(accepted, "warning", "warnings")} you accepted`, tone: "warn" };
  if (r.status === "problems_found") return { text: "Something in this design does not work", tone: "bad" };
  return r.counts.works > 0 ? { text: "Works, as far as Preflight can check", tone: "unknown" } : { text: "Preflight can't check this design yet", tone: "unknown" };
}
