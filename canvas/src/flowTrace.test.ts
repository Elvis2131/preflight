import { describe, expect, it } from "vitest";
import { collectPorts, flowNodeOptions, parsePort, replayPath, suggestedPorts } from "./flowTrace";
import type { FlowHop } from "./api";

const hops: FlowHop[] = [
  { from: "internet", to: "dns", needs_port: false },
  { from: "dns", to: "lb", needs_port: true, suggested_port: 443, suggested_from: "Web" },
  { from: "lb", to: "app", needs_port: true },
];

describe("flowNodeOptions", () => {
  it("lists services only, by label, and never network plumbing", () => {
    const got = flowNodeOptions([
      { id: "vpc", type: "network_boundary", label: "VPC" },
      { id: "b", type: "compute", label: "Beta" },
      { id: "a", type: "load_balancer", label: "Alpha" },
      { id: "c", type: "managed_database" },
    ]);
    expect(got.map((o) => o.id)).toEqual(["a", "b", "c"]);
    expect(got[2].label).toBe("c");
  });
});

describe("ports", () => {
  it("accepts only whole numbers 1-65535", () => {
    expect(parsePort("443")).toBe(443);
    expect(parsePort(" 8080 ")).toBe(8080);
    for (const bad of ["", "0", "65536", "-1", "80.5", "http", "1e3"]) expect(parsePort(bad)).toBeNull();
  });
  it("never invents a port: a blank hop is reported as missing", () => {
    expect(collectPorts(hops, { lb: "443" }).missing?.to).toBe("app");
    expect(collectPorts(hops, { lb: "443", app: "8080" })).toEqual({ ports: { lb: 443, app: 8080 }, missing: null });
  });
  it("a DNS lookup takes no port", () => {
    expect(collectPorts([hops[0]], {}).missing).toBeNull();
  });
  it("pre-fills only what a declared journey already uses", () => {
    expect(suggestedPorts(hops)).toEqual({ lb: "443" });
  });
});

describe("replayPath", () => {
  it("leaves out DNS records, like a declared journey", () => {
    expect(replayPath(["internet", "dns", "lb", "app"], hops)).toEqual(["internet", "lb", "app"]);
  });
});
