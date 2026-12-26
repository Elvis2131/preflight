import { describe, expect, it } from "vitest";
import { outsideIn } from "./serviceConfiguration";
import { contentOf, openContent, type OpenDesign } from "./projectContent";
import type { ProjectContent } from "./projects";
import type { CanvasDocument } from "./types";
import { emptyWorkloadFormValue, newPath } from "./workloadModel";
import { rectOf } from "./containment";

// A project is opened, and what is saved of it holds everything that was in it: the drawing with its places in both
// views, the workload, what is typed and not finished, and every field this version does not know.

const outside = outsideIn([]);
const open = (content: unknown) => openContent(content as ProjectContent, outside);
const again = (d: OpenDesign) => open(JSON.parse(JSON.stringify(contentOf(d))));

const files = import.meta.glob<CanvasDocument>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });
const template = (id: string) => ({
  canvas: files[`../../golden/templates/${id}/canvas.json`],
  workload: { schema_version: "1.0.0", name: "x", regions: ["eu-west-1"] },
});

describe("saving and opening", () => {
  it.each(["three-tier-vpc", "enterprise-aws-network", "event-driven"])("%s: a second look saves the same", (id) => {
    const first = open(template(id)), saved = contentOf(first);
    expect(saved.canvas.nodes.length).toBe(template(id).canvas.nodes.length);
    expect(JSON.stringify(contentOf(open(JSON.parse(JSON.stringify(saved)))))).toBe(JSON.stringify(saved));
  });

  it("keeps every place, the size of a box, and where a part stood in the other view", () => {
    const d = open(template("three-tier-vpc"));
    d.nodes = d.nodes.map((n, i) => ({ ...n, position: { x: i * 10.5, y: 7 - i }, data: { ...n.data, placedOnCanvas: i % 2 === 0, networkPosition: { x: i, y: 2 * i, place: "vpc a" }, servicePosition: { x: 1 - i, y: 3 } } }));
    d.nodes = d.nodes.map((n) => n.data.serviceID === "aws_vpc" ? { ...n, style: { width: 1234, height: 777 } } : n);
    d.network = false;
    const back = again(d);
    expect(back.network).toBe(false);
    back.nodes.forEach((n, i) => {
      expect([n.position, n.data.placedOnCanvas ?? false, n.data.networkPosition, n.data.servicePosition]).toEqual([d.nodes[i].position, i % 2 === 0, { x: i, y: 2 * i, place: "vpc a" }, { x: 1 - i, y: 3 }]);
    });
    expect(rectOf(back.nodes.find((n) => n.data.serviceID === "aws_vpc")!)).toMatchObject({ w: 1234, h: 777 });
  });

  it("a part without a place stands beside the others, and none of them moves", () => {
    const d = open(template("three-tier-vpc")), saved = contentOf(d), [lost] = Object.keys(saved.layout!);
    delete saved.layout![lost];
    const back = open(saved);
    for (const n of back.nodes) if (n.id !== lost) expect(n.position).toEqual(d.nodes.find((m) => m.id === n.id)!.position);
    const at = back.nodes.find((n) => n.id === lost)!.position;
    expect(at.x).toBeGreaterThan(Math.max(...back.nodes.filter((n) => n.id !== lost).map((n) => n.position.x)));
  });
});

describe("what is typed", () => {
  const drawn = { nodes: [{ id: "a", type: "compute", label: "Web", capability: {} }, { id: "b", type: "managed_database", label: "Orders", capability: {} }], edges: [] };
  const withForm = (patch: Partial<OpenDesign["form"]>) => {
    const d = open({ canvas: drawn, workload: { schema_version: "1.0.0", name: "Shop", regions: ["eu-west-1"], custom: { deep: 1 } } });
    return { ...d, form: { ...d.form, ...patch } };
  };

  it("a path that is not finished is still there, and is not sent as one", () => {
    const d = withForm({}), path = { ...newPath(d.form), pathText: "a, b" }; // no port yet
    const edited = withForm({ journeyRows: [path] }), saved = contentOf(edited);
    expect(saved.workload.journeys).toBeUndefined();
    expect(open(saved).form.journeyRows).toEqual([path]);
  });

  it("a number that is not one is still there", () => {
    expect(again(withForm({ nodeCapacity: { b: "12x" } })).form.nodeCapacity).toEqual({ b: "12x" });
  });

  it("says nothing twice when all of it is in the workload", () => {
    const saved = contentOf(withForm({ description: "Sells tea", owner: "Team Green", networkRanges: [{ region: "eu-west-1", cidr: "10.0.0.0/12" }] }));
    expect(saved.draft).toBeUndefined();
    expect(saved.workload).toMatchObject({ description: "Sells tea", owner: "Team Green", network_ranges: [{ region: "eu-west-1", cidr: "10.0.0.0/12" }] });
    expect(open(saved).form).toMatchObject({ description: "Sells tea", owner: "Team Green" });
  });

  it("the workload wins when somebody changed it without the page", () => {
    const saved = contentOf(withForm({ nodeCapacity: { b: "12x" } }));
    saved.workload.name = "Shop 2";
    expect(open(saved).form).toMatchObject({ name: "Shop 2", nodeCapacity: {} });
  });

  it("a draft that cannot be read is no reason not to open a project", () => {
    for (const workload of [null, 7, { journeyRows: 3 }, { ...emptyWorkloadFormValue(), requirementRows: [null] }]) {
      expect(open({ ...contentOf(withForm({})), draft: { workload } }).form.name).toBe("Shop");
    }
  });
});

it("a field this version does not know is still there after a change", () => {
  const content = {
    canvas: { schema_hint: "later", nodes: [{ id: "a", type: "compute", label: "Web", capability: {}, colour: "red", notes: [{ by: "x" }] }, { id: "b", type: "cache", label: "C", capability: {} }],
      edges: [{ id: "e", type: "routes_to", from: "a", to: "b", weight: 3 }] },
    workload: { schema_version: "1.0.0", name: "Shop", regions: ["eu-west-1"], environment_of_later: "x" },
    comments: [{ text: "hello" }],
  };
  const d = open(content);
  d.nodes = d.nodes.map((n) => n.id === "a" ? { ...n, position: { x: 5, y: 5 }, data: { ...n.data, label: "Web shop" } } : n);
  const saved = JSON.parse(JSON.stringify(contentOf(d)));
  expect(saved).toMatchObject({ ...content, canvas: { ...content.canvas, nodes: [{ ...content.canvas.nodes[0], label: "Web shop" }, content.canvas.nodes[1]] } });
  // It belongs to the part: it goes when the part goes.
  d.nodes = d.nodes.filter((n) => n.id !== "a");
  expect(JSON.stringify(contentOf(d))).not.toContain("colour");
});

describe("a very large design opens and saves in a moment", () => {
  const workload = { schema_version: "1.0.0", name: "Large", regions: ["eu-west-1"] };
  const nodes = Array.from({ length: 3000 }, (_, i) => ({ id: `n${i}`, type: "compute", label: `S ${i}`, capability: {} }));
  const quickly = (content: Parameters<typeof open>[0], count: number) => {
    const start = performance.now(), d = open(content), saved = contentOf(d);
    expect(performance.now() - start).toBeLessThan(1500);
    expect(saved.canvas.nodes).toHaveLength(count);
    return d;
  };

  it("without a network", () => {
    quickly({ canvas: { nodes, edges: [] }, layout: Object.fromEntries(nodes.map((n, i) => [n.id, { x: i, y: i }])), workload }, 3000);
  });

  it("with every service in a subnet", () => {
    const box = (id: string, service_id: string) => ({ id, type: "network_boundary", service_id, label: id, capability: {} }), layout: Record<string, { x: number; y: number; width?: number; height?: number }> = {}, edges: { id: string; from: string; to: string; type: string }[] = [], boxes: ReturnType<typeof box>[] = [];
    const inside = (from: string, to: string) => edges.push({ id: `${from}-${to}`, from, to, type: "contained_in" });
    for (let v = 0; v < 10; v++) {
      boxes.push(box(`v${v}`, "aws_vpc"));
      layout[`v${v}`] = { x: 0, y: v * 20000, width: 700, height: 19000 };
      for (const s of [0, 1]) {
        boxes.push(box(`v${v}s${s}`, "aws_subnet"));
        layout[`v${v}s${s}`] = { x: 20 + s * 340, y: v * 20000 + 60, width: 280, height: 18900 };
        inside(`v${v}s${s}`, `v${v}`);
      }
    }
    nodes.forEach((n, i) => {
      const v = i % 10, s = Math.floor(i / 10) % 2;
      layout[n.id] = { x: 50 + s * 340, y: v * 20000 + 120 + Math.floor(i / 20) * 120 };
      inside(n.id, `v${v}s${s}`);
    });
    expect(quickly({ canvas: { nodes: [...boxes, ...nodes], edges }, layout, view: { network: true }, workload }, 3030).stored).toBeUndefined();
  });
});
