import { useEffect, useState } from "react";
import type { DesignFix } from "./api";

export interface AskedFix { problem: string; label: string }
type WithFixes = { id: string; fixes: DesignFix[] };

// asked names a repair, so that it can be found again in a later answer.
export const asked = (problems: WithFixes[], fix: DesignFix): AskedFix | undefined => {
  const of = problems.find((p) => p.fixes.includes(fix));
  return of && { problem: of.id, label: fix.label };
};

// sameFix is that repair in a newer answer, or nothing when there is no need for it any more.
export const sameFix = (problems: WithFixes[], { problem, label }: AskedFix): DesignFix | undefined =>
  problems.find((p) => p.id === problem)?.fixes.find((f) => f.label === label);

// useFreshFix applies a repair to the drawing it was worked out for. When the drawing has changed since, the press waits
// for the answer about the drawing of now and takes its repair: the old one would put back what was just typed. state is
// ready when problems belong to the drawing of now.
export function useFreshFix(problems: WithFixes[], state: string, apply: (fix: DesignFix) => void): (fix: DesignFix) => void {
  const [waiting, setWaiting] = useState<AskedFix>();
  useEffect(() => {
    if (!waiting || state === "checking") return;
    const fix = state === "ready" ? sameFix(problems, waiting) : undefined;
    setWaiting(undefined);
    if (fix) apply(fix);
    // apply is new with every drawing; the press waits for the answer.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [waiting, state, problems]);
  return (fix) => state === "ready" ? apply(fix) : setWaiting(asked(problems, fix));
}
