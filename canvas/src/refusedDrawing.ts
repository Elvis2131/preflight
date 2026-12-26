import { serverText } from "./designTest";

// The server refuses a drawing with every rule it breaks, each as "[RULE] id: why". These are the same reasons in the
// names on the drawing, each with the service to change.

export interface DrawingProblem { id: string; text: string }

export function drawingProblems(message: string, names: (id: string) => string): DrawingProblem[] {
  return [...message.matchAll(/\[[A-Z][A-Z0-9-]+\] (.+?): (.+?)(?=; \[[A-Z][A-Z0-9-]+\] |$)/gs)]
    .map(([, id, why]) => ({ id, text: `${names(id)}: ${goingOn(why, serverText(why, names))}` }));
}

// Whether the server refused the drawing itself, for rules it breaks.
export const breaksRules = (message: string) => drawingProblems(message, (id) => id).length > 0;

// The reason follows a name and a colon, so it starts as small as the server wrote it.
const goingOn = (written: string, said: string) => /^[a-z]/.test(written) ? said.charAt(0).toLowerCase() + said.slice(1) : said;

// The whole refusal as one text, for a place with no room for a list. A message that names no rule stays as it is.
export const drawingRefusal = (message: string, names: (id: string) => string): string =>
  drawingProblems(message, names).map((p) => p.text).join(" ") || serverText(message, names);
