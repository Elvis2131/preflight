import { describe, expect, it } from "vitest";
import { boxTitle, nameInBox } from "./boxTitle";
import type { CanvasNodeData } from "./types";

const subnet = (label: string, visibility?: "public" | "private" | "not_assessable", more: Partial<CanvasNodeData> = {}): CanvasNodeData =>
  ({ nodeType: "network_boundary", serviceID: "aws_subnet", label, capability: {}, availabilityZone: "eu-west-1a", cidrBlock: "10.40.20.0/24",
    ...(visibility ? { subnetFact: { node_id: "s", visibility, reason: "" } as unknown as CanvasNodeData["subnetFact"] } : {}), ...more });

describe("the name of a subnet on the drawing", () => {
  it("leaves out the name of the VPC around it, which stands there already", () => {
    expect(nameInBox("Production VPC · data A", "Production VPC")).toBe("data A");
    expect(nameInBox("prod-private-a", "prod")).toBe("private-a");
    expect(nameInBox("Shop network: App zone A", "Shop network")).toBe("App zone A");
  });
  it("stays whole when it only looks alike, or when nothing would be left", () => {
    expect(nameInBox("Production", "Prod")).toBe("Production");
    expect(nameInBox("Production VPC", "Production VPC")).toBe("Production VPC");
    expect(nameInBox("Shop - ", "Shop")).toBe("Shop - ");
    expect(nameInBox("App zone A", undefined)).toBe("App zone A");
    expect(nameInBox("App zone A", "")).toBe("App zone A");
  });
});

describe("the title of a box", () => {
  it("has the mark beside the name, and the kind, the zone and the range under it", () => {
    const t = boxTitle(subnet("data A", "not_assessable"), 252);
    expect([t.name, t.markBeside, t.line]).toEqual(["data A", "name", "Subnet · eu-west-1a · 10.40.20.0/24"]);
  });
  it("puts the mark on the second line when the name needs the first one", () => {
    const t = boxTitle(subnet("Application servers, zone A", "not_assessable"), 252);
    expect(t.markBeside).toBe("line");
    expect(t.line).toBe("eu-west-1a"); // what the mark says is a subnet, and the range is in its settings
    expect(boxTitle(subnet("Application servers, zone A", "private"), 252).line).toBe("eu-west-1a · 10.40.20.0/24");
    expect(boxTitle(subnet("Application servers, zone A"), 252).line).toBe("Subnet · eu-west-1a · 10.40.20.0/24");
  });
  it("says the kind once when the box still has the name of its kind", () => {
    const vpc: CanvasNodeData = { nodeType: "network_boundary", serviceID: "aws_vpc", label: "VPC", capability: {} };
    expect(boxTitle(vpc, 500).line).toBe("");
    expect(boxTitle({ ...vpc, cidrBlock: "10.0.0.0/16", boxParts: ["Internet gateway"] }, 500).line).toBe("10.0.0.0/16 · Internet gateway");
    expect(boxTitle(subnet("Subnet"), 252).line).toBe("eu-west-1a · 10.40.20.0/24");
  });
  it("names the parts of a box as far as there is room", () => {
    const vpc: CanvasNodeData = { nodeType: "network_boundary", serviceID: "aws_vpc", label: "Shop", capability: {}, cidrBlock: "10.0.0.0/16", boxParts: ["Internet gateway"] };
    expect(boxTitle(vpc, 500).line).toBe("VPC · 10.0.0.0/16 · Internet gateway");
    expect(boxTitle(vpc, 200).line).toBe("VPC · 10.0.0.0/16");
  });
  it("says where its words stand, so that no arrow runs through them: never outside the box, and the mark at its right", () => {
    for (const label of ["A", "data A", "Application servers, zone A", "A very long name for a very small subnet indeed"]) for (const width of [160, 252, 600]) for (const mark of [undefined, "public", "not_assessable"] as const) {
      const { places } = boxTitle(subnet(label, mark), width);
      expect(places).toHaveLength(mark ? 2 : 1);
      for (const p of places) expect(p.x >= 0 && p.x + p.width <= width, `${label} ${width} ${mark}`).toBe(true);
      if (mark) expect(places[1].x + places[1].width).toBe(width);
    }
  });
  it("stands lower when a card lies over the upper border, and so do the places that arrows stay off", () => {
    const data = subnet("data A", "private"), top = boxTitle(data, 252), lower = boxTitle({ ...data, nameBelow: 31 }, 252);
    expect(lower).toEqual({ ...top, places: top.places.map((p) => ({ ...p, y: p.y + 31 })) });
  });
});
