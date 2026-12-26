import { useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type RefObject } from "react";
import { useStoreApi, type NodeChange } from "@xyflow/react";
import { withLaid } from "./boxRoom";
import { boxesOf, copiedWords, copyParts, needsRange, offerWords, withContents, type Copies } from "./copyParts";
import { switchView } from "./arrange";
import { beside, LINED_UP, lineUp, linedUpWords, toTheRight, type Lining } from "./lineUp";
import type { Design, Drop } from "./placement";
import { containerRank } from "./containment";
import { visibleServiceNodes, type Outside, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";

// useParts is what can be done with the parts that are picked, one or several, and every way in to it: the keys, the menu
// of the right mouse button, the bar for several parts and the settings panel. What a copy is stands in copyParts.ts, and
// lining up in lineUp.ts. Putting copies down by dragging is in usePlacing.ts, which asks here for the copies.

export interface Offer { label: string; edges: ServiceEdge[]; done: string } // arrows that can be added with one press
export interface More { offer?: Offer | null; lay?: boolean } // lay: only the drawing changed, and the offer ends when it changes again

interface Options {
  nodes: ServiceNode[];
  edges: ServiceEdge[];
  drawn: ServiceNode[]; // what is on the drawing
  network: boolean; // whether the VPCs and subnets are
  enabled: boolean;
  outside: Outside;
  setNodes: (change: (nodes: ServiceNode[]) => ServiceNode[]) => void;
  setEdges: (change: (edges: ServiceEdge[]) => ServiceEdge[]) => void;
  selectedNodeID: string | null; // the part whose settings are open
  openSettings: (id: string | null) => void;
  newID: (prefix: string, taken: { id: string }[]) => string;
  designCount: number; // another number is another design
  say: (what: string, after: Design, before?: Design, more?: More) => void;
  saying?: string; // the line that is on the drawing now
  // A copied box shows a network that was hidden. With before, a drawing nobody moved anything on is arranged again.
  place: (next: Design, ids: string[], network: boolean, before?: Design) => Design;
  // Asks for the ranges of copied boxes, and then says what was done.
  fillCopies: (ids: string[], after: Design, before: Design, words: { said: string; without: string; more: More }) => void;
  move: (changes: NodeChange<ServiceNode>[]) => void;
  onDelete: (ids: string[]) => void;
  stage: RefObject<HTMLElement | null>;
  showAll: () => void;
}

// How much of the drawing is covered at the bottom by the counts and the line that says what was done. On a small one that
// line stands above the buttons for the view.
export const coveredBelow = (drawing: { width: number }) => drawing.width > 760 && window.innerWidth >= 1400 ? 96 : 140;
const inText = (target: EventTarget | null) => target instanceof Element && !!target.closest("input, select, textarea, [contenteditable]");
// Where Cmd or Ctrl with D, C and V belong to the text. A list to choose from or a box to tick holds none.
export const typing = (target: EventTarget | null) => target instanceof Element && !!target.closest("textarea, [contenteditable], input:not([type=checkbox], [type=radio], [type=range], [type=file])");
const ARROWS: Record<string, [number, number, string]> = { ArrowLeft: [-1, 0, "left"], ArrowRight: [1, 0, "right"], ArrowUp: [0, -1, "up"], ArrowDown: [0, 1, "down"] };
const MAC = /Mac|iP(hone|ad)/.test(navigator.platform);
export const KEY = { command: MAC ? "⌘" : "Ctrl+", remove: MAC ? "⌫" : "Del", undo: MAC ? "⌘Z" : "Ctrl+Z", redo: MAC ? "⇧⌘Z" : "Ctrl+Shift+Z" };

export function useParts({ nodes, edges, drawn, network, enabled, outside, setNodes, setEdges, selectedNodeID, openSettings, newID, designCount, say, saying, place, fillCopies, move, onDelete, stage, showAll }: Options) {
  const store = useStoreApi();
  const picked = drawn.filter((n) => n.selected).map((n) => n.id);
  // What is picked on the drawing, else the part whose settings are open.
  const chosen = !enabled ? [] : picked.length ? picked : selectedNodeID ? [selectedNodeID] : [];
  const nameOf = (id: string) => nodes.find((n) => n.id === id)?.data.label || "This part";
  const tell = (ariaLiveMessage: string) => store.setState({ ariaLiveMessage });

  const element = (id: string) => stage.current?.querySelector<HTMLElement>(`.react-flow__node[data-id="${CSS.escape(id)}"]`);
  const pick = (ids: string[]) => {
    setNodes((now) => now.map((n) => !!n.selected === ids.includes(n.id) ? n : { ...n, selected: ids.includes(n.id) }));
    setEdges((now) => now.some((e) => e.selected) ? now.map((e) => e.selected ? { ...e, selected: false } : e) : now);
  };
  // The keys go to the new parts, and the drawing moves only when they cannot be seen.
  const reveal = (ids: string[]) => requestAnimationFrame(() => requestAnimationFrame(() => {
    const view = stage.current?.getBoundingClientRect(), all = ids.flatMap((id) => element(id) ?? []);
    all[0]?.focus({ preventScroll: true });
    if (view && all.some((e) => { const r = e.getBoundingClientRect(); return r.left < view.left || r.top < view.top || r.right > view.right || r.bottom > view.bottom - coveredBelow(view); })) showAll();
  }));

  // ---- copies
  const copy = (ids: string[], from: Design) => copyParts(ids, from, from, newID);
  // ids are the copies of the parts that were picked. drops is what the place where they lie changed.
  const copied = (ids: string[], copies: Copies, drops: Drop[], after: Design, before: Design) => {
    const label = offerWords(copies.arrows.length, ids.length);
    pick(ids);
    openSettings(ids.length === 1 ? ids[0] : null);
    const said = copiedWords(ids, copies, drops, (id) => after.nodes.find((n) => n.id === id)?.data.label || "this part"), boxes = boxesOf(copies);
    const more = { offer: label ? { label, edges: copies.arrows, done: copies.arrows.length > 1 ? `The ${copies.arrows.length} connections are copied too.` : "The connection is copied too." } : null };
    if (boxes.length > 0) fillCopies(boxes, after, before, { said, without: needsRange(boxes.length), more });
    else say(said, after, before, more);
    reveal(ids);
  };
  // The drawing as it is when ids are on it. A box can be copied from its settings while the network is hidden.
  const showing = (ids: string[], list: ServiceNode[]) => network || list.some((n) => ids.includes(n.id) && containerRank(n.data.serviceID) > 0);
  const laid = (list: ServiceNode[], lines: ServiceEdge[], shown: boolean) => shown === network ? list : switchView(list, lines, shown, outside);
  // Copies parts of from, which is this design or another one, and puts the copies beside what there is.
  const put = (ids: string[], from: Design, foreign: boolean) => {
    const shown = showing(ids, from.nodes), now = laid(nodes, edges, shown), there = visibleServiceNodes(now, shown);
    // Next to the original where it lies now.
    const at = new Map(foreign ? [] : there.map((n) => [n.id, n])), source = { nodes: from.nodes.map((n) => { const is = at.get(n.id); return is ? { ...n, position: is.position, style: is.style } : n; }), edges: from.edges };
    const copies = copyParts(ids, source, { nodes: now, edges }, newID), parts = visibleServiceNodes(source.nodes, shown).filter((n) => ids.includes(n.id)), by = foreign ? toTheRight(parts, there) : beside(parts, there);
    const next = { nodes: [...now, ...copies.nodes.map((n) => ({ ...n, position: { x: n.position.x + by.x, y: n.position.y + by.y } }))], edges: [...edges, ...copies.edges] };
    const made = ids.map((id) => copies.of.get(id)!);
    const before = { nodes: now, edges, hidden: shown === network ? undefined : { nodes, edges } };
    copied(made, copies, [], place(next, made, shown, foreign ? undefined : before), before);
  };
  const duplicate = (ids = chosen) => { if (ids.length) put(ids, { nodes, edges }, false); };

  // What Cmd or Ctrl and C took, as it was then. In another design it comes without what it used in its own.
  const clip = useRef<{ ids: string[]; from: Design; designCount: number } | null>(null);
  const take = () => {
    clip.current = { ids: chosen, from: { nodes: laid(nodes, edges, showing(chosen, nodes)), edges }, designCount };
    tell(`${chosen.length > 1 ? `${chosen.length} parts` : nameOf(chosen[0])} copied. Paste adds ${chosen.length > 1 ? "them" : "it"}.`);
  };
  const paste = () => {
    const { ids, from, designCount: count } = clip.current!, own = withContents(ids, from), foreign = count !== designCount;
    put(ids, foreign ? { nodes: from.nodes, edges: from.edges.filter((e) => own.has(e.source) && own.has(e.target)) } : from, foreign);
  };

  // ---- several at once
  const line = (how: Lining) => {
    const { laid, stayed, units } = lineUp(how, chosen, { nodes, edges }, drawn, outside), next = withLaid(nodes, laid);
    if (laid.size) setNodes(() => next);
    else if (saying?.startsWith(LINED_UP[how])) return; // a second press leaves the line of the first one, and its Undo
    say(linedUpWords(how, laid.size, stayed, nameOf, units), { nodes: next, edges }, laid.size ? { nodes, edges } : undefined, { lay: true });
  };
  const nudge = (key: string, far: boolean) => {
    const [x, y, way] = ARROWS[key], by = far ? 10 : 1;
    move(drawn.filter((n) => chosen.includes(n.id)).map((n) => ({ type: "position", id: n.id, position: { x: n.position.x + x * by, y: n.position.y + y * by }, dragging: false })));
    tell(`Moved ${way} by ${by}.`);
  };

  // ---- the menu of a part. back is where the keys go when it is closed.
  const [menu, setMenu] = useState<{ x: number; y: number; back: HTMLElement | null } | null>(null);
  const openMenu = (id: string | null, at: { x: number; y: number }) => {
    if (id && !chosen.includes(id)) pick([id]);
    setMenu({ ...at, back: id ? element(id) ?? null : document.activeElement as HTMLElement | null });
  };
  const closeMenu = (goBack = false) => {
    if (goBack) menu?.back?.focus({ preventScroll: true });
    setMenu(null);
  };

  // The keys on the drawing. Every key that is not used here goes on to React Flow.
  const onKeyDown = (e: ReactKeyboardEvent<HTMLElement>) => {
    if (!enabled || inText(e.target)) return;
    const node = e.target as Element, id = node.classList.contains("react-flow__node") ? node.getAttribute("data-id") : null;
    const known = id !== null && nodes.some((n) => n.id === id), several = !!node.closest(".react-flow__nodesselection-rect, .parts-bar");
    if (e.key === "ContextMenu" || e.key === "F10" && e.shiftKey) {
      if (!known && !(several && chosen.length)) return;
      const r = (known ? node : element(chosen[0]) ?? node).getBoundingClientRect();
      openMenu(known ? id : null, { x: r.left + 16, y: r.top + 16 });
    } else if (e.key in ARROWS && !e.metaKey && !e.ctrlKey && !e.altKey && (known && chosen.includes(id) || several && chosen.length)) nudge(e.key, e.shiftKey);
    else return;
    e.preventDefault();
    e.stopPropagation();
  };
  // Copying works wherever the keys are, but never in a field, where these keys belong to the text.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!enabled || !(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey || document.querySelector("dialog[open], [role=dialog]")) return;
      if (typing(e.target)) return;
      const key = e.key.toLowerCase();
      if (key === "d" && chosen.length) { e.preventDefault(); if (!e.repeat) duplicate(); }
      if (key === "c" && chosen.length && !getSelection()?.toString()) take();
      if (key === "v" && clip.current) { e.preventDefault(); if (!e.repeat) paste(); }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  // An open settings panel goes with what is picked, and closes when that is several parts.
  const onPicked = (changes: NodeChange<ServiceNode>[]) => {
    const now = new Map(changes.flatMap((c) => c.type === "select" ? [[c.id, c.selected] as const] : []));
    if (!enabled || now.size === 0) return;
    const next = drawn.filter((n) => now.get(n.id) ?? n.selected).map((n) => n.id);
    if (next.length > 1) { openSettings(null); tell(`${next.length} parts selected.`); }
    else if (next.length === 1 && selectedNodeID) openSettings(next[0]);
  };

  return { chosen, pick, copy, copied, duplicate, line, remove: () => onDelete(chosen), menu, openMenu, closeMenu, onKeyDown, onPicked };
}
