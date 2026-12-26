import { useEffect, useRef, type PointerEvent as ReactPointerEvent } from "react";
import { useReactFlow, useStore, useViewport, ViewportPortal } from "@xyflow/react";
import type { Rect } from "./containment";
import { fits, RULER, ticks } from "./rulerTicks";
import type { Axis, Line } from "./snapping";
import type { RulersState } from "./useRulers";
import "./canvasTools.css";

// Pulls a line out of a ruler, or moves one that is there. Let go on the ruler again, it is gone. Escape puts it back.
function usePull(rulers: RulersState) {
  const { screenToFlowPosition } = useReactFlow();
  return (e: ReactPointerEvent<HTMLElement>, axis: Axis, line?: Line) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.stopPropagation();
    const stage = e.currentTarget.closest(".canvas-stage")!, drawing = stage.querySelector(".react-flow")!;
    const at = (p: { clientX: number; clientY: number }) => Math.round(screenToFlowPosition({ x: p.clientX, y: p.clientY })[axis]);
    const out = (p: { clientX: number; clientY: number }) => { const r = drawing.getBoundingClientRect(); return axis === "x" ? p.clientX < r.left : p.clientY < r.top; };
    const id = line?.id ?? rulers.add(axis, at(e)), way = new AbortController();
    rulers.setActive({ id, out: !line });
    const drop = (keep: boolean) => {
      way.abort();
      rulers.setActive(null);
      if (!keep) return rulers.remove(id);
      stage.querySelector<HTMLElement>(`[data-line="${id}"]`)?.focus({ preventScroll: true });
    };
    addEventListener("pointermove", (p) => { rulers.move(id, at(p)); rulers.setActive({ id, out: out(p) }); }, { signal: way.signal });
    addEventListener("pointerup", (p) => drop(!out(p)), { signal: way.signal });
    addEventListener("pointercancel", () => drop(!!line), { signal: way.signal });
    addEventListener("keydown", (k) => {
      if (k.key !== "Escape") return;
      k.stopPropagation();
      if (line) rulers.move(id, line.at);
      drop(!!line);
    }, { signal: way.signal, capture: true });
  };
}

// The rulers along the top and the left, beside the drawing. extent is what is picked.
export function Rulers({ rulers, extent }: { rulers: RulersState; extent: Rect | null }) {
  const { x, y, zoom } = useViewport(), width = useStore((s) => s.width) + RULER, height = useStore((s) => s.height) + RULER;
  const pull = usePull(rulers), root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const stage = root.current!.parentElement!, [across, down] = root.current!.querySelectorAll<HTMLElement>(".ruler-pointer"), way = new AbortController();
    const show = (seen: boolean) => { for (const mark of [across, down]) mark.style.visibility = seen ? "visible" : "hidden"; };
    // Capture: a drag of React Flow keeps the event to itself.
    stage.addEventListener("pointermove", (e) => {
      const r = root.current!.getBoundingClientRect();
      across.style.transform = `translateX(${e.clientX - r.left}px)`;
      down.style.transform = `translateY(${e.clientY - r.top}px)`;
      show(true);
    }, { capture: true, signal: way.signal });
    stage.addEventListener("pointerleave", () => show(false), { signal: way.signal });
    return () => way.abort();
  }, []);
  const active = rulers.active && !rulers.active.out ? rulers.lines.find((l) => l.id === rulers.active!.id) : undefined;
  // The ruler along the top measures across, and a line pulled down from it lies level.
  const strip = (along: Axis, pulls: Axis, offset: number, length: number, from?: number, size = 0) => {
    const { numbers, marks } = ticks(offset, zoom, length), level = along === "x";
    return <div className="ruler" data-along={along} title={level ? "Drag down to place a line" : "Drag to the right to place a line"} onPointerDown={(e) => pull(e, pulls)}>
      {from !== undefined && <span className="ruler-extent" style={level ? { left: from * zoom + offset, width: size * zoom } : { top: from * zoom + offset, height: size * zoom }} />}
      <svg width={level ? length : RULER} height={level ? RULER : length}>
        <path d={[...marks.map((at) => [at, 4]), ...numbers.map(({ at }) => [at, 9])].map(([at, long]) => level ? `M${at.toFixed(1)} ${RULER}v-${long}` : `M${RULER} ${at.toFixed(1)}h-${long}`).join("")} />
        {numbers.filter((n) => fits(n, length, level)).map(({ at, says }) => <text key={says} transform={level ? `translate(${at + 3} 11)` : `translate(11 ${at - 3}) rotate(-90)`}>{says}</text>)}
      </svg>
      {active?.axis === along && <span className="ruler-place" style={{ [level ? "left" : "top"]: active.at * zoom + offset }}><span>{active.at}</span></span>}
      <span className="ruler-pointer" />
    </div>;
  };
  return <div className="rulers" ref={root} aria-hidden data-testid="rulers">
    {strip("x", "y", x + RULER, width, extent?.x, extent?.w)}
    {strip("y", "x", y + RULER, height, extent?.y, extent?.h)}
    <span className="ruler-corner" />
  </div>;
}

// The lines that were pulled out. They lie on the boxes and under the services, so a service on a line can still be taken.
export function RulerLines({ rulers, onGone }: { rulers: RulersState; onGone: () => void }) {
  const { x, y, zoom } = useViewport(), width = useStore((s) => s.width), height = useStore((s) => s.height), pull = usePull(rulers);
  const wide = 9 / zoom; // to take hold of, on the screen
  return <ViewportPortal>{rulers.lines.map((line) => {
    const upright = line.axis === "x", from = upright ? x : y, start = (Math.round(line.at * zoom + from) - 4 - from) / zoom; // on a whole pixel, so that it is thin
    const grow: Record<string, number> = upright ? { ArrowLeft: -1, ArrowRight: 1 } : { ArrowUp: -1, ArrowDown: 1 };
    return <div key={line.id} className="ruler-line nopan nodrag nokey" data-line={line.id} data-axis={line.axis} data-out={rulers.active?.id === line.id && rulers.active.out || undefined}
      role="separator" tabIndex={0} aria-orientation={upright ? "vertical" : "horizontal"} aria-valuenow={line.at} aria-valuemin={-100000} aria-valuemax={100000}
      aria-label={`${upright ? "Upright" : "Level"} line at ${line.at}. The arrow keys move it, Delete removes it.`}
      style={{ outlineWidth: 2 / zoom, ...(upright ? { left: start, top: -y / zoom, width: wide, height: height / zoom } : { top: start, left: -x / zoom, height: wide, width: width / zoom }) }}
      onPointerDown={(e) => pull(e, line.axis, line)}
      onFocus={() => rulers.setActive({ id: line.id, out: false })} onBlur={() => rulers.setActive(null)}
      onKeyDown={(e) => {
        if (e.key === "Delete" || e.key === "Backspace") { rulers.remove(line.id); rulers.setActive(null); onGone(); }
        else if (e.key in grow) rulers.move(line.id, line.at + grow[e.key] * (e.shiftKey ? 10 : 1));
        else return;
        e.preventDefault();
        e.stopPropagation(); // Delete is for the line, not for the services that are picked
      }}>
      <span style={upright ? { width: 1 / zoom } : { height: 1 / zoom }} />
    </div>;
  })}</ViewportPortal>;
}
