import { containerRank } from "./containment";
import type { Box } from "./arrowRoutes";
import type { CanvasNodeData } from "./types";

// boxTitle.ts: the two lines at the top of a VPC or a subnet, for the box itself and for the arrows, which stay off
// them. The name comes first: what else is said takes the room that is left.

export const MARK_WORDS = { public: "public", private: "private", isolated: "isolated", not_assessable: "public or private?" } as const;

const SIDE = 10, ICON = 24, GAP = 8;
// The width of words, a little generous, because it is not measured.
const wide = { name: (text: string) => text.length * 6.6, line: (text: string) => text.length * 5.8, mark: (text: string) => text.length * 5.8 + 14 };

// How far the name of a box reaches from its left border, with the icon in front of it.
export const nameReaches = (name: string) => SIDE + ICON + wide.name(name) + GAP;

export interface BoxTitle {
  name: string;
  line: string;
  markBeside: "name" | "line";
  icon: boolean;
  places: Box[]; // where the words stand, and the mark, from the corner of the box
}

// A subnet is drawn in its VPC, so its name does not say the name of the VPC again.
export function nameInBox(name: string, around: string | undefined): string {
  if (!around || !name.toLowerCase().startsWith(around.toLowerCase())) return name;
  const rest = name.slice(around.length), own = rest.replace(/^[\s·:|/_–—-]+/, "");
  return own && own !== rest ? own : name;
}

export function boxTitle(data: CanvasNodeData, width: number): BoxTitle {
  const vpc = containerRank(data.serviceID) === 1, name = nameInBox(data.label, data.boxAround);
  const mark = !vpc && data.subnetFact ? wide.mark(MARK_WORDS[data.subnetFact.visibility]) : 0;
  const icon = vpc || !!data.subnetFact && data.subnetFact.visibility !== "not_assessable";
  const before = SIDE + (icon ? ICON : 0), markBeside = mark && before + wide.name(name) + GAP + mark + SIDE > width ? "line" : "name";
  const own = [vpc ? undefined : data.availabilityZone, data.cidrBlock].filter((w): w is string => !!w);
  const room = width - 2 * SIDE - (markBeside === "line" ? mark + GAP : 0);
  const longest = (start: string, more: string[]) => more.reduce((line, part) => wide.line(`${line} · ${part}`) <= room ? `${line} · ${part}` : line, start);
  const kind = vpc ? "VPC" : "Subnet", says = [...name === kind ? [] : [kind], ...own], parts = data.boxParts ?? [];
  const line = markBeside === "line" && own.length ? longest(own[0], own.slice(1)) : says.length ? longest(says.join(" · "), parts) : longest(parts[0] ?? "", parts.slice(1));
  const words = Math.min(width, Math.max(before + wide.name(name), SIDE + wide.line(line)) + 14);
  return { name, line, markBeside, icon, places: [{ x: 0, y: 0, width: words, height: 48 },
    ...(mark ? [{ x: width - Math.min(width, mark + SIDE), y: markBeside === "name" ? 0 : 20, width: Math.min(width, mark + SIDE), height: 28 }] : [])] };
}
