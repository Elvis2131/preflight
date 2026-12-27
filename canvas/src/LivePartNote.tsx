import { CopyLog, LogLines } from "./LiveBar";
import { useLivePart } from "./useLiveTraffic";

// What the local environment saw of a part, at the top of its settings: what is wrong with it, what it calls that is not on the
// drawing, and why nothing of it can be seen.
export function LivePartNote({ id, nameOf }: { id: string; nameOf: (id: string) => string }) {
  const { problem, elsewhere, unseen } = useLivePart(id);
  if (!problem && !elsewhere && !unseen) return null;
  return <ul className="part-problems" aria-label="Live traffic" data-testid="live-part">
    {problem && <li data-level="must_fix" data-testid="live-part-problem">
      <strong>{problem.says}</strong>
      {problem.detail && !problem.says.includes(problem.detail) && <p>{problem.detail}</p>}
      {problem.seenBy && <p>Seen by {nameOf(problem.seenBy)}.</p>}
      {!!problem.log?.length && <><LogLines problem={problem} /><div className="button-row"><CopyLog lines={problem.log} /></div></>}
    </li>}
    {elsewhere && <li data-testid="live-part-elsewhere">Also calls: {elsewhere.map(nameOf).join(", ")}. There is no arrow for that on the drawing.</li>}
    {unseen && <li data-testid="live-part-unseen">{unseen}</li>}
  </ul>;
}
