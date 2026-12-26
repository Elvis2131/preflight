import { afterEach, describe, it, expect, vi } from "vitest";
import { APIError, assessCanvas, deriveCanvas, describeSimError } from "./api";
import { buildWorkload, emptyWorkloadFormValue } from "./workloadModel";

// PC-95's own acceptance criterion, verbatim: "Canvas UI updated to branch on the new
// structured signal for at least one case (e.g. session-not-found), as proof it's
// actually usable and not just theoretically available." describeSimError is that
// branch, extracted into a pure function so it's actually testable — App.tsx's own
// real flow (assessCanvas always runs before simulateNodeLoss) never triggers
// session_not_found through normal clicking, since assessCanvas creates the session
// first; this test exercises the branch directly rather than requiring a contrived
// live scenario just to reach it.

describe("describeSimError", () => {
  it("gives session_not_found a distinct, actionable message", () => {
    const err = new APIError(404, "session_not_found", "server: no session x found");
    const msg = describeSimError(err);
    expect(msg).toContain("no longer exists on the server");
    expect(msg).not.toMatch(/session_not_found|server: /); // the code is on the error, not in the sentence
    expect(err.code).toBe("session_not_found");
  });

  it("falls back to the plain message for any OTHER APIError code", () => {
    const err = new APIError(404, "version_not_found", "server: no version 5 found");
    expect(describeSimError(err)).toBe("no version 5 found");
  });

  it("gives a too-small design the server's own advice", () => {
    const message = "This design is too small to check. Add a data store (a database, cache, queue or object store): a design that keeps no data gives a failure nothing to threaten.";
    expect(describeSimError(new APIError(422, "insufficient_model", message))).toBe(message);
  });

  it("falls back to the plain message for a non-APIError Error", () => {
    expect(describeSimError(new Error("network failure"))).toBe("network failure");
  });

  it("stringifies a non-Error thrown value", () => {
    expect(describeSimError("just a string")).toBe("just a string");
  });
});

describe("deriveCanvas", () => {
  afterEach(() => vi.unstubAllGlobals());
  const doc = { nodes: [], edges: [] };
  const sent = async (...ask: Parameters<typeof deriveCanvas> extends [unknown, ...infer Rest] ? Rest : never) => {
    const fetched = vi.fn(async (_url: string, _init: RequestInit) => new Response(JSON.stringify({ subnets: [], connections: [] })));
    vi.stubGlobal("fetch", fetched);
    await deriveCanvas(doc, ...ask);
    return JSON.parse(String(fetched.mock.calls[0][1].body));
  };

  it("sends the drawing alone unless something is asked about it", async () => {
    expect(await sent()).toEqual({ canvas: doc });
  });

  it("can ask what an arrow about to be drawn could mean, and which warnings this session accepted", async () => {
    expect(await sent({ sessionID: "s", candidate: { from: "db", to: "table" } }))
      .toEqual({ canvas: doc, session_id: "s", candidate: { from: "db", to: "table" } });
  });
});

describe("assessCanvas", () => {
  afterEach(() => vi.unstubAllGlobals());
  const doc = { nodes: [], edges: [] }, workload = buildWorkload(emptyWorkloadFormValue());
  const sent = async (again?: boolean) => {
    const fetched = vi.fn(async (_url: string, _init: RequestInit) => new Response(JSON.stringify({ version_number: 1 })));
    vi.stubGlobal("fetch", fetched);
    await assessCanvas("s", doc, workload, again);
    return JSON.parse(String(fetched.mock.calls[0][1].body));
  };

  it("asks for the version that is there when the design has not changed: a simulation is no step in the design", async () => {
    expect(await sent()).toEqual({ canvas: doc, workload, reuse_unchanged: true });
  });

  it("makes a new version when that is what was asked for, as pricing the design again does", async () => {
    expect(await sent(true)).toEqual({ canvas: doc, workload });
  });
});
