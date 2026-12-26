import { useCallback, useEffect, useRef, useState } from "react";
import type { NodeChange, OnNodeDrag } from "@xyflow/react";
import { boundsOf, boxesUnder, containerRank, rectOf, type Under } from "./containment";
import { noSmaller, roomFor, roomForTaller, takenAlong, withLaid } from "./boxRoom";
import type { Copies } from "./copyParts";
import { snapTo, type Marks, type Near } from "./snapping";
import { applyCanvasNodeChanges } from "./containerResize";
import { arrangedWith } from "./arrange";
import { afterDrop, afterSetting, underNew } from "./moves";
import { dropAll, dropHints, dropsInWords, type Design, type Drop } from "./placement";
import { visibleServiceNodes, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// usePlacing is the drawing while somebody moves things on it. A drag shows where the part would go, a drop puts it
// there, and a box takes along what is in it. What a drop means is in placement.ts, what the boxes do is in boxRoom.ts,
// and one change as a whole is in moves.ts.
//
// A drag is read from the changes that React Flow sends, not from its start and stop events: those are missing when a
// second finger comes down, or when the part is deleted, in the middle of a drag.
//
// On the way a part goes to where it is level with something near by (snapping.ts), unless Cmd or Ctrl is held. While Alt
// is held, copies are dragged and the parts themselves stay where they were. Both keys count as they are held at the drop.

interface Options {
  nodes: ServiceNode[];
  edges: ServiceEdge[];
  setNodes: (change: (nodes: ServiceNode[]) => ServiceNode[]) => void;
  setEdges: (edges: ServiceEdge[]) => void;
  network: boolean;
  outside: Outside;
  // Called when a drop changed the place of something: the line that says so, the design after it and the one before.
  onPlaced: (what: string, after: Design, before: Design) => void;
  // Called when somebody begins to move or resize something by hand, with the drawing as it is then.
  onHand: (nodes: ServiceNode[]) => void;
  // What is near on the screen, for a part that is dragged now.
  near: () => Near;
  // Makes the copies that Alt and a drag put down, and hears where they went.
  copy: (ids: string[], from: Design) => Copies;
  onCopied: (ids: string[], copies: Copies, drops: Drop[], after: Design, before: Design) => void;
}

type Point = { x: number; y: number };
// What is dragged and what it takes along, each with the place it had when the drag began, and how far the mouse has
// gone. A card can become taller on the way, because it says more. sizes has what the browser measured since then: a drop
// can come before React has it.
interface Held { ids: string[]; along: string[]; start: Map<string, Point>; sizes: Map<string, ServiceNode["measured"]>; mouse: Point; copies?: Copies }
export interface Ghosts { nodes: ServiceNode[]; of: Map<string, string> } // the copies on their way, and the original of each

const STILL = 500;
const NO_HINTS = new Map<string, string>();
const sameHints = (a: Map<string, string>, b: Map<string, string>) => a.size === b.size && [...a].every(([id, text]) => b.get(id) === text);

// The nodes with the places and sizes that others of the same name have.
const placedAs = (laid: ServiceNode[], nodes: ServiceNode[]) => {
  const lay = new Map(laid.map((n) => [n.id, n]));
  return nodes.map((n) => { const to = lay.get(n.id); return to ? { ...n, position: to.position, style: to.style, width: to.width, height: to.height } : n; });
};
const withoutPlaces = (changes: NodeChange<ServiceNode>[]) => changes.map((c) => c.type === "position" ? { ...c, position: undefined } : c);

export function usePlacing({ nodes, edges, setNodes, setEdges, network, outside, onPlaced, onHand, near, copy, onCopied }: Options) {
  const [hints, setHints] = useState(NO_HINTS);
  const hint = useCallback((next: Map<string, string>) => setHints((now) => sameHints(now, next) ? now : next), []);
  // "over" is a drag that no longer counts, because the design was changed by something else in the middle of it.
  const drag = useRef<Held | "over" | null>(null);
  const keys = useRef({ copy: false, free: false });
  const [marks, setMarks] = useState<Marks | null>(null);
  const [ghosts, setGhosts] = useState<Ghosts | null>(null);
  // The drawing when the drag began, for what the cards say: they keep their words until the drop. A card that changed its
  // height on the way would make the browser measure it again and again, and the drag would flicker.
  const [dragFrom, setDragFrom] = useState<ServiceNode[] | null>(null);
  const resize = useRef<ServiceNode[] | null>(null);
  const nameOf = (list: ServiceNode[]) => (id: string) => list.find((n) => n.id === id)?.data.label || "this service";
  const drawnOf = useCallback((list: ServiceNode[], shown = network, lines = edges) => visibleServiceNodes(list, shown, lines), [network, edges]);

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

  const letGo = useCallback(() => {
    setDragFrom(null);
    setMarks(null);
    setGhosts(null);
    hint(NO_HINTS);
  }, [hint]);
  // The design was changed by something else than the mouse: what is dragged stays where that puts it.
  const cancel = useCallback(() => {
    if (drag.current) drag.current = "over";
    setWalked(null);
    letGo();
  }, [letGo]);

  const hold = (ids: string[]): Held => {
    const along = takenAlong(ids, { nodes, edges }, drawnOf(nodes), outside);
    return { ids, along, mouse: { x: 0, y: 0 }, sizes: new Map(), start: new Map(nodes.filter((n) => ids.includes(n.id) || along.includes(n.id)).map((n) => [n.id, n.position])) };
  };
  // The design as it is now, with what is held where it was. It is on no drag there: React Flow takes what is on one into
  // every frame that is drawn with Shift.
  const back = ({ start }: Held, was = edges): Design => ({ nodes: nodes.map((n) => start.has(n.id) ? { ...n, position: start.get(n.id)!, dragging: false } : n), edges: was });
  // How far the mouse has gone with what is held. Everything goes the same way.
  const goes = (held: Held, to: Map<string, Point>) => {
    const lead = held.ids.find((id) => to.has(id) && held.start.has(id));
    if (lead) held.mouse = { x: to.get(lead)!.x - held.start.get(lead)!.x, y: to.get(lead)!.y - held.start.get(lead)!.y };
  };

  // Where the mouse has the dragged parts, or the copies of them, when by is added to its way.
  const plan = (held: Held, by: Point) => {
    const from = back(held), copies = keys.current.copy ? held.copies ??= copy(held.ids, from) : undefined;
    const start = copies ? { nodes: [...from.nodes, ...copies.nodes], edges: [...edges, ...copies.edges] } : from;
    const going = new Set(copies ? copies.nodes.map((n) => n.id) : held.start.keys());
    const now = start.nodes.map((n) => ({ ...n, ...(held.sizes.has(n.id) ? { measured: held.sizes.get(n.id) } : {}), ...(going.has(n.id) ? { position: { x: n.position.x + held.mouse.x + by.x, y: n.position.y + held.mouse.y + by.y } } : {}) }));
    const ids = held.ids.map((id) => copies?.of.get(id) ?? id).filter((id) => now.some((n) => n.id === id)), drawn = drawnOf(now, network, start.edges);
    const { drops } = dropAll(ids, drawnOf(start.nodes, network, start.edges), drawn, { nodes: now, edges: start.edges }, outside);
    // Which boxes a drop here means, to tell whether another place means the same.
    const means = JSON.stringify([drops.map(({ node, dropped: d }) => [node.id, d.into, d.outOf, d.staysOutside]), drawn.flatMap((n) => ids.includes(n.id) ? [boxesUnder(n, drawn)] : [])]);
    return { from, copies, going, ids, now, drawn, drops, means };
  };
  // The same, level with what is near.
  const levelled = (held: Held) => {
    const is = plan(held, { x: 0, y: 0 }), lie = is.drawn.filter((n) => is.ids.includes(n.id));
    if (keys.current.free || lie.length === 0) return { is, level: null };
    const kind = (n: ServiceNode) => String(containerRank(n.data.serviceID)), kinds = new Set(lie.map(kind));
    const others = is.drawn.filter((n) => !is.going.has(n.id)).map((n) => ({ r: rectOf(n), kind: kind(n) }));
    const level = snapTo(boundsOf(lie.map(rectOf)), kinds.size === 1 ? [...kinds][0] : "", others, near(), (by) => plan(held, by).means === is.means);
    return { is: level.by.x || level.by.y ? plan(held, level.by) : is, level };
  };
  // What a drag shows: the parts on their way, what they are level with, and what a drop here would do.
  const show = (held: Held) => {
    const { is, level } = levelled(held);
    // The parts themselves stay where they were while copies of them are dragged.
    const at = new Map(is.now.flatMap((n) => held.start.has(n.id) ? [[n.id, n.position] as const] : []));
    setNodes((current) => current.map((n) => at.has(n.id) ? { ...n, position: at.get(n.id)! } : n));
    setGhosts(is.copies ? { nodes: is.now.filter((n) => is.going.has(n.id)), of: new Map([...is.copies.of].map(([original, id]) => [id, original])) } : null);
    setMarks(level && (level.levels.length || level.gaps.length) ? level : null);
    const out = new Map(is.drops.flatMap(({ node, dropped }) => is.ids.includes(node.id) ? [...dropHints(dropped, nameOf(is.now))] : []));
    const taken = is.drops.filter(({ node }) => !is.ids.includes(node.id)).map(({ node }) => node.data.label);
    if (taken.length) out.set(is.ids[0], `Takes in ${taken.length > 2 ? `${taken.length} services` : taken.join(" and ")}`);
    hint(out);
  };

  // The two keys can change while the mouse stands still. What is dragged follows them at once.
  const showNow = useRef(show);
  useEffect(() => { showNow.current = show; });
  useEffect(() => {
    const read = (e: PointerEvent | KeyboardEvent) => {
      const was = keys.current, held = drag.current, pressed = "key" in e;
      if (pressed && e.key === "Alt" && held) e.preventDefault(); // it opens the menu of the browser on some systems
      keys.current = { copy: e.altKey, free: e.metaKey || e.ctrlKey };
      if (pressed && held && held !== "over" && (held.mouse.x || held.mouse.y) && (was.copy !== e.altKey || was.free !== keys.current.free)) showNow.current(held);
    };
    const types = ["pointerdown", "pointermove", "keydown", "keyup"] as const;
    types.forEach((type) => window.addEventListener(type, read, true));
    return () => types.forEach((type) => window.removeEventListener(type, read, true));
  }, []);

  // finish is the drop: the design gets the places, and the boxes make room.
  const finish = (ids: string[], now: ServiceNode[], from: Design, { copies, shown = network, ...how }: { room: boolean; at?: Under; shown?: boolean; guided?: boolean; copies?: Copies }): Design => {
    const after = afterDrop(ids, from, now, { network: shown, outside, copies, ...how });
    setNodes((current) => [...placedAs(after.nodes, current), ...after.nodes.filter((n) => !nodes.some((c) => c.id === n.id) && !current.some((c) => c.id === n.id))]);
    if (after.edges !== edges) setEdges(after.edges);
    const what = dropsInWords(after.drops, nameOf(after.nodes));
    if (copies) onCopied(ids, copies, after.drops, after, from);
    else if (what) onPlaced(what, after, from);
    return after;
  };

  // With Cmd or Ctrl held, React Flow also takes along what was picked before, but only the part under the mouse is meant.
  const meant = useRef<string | null>(null);
  const onNodeDragStart: OnNodeDrag<ServiceNode> = (_, node) => { meant.current = node && !nodes.find((n) => n.id === node.id)?.selected ? node.id : null; };

  const onNodesChange = (changes: NodeChange<ServiceNode>[]) => {
    const resizing = changes.find((c) => c.type === "dimensions" && c.resizing !== undefined);
    const moves = changes.filter((c) => c.type === "position"), dragging = moves.some((c) => c.dragging);
    const to = new Map(moves.flatMap((c) => c.position ? [[c.id, c.position] as const] : []));
    if (dragging && !drag.current) {
      drag.current = hold(meant.current && to.has(meant.current) ? [meant.current] : [...to.keys()]);
      setDragFrom(nodes);
      onHand(nodes);
    }
    const held = drag.current;
    if (held && held !== "over") for (const c of changes) if (c.type === "dimensions" && c.dimensions) held.sizes.set(c.id, c.dimensions);
    if (held && moves.length > 0) {
      setNodes((current) => applyCanvasNodeChanges(withoutPlaces(changes), current));
      if (held !== "over") goes(held, to);
      if (dragging) { if (held !== "over") show(held); return; }
      drag.current = null;
      meant.current = null;
      letGo();
      if (held === "over") return;
      const { is } = levelled(held);
      if (is.ids.length > 0) {
        setNodes((current) => current.map((n) => { const picked = !is.copies && is.ids.includes(n.id); return !!n.selected === picked ? n : { ...n, selected: picked }; }));
        finish(is.ids, is.now, is.from, { room: true, guided: true, copies: is.copies });
      // The box was deleted on the way. What it took along goes back to where it was.
      } else setNodes((current) => placedAs(is.from.nodes, current));
      return;
    }
    // The arrow keys move a part without a drag.
    if (to.size > 0 && !resizing) {
      onHand(nodes);
      const ids = [...to.keys()], on = walked && walked.edges === edges && ids.join() === walked.held.ids.join() ? walked : { held: hold(ids), from: { nodes, edges } };
      goes(on.held, to);
      const { start, mouse } = on.held, now = nodes.map((n) => start.has(n.id) ? { ...n, position: { x: start.get(n.id)!.x + mouse.x, y: start.get(n.id)!.y + mouse.y } } : n);
      setNodes((current) => applyCanvasNodeChanges(changes, current));
      const after = finish(ids, now, back(on.held, on.from.edges), { room: false });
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
    if (resizing && !resize.current) {
      resize.current = nodes;
      onHand(nodes);
    }
    const limit = (current: ServiceNode[]) => (box: ServiceNode, wanted: Parameters<typeof noSmaller>[1]) => noSmaller(box, wanted, { nodes: current, edges }, drawnOf(current), outside);
    setNodes((current) => applyCanvasNodeChanges(changes, current, limit(current)));
    // A card that says more has become taller. Its boxes make room in the next frame: the browser is still measuring now,
    // and a box that grew in the middle of that would make it start again.
    const taller = resizing || held ? [] : changes.flatMap((c) => {
      const old = c.type === "dimensions" && c.dimensions && nodes.find((n) => n.id === c.id);
      return old && containerRank(old.data.serviceID) === 0 && c.dimensions!.height > rectOf(old).h ? [[old.id, rectOf(old).h] as const] : [];
    });
    if (taller.length > 0) requestAnimationFrame(() => setNodes((current) => withLaid(current, roomForTaller(new Map(taller), { nodes: current, edges }, drawnOf(current), outside))));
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
  // from is what it comes to: a box also shows the ones that were hidden. It returns the drawing with the part, and the
  // boxes it was let go on.
  const add = (part: ServiceNode, from: Design, point?: Point) => {
    hint(NO_HINTS);
    const shown = network || containerRank(part.data.serviceID) > 0, at = underNew(part, drawnOf(from.nodes, shown), point);
    return { ...finish([part.id], [...from.nodes, part], from, { room: true, shown, at }), at };
  };

  // set is the way of the settings: the design has the new places already, and the cards and boxes go there. With neat,
  // the drawing without what is new, a drawing nobody moved anything on is arranged again. shown is whether the boxes are
  // on the drawing then.
  const set = (next: Design, { ids, neat, shown = network }: { ids?: string[]; neat?: Design; shown?: boolean } = {}): Design => {
    cancel();
    const laid = neat && shown && arrangedWith(next, neat, outside);
    const after = laid ? { nodes: laid, edges: next.edges } : afterSetting({ nodes, edges }, next, { network: shown, outside, ids });
    setNodes(() => after.nodes);
    setEdges(after.edges);
    return after;
  };

  return { hints, dragFrom, marks, ghosts, clearHints: () => hint(NO_HINTS), walking: walked !== null, cancel, onNodesChange, onNodeDragStart, over, add, set };
}
