import { useCallback, useEffect, useRef, useState } from "react";
import type { NodeChange } from "@xyflow/react";
import { containerRank, rectOf, type Under } from "./containment";
import { noSmaller, roomFor, roomForTaller, takenAlong, withLaid } from "./boxRoom";
import { applyCanvasNodeChanges } from "./containerResize";
import { afterDrop, afterSetting, underNew } from "./moves";
import { dropAll, dropHints, dropsInWords, type Design } from "./placement";
import { visibleServiceNodes, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// usePlacing is the drawing while somebody moves things on it. A drag shows where the part would go, a drop puts it
// there, and a box takes along what is in it. What a drop means is in placement.ts, what the boxes do is in boxRoom.ts,
// and one change as a whole is in moves.ts.
//
// A drag is read from the changes that React Flow sends, not from its start and stop events: those are missing when a
// second finger comes down, or when the part is deleted, in the middle of a drag.

interface Options {
  nodes: ServiceNode[];
  edges: ServiceEdge[];
  setNodes: (change: (nodes: ServiceNode[]) => ServiceNode[]) => void;
  setEdges: (edges: ServiceEdge[]) => void;
  network: boolean;
  outside: Outside;
  // Called when a drop changed the place of something: the line that says so, the design after it and the one before.
  onPlaced: (what: string, after: Design, before: Design) => void;
}

type Point = { x: number; y: number };
// What is dragged and what it takes along, each with the place it had when the drag began. A card can become taller on
// the way, because it says more. sizes has what the browser measured since then: a drop can come before React has it.
interface Held { ids: string[]; along: string[]; start: Map<string, Point>; sizes: Map<string, ServiceNode["measured"]> }

const STILL = 500;
const NO_HINTS = new Map<string, string>();
const sameHints = (a: Map<string, string>, b: Map<string, string>) => a.size === b.size && [...a].every(([id, text]) => b.get(id) === text);

// The nodes with the places and sizes that others of the same name have.
const placedAs = (laid: ServiceNode[], nodes: ServiceNode[]) => {
  const lay = new Map(laid.map((n) => [n.id, n]));
  return nodes.map((n) => { const to = lay.get(n.id); return to ? { ...n, position: to.position, style: to.style, width: to.width, height: to.height } : n; });
};

// What is taken along goes as far as the parts that are dragged.
function moveTo(before: ServiceNode[], { ids, along, start, sizes }: Held, to: Map<string, Point>): ServiceNode[] {
  const lead = ids.find((id) => to.has(id)), nodes = sizes.size ? before.map((n) => sizes.has(n.id) ? { ...n, measured: sizes.get(n.id) } : n) : before;
  if (!lead) return nodes;
  const dx = to.get(lead)!.x - start.get(lead)!.x, dy = to.get(lead)!.y - start.get(lead)!.y;
  return nodes.map((n) => to.has(n.id) ? { ...n, position: to.get(n.id)! } : along.includes(n.id) ? { ...n, position: { x: start.get(n.id)!.x + dx, y: start.get(n.id)!.y + dy } } : n);
}

export function usePlacing({ nodes, edges, setNodes, setEdges, network, outside, onPlaced }: Options) {
  const [hints, setHints] = useState(NO_HINTS);
  const hint = useCallback((next: Map<string, string>) => setHints((now) => sameHints(now, next) ? now : next), []);
  // "over" is a drag that no longer counts, because the design was changed by something else in the middle of it.
  const drag = useRef<Held | "over" | null>(null);
  const [dragFrom, setDragFrom] = useState<ServiceNode[] | null>(null);
  const resize = useRef<ServiceNode[] | null>(null);
  const nameOf = (list: ServiceNode[]) => (id: string) => list.find((n) => n.id === id)?.data.label || "this service";
  const drawnOf = useCallback((list: ServiceNode[], shown = network) => visibleServiceNodes(list, shown), [network]);

  // What the arrow keys move. Every press is a drop, but a row of presses is one move: it starts from the design before
  // the first one, so what was passed on the way is not taken in, and one Undo brings all of it back. The boxes make
  // room when the keys have been still for a moment. edges is what the last press made of the design.
  const [walked, setWalked] = useState<{ held: Held; from: Design; edges: ServiceEdge[] } | null>(null);
  useEffect(() => {
    if (!walked) return;
    const still = setTimeout(() => {
      if (drag.current) return; // it goes on after the drop
      setWalked(null);
      const laid = roomFor(walked.held.ids, { nodes, edges }, drawnOf(nodes), { drop: true, before: drawnOf(walked.from.nodes), was: walked.from, outside });
      if (laid.size > 0) setNodes((current) => withLaid(current, laid));
    }, STILL);
    return () => clearTimeout(still);
  }, [walked, nodes, edges, drawnOf, outside, setNodes]);

  // The design was changed by something else than the mouse: what is dragged stays where that puts it.
  const cancel = useCallback(() => {
    if (drag.current) drag.current = "over";
    setDragFrom(null);
    setWalked(null);
    hint(NO_HINTS);
  }, [hint]);

  const hold = (ids: string[]): Held => {
    const along = takenAlong(ids, { nodes, edges }, drawnOf(nodes), outside);
    return { ids, along, sizes: new Map(), start: new Map(nodes.filter((n) => ids.includes(n.id) || along.includes(n.id)).map((n) => [n.id, n.position])) };
  };
  // The design as it is now, with what is held where it was.
  const back = ({ start }: Held, was = edges): Design => ({ nodes: nodes.map((n) => start.has(n.id) ? { ...n, position: start.get(n.id)! } : n), edges: was });

  // finish is the drop: the design gets the places, and the boxes make room.
  const finish = (ids: string[], now: ServiceNode[], from: Design, { room, at, shown = network }: { room: boolean; at?: Under; shown?: boolean }): Design => {
    const after = afterDrop(ids, from, now, { network: shown, outside, room, at });
    setNodes((current) => [...placedAs(after.nodes, current), ...after.nodes.filter((n) => !nodes.some((c) => c.id === n.id) && !current.some((c) => c.id === n.id))]);
    if (after.edges !== edges) setEdges(after.edges);
    const what = dropsInWords(after.drops, nameOf(after.nodes));
    if (what) onPlaced(what, after, from);
    return after;
  };

  // What the boxes say while something is dragged.
  const show = (held: Held, now: ServiceNode[]) => {
    const from = back(held), { drops } = dropAll(held.ids, drawnOf(from.nodes), drawnOf(now), { nodes: now, edges }, outside);
    const out = new Map(drops.flatMap(({ node, dropped }) => held.ids.includes(node.id) ? [...dropHints(dropped, nameOf(now))] : []));
    const taken = drops.filter(({ node }) => !held.ids.includes(node.id)).map(({ node }) => node.data.label);
    if (taken.length) out.set(held.ids[0], `Takes in ${taken.length > 2 ? `${taken.length} services` : taken.join(" and ")}`);
    hint(out);
  };

  const onNodesChange = (changes: NodeChange<ServiceNode>[]) => {
    const resizing = changes.find((c) => c.type === "dimensions" && c.resizing !== undefined);
    const moves = changes.filter((c) => c.type === "position"), dragging = moves.some((c) => c.dragging);
    const to = new Map(moves.flatMap((c) => c.position ? [[c.id, c.position] as const] : []));
    if (dragging && !drag.current) { drag.current = hold([...to.keys()]); setDragFrom(nodes); }
    const held = drag.current;
    if (held && held !== "over") for (const c of changes) if (c.type === "dimensions" && c.dimensions) held.sizes.set(c.id, c.dimensions);
    if (held && moves.length > 0) {
      if (!dragging) { drag.current = null; setDragFrom(null); }
      if (held === "over") return setNodes((current) => applyCanvasNodeChanges(changes.map((c) => c.type === "position" ? { ...c, position: undefined } : c), current));
      setNodes((current) => moveTo(applyCanvasNodeChanges(changes, current), held, to));
      const now = moveTo(nodes, held, to);
      if (dragging) return show(held, now);
      hint(NO_HINTS);
      const ids = held.ids.filter((id) => now.some((n) => n.id === id));
      if (ids.length > 0) finish(ids, now, back(held), { room: true });
      // The box was deleted on the way. What it took along goes back to where it was.
      else setNodes((current) => placedAs(back(held).nodes, current));
      return;
    }
    // The arrow keys move a part without a drag.
    if (to.size > 0 && !resizing) {
      const ids = [...to.keys()], on = walked && walked.edges === edges && ids.join() === walked.held.ids.join() ? walked : { held: hold(ids), from: { nodes, edges } };
      setNodes((current) => applyCanvasNodeChanges(changes, current));
      const after = finish(ids, moveTo(nodes, on.held, to), back(on.held, on.from.edges), { room: false });
      setWalked({ ...on, edges: after.edges });
      return;
    }
    // Something was deleted. What was in it stays in the design, and lies where the design says.
    const gone = new Set(changes.flatMap((c) => c.type === "remove" ? [c.id] : []));
    if (gone.size > 0) {
      const rest = afterSetting({ nodes, edges }, { nodes: nodes.filter((n) => !gone.has(n.id)), edges: edges.filter((e) => !gone.has(e.source) && !gone.has(e.target)) }, { network, outside });
      setNodes((current) => placedAs(rest.nodes, applyCanvasNodeChanges(changes, current)));
      return;
    }
    if (resizing) resize.current ??= nodes;
    const limit = (current: ServiceNode[]) => (box: ServiceNode, wanted: Parameters<typeof noSmaller>[1]) => noSmaller(box, wanted, { nodes: current, edges }, drawnOf(current), outside);
    setNodes((current) => {
      const next = applyCanvasNodeChanges(changes, current, limit(current));
      // A card that says more has become taller.
      const old = new Map(current.map((n) => [n.id, rectOf(n).h])), drawn = drawnOf(next);
      const taller = new Map(drawn.flatMap((n) => containerRank(n.data.serviceID) === 0 && rectOf(n).h > old.get(n.id)! ? [[n.id, old.get(n.id)!] as const] : []));
      return taller.size > 0 && !resizing && !held ? withLaid(next, roomForTaller(taller, { nodes: next, edges }, drawn, outside)) : next;
    });
    if (resizing?.type === "dimensions" && resizing.resizing === false) {
      const from = resize.current!;
      resize.current = null;
      // A box that became larger moves away what it is over now. It takes nothing in: that is what a drop does.
      setNodes((current) => withLaid(current, roomFor([resizing.id], { nodes: current, edges }, drawnOf(current), { drop: true, before: drawnOf(from), outside })));
    }
  };

  const over = (part: ServiceNode, point: Point) => {
    const now = [...nodes, part];
    const { drops } = dropAll([part.id], drawnOf(nodes), drawnOf(now), { nodes: now, edges }, outside, underNew(part, drawnOf(nodes), point));
    hint(new Map(drops.filter((d) => d.node.id === part.id).flatMap(({ dropped }) => [...dropHints(dropped, nameOf(now))])));
  };
  // from is the drawing it comes to: a box also shows the ones that were hidden.
  const add = (part: ServiceNode, from: ServiceNode[], point?: Point) => {
    hint(NO_HINTS);
    const shown = network || containerRank(part.data.serviceID) > 0;
    finish([part.id], [...from, part], { nodes: from, edges }, { room: true, shown, at: underNew(part, drawnOf(from, shown), point) });
  };

  // set is the way of the settings: the design has the new places already, and the cards and boxes go there.
  const set = (next: Design): Design => {
    cancel();
    const after = afterSetting({ nodes, edges }, next, { network, outside });
    setNodes(() => after.nodes);
    setEdges(after.edges);
    return after;
  };

  return { hints, dragFrom, clearHints: () => hint(NO_HINTS), walking: walked !== null, cancel, onNodesChange, over, add, set };
}
