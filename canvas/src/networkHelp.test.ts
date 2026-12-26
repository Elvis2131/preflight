import { describe, expect, it } from "vitest";
import type { DesignProblem } from "./api";
import { fixesAt, marks, partProblems, zoneNames } from "./networkHelp";
import type { ServiceEdge, ServiceNode } from "./serviceConfiguration";

const problem = (code: string, about: string[], more: Partial<DesignProblem> = {}): DesignProblem =>
  ({ id: `${code}:${about[0]}`, code, level: "must_fix", about, arrows: [], title: `${code} of ${about[0]}`, why: "", source: null, fixes: [], provenance: { kind: "derived", source: "" }, ...more });

describe("partProblems", () => {
  const several = problem("subnet_range", ["a", "b"], { title: "2 subnets have ranges AWS would refuse", parts: [{ id: "a", says: "It is too large" }, { id: "b", says: "It overlaps a" }] });

  it("says about each part what is wrong with that one", () => {
    expect(partProblems([several], "b", "range").map((p) => p.says)).toEqual(["It overlaps a"]);
    expect(partProblems([several], "b", "zone")).toEqual([]);
    expect(partProblems([several], "c")).toEqual([]);
  });

  it("stands at the field it is about", () => {
    for (const code of ["zone_region", "zone_unlisted", "missing_zone"]) expect(partProblems([problem(code, ["a"])], "a", "zone"), code).toHaveLength(1);
    for (const code of ["network_range", "subnet_range", "range_start"]) expect(partProblems([problem(code, ["a"])], "a", "range"), code).toHaveLength(1);
  });

  it("belongs to the first part it names, and an overlap to both VPCs", () => {
    const gateway = problem("gateway_place", ["nat", "a"]), overlap = problem("networks_overlap", ["vpc-1", "vpc-2"]);
    expect(partProblems([gateway], "a")).toEqual([]);
    expect(partProblems([gateway], "nat", "top")).toHaveLength(1);
    expect(partProblems([overlap], "vpc-2", "range")).toHaveLength(1);
  });
});

describe("fixesAt", () => {
  it("offers the repair of the part itself first", () => {
    const moves = (id: string) => ({ label: id, says: "", change: { replace_nodes: [{ id, type: "network_boundary" as const, label: id, capability: {} }], add_nodes: [], add_edges: [], remove_edges: [] } });
    const fixes = [moves("a"), moves("b"), moves("vpc")];
    expect(fixesAt("b", fixes).map((f) => f.label)).toEqual(["b", "a", "vpc"]);
    expect(fixesAt("c", fixes)).toEqual(fixes);
  });
});

describe("marks", () => {
  it("marks a part once for everything that has to be fixed, and not for advice", () => {
    const got = marks([problem("subnet_range", ["a"]), problem("zone_region", ["a"]), problem("missing_range", ["b"], { level: "advice" })]);
    expect([...got]).toEqual([["a", "subnet_range of a. zone_region of a"]]);
  });
});

describe("zoneNames", () => {
  const subnet = (id: string, zone?: string): ServiceNode => ({ id, position: { x: 0, y: 0 }, data: { nodeType: "network_boundary", serviceID: "aws_subnet", label: id.toUpperCase(), capability: {}, availabilityZone: zone } });
  const vpc = (id: string): ServiceNode => ({ ...subnet(id), data: { ...subnet(id).data, serviceID: "aws_vpc" } });
  const inside = (source: string, target: string): ServiceEdge => ({ id: `${source}-${target}`, source, target, data: { edgeType: "contained_in" } });

  it("names the other subnets of the same VPC", () => {
    const nodes = [vpc("v"), vpc("w"), subnet("a", "eu-west-1a"), subnet("b", "eu-west-1a"), subnet("c"), subnet("d", "eu-west-1b")];
    const edges = [inside("a", "v"), inside("b", "v"), inside("c", "v"), inside("d", "w")];
    expect([...zoneNames(nodes[4], { nodes, edges })]).toEqual([["eu-west-1a", ["A", "B"]]]);
    expect([...zoneNames(nodes[2], { nodes, edges })]).toEqual([["eu-west-1a", ["B"]]]);
  });
});
