import oldDesigns from "../../server/testdata/old-product/designs.json";
import networks from "../../providers/aws/testdata/blind2/networks.json";
import { CONTAINER_SIZE } from "./containment";
import type { Design } from "./placement";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";
import { templateToCanvasState } from "./templateLoader";
import type { CanvasDocument } from "./types";

// The designs that the tests of the drawing go through: every template, the designs stored by earlier versions, the
// golden network designs, and designs made up at random. Only tests use this.

export const templateFiles = import.meta.glob<CanvasDocument>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });
const templates = Object.entries(templateFiles).map(([path, canvas]) => [path.split("/").at(-2)!, canvas] as const);
const old = Object.entries(oldDesigns as unknown as Record<string, { canvas: CanvasDocument }>).map(([name, d]) => [`old ${name}`, d.canvas] as const);
const drawings = (networks as unknown as { id: string; canvas: CanvasDocument }[]).map((d) => [d.id, d.canvas] as const);

// A design from nothing: up to two VPCs, subnets in up to three zones, services anywhere, arrows anywhere.
export function randomDesign(seed: number): Design {
  let state = seed;
  const next = () => ((state = (state * 1103515245 + 12345) % 2147483648) / 2147483648), upTo = (n: number) => Math.floor(next() * n), pick = <T,>(list: T[]) => list[upTo(list.length)];
  const nodes: ServiceNode[] = [], edges: ServiceEdge[] = [];
  const add = (id: string, serviceID: string, nodeType: ServiceNode["data"]["nodeType"], zone?: string) => {
    nodes.push({ id, type: "golden", position: { x: upTo(2000), y: upTo(1000) }, ...(CONTAINER_SIZE[serviceID] ? { style: { ...CONTAINER_SIZE[serviceID] } } : { measured: { width: 220, height: 100 + upTo(80) } }),
      data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: next() < 0.8 || undefined, availabilityZone: zone } });
    return id;
  };
  const link = (source: string, target: string, edgeType: "contained_in" | "routes_to" | "depends_on") => edges.push({ id: `${edgeType}:${source}:${target}`, source, target, data: { edgeType } });
  const vpcs = Array.from({ length: upTo(3) }, (_, i) => add(`vpc ${i}`, "aws_vpc", "network_boundary"));
  const subnets = Array.from({ length: upTo(8) }, (_, i) => { const zone = pick(["a", "b", "c", undefined]); return add(next() < 0.7 ? `${pick(["app", "data", "web"])}-${zone ?? i}-${i}` : `net ${i}`, "aws_subnet", "network_boundary", zone); });
  for (const s of subnets) if (vpcs.length && next() < 0.8) link(s, pick(vpcs), "contained_in");
  const group = add("group", "aws_db_subnet_group", "network_boundary");
  for (const s of subnets) if (next() < 0.3) link(s === "" ? s : group, s, "contained_in");
  const services = Array.from({ length: 1 + upTo(12) }, (_, i) => add(`service ${i}`, pick(["aws_instance", "aws_lb", "aws_db_instance", "aws_s3_bucket", "aws_sqs_queue"]), "compute"));
  const rules = add("rules", "aws_security_group", "network_boundary");
  for (const s of services) {
    const many = pick([0, 1, 1, 2, 2, 3]), some = [...subnets].sort(() => next() - 0.5).slice(0, many);
    if (next() < 0.15) link(s, group, "contained_in"); else for (const id of some) link(s, id, "contained_in");
    if (next() < 0.3) link(s, rules, "depends_on");
    if (next() < 0.8) link(s, pick(services), "routes_to");
  }
  return { nodes, edges };
}

export const everyDesign: [string, Design][] = [
  ...[...templates, ...old, ...drawings].map(([name, canvas]): [string, Design] => [name, templateToCanvasState({ canvas, layout: {} })]),
  ...Array.from({ length: 200 }, (_, i): [string, Design] => [`random ${i}`, randomDesign(i + 1)]),
];
