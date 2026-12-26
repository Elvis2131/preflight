import { describe, expect, it } from "vitest";
import { readSavedDesign, savedDesignText } from "./savedDesign";
import { serialize } from "./serialize";
import { templateToCanvasState } from "./templateLoader";
import { buildWorkload, workloadToFormValue } from "./workloadModel";
import { emptyWorkload } from "./workloadTypes";

const canvas = { nodes: [{ id: "a", type: "compute", label: "App", capability: {}, service_id: "aws_instance" }], edges: [] };
const refused = (text: string) => { try { readSavedDesign(text); return "opened"; } catch (e) { return (e as Error).message; } };

describe("readSavedDesign", () => {
  it("reads a drawing, a workload, or both in one file", () => {
    expect(readSavedDesign(JSON.stringify(canvas))).toEqual({ canvas });
    const workload = { ...emptyWorkload(), name: "Orders", regions: ["eu-west-1"] };
    expect(readSavedDesign(JSON.stringify(workload))).toEqual({ workload });
    expect(readSavedDesign(savedDesignText({ canvas: canvas as never, workload }))).toEqual({ canvas, workload });
  });

  // A file has the places too, and what a newer version wrote. What is typed and not finished is not for a file.
  it("keeps where everything stands, and drops only what cannot be a place", () => {
    const workload = { ...emptyWorkload(), name: "Orders", regions: ["eu-west-1"] };
    const file = { canvas: canvas as never, workload, layout: { a: { x: 3, y: 4, placed: true } }, view: { network: false }, comments: ["hi"] };
    expect(readSavedDesign(savedDesignText({ ...file, draft: { workload: {} } } as never))).toEqual(file);
    expect(readSavedDesign(JSON.stringify({ ...file, layout: { a: { x: 3, y: 4 }, b: null, c: { x: "3" } }, view: 1 }))).toMatchObject({ canvas, layout: { a: { x: 3, y: 4 } } });
  });

  it("says in plain words why it can't read something, and names the service", () => {
    expect(refused("")).toContain("nothing to open");
    expect(refused("{ nodes: ")).toContain("not complete JSON");
    expect(refused("[1]")).toContain("not a Preflight design");
    expect(refused('{"hello": 1}')).toContain("not a Preflight design");
    expect(refused(JSON.stringify({ nodes: [{ ...canvas.nodes[0], type: "toaster" }], edges: [] }))).toBe('"App" is of a type Preflight does not know.');
    expect(refused(JSON.stringify({ nodes: [{ ...canvas.nodes[0], sizing: { instance_count: 3 } }], edges: [] }))).toBe('The settings of "App" can\'t be read.');
    expect(refused(JSON.stringify({ nodes: [canvas.nodes[0], canvas.nodes[0]], edges: [] }))).toContain('the id "a"');
    expect(refused(JSON.stringify({ canvas, workload: { journeys: [{ id: "p", path: "a" }] } }))).toContain("traffic path");
    for (const text of ["", "{", "[1]", "null", '{"nodes": 1}', '{"canvas": null}']) expect(refused(text), text).not.toMatch(/undefined|Unexpected token|nodes\b|_/);
  });

  // Every design Preflight ships is opened from its text and written again: nothing it states is lost.
  const files = import.meta.glob<string>("../../golden/templates/*/{canvas,workload}.json", { query: "?raw", import: "default", eager: true });
  const samples = [...new Set(Object.keys(files).map((path) => path.split("/").at(-2)!))];
  it("finds the designs Preflight ships", () => expect(samples.length).toBeGreaterThanOrEqual(6));
  it.each(samples)("%s keeps every value when it is opened and saved again", (id) => {
    const file = (name: string) => JSON.parse(files[`../../golden/templates/${id}/${name}.json`]);
    const read = readSavedDesign(JSON.stringify({ canvas: file("canvas"), workload: file("workload") }));
    const { nodes, edges } = templateToCanvasState({ canvas: read.canvas!, layout: {} });
    const again = serialize(nodes, edges), byId = (items: { id: string }[]) => [...items].sort((a, b) => a.id.localeCompare(b.id));
    expect(byId(again.nodes)).toEqual(byId(file("canvas").nodes));
    // The edge a drawn container owns has an id of its own.
    const plain = (e: { type: string; from: string; to: string; purpose?: string }) => [e.type, e.from, e.to, e.purpose].join(" ");
    expect(again.edges.map(plain).sort()).toEqual(file("canvas").edges.map(plain).sort());
    expect(buildWorkload(workloadToFormValue(read.workload!))).toEqual(file("workload"));
  });
});
