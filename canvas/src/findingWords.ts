import { connectionWords, type ConnectionTone, type ConnectionWords } from "./connectionWords";
import { namesIn, plainNames } from "./simulationLabels";

// The words for what the server found about a whole design: the rules it checked, the failures it tried, and how a
// version differs from the one before. The server's own codes and ids stay in Details.

type Names = (id: string) => string;

export interface NamedFinding { id: string; title: string; dimensions?: { affected_components?: unknown } }

// The finding's title in the drawing's names. A rule that is checked for each service has one title for all of them, so
// the one service it is about is added.
const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);
export function findingName(id: string, findings: NamedFinding[], names: Names): string {
  const finding = findings.find((f) => f.id === id);
  if (!finding) return capital(id.replace(/^finding\./, "").replace(/[._-]+/g, " "));
  // A title can give the two names and then the two ids, which are the same names here.
  const title = capital(plainNames(finding.title, names).replace(/^(.*: )?(.+) \(\2\)$/, "$1$2")), about = finding.dimensions?.affected_components;
  const only = Array.isArray(about) && about.length === 1 ? names(String(about[0])) : "";
  return only && !title.includes(only) ? `${title}: ${only}` : title;
}

// The findings of the versions before this one, the newest first. A change can be about a check that is gone.
export const earlierFindings = (versions: { version_number: number; findings?: NamedFinding[] }[], version: number): NamedFinding[] =>
  versions.filter((v) => v.version_number < version).sort((a, b) => b.version_number - a.version_number).flatMap((v) => v.findings ?? []);

// What a language model wrote, with the names of the components and of the findings it mentions.
export const narrativeWords = (text: string, names: Names, nameOfFinding: Names) => namesIn(text, (id) => id.startsWith("finding.") ? nameOfFinding(id) : names(id));

const STATUS = new Map<string, ConnectionWords>([
  ["satisfied", { text: "Met", tone: "ok" }],
  ["partial", { text: "Partly met", tone: "warn" }],
  ["unsatisfied", { text: "Not met", tone: "bad" }],
  ["applicable", { text: "Applies", tone: "neutral" }],
  ["trade_off", { text: "Missed, but only nice to have", tone: "warn" }],
  ["accepted", { text: "Warning accepted", tone: "warn" }],
]);

// A status is one of the words above, an answer about a connection, or a sentence of the server's own.
export function statusWords(status: string, names: Names): ConnectionWords {
  return STATUS.get(status) ?? (/^[a-z]+(?:_[a-z]+)*$/.test(status) ? connectionWords(status) : { text: plainNames(status, names), tone: "neutral" });
}

// Why an answer in red or amber is what it is, as the server says it. Without it the reader has to guess what to do.
export function whyNotMet(f: { outcome: { state: string; value?: unknown }; dimensions?: Record<string, unknown>; evidence?: { description: string }[] }, names: Names): string {
  const { tone } = statusWords(String(f.outcome.value ?? f.outcome.state), names);
  const why = f.dimensions?.gap ?? f.evidence?.[0]?.description;
  return (tone === "bad" || tone === "warn") && typeof why === "string" ? plainNames(why, names) : "";
}

const CHANGE = new Map<string, { text: string; tone: ConnectionTone }>([
  ["improvement", { text: "Better", tone: "ok" }],
  ["resolved_risk", { text: "Risk gone", tone: "ok" }],
  ["regression", { text: "Worse", tone: "bad" }],
  ["new_risk", { text: "New risk", tone: "bad" }],
  ["unchanged", { text: "No change", tone: "neutral" }],
]);
const NOT_COMPARED = { text: "Can't be compared", tone: "unknown" as const };

// The server ranks a change only when one answer is better than the other. Two answers that read the same need no word.
export const nothingToSay = (d: { kind: string; old_status?: string; new_status?: string }) => !CHANGE.has(d.kind) && d.old_status === d.new_status;

// How a finding changed since the version before, as the server classified it. One it could not rank is not called a change.
export const changeWords = (kind: string) => CHANGE.get(kind) ?? NOT_COMPARED;
