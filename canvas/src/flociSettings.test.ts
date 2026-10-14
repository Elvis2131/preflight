import { describe, expect, it } from "vitest";
import type { FlociCheck } from "./api";
import { checkView, CHECK_TITLE, endpointHint, isDirty, isLoopbackHost } from "./flociSettings";

describe("Floci endpoint hints (PC-181)", () => {
  it("accepts an address that looks right", () => {
    for (const ok of ["http://10.0.0.5:4566", "https://floci.internal:8443", "http://localhost:4566", " http://10.0.0.5:4566/ "]) expect(endpointHint(ok)).toBe("");
  });
  it("catches the obvious slips in words, before any request", () => {
    expect(endpointHint("")).toMatch(/Enter the address/);
    expect(endpointHint("10.0.0.5:4566")).not.toBe("");
    expect(endpointHint("ftp://10.0.0.5:4566")).toMatch(/http:\/\/ or https:\/\//);
    expect(endpointHint("http://10.0.0.5")).toMatch(/Add the port/);
    expect(endpointHint("http://10.0.0.5:4566/aws")).toMatch(/no path/);
    expect(endpointHint("http://user:pw@10.0.0.5:4566")).toMatch(/username and password/);
    expect(endpointHint("https://sqs.us-east-1.amazonaws.com:443")).toMatch(/AWS address/);
    expect(endpointHint("https://sts.api.aws:443")).toMatch(/AWS address/);
  });
  it("never repeats a credential back", () => {
    expect(endpointHint("http://admin:hunter2pw@10.0.0.5:4566")).not.toContain("hunter2pw");
  });
  it("recognises an address on this machine, which an app's container cannot use", () => {
    for (const h of ["http://localhost:4566", "http://127.0.0.1:4566", "http://[::1]:4566"]) expect(isLoopbackHost(h)).toBe(true);
    for (const h of ["http://10.0.0.5:4566", "http://floci.example.com:4566", "garbage"]) expect(isLoopbackHost(h)).toBe(false);
  });
});

describe("connection test outcomes", () => {
  const c = (p: Partial<FlociCheck>): FlociCheck => ({ ok: false, message: "m", ...p });
  it("names each way a server can be wrong distinctly", () => {
    expect(checkView(c({ ok: true }))).toBe("ok");
    expect(checkView(c({ ok: true, managed: true }))).toBe("managed");
    expect(checkView(c({ layer: "endpoint" }))).toBe("address");
    expect(checkView(c({ layer: "reachability" }))).toBe("unreachable");
    expect(checkView(c({ layer: "identity" }))).toBe("not_floci");
    const titles = new Set(Object.values(CHECK_TITLE));
    expect(titles.size).toBe(5);
  });
});

describe("dirty state", () => {
  it("is dirty only when the choice differs from what is saved", () => {
    expect(isDirty({ mode: "managed" }, "managed", "")).toBe(false);
    expect(isDirty({ mode: "managed" }, "external", "http://10.0.0.5:4566")).toBe(true);
    expect(isDirty({ mode: "external", endpoint: "http://10.0.0.5:4566" }, "external", "http://10.0.0.5:4566/")).toBe(false);
    expect(isDirty({ mode: "external", endpoint: "http://10.0.0.5:4566" }, "external", "http://10.0.0.6:4566")).toBe(true);
    expect(isDirty({ mode: "external", endpoint: "http://10.0.0.5:4566" }, "managed", "")).toBe(true);
  });
});
