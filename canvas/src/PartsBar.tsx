import { LineUpButtons } from "./LineUpButtons";
import type { Lining } from "./lineUp";
import "./canvasTools.css";

// What can be done with several parts at once. It stands where the hint stands, so that nothing moves when it comes.
export function PartsBar({ count, onLine, onDuplicate, onDelete }: { count: number; onLine: (how: Lining) => void; onDuplicate: () => void; onDelete: () => void }) {
  return <div className="parts-bar" role="group" aria-label={`${count} selected`} data-testid="parts-bar">
    <strong>{count} selected</strong>
    <LineUpButtons count={count} onLine={onLine} />
    <button onClick={onDuplicate}>Duplicate</button>
    <button className="danger-action" onClick={onDelete}>Delete</button>
  </div>;
}
