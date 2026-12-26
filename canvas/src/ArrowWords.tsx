import { useState } from "react";
import { EdgeLabelRenderer } from "@xyflow/react";
import { StatusIcon, type StatusShape } from "./StatusMark";
import type { ArrowMark, MarkKind } from "./connectionAnswers";
import type { Point } from "./arrowRoutes";

const SHAPES: Partial<Record<MarkKind, StatusShape>> = { warning: "warn", refused: "bad", accepted: "accepted" };

// The words of an arrow and the server's mark. says is what always shows; the full words show when asked for.
export function ArrowWords({ id, at, says, words, asked, behind, mark }: { id: string; at: Point; says?: string; words?: string; asked: boolean; behind?: boolean; mark?: ArrowMark }) {
  const [onMark, setOnMark] = useState(false);
  const shown = asked || onMark ? words : says;
  if (!shown && !mark) return null;
  return <EdgeLabelRenderer>
    <span className="arrow-words" data-asked={asked || onMark} data-behind={behind} style={{ transform: `translate(-50%, -50%) translate(${at.x}px, ${at.y}px)` }}>
      {shown && <span className="arrow-label" data-edge={id} data-on-demand={!says || undefined}>{shown}</span>}
      {mark && <span className="arrow-mark" data-kind={mark.kind} data-edge={id} role="img" aria-label={mark.name} title={mark.name} onPointerEnter={() => setOnMark(true)} onPointerLeave={() => setOnMark(false)}>
        {SHAPES[mark.kind] && <StatusIcon shape={SHAPES[mark.kind]!} />}{mark.text}
      </span>}
    </span>
  </EdgeLabelRenderer>;
}
