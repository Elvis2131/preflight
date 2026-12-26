import { createContext } from "react";
import type { DesignFix, DesignProblem, RuleHint } from "./api";
import { placeOf, type Design } from "./placement";
import type { ServiceNode } from "./serviceConfiguration";

// What the server says about the network while it is drawn, for the settings of its parts. The server finds what is wrong
// and works out every range and zone; the settings show it and have the button.

export interface NetworkHelp {
  problems: DesignProblem[];
  ranges: Map<string, string>; // how many addresses a VPC or subnet has, by id
  regions: string[]; // of the project
  hints?: RuleHint[]; // questions about fields of rules
  onFix: (fix: DesignFix) => void;
  onHint?: (fix: DesignFix) => void;
  onAddSubnet: (vpcID: string) => void;
  onAddZone: (vpcID: string) => void;
}

export const NetworkHelpContext = createContext<NetworkHelp>({ problems: [], ranges: new Map(), regions: [], onFix: () => {}, onAddSubnet: () => {}, onAddZone: () => {} });

// Where in the settings a problem is shown: at the field it is about, or at the top.
const FIELD: Record<string, "range" | "zone"> = {
  network_range: "range", subnet_range: "range", missing_range: "range", range_start: "range", networks_overlap: "range", outside_project_range: "range",
  zone_region: "zone", zone_unlisted: "zone", missing_zone: "zone",
};
export type Place = "range" | "zone" | "top";

export interface PartProblem { problem: DesignProblem; says: string }

// partProblems are the problems of one part, for one place in its settings. One that is about several parts says
// something about each. Anything else belongs to the first part it names. The card and the settings of a VPC endpoint say
// what is wrong with it themselves.
export function partProblems(problems: DesignProblem[], id: string, at?: Place): PartProblem[] {
  return problems.flatMap((problem) => {
    if (problem.code === "endpoint") return [];
    if (at && (FIELD[problem.code] ?? "top") !== at) return [];
    const part = problem.parts?.find((p) => p.id === id);
    if (part) return [{ problem, says: part.says }];
    return problem.about[0] === id || problem.code === "networks_overlap" && problem.about.includes(id) ? [{ problem, says: problem.title }] : [];
  });
}

// hintAt is the question about one field of a rule. One about something that is not in the field any more is out of date.
export const hintAt = (hints: RuleHint[], id: string, rule: number, field: RuleHint["field"], value: string | number | undefined): RuleHint | undefined =>
  hints.find((h) => h.node_id === id && h.rule === rule && h.field === field && h.typed === String(value ?? "").trim());

// hintFixes are the repairs of the questions, each under a name of its own.
export const hintFixes = (hints: RuleHint[]) => hints.map((h) => ({ id: `${h.node_id} ${h.rule} ${h.field}`, fixes: h.fix ? [h.fix] : [] }));

// fixesAt are the repairs as the settings of one part offer them: the ones that change this part come first.
export function fixesAt(id: string, fixes: DesignFix[]): DesignFix[] {
  const here = (f: DesignFix) => f.change.replace_nodes.some((n) => n.id === id);
  return [...fixes.filter(here), ...fixes.filter((f) => !here(f))];
}

// marks has a line for each part that something must be done about.
export function marks(problems: DesignProblem[]): Map<string, string> {
  const must = problems.filter((p) => p.level === "must_fix");
  const ids = new Set(must.flatMap((p) => [...p.about, ...p.parts?.map((x) => x.id) ?? []]));
  return new Map([...ids].flatMap((id) => {
    const said = partProblems(must, id).map((p) => p.says);
    return said.length > 0 ? [[id, said.join(". ")] as const] : [];
  }));
}

// zoneNames says for each zone which other subnets of the same VPC are in it.
export function zoneNames(node: ServiceNode, design: Design): Map<string, string[]> {
  const vpc = placeOf(node.id, design).vpc, out = new Map<string, string[]>();
  for (const n of design.nodes) {
    const zone = n.data.availabilityZone;
    if (n.id === node.id || n.data.serviceID !== "aws_subnet" || !zone || placeOf(n.id, design).vpc !== vpc) continue;
    out.set(zone, [...out.get(zone) ?? [], n.data.label]);
  }
  return out;
}
