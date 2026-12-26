import { describe, expect, it } from "vitest";
import { collectPorts, flowNodeOptions, isUntouchedDefault, parsePort, portsForProtocol, replayPath, suggestedPorts } from "./flowTrace";
import type { FlowHop } from "./api";

const hops: FlowHop[] = [
  { from: "internet", to: "dns", needs_port: false, name_lookup: true },
  { from: "dns", to: "lb", needs_port: true, suggested_port: 443, suggested_source: "stated", suggested_from: "Web" },
  { from: "lb", to: "app", needs_port: true },
];
const db: FlowHop = { from: "app", to: "db", needs_port: true, suggested_port: 5432, suggested_source: "assumed",
  default_ports: [{ number: 5432, protocol: "tcp", evidence: [], provenance: { kind: "assumed", source: "test" } }] };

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
    expect(collectPorts(hops, { lb: "443" }, "tcp").missing?.to).toBe("app");
    expect(collectPorts(hops, { lb: "443", app: "8080" }, "tcp")).toEqual({ ports: { lb: 443, app: 8080 }, missing: null });
  });
  it("a DNS lookup takes no port", () => {
    expect(collectPorts([hops[0]], {}, "tcp").missing).toBeNull();
  });
  it("pre-fills only what the server suggests", () => {
    expect(suggestedPorts(hops, "tcp")).toEqual({ lb: "443" });
  });
  it("leaves an untouched default out, so the server tags it assumed and not stated by the user", () => {
    expect(suggestedPorts([db], "tcp")).toEqual({ db: "5432" });
    expect(collectPorts([db], { db: "5432" }, "tcp")).toEqual({ ports: {}, missing: null });
    expect(collectPorts([db], { db: "6000" }, "tcp")).toEqual({ ports: { db: 6000 }, missing: null });
    expect(collectPorts([db], { db: "" }, "tcp").missing?.to).toBe("db");
  });
});

describe("a documented default belongs to one protocol", () => {
  it("is offered for that protocol only", () => {
    expect(suggestedPorts([db], "tcp")).toEqual({ db: "5432" });
    expect(suggestedPorts([db], "udp")).toEqual({});
    expect(suggestedPorts(hops, "udp")).toEqual({ lb: "443" });
  });
  it("counts as the user's own port once it is typed for the other one", () => {
    expect(isUntouchedDefault(db, { db: "5432" }, "udp")).toBe(false);
    expect(collectPorts([db], { db: "5432" }, "udp")).toEqual({ ports: { db: 5432 }, missing: null });
  });
  it("leaves the box when the protocol changes and comes back with it, and a typed port stays", () => {
    const udp = portsForProtocol([db], { db: "5432" }, "tcp", "udp");
    expect(udp).toEqual({});
    expect(collectPorts([db], udp, "udp").missing?.to).toBe("db");
    expect(portsForProtocol([db], udp, "udp", "tcp")).toEqual({ db: "5432" });
    expect(portsForProtocol([db], { db: "6000" }, "tcp", "udp")).toEqual({ db: "6000" });
    expect(portsForProtocol(hops, { lb: "8443", app: "8080" }, "tcp", "udp")).toEqual({ lb: "8443", app: "8080" });
  });
});

describe("replayPath", () => {
  it("leaves out DNS records, like a declared journey", () => {
    expect(replayPath(["internet", "dns", "lb", "app"], hops)).toEqual(["internet", "lb", "app"]);
  });
  it("keeps a service that needs no port", () => {
    const delivered: FlowHop = { from: "bucket", to: "fn", needs_port: false, no_port_reason: "delivered by the provider" };
    expect(replayPath(["bucket", "fn"], [delivered])).toEqual(["bucket", "fn"]);
  });
});
