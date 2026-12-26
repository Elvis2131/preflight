import { EDGE_TYPE_LABELS, type EdgeType } from "./goldenVocabulary";
import type { ConnectionCheck, ConnectionOption, ConnectionOpener } from "./api";
import type { ConnectionPurpose } from "./types";

// What an arrow can mean, in the words of the connection card. The server says which meanings exist, what each one's
// answer is and which come first; this only names them and folds the ones that read the same into one choice.

export interface ArrowMeaning {
  edge_type: EdgeType;
  purpose?: ConnectionPurpose;
}

export type OfferedMeaning = ArrowMeaning & Partial<Omit<ConnectionOption, keyof ArrowMeaning>>;

export interface ConnectionChoice {
  key: string;
  title: string;
  option: OfferedMeaning;
}

export interface ConnectionChoices {
  suggested: ConnectionChoice[]; // what the server recommends
  others: ConnectionChoice[];
  sameAgain: ConnectionChoice[]; // another way to draw one of the above
}

const PURPOSES: Record<ConnectionPurpose, string> = {
  request: "Requests",
  event: "Events or messages",
  log_or_export: "Logs or exports",
  replication: "Copies of the data",
  administration: "Administration",
};

// An arrow whose purpose is not stated.
export const GENERAL_TRAFFIC = "Traffic in general";

// Offered when the server cannot be asked, so that drawing never stops. Nothing here says which one fits.
export const EVERY_MEANING: OfferedMeaning[] = [
  { edge_type: "routes_to" },
  ...(Object.keys(PURPOSES) as ConnectionPurpose[]).map((purpose) => ({ edge_type: "routes_to" as const, purpose })),
  { edge_type: "depends_on" }, { edge_type: "authenticates_via" },
];

export const meaningKey = ({ edge_type, purpose }: ArrowMeaning) => purpose ? `${edge_type}:${purpose}` : edge_type;

// The label on the arrow: what it is for when that is stated, else its type.
export const arrowLabel = (type: EdgeType, purpose?: ConnectionPurpose) => purpose ? PURPOSES[purpose] ?? purpose : EDGE_TYPE_LABELS[type];

// An arrow says already that data flows. Its words are only worth showing all the time when they say more than that.
export const saysMore = (type: EdgeType, purpose?: ConnectionPurpose) => !carriesTraffic(type) || (purpose !== undefined && purpose !== "request");

const carriesTraffic = (type: EdgeType) => type === "routes_to" || type === "reads/writes";

// Meanings that read the same to the person drawing.
function sameWords({ edge_type, purpose }: ArrowMeaning): string {
  if (carriesTraffic(edge_type)) return `traffic:${purpose ?? ""}`;
  return edge_type === "replicates_to" && !purpose ? "traffic:replication" : meaningKey({ edge_type, purpose });
}

// A new arrow is drawn without a question when the server says that it works as traffic in general: that covers every
// use of it, and the arrow can say more later. alike: both ends are the same service, so that it may as well be a copy.
export function worksAsDrawn(options: ConnectionOption[] | undefined, alike: boolean): boolean {
  const offered = (options ?? []).filter((o) => o.recommended);
  return offered.some((o) => o.edge_type === "routes_to" && !o.purpose && o.verdict === "possible") && !(alike && offered.some((o) => o.purpose === "replication"));
}

// Who opens the connection for a request, when every documented way agrees. An arrow shows where the data flows, so a
// function that reads a queue is the one that asks.
export function requestOpener(check: ConnectionCheck | undefined): ConnectionOpener | undefined {
  const openers = new Set((check?.ways ?? []).filter((w) => w.purposes.includes("request")).map((w) => w.opener));
  return openers.size === 1 ? [...openers][0] : undefined;
}

function titleOf(meaning: ArrowMeaning, source: string, target: string, opener: ConnectionOpener | undefined): string {
  switch (sameWords(meaning)) {
    case "traffic:": return GENERAL_TRAFFIC;
    case "traffic:request": return opener === "target" ? `Requests: ${target} asks ${source}` : `Requests: ${source} calls ${target}`;
    case "traffic:replication": return "Copies of the data (replication)";
    case "authenticates_via": return `Signs in through ${target}`;
    case "depends_on": return `Depends on ${target} (not traffic)`;
    case "contained_in": return `Is inside ${target} (not traffic)`;
  }
  return carriesTraffic(meaning.edge_type) ? arrowLabel(meaning.edge_type, meaning.purpose) : drawnAs(meaning);
}

const drawnAs = ({ edge_type, purpose }: ArrowMeaning) => purpose ? `${EDGE_TYPE_LABELS[edge_type]}: ${arrowLabel(edge_type, purpose).toLowerCase()}` : EDGE_TYPE_LABELS[edge_type];

// connectionChoices keeps the server's order. Of the meanings that read the same, the arrow's own one stands for them
// all when it has one, else the first the server offers.
export function connectionChoices(options: OfferedMeaning[], names: { source: string; target: string; opener?: ConnectionOpener }, current?: ArrowMeaning): ConnectionChoices {
  const out: ConnectionChoices = { suggested: [], others: [], sameAgain: [] };
  const own = current && meaningKey(current);
  // Being inside something is where a part lies on the drawing, and no kind of arrow.
  const kinds = options.filter((o) => o.edge_type !== "contained_in" || meaningKey(o) === own);
  // An arrow can have a meaning the server does not offer. It stays visible until somebody changes it.
  const offered = own && !kinds.some((o) => meaningKey(o) === own) ? [...kinds, { edge_type: current.edge_type, purpose: current.purpose }] : kinds;
  const seen = new Set<string>();
  const ownWords = current && sameWords(current);
  for (const option of offered) {
    const key = meaningKey(option), words = sameWords(option);
    const stands = words === ownWords ? key === own : !seen.has(words);
    seen.add(words);
    if (!stands) out.sameAgain.push({ key, title: drawnAs(option), option });
    else (option.recommended ? out.suggested : out.others).push({ key, title: titleOf(option, names.source, names.target, names.opener), option });
  }
  return out;
}

// inTwoSteps is what a new arrow offers at once, and what waits under "More types": everything else when the server
// recommends some, else signing in through the other service, unless the server puts that first.
// Anything can depend on anything, so that one stays.
export function inTwoSteps({ suggested, others, sameAgain }: ConnectionChoices): { first: ConnectionChoice[]; more: ConnectionChoice[] } {
  if (suggested.length > 0) return { first: suggested, more: [...others, ...sameAgain] };
  const idle = ({ option }: ConnectionChoice) => option.verdict === "not_traffic" && option.edge_type !== "depends_on";
  if (others[0]?.option.verdict === "not_traffic") return { first: others, more: sameAgain };
  return { first: others.filter((c) => !idle(c)), more: [...others.filter(idle), ...sameAgain] };
}

export interface ExplainedChoices {
  reason?: string;
  conditions: string[];
  choices: ConnectionChoice[];
}

// Choices next to each other that the server explains in the same words are explained once.
export function explainOnce(choices: ConnectionChoice[]): ExplainedChoices[] {
  const out: ExplainedChoices[] = [];
  for (const choice of choices) {
    const { reason, conditions = [] } = choice.option;
    const last = out.at(-1);
    if (last && last.reason === reason && JSON.stringify(last.conditions) === JSON.stringify(conditions)) last.choices.push(choice);
    else out.push({ reason, conditions, choices: [choice] });
  }
  return out;
}
