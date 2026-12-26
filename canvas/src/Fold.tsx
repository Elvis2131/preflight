import type { ReactNode } from "react";

// A line to press, and what is under it. says: one line on what is in there. open: something in it was picked on the
// canvas. Somebody can still close it.
export function Fold({ title, says, testID, open, children }: { title: string; says?: string; testID?: string; open?: boolean; children: ReactNode }) {
  return <details key={String(open)} className="test-fold" data-testid={testID} open={open || undefined}><summary>{title}</summary>{says && <p className="test-note">{says}</p>}{children}</details>;
}
