import { expect, it } from "vitest";
import type { DesignFix, DesignProblem } from "./api";
import { asked, sameFix } from "./useFreshFix";

const fix = (label: string, cidr: string): DesignFix => ({ label, says: "", change: { replace_nodes: [{ id: "a", type: "network_boundary", label: "A", capability: {}, cidr_block: cidr }], add_nodes: [], add_edges: [], remove_edges: [] } });
const problem = (id: string, fixes: DesignFix[]): DesignProblem => ({ id, code: id, level: "must_fix", about: ["a"], arrows: [], title: id, why: "", source: null, fixes, provenance: { kind: "derived", source: "" } });

it("takes the repair of the newer answer, and none when it is put right already", () => {
  const old = fix("Give A its own range", "10.0.1.0/24"), now = fix("Give A its own range", "10.0.2.0/24");
  const press = asked([problem("other", [fix("Give A its own range", "x")]), problem("range", [old])], old)!;
  expect(press).toEqual({ problem: "range", label: "Give A its own range" });
  expect(sameFix([problem("range", [fix("Remove A", "y"), now])], press)).toBe(now);
  expect(sameFix([problem("other", [now])], press)).toBeUndefined();
});
