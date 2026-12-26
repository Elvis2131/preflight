import type { Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";

// containment.ts: where a part lies on the drawing, and nothing else. It says which of the boxes on the drawing (VPCs
// and subnets) a part lies in; placement.ts turns that into the contained_in edges of the document. It decides nothing
// about validity: whether a placement is allowed is the SERVER's call (core.ValidateCanvasPlacement, error_code
// invalid_placement).
//
// Only boxes that are DRAWN take anything in. The functions here get the parts on the drawing and never the whole
// design, so a network that is hidden cannot catch a card that happens to be moved over where it would be.
//
// Nesting (mirrors core/canvas.go's CanvasNode doc): resource → subnet → VPC, as contained_in edges, plus the subnet's
// own availability_zone attribute. An Availability Zone is an attribute, not a node, as in Terraform.

type Part = Node<CanvasNodeData>;
export interface Rect { x: number; y: number; w: number; h: number }

const RANK: Record<string, number> = { aws_vpc: 1, aws_subnet: 2 };

// The size of a box when it is dropped. A card and its title fit in a subnet, and two subnets fit in a VPC.
export const CONTAINER_SIZE: Record<string, { width: number; height: number }> = {
  aws_vpc: { width: 560, height: 380 },
  aws_subnet: { width: 260, height: 190 },
};

export const CARD_WIDTH = 220;
export const NAME_LINE = 52; // the height of the line with the name
const ENDPOINT_WIDTH = 180; // a VPC endpoint is a small card

// How many lines the name of a service takes on its card. A word that does not fit goes on the next line, and one that is
// longer than a line is broken. The letters have about the width that they have on the screen.
const NAME_WIDTH = 162, NAME_LEADING = 18;
const letter = (c: string) => /[iljI|.,:;'!/ ]/.test(c) ? 4 : /[frt1()[\]"-]/.test(c) ? 5.5 : /[mwMW%@]/.test(c) ? 11.8 : /[A-Z&]/.test(c) ? 9.2 : 7.9;
export function nameLines(name: string): number {
  let lines = 1, x = 0;
  for (const word of name.split(/(?<=[ -])/)) {
    const wide = [...word.trimEnd()].reduce((sum, c) => sum + letter(c), 0);
    if (x > 0 && x + wide > NAME_WIDTH) { lines++; x = 0; }
    if (wide > NAME_WIDTH) { lines += Math.ceil(wide / NAME_WIDTH) - 1; x = wide % NAME_WIDTH; } else x += wide + (word.endsWith(" ") ? letter(" ") : 0);
  }
  return lines;
}
export const moreForName = (name: string) => NAME_LEADING * (nameLines(name) - 1);
// Until a card has been measured. One that an app can be linked to has a line more, and so has one with a long name.
const cardHeight = ({ data }: Part) => data.serviceID === "aws_vpc_endpoint" ? 33 + 16 * Math.ceil(data.label.length / 18) : (data.nodeType === "compute" || data.nodeType === "container_workload" ? 128 : 104) + moreForName(data.label);

export function containerRank(serviceID: string | undefined): number {
  return serviceID ? (RANK[serviceID] ?? 0) : 0;
}

export function rectOf(n: Part): Rect {
  const style = (n.style ?? {}) as { width?: number; height?: number };
  // The size a box was drawn with wins over the size React Flow measured, which comes later.
  return { ...n.position, w: style.width ?? n.measured?.width ?? n.width ?? (n.data.serviceID === "aws_vpc_endpoint" ? ENDPOINT_WIDTH : CARD_WIDTH), h: style.height ?? n.measured?.height ?? n.height ?? cardHeight(n) };
}

export const right = (r: Rect) => r.x + r.w;
export const bottom = (r: Rect) => r.y + r.h;
export const overlaps = (a: Rect, b: Rect, margin = 0) =>
  a.x < right(b) + margin && b.x < right(a) + margin && a.y < bottom(b) + margin && b.y < bottom(a) + margin;
// How far the cards that lie over the upper border of a box reach into it. Its name stands below them.
export const overTop = (box: Rect, cards: Rect[]) => Math.max(0, ...cards.filter((r) => r.y < box.y && r.x < right(box) && box.x < right(r)).map((r) => bottom(r) - box.y));
export const holds = (box: Rect, r: Rect) => r.x >= box.x && r.y >= box.y && right(r) <= right(box) && bottom(r) <= bottom(box);

export const boundsOf = (rects: Rect[]): Rect => {
  const x = Math.min(...rects.map((r) => r.x)), y = Math.min(...rects.map((r) => r.y));
  return { x, y, w: Math.max(...rects.map(right)) - x, h: Math.max(...rects.map(bottom)) - y };
};

// How much of a part lies on a box, from 0 to 1.
export function shareOn(part: Rect, box: Rect): number {
  const w = Math.min(right(part), right(box)) - Math.max(part.x, box.x), h = Math.min(bottom(part), bottom(box)) - Math.max(part.y, box.y);
  return w > 0 && h > 0 ? (w * h) / (part.w * part.h) : 0;
}

// THE rule. A part is in every subnet that a third of it or more lies on, and in the one VPC that most of it lies on,
// from a third as well. A load balancer laid across two subnets is so in both, and a corner that sticks out changes nothing.
const ENOUGH = 1 / 3 - 1e-9;
// Two subnets drawn by hand often stand further apart than Arrange puts them, and then a third of a card cannot lie on
// each. A part that bridges the space between them is in both when each has at least three eighths of what can lie on
// them, and enough to be seen. The two are in one VPC: what lies between two VPCs is in neither of them.
const OF_THE_REST = 3 / 8;
export const SEEN = 12; // px of a card on a box

const bridges = (part: Rect, a: Rect, b: Rect): boolean => (["x", "y"] as const).some((from) => {
  const size = from === "x" ? "w" : "h", [p, q] = a[from] <= b[from] ? [a, b] : [b, a];
  const end = part[from] + part[size], gap = q[from] - p[from] - p[size];
  if (gap < 0 || p[from] + p[size] - part[from] < SEEN || end - q[from] < SEEN) return false;
  const enough = Math.min(ENOUGH, OF_THE_REST * (1 - gap / part[size]) - 1e-9);
  return shareOn(part, a) >= enough && shareOn(part, b) >= enough;
});

export interface Under { subnets: string[]; vpc: string | null }
export const NOWHERE: Under = { subnets: [], vpc: null };

const byShare = (drawn: Part[], share: (box: Part) => number) => drawn.map((b) => ({ id: b.id, at: rectOf(b), share: share(b) })).filter((b) => b.share > 0).sort((a, b) => b.share - a.share);
const boxesOf = (drawn: Part[], rank: number, self?: string) => drawn.filter((b) => b.id !== self && containerRank(b.data.serviceID) === rank);

export function boxesUnder(part: Part, drawn: Part[], at: Rect = rectOf(part)): Under {
  const on = (rank: number, r = at) => byShare(boxesOf(drawn, rank, part.id), (b) => shareOn(r, rectOf(b))), subnets = on(2), [vpc] = on(1);
  const together = (a: Rect, b: Rect) => bridges(at, a, b) && on(1, a)[0]?.id === on(1, b)[0]?.id;
  return { subnets: subnets.filter((b) => b.share >= ENOUGH || subnets.some((other) => other !== b && together(b.at, other.at))).map((b) => b.id), vpc: vpc?.share >= ENOUGH ? vpc.id : null };
}

// Something new is dropped where the mouse points, and the box under the mouse is the one that is meant.
export function boxesAt(p: { x: number; y: number }, drawn: Part[]): Under {
  const on = (rank: number) => boxesOf(drawn, rank).filter((b) => holds(rectOf(b), { ...p, w: 0, h: 0 })).map((b) => b.id);
  return { subnets: on(2), vpc: on(1)[0] ?? null };
}
