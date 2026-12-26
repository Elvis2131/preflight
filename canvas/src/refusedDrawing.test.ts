import { describe, expect, it } from "vitest";
import { breaksRules, drawingProblems, drawingRefusal } from "./refusedDrawing";

const names = (id: string) => ({ "config-6": "private-a", "queue/stream-1": "Orders queue", igw: "Gateway" })[id] ?? id;
const refusal = "invalid placement (2 violation(s)): [PLACE-SUBNET-ONE-VPC] config-6: a subnet belongs to one VPC, and this one is in none; [NETCTL-ROUTE-TARGET] queue/stream-1: route 1 goes to \"igw\", which is not in this design";

describe("a drawing the server refuses", () => {
  it("gives each reason in the drawing's names, with the service to change", () => {
    expect(drawingProblems(refusal, names)).toEqual([
      { id: "config-6", text: "private-a: a subnet belongs to one VPC, and this one is in none." },
      { id: "queue/stream-1", text: "Orders queue: route 1 goes to \"Gateway\", which is not in this design." },
    ]);
  });

  it("leaves no rule name, id or count of violations in the text", () => {
    expect(drawingRefusal(refusal, names)).not.toMatch(/violation|\[|config-6|PLACE|NETCTL/);
  });

  it("tells a drawing that breaks rules from every other refusal", () => {
    expect(breaksRules(refusal)).toBe(true);
    expect(breaksRules("the design needs an entry point")).toBe(false);
  });

  it("keeps a message that names no rule", () => {
    expect(drawingProblems("the design is too large", names)).toEqual([]);
    expect(drawingRefusal("the design is too large", names)).toBe("The design is too large.");
  });
});
