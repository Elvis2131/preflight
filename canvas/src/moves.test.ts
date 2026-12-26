import { describe, expect, it } from "vitest";
import { arrange, openView, switchView } from "./arrange";
import { takenAlong } from "./boxRoom";
import { boxesUnder, containerRank, CONTAINER_SIZE, holds, overlaps, rectOf } from "./containment";
import { afterDrop, afterSetting, underNew, type View } from "./moves";
import { dropHints, dropsInWords, heightsOf, placeIsShown, placeOf, summaryOf, takes, type Design, type Drop } from "./placement";
import { serialize } from "./serialize";
import { configurationSpecs, replaceAttachment, settableSpecs, SPECS, visibleServiceNodes, attachedResources, type ServiceEdge, type ServiceNode } from "./serviceConfiguration";
import { everyDesign } from "./testDesigns";

// The drawing and the design say the same after every change, whatever came before it.

const outside = (n: ServiceNode) => ["aws_s3_bucket", "aws_sqs_queue", "aws_dynamodb_table"].includes(n.data.serviceID ?? "");
const shown: View = { network: true, outside };
const part = (id: string, serviceID: string, nodeType: ServiceNode["data"]["nodeType"], x = 0, y = 0): ServiceNode => ({
  id, type: "golden", position: { x, y }, ...(CONTAINER_SIZE[serviceID] ? { style: { ...CONTAINER_SIZE[serviceID] } } : { measured: { width: 220, height: 100 } }),
  data: { label: id, serviceID, nodeType, capability: {}, placedOnCanvas: true },
});
const inside = (source: string, target: string): ServiceEdge => ({ id: `${source}:${target}`, source, target, data: { edgeType: "contained_in" } });
const get = (d: Design, id: string) => d.nodes.find((n) => n.id === id)!;
const nameOf = (d: Design) => (id: string) => get(d, id).data.label;

// Where the picture says something else than the design.
function disagreements(d: Design): string[] {
  const out: string[] = [], drawn = visibleServiceNodes(d.nodes, true);
  for (const n of drawn) {
    const under = boxesUnder(n, drawn), { subnets, vpc } = placeOf(n.id, d);
    if (takes(n) === "nothing") continue;
    if (containerRank(n.data.serviceID) === 2) { if (under.vpc !== vpc) out.push(`${n.id} is drawn in ${under.vpc}, the design says ${vpc}`); continue; }
    const wrong = under.subnets.filter((s) => !subnets.includes(s));
    if (wrong.length) out.push(`${n.id} lies on ${wrong}, the design says ${subnets}`);
    if (subnets.length && under.vpc && under.vpc !== vpc) out.push(`${n.id} is drawn in ${under.vpc}, the design says ${vpc}`);
    if (takes(n) === "vpc") continue;
    const says = summaryOf(n, d, drawn, true, outside)?.all ?? "";
    // The part with the name is what one reads, and over the border between two subnets the card without the words about its place.
    const at = rectOf(n), reads = [60, at.h, heightsOf(n, d)[1]].some((h) => placeIsShown(n, d, drawn, boxesUnder(n, drawn, { ...at, h: Math.min(at.h, h) })));
    if (!reads && !(subnets.length ? subnets : vpc ? [vpc] : []).every((s) => says.includes(get(d, s).data.label))) out.push(`${n.id} is in ${subnets}, which is neither drawn nor said: ${says}`);
    if (!subnets.length && !vpc && under.vpc && !outside(n) && !says.includes("Not in a subnet yet")) out.push(`${n.id} looks as if it were in ${under.vpc}`);
  }
  return out;
}

// The page as a person uses it: drags the parts with these ids by dx and dy.
function drag(d: Design, ids: string[], dx: number, dy: number): Design & { drops: Drop[] } {
  const moves = new Set([...ids, ...takenAlong(ids, d, visibleServiceNodes(d.nodes, true), outside)]);
  const now = d.nodes.map((n) => moves.has(n.id) ? { ...n, position: { x: n.position.x + dx, y: n.position.y + dy } } : n);
  return afterDrop(ids, d, now, { ...shown, room: true });
}
const remove = (d: Design, id: string): Design => afterSetting(d, { nodes: d.nodes.filter((n) => n.id !== id), edges: d.edges.filter((e) => e.source !== id && e.target !== id) }, shown);
// openView lays out cards that nobody has measured yet. The ones here have a size of their own.
const opened = (d: Design): Design => ({ nodes: arrange(openView(d.nodes, d.edges, true, outside).nodes, d.edges, true, outside), edges: d.edges });

const small = (): Design => ({
  nodes: [part("Main", "aws_vpc", "network_boundary", 0, 0), { ...part("A", "aws_subnet", "network_boundary", 20, 60) }, part("B", "aws_subnet", "network_boundary", 304, 60), part("app", "aws_instance", "compute", 36, 200), part("lb", "aws_lb", "load_balancer", 182, 100)],
  edges: [inside("A", "Main"), inside("B", "Main"), inside("app", "A"), inside("lb", "A"), inside("lb", "B")],
});

describe("a change of the drawing", () => {
  it("moves two subnets out of their VPC with the service that lies across them", () => {
    const d = drag(small(), ["A", "B"], 0, 900), from = small();
    for (const id of ["A", "B"]) expect(placeOf(id, d).vpc, id).toBeNull();
    expect(get(d, "lb").position.y - get(from, "lb").position.y).toBe(get(d, "A").position.y - get(from, "A").position.y);
    expect(placeIsShown(get(d, "lb"), d, d.nodes)).toBe(true);
    expect(disagreements(d)).toEqual([]);
  });

  it("keeps a service in two subnets that leave their VPC one after the other", () => {
    const one = drag(small(), ["A"], 0, 900), both = drag(one, ["B"], 0, 900);
    for (const d of [one, both]) {
      expect(placeOf("lb", d).subnets).toEqual(["A", "B"]);
      expect(disagreements(d)).toEqual([]);
    }
  });

  it("moves a database out of the subnets that it was only in through a subnet group, when the group is deleted", () => {
    const at = small(), d: Design = { nodes: [...at.nodes, part("orders", "aws_db_instance", "managed_database", 182, 230), part("group", "aws_db_subnet_group", "network_boundary", 900, 500)], edges: [...at.edges.filter((e) => e.source !== "app"), inside("orders", "group"), inside("group", "A"), inside("group", "B")] };
    const tidy = afterSetting({ nodes: d.nodes, edges: [] }, d, shown);
    expect(placeIsShown(get(tidy, "orders"), tidy, tidy.nodes)).toBe(true);
    const gone = remove(tidy, "group");
    expect(placeOf("orders", gone).subnets).toEqual([]);
    expect(disagreements(gone)).toEqual([]);
    expect(rectOf(get(gone, "Main")).w).toBeLessThan(1500);
  });

  it("says nothing when a service is moved out of a subnet that it is in through something else", () => {
    const at = small(), d: Design = { nodes: [...at.nodes, part("cluster", "aws_ecs_cluster", "container_workload", 40, 300)], edges: [...at.edges.filter((e) => e.source !== "app"), inside("cluster", "A"), inside("app", "cluster")] };
    expect(placeOf("app", d).subnets).toEqual(["A"]);
    const away = drag(d, ["app"], 1500, 900);
    expect(away.edges).toBe(d.edges);
    expect(away.drops).toEqual([]);
    const intoB = drag(d, ["app"], 284, 0);
    expect(placeOf("app", intoB).subnets).toEqual(["A", "B"]);
    expect(dropsInWords(intoB.drops, nameOf(d))).toBe("app is now in B.");
  });

  it("takes a service to the other VPC with its subnet, also when an old design names the VPC twice", () => {
    const at = small(), d: Design = { nodes: [...at.nodes, part("Other", "aws_vpc", "network_boundary", 0, 2000)], edges: [...at.edges, inside("app", "Main"), inside("lb", "Main")] };
    const moved = drag(d, ["A"], 0, 2000);
    expect(placeOf("A", moved).vpc).toBe("Other");
    expect(attachedResources("app", SPECS.vpc, moved.nodes, moved.edges)).toEqual([]);
    expect(placeOf("app", moved)).toEqual({ subnets: ["A"], vpc: "Other" });
    // lb is still in B, which stayed.
    expect(attachedResources("lb", SPECS.vpc, moved.nodes, moved.edges).map((n) => n.id)).toEqual(["Main"]);
    const set = afterSetting(d, { nodes: d.nodes, edges: replaceAttachment("A", SPECS.vpc, ["Other"], d.nodes, d.edges) }, shown);
    expect(placeOf("app", set)).toEqual({ subnets: ["A"], vpc: "Other" });
    expect(disagreements(set)).toEqual([]);
  });

  it("keeps the size of two subnets that share services, when one is dragged to a corner of the other with a third one beside it", () => {
    const large = (id: string, x: number): ServiceNode => ({ ...part(id, "aws_subnet", "network_boundary", x, 46), style: { width: 252, height: 983 } });
    const d: Design = {
      nodes: [{ ...part("Main", "aws_vpc", "network_boundary", 0, 0), style: { width: 1194, height: 1497 } }, large("A", 322), large("B", 620), large("C", 918),
        part("one", "aws_lb", "load_balancer", 487, 92), part("two", "aws_lb", "load_balancer", 487, 234), part("three", "aws_lb", "load_balancer", 785, 92)],
      edges: [inside("A", "Main"), inside("B", "Main"), inside("C", "Main"), inside("one", "A"), inside("one", "B"), inside("two", "A"), inside("two", "B"), inside("three", "B"), inside("three", "C")],
    };
    for (const [dx, dy] of [[525, 857], [400, 900], [350, 950]]) {
      const after = drag(d, ["A"], dx, dy);
      expect(disagreements(after)).toEqual([]);
      for (const id of ["A", "B", "C"]) expect(rectOf(get(after, id)).w, `${id} after ${dx}, ${dy}`).toBeLessThan(800);
      expect(rectOf(get(after, "Main")).w).toBeLessThan(2500);
    }
  });

  it("makes room for a card that becomes a subnet in its settings", () => {
    const d: Design = { nodes: [part("rules", "aws_security_group", "network_boundary", 0, 0), part("app", "aws_instance", "compute", 20, 60)], edges: [] };
    const next = d.nodes.map((n) => n.id === "rules" ? part("rules", "aws_subnet", "network_boundary", 0, 0) : n);
    const after = afterSetting(d, { nodes: next, edges: [] }, shown);
    expect(placeOf("app", after).subnets).toEqual([]);
    expect(disagreements(after)).toEqual([]);
  });

  it.each([["aws_vpc", "a VPC"], ["aws_security_group", "a security group"], ["aws_nat_gateway", "a NAT gateway"]])("leaves nothing in a subnet that becomes %s", (serviceID) => {
    const d = small(), after = afterSetting(d, { nodes: d.nodes.map((n) => n.id === "A" ? part("A", serviceID, "network_boundary", 20, 60) : n), edges: d.edges }, shown);
    expect(placeOf("app", after)).toEqual({ subnets: [], vpc: null });
    expect(placeOf("lb", after).subnets).toEqual(["B"]);
    expect(after.edges.filter((e) => e.source === "A" || e.target === "A")).toEqual([]);
    expect(disagreements(after)).toEqual([]);
  });

  it("puts what is let go between two subnets into both, also near their lower border", () => {
    const d = small(), { measured: _, ...store } = part("store", "aws_db_instance", "managed_database", 292 - 110, 230 - 26);
    const at = underNew(store, d.nodes, { x: 292, y: 230 }); // A and B end at 250, and nobody knows yet how tall the card will be
    expect(at.subnets.toSorted()).toEqual(["A", "B"]);
    const after = afterDrop(["store"], d, [...d.nodes, store], { ...shown, room: true, at });
    expect(placeOf("store", after).subnets.toSorted()).toEqual(["A", "B"]);
    expect(disagreements(after)).toEqual([]);
  });

  it("puts an internet gateway into the VPC that it lies on, when the mouse points at a subnet of its own beside it", () => {
    const d: Design = { nodes: [part("Main", "aws_vpc", "network_boundary", 300, 0), part("Loose", "aws_subnet", "network_boundary", 20, 0)], edges: [] };
    const { measured: _, ...igw } = part("igw", "aws_internet_gateway", "network_boundary", 200, 60);
    const after = afterDrop(["igw"], d, [...d.nodes, igw], { ...shown, room: true, at: underNew(igw, d.nodes, igw.position) });
    expect(placeOf("igw", after).vpc).toBe("Main");
    expect(disagreements(after)).toEqual([]);
  });

  it("moves a security group that becomes a NAT gateway off a subnet that it is not in", () => {
    const d: Design = { nodes: [...small().nodes, part("rules", "aws_security_group", "network_boundary", 340, 200)], edges: small().edges };
    const after = afterSetting(d, { nodes: d.nodes.map((n) => n.id === "rules" ? { ...n, data: { ...n.data, serviceID: "aws_nat_gateway" } } : n), edges: d.edges }, shown);
    expect(placeOf("rules", after).subnets).toEqual([]);
    expect(disagreements(after)).toEqual([]);
  });

  it("takes a NAT gateway that becomes a security group out of its subnet, and keeps the VPC of an internet gateway", () => {
    const at = small(), d: Design = { nodes: [...at.nodes, part("nat", "aws_nat_gateway", "network_boundary", 40, 300), part("igw", "aws_internet_gateway", "network_boundary", 40, 320)], edges: [...at.edges, inside("nat", "A"), inside("igw", "Main")] };
    const after = afterSetting(d, { nodes: d.nodes.map((n) => ["nat", "igw"].includes(n.id) ? { ...n, data: { ...n.data, serviceID: "aws_security_group" } } : n), edges: d.edges }, shown);
    expect(placeOf("nat", after)).toEqual({ subnets: [], vpc: null });
    expect(placeOf("igw", after).vpc).toBe("Main");
  });
});

describe("a service that is in nothing yet", () => {
  it.each([["a new VPC", "Main", 41], ["its upper border just under the name", "Main", 55]])("lies in the VPC that comes under it and says so, or lies beside it: %s", (_what, id, y) => {
    const loose = part("app", "aws_instance", "compute", 634, 0), start: Design = { nodes: [loose], edges: [] };
    const box = part(id, "aws_vpc", "network_boundary", 544, y), d = afterDrop([id], start, [...start.nodes, box], { ...shown, room: true });
    expect(disagreements(d)).toEqual([]);
    const card = rectOf(get(d, "app")), vpc = rectOf(get(d, id));
    expect(holds(vpc, card) || !overlaps(vpc, card), JSON.stringify([card, vpc])).toBe(true);
    expect(d.edges).toEqual([]);
  });
});

describe("any row of changes, from any design", () => {
  it.each(everyDesign)("%s: opens, and the drawing agrees with the design after every step", (name, start) => {
    const doc = JSON.stringify(serialize(start.nodes, start.edges));
    let d = opened(start), seed = [...name].reduce((sum, c) => sum * 31 + c.charCodeAt(0) | 0, 7) >>> 0;
    const next = () => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648), upTo = (n: number) => Math.floor(next() * n), pick = <T,>(list: T[]) => list[upTo(list.length)];
    expect(JSON.stringify(serialize(d.nodes, d.edges))).toBe(doc);
    // A service can be in subnets of two VPCs, in a design from elsewhere. Its card then names the subnets.
    const inTwo = (n: ServiceNode) => new Set(placeOf(n.id, d).subnets.map((s) => placeOf(s, d).vpc)).size > 1;
    const wrong = () => disagreements(d).filter((line) => !d.nodes.some((n) => inTwo(n) && line.startsWith(`${n.id} is drawn in`)));
    expect(wrong()).toEqual([]);
    const wide = () => { const drawn = visibleServiceNodes(d.nodes, true).map(rectOf); return Math.max(...drawn.map((r) => r.x + r.w)) - Math.min(...drawn.map((r) => r.x)) + Math.max(...drawn.map((r) => r.y + r.h)) - Math.min(...drawn.map((r) => r.y)); };
    for (let step = 0; step < 12; step++) {
      const size = wide(), was = d, drawn = visibleServiceNodes(d.nodes, true), before = JSON.stringify(serialize(d.nodes, d.edges)), act = next();
      if (drawn.length === 0) return;
      let what = "", far = 0;
      if (act < 0.55) {
        const ids = [...new Set(Array.from({ length: next() < 0.75 ? 1 : 2 + upTo(3) }, () => pick(drawn).id))], first = rectOf(get(d, ids[0]));
        const box = next() < 0.8 ? rectOf(pick(drawn)) : { x: upTo(3000) - 500, y: upTo(2000) - 500, w: 1, h: 1 };
        const dx = Math.round(box.x + (next() * 1.2 - 0.3) * box.w - first.x), dy = Math.round(box.y + (next() * 1.2 - 0.3) * box.h - first.y);
        const after = drag(d, ids, dx, dy);
        what = `drag ${ids} by ${dx}, ${dy}`;
        far = Math.abs(dx) + Math.abs(dy);
        // What the boxes say before the drop is what it does, and a design that changed says so.
        for (const { dropped } of after.drops) for (const [id] of dropHints(dropped, nameOf(d))) expect([...dropped.into, ...dropped.outOf, dropped.staysOutside], what).toContain(id);
        const changed = JSON.stringify(serialize(after.nodes, after.edges)) !== before;
        if (changed) expect(dropsInWords(after.drops, nameOf(d)), what).not.toBeNull();
        for (const { node, dropped } of after.drops) if (dropped.outOf.length) for (const id of dropped.outOf) expect(placeOf(node.id, after).subnets, `${what}: ${node.id} is said to be out of ${id}`).not.toContain(id);
        d = after;
      } else if (act < 0.65) {
        const [type, kind] = pick([["aws_instance", "compute"], ["aws_subnet", "network_boundary"], ["aws_vpc", "network_boundary"], ["aws_s3_bucket", "object_store"], ["aws_security_group", "network_boundary"], ["aws_internet_gateway", "network_boundary"], ["aws_nat_gateway", "network_boundary"]] as const), on = rectOf(pick(drawn));
        const id = `new ${step}`;
        // It has no size of its own until the browser has drawn it.
        const { measured, ...one } = part(id, type, kind, on.x + upTo(on.w), on.y + upTo(on.h));
        const placed = afterDrop([id], d, [...d.nodes, one], { ...shown, room: true, at: underNew(one, drawn, one.position) });
        d = { nodes: placed.nodes.map((n) => n.id === id && measured ? { ...n, measured: { width: 220, height: 70 } } : n), edges: placed.edges };
        what = `new ${type}`;
      } else if (act < 0.75) {
        const id = pick(d.nodes).id;
        d = remove(d, id);
        what = `delete ${id}`;
      } else if (act < 0.9) {
        const n = pick(d.nodes.filter((x) => configurationSpecs(x).length)) ?? d.nodes[0], spec = pick(settableSpecs(n, d.nodes, d.edges, outside));
        if (!spec) continue;
        const some = d.nodes.filter((x) => x.data.serviceID === spec.serviceID && next() < 0.4).map((x) => x.id);
        d = afterSetting(d, { nodes: d.nodes, edges: replaceAttachment(n.id, spec, some, d.nodes, d.edges) }, shown);
        what = `${n.id}: ${spec.label} = ${some}`;
      } else if (act < 0.92) {
        const one = pick(drawn.filter((n) => n.data.nodeType === "network_boundary"));
        if (!one) continue;
        const type = pick(["aws_vpc", "aws_subnet", "aws_security_group", "aws_nat_gateway"].filter((t) => t !== one.data.serviceID)), { style: _, ...rest } = one;
        d = afterSetting(d, { nodes: d.nodes.map((n) => n.id === one.id ? { ...rest, ...(CONTAINER_SIZE[type] ? { style: { ...CONTAINER_SIZE[type] } } : { measured: { width: 220, height: 100 } }), data: { ...n.data, serviceID: type, placedOnCanvas: true } } : n), edges: d.edges }, shown);
        what = `${one.id} becomes ${type}`;
      } else if (act < 0.96) {
        d = { ...d, nodes: switchView(switchView(d.nodes, d.edges, false, outside), d.edges, true, outside) };
        what = "hide and show the network";
        expect(JSON.stringify(serialize(d.nodes, d.edges))).toBe(before);
      } else {
        d = { ...d, nodes: arrange(d.nodes, d.edges, true, outside) };
        what = "arrange";
        expect(JSON.stringify(serialize(d.nodes, d.edges))).toBe(before);
      }
      expect(wrong(), `step ${step}, ${what}, from ${JSON.stringify(visibleServiceNodes(was.nodes, true).map((n) => [n.id, rectOf(n), placeOf(n.id, was)]))}`).toEqual([]);
      // The boxes make room, and do not push each other out of sight.
      expect(wide(), `the size of the drawing after ${what}`).toBeLessThan(size + far + 1500);
    }
  });
});
