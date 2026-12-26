import { describe, expect, it } from "vitest";
import { nextStep, type Drawn } from "./nextStep";

const drawn = (over: Partial<Drawn> = {}): Drawn => ({ vpcs: ["Main network"], subnets: [], services: [], arrows: 0, tested: false, ...over });
const starter = [{ name: "Public A", visibility: "public" }, { name: "Public B", visibility: "public" }, { name: "Private A", visibility: "private" }];

describe("the next step on the drawing", () => {
  it("in a network without a service: what lets people in, on the subnets the server calls public", () => {
    expect(nextStep(drawn({ subnets: starter }))).toBe("Drop a load balancer on the public subnets, Public A and Public B.");
    expect(nextStep(drawn({ subnets: starter.slice(1) }))).toBe("Drop a load balancer on the public subnet, Public B.");
  });
  it("does not call a subnet public before the server has said so", () => {
    expect(nextStep(drawn({ subnets: starter.map(({ name }) => ({ name })) }))).toBe("Drop a service in a subnet.");
  });
  it("a VPC without a subnet has no place for a service yet", () => {
    expect(nextStep(drawn())).toBe("Drop a subnet in Main network.");
  });
  it("then the service it talks to, an arrow, and the test", () => {
    expect(nextStep(drawn({ subnets: starter, services: ["Load balancer"] }))).toBe("Drop the service that Load balancer sends data to.");
    expect(nextStep(drawn({ services: ["Load balancer", "App"] }))).toBe("Drag from a dot on one service to another to draw an arrow.");
    expect(nextStep(drawn({ services: ["Load balancer", "App"], arrows: 1 }))).toBe("Press Test design to see whether it works.");
  });
  it("once it is tested there is no next step on the drawing, only what can be done there", () => {
    expect(nextStep(drawn({ services: ["Load balancer", "App"], arrows: 1, tested: true }))).toBe("Click a service to see its settings, or an arrow to change it.");
  });
});
