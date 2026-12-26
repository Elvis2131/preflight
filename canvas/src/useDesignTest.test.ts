import { describe, expect, it, vi } from "vitest";
import { APIError, listVersions, type DesignTestResponse, type SimulateResponse } from "./api";
import { failure, runDesignTest, type DesignTest } from "./useDesignTest";
import { emptyWorkload, type Workload } from "./workloadTypes";

const canvas = { nodes: [], edges: [] };
const described: Workload = { ...emptyWorkload(), journeys: [{ id: "web", name: "Web", path: ["a", "b"], protocol: "tcp", port: 443, criticality: "tier1" }] };
const result = (version_number: number) => ({ version_number, connections: [] }) as unknown as DesignTestResponse;
const simulation = { flow_detail: [] } as unknown as SimulateResponse;
const go = async (workload: Workload, version: number, { simulate = async () => simulation, wanted = () => true }: { simulate?: () => Promise<SimulateResponse>; wanted?: () => boolean } = {}) => {
  const reports: DesignTest[] = [];
  const calls = { test: vi.fn(async () => result(version)), simulate: vi.fn(simulate) };
  const last = await runDesignTest(calls, "s", canvas, workload, "key", wanted, (t) => reports.push(t));
  return { reports, last, calls };
};

describe("a server that is away", () => {
  it("says in words that the server is away, and keeps what the browser said for Details", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    const err = await listVersions("s", "http://x").catch((e: unknown) => e);
    vi.unstubAllGlobals();
    expect(err).toHaveProperty("message", "The server did not answer. See that it is running, then try again.");
    expect(failure("key", err)).toEqual({ inputKey: "key", message: "The server did not answer. See that it is running, then try again.", details: "Failed to fetch" });
  });
});

describe("running a test", () => {
  it("shows the connections first, and then the load of the same version", async () => {
    const { reports, calls } = await go(described, 3);
    expect(reports.map((r) => r.simulation)).toEqual([null, simulation]);
    expect(reports.every((r) => r.inputKey === "key" && r.result.version_number === 3)).toBe(true);
    expect(calls.simulate).toHaveBeenCalledExactlyOnceWith("s", 3);
  });
  it("asks for no load when no traffic is described, or when nothing was stored", async () => {
    for (const [workload, version] of [[emptyWorkload(), 1], [described, 0]] as const) {
      const { reports, calls } = await go(workload, version);
      expect(calls.simulate).not.toHaveBeenCalled();
      expect(reports).toHaveLength(1);
    }
  });
  it("keeps the connection answers when the load could not be asked for, and says so", async () => {
    const { last } = await go(described, 1, { simulate: async () => { throw new Error("connection refused"); } });
    expect(last).toMatchObject({ simulation: null, loadError: { details: "connection refused" } });
    expect(last!.result.version_number).toBe(1);
  });
  it("drops an answer nobody waits for any more", async () => {
    expect((await go(described, 1, { wanted: () => false })).reports).toEqual([]);
    let asked = 0;
    const { reports, last } = await go(described, 1, { wanted: () => ++asked === 1 }); // replaced while the load was on its way
    expect(reports).toHaveLength(1);
    expect(last).toBeNull();
  });
});

describe("a test that did not run", () => {
  it("offers to try again when the server could not be asked, and not when it read the design and refused it", () => {
    expect(failure("key", new TypeError("Failed to fetch"))).toEqual({ inputKey: "key", message: "The server did not answer. See that it is running, then try again.", details: "Failed to fetch" });
    expect(failure("key", new APIError(500, "internal", "database is locked")).refused).toBeUndefined();
    expect(failure("key", new APIError(422, "insufficient_model", "This design is too small to check."))).toEqual({ inputKey: "key", refused: "drawing", message: "This design is too small to check." });
  });
  it("keeps the names of a file's fields out of the main text", () => {
    const f = failure("key", new APIError(422, "invalid_workload", "Key: 'Workload.Name' Error:Field validation for 'Name' failed on the 'required' tag"));
    expect(f.refused).toBe("workload");
    expect(f.message).not.toMatch(/Key:|tag|validation/);
    expect(f.details).toContain("Workload.Name");
    const why = failure("key", new APIError(422, "invalid_workload", 'load workload: inline workload does not satisfy the frozen workload schema: capacity "managed_database_rps" must be a number greater than 0 (got 0)'));
    expect(why).toEqual({ inputKey: "key", refused: "workload", field: "capacity", message: 'Capacity "managed_database_rps" must be a number greater than 0 (got 0).' });
  });
  it("says each thing that is wrong with the drawing, with the service to change", () => {
    const refused = new APIError(422, "invalid_placement", "server: invalid placement (1 violation(s)): [PLACE-SUBNET-ONE-VPC] config-6: a subnet belongs to one VPC, and this one is in none");
    const f = failure("key", refused, { inWords: (message) => message, names: (id) => id === "config-6" ? "private-a" : id });
    expect(f).toMatchObject({ refused: "drawing", problems: [{ id: "config-6", text: "private-a: a subnet belongs to one VPC, and this one is in none." }] });
    expect(f.message).not.toMatch(/violation|config-6|\[/);
    expect(f.details).toContain("PLACE-SUBNET-ONE-VPC");
  });
  it("names the field of the form that was refused, and where to open the form", () => {
    const inWords = (message: string) => message.replace(/^.*capacity "managed_database_rps"/, "What you entered for every database");
    const refused = new APIError(422, "invalid_workload", 'load workload: inline workload does not satisfy the frozen workload schema: capacity "managed_database_rps" must be a number greater than 0 (got 0)');
    expect(failure("key", refused, { inWords, names: (id) => id })).toMatchObject({ refused: "workload", field: "capacity", message: "What you entered for every database must be a number greater than 0 (got 0)." });
  });
});
