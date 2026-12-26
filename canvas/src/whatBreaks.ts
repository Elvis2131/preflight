import type { Fault, SimulateResponse } from "./api";
import { groupDestinations, namesIn, plainNames, splitReason, type Tone } from "./simulationLabels";

// What a failure does, in one sentence, and what still works. The server worked out every part of it: which connections
// and paths go on, what is cut off, and how the design as a whole comes out of it. This puts it in an order to read.

type Names = (id: string) => string;

// Some connections or paths, by name, and the one reason they share. about is the parts that the reason names, by id.
export interface Because { why: string; arrows: string[]; about: string[] }

export interface FaultAnswer {
  head: { text: string; tone: Tone };
  // What still works, or "" when there is nothing certain to say about it.
  line: string;
  stops: Because[];
  keeps: string[];
  // They did not work before the failure either.
  before: string[];
  unknown: Because[];
}

const list = (words: string[], last: string) => words.length < 2 ? words.join("") : `${words.slice(0, -1).join(", ")} ${last} ${words.at(-1)}`;

// A reason of the server as a sentence that names the place, once.
function because(reason: string | undefined, names: Names): string {
  const { place, why } = splitReason(reason), says = plainNames(why, names).replace(/\.$/, "");
  const line = !place || says.includes(names(place)) ? says : /^it /.test(why) ? `${names(place)}${says.slice(2)}` : `${names(place)}: ${says}`;
  return line && `${line[0].toUpperCase()}${line.slice(1)}.`;
}

function partsIn(reason: string | undefined, names: Names): string[] {
  const found = new Set<string>();
  namesIn(reason ?? "", (word) => { if (names(word) !== word) found.add(word); return word; });
  return [...found];
}

function grouped(items: { name: string; reason?: string }[], names: Names): Because[] {
  const groups = new Map<string, Because>();
  for (const { name, reason } of items) {
    const why = because(reason, names), group = groups.get(why) ?? { why, arrows: [], about: partsIn(reason, names) };
    group.arrows.push(name);
    groups.set(why, group);
  }
  return [...groups.values()];
}

export function faultAnswer(r: SimulateResponse, faults: Fault[], names: Names, journeyName: Names): FaultAnswer {
  const arrows = (r.connections ?? []).map((c) => ({ ...c, name: `${names(c.from)} → ${names(c.to)}` }));
  const paths = (r.baseline?.journeys ?? []).map((j) => ({ ...j, name: journeyName(j.journey_id) }));
  const keeps = arrows.filter((c) => c.status === "flows_before_and_after").map((c) => c.name);
  const blocked = (all: { name: string; status: string }[]) => all.filter((x) => x.status === "already_blocked").map((x) => x.name);
  // A described path says more than its arrows only when they all go on: its own port, or what it goes through.
  const before = blocked(arrows).length > 0 ? blocked(arrows) : blocked(paths);
  const stopped = arrows.filter((c) => c.status === "broken_by_fault");
  const stoppedPaths = stopped.length > 0 ? [] : paths.filter((j) => j.status === "broken_by_fault");
  const unsure = arrows.filter((c) => c.status === "not_assessable");
  const undecided = unsure.length > 0 ? unsure : paths.filter((j) => j.status === "not_assessable").map((j) => ({ name: j.name, reason: j.after_fault_reason ?? j.baseline_reason }));
  const weaker = paths.filter((j) => j.status === "degraded_by_fault").map((j) => j.name);

  const verdict = r.verdict.state === "assessed" ? r.verdict.value : null;
  const unknown = verdict === null ? [{ why: because(r.verdict.reason, names), arrows: undecided.map((c) => c.name), about: partsIn(r.verdict.reason, names) }] : grouped(undecided, names);
  // Asked for a service, nobody wants to hear that nothing reaches that service.
  const lost = new Set(faults.map((f) => f.target));
  const cut = [...new Set([...r.severed_paths ?? [], ...groupDestinations(r.journeys).lost])].filter((id) => !lost.has(id));

  const head = ((): FaultAnswer["head"] => {
    if (verdict === "total_outage") return { text: keeps.length + unknown.length === 0 ? "Everything stops" : "The design stops working", tone: "bad" };
    if (stopped.length + stoppedPaths.length > 0 || verdict === "degraded") return { text: "Part of the design stops", tone: "warn" };
    if (weaker.length > 0) return { text: "It still works, on a fallback path", tone: "warn" };
    if (keeps.length === 0 && before.length > 0 && unknown.length === 0) return { text: "Nothing worked before this failure either", tone: "warn" };
    if (keeps.length === 0) return { text: "Preflight can't say what this failure does yet", tone: "unknown" };
    if (unknown.length > 0) return { text: "Nothing stops, as far as Preflight can check", tone: "unknown" };
    if (before.length > 0) return { text: "What worked before still works", tone: "unknown" };
    return { text: "Everything still works", tone: "ok" };
  })();

  const says: string[] = [];
  const nothingLeft = head.tone === "bad" && keeps.length + unknown.length === 0;
  if (cut.length > 0 && !nothingLeft) says.push(`Nothing from outside reaches ${list(cut.map(names), "or")} any more.`);
  if (keeps.length > 0) {
    const which = keeps.length < 3 ? list(keeps, "and") : keeps.length === arrows.length ? `All ${keeps.length} connections` : `${keeps.length} of ${arrows.length} connections`;
    says.push(`${head.tone === "bad" ? "Only " : ""}${which} still work${keeps.length === 1 ? "s" : ""}.`);
  } else if (nothingLeft) says.push("No connection is left.");
  if (weaker.length > 0) says.push(`${list(weaker, "and")} get${weaker.length === 1 ? "s" : ""} through on ${weaker.length === 1 ? "its" : "their"} fallback path.`);
  if (head.tone === "ok" && r.capacity.state !== "assessed") says.push("Whether what is left can carry the load is not known.");

  return { head, line: says.join(" "), keeps, before, unknown,
    stops: grouped([...stopped, ...stoppedPaths.map((j) => ({ name: j.name, reason: j.after_fault_reason }))], names) };
}
