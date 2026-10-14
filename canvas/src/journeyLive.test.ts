import { describe, expect, it } from "vitest";
import type { HopComparison } from "./api";
import { requestHint, staticLabel, timing, toRequest } from "./journeyLive";

const hop = (over: Partial<HopComparison["static"]>): HopComparison => ({
  from: "a", to: "b", static: { evaluated: true, allowed: true, ...over }, live: { from: "a", to: "b", status: "passed", reason: "" }, verdict: "agree", explanation: "",
});

describe("staticLabel", () => {
  it("says what the design side was, including when it could not decide", () => {
    expect(staticLabel(hop({}))).toBe("Flows");
    expect(staticLabel(hop({ allowed: false }))).toBe("Blocked");
    expect(staticLabel(hop({ notAssessable: true, allowed: false }))).toBe("Could not be decided");
    expect(staticLabel(hop({ evaluated: false }))).toBe("Not evaluated");
  });
});

describe("requestHint", () => {
  it("catches the obvious slips and accepts a normal request", () => {
    expect(requestHint({ method: "POST", path: "/orders", port: "8080" })).toBe("");
    expect(requestHint({ method: "POST", path: "orders", port: "8080" })).not.toBe("");
    expect(requestHint({ method: "POST", path: "/a b", port: "8080" })).not.toBe("");
    expect(requestHint({ method: "POST", path: "/", port: "0" })).not.toBe("");
    expect(requestHint({ method: "BREW", path: "/", port: "80" })).not.toBe("");
  });
});

describe("toRequest and timing", () => {
  it("omits an empty body and shows a timing only when one was measured", () => {
    expect(toRequest({ method: "GET", path: "/", body: "  ", port: "80" })).toEqual({ method: "GET", path: "/", port: 80 });
    expect(toRequest({ method: "POST", path: "/", body: "{}", port: "80" }).body).toBe("{}");
    expect(timing(undefined)).toBe("");
    expect(timing(41)).toBe("41 ms");
  });
});
