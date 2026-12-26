import type { DerivedConnection, DeriveResult } from "./api";
import type { CanvasDocument } from "./types";
import { NOT_CHECKED_NOW, connectionWords } from "./connectionWords";

// How the server's answers while drawing are shown on the canvas. Nothing here decides one.

// checking: the drawing changed and its answers are on the way. failed: the server could not be asked.
export type AnswersState = "empty" | "checking" | "ready" | "failed";

// An older server can reply without any answer about the arrows. That is a failure to show, not an empty list.
export const hasAnswers = (reply: { subnets: DeriveResult["subnets"]; connections?: DerivedConnection[] | null }) => Array.isArray(reply.connections);

// arrow marks: warning and refused are problems, accepted is a warning somebody lives with, unchecked is no answer.
export type MarkKind = "warning" | "refused" | "accepted" | "unchecked" | "checking";

export interface ArrowMark {
  kind: MarkKind;
  text: string; // on the canvas
  name: string; // read aloud, and in the footer
}

// arrowMark is what an arrow shows next to its label. A connection that makes sense, and one that carries no traffic,
// show nothing. An arrow without an answer never looks like one of those.
export function arrowMark(answer: DerivedConnection | undefined, state: AnswersState): ArrowMark | undefined {
  if (state === "checking") return { kind: "checking", text: "…", name: "Checking" };
  if (state === "failed" || !answer) return { kind: "unchecked", text: "?", name: NOT_CHECKED_NOW };
  const words = connectionWords(answer.check.verdict, answer.accepted?.accepted_by);
  switch (answer.check.verdict) {
    case "possible":
    case "not_traffic":
      return undefined;
    case "no_documented_path":
      return answer.accepted ? { kind: "accepted", text: "Accepted", name: words.text } : { kind: "warning", text: "Undocumented", name: words.text };
    case "not_supported":
      return { kind: "refused", text: words.text, name: words.text };
    default:
      return { kind: "unchecked", text: "?", name: words.text };
  }
}

// Renaming a component does not change what it can connect to, so its answers stay on screen while the new name is
// being sent. Any other change takes them off until the server has answered again.
export const answersKey = (doc: CanvasDocument) => JSON.stringify({ ...doc, nodes: doc.nodes.map((n) => ({ ...n, label: "" })) });

export interface MarkCount {
  kind: MarkKind;
  text: string;
  ids: string[];
}

const COUNTED: [MarkKind, (n: number) => string][] = [
  ["refused", (n) => `${n} not supported`],
  ["warning", (n) => `${n} ${n === 1 ? "warning" : "warnings"}`],
  ["unchecked", (n) => `${n} not checked`],
  ["accepted", (n) => `${n} accepted`],
];

export function countMarks(arrows: { id: string; mark?: ArrowMark }[]): MarkCount[] {
  return COUNTED.flatMap(([kind, words]) => {
    const ids = arrows.filter((a) => a.mark?.kind === kind).map((a) => a.id);
    return ids.length ? [{ kind, text: words(ids.length), ids }] : [];
  });
}
