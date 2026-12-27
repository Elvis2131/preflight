import { describe, expect, it } from "vitest";
import type { TestOffer } from "./liveTraffic";
import { changed, openPlaces, jsonSlip, offerFor, portOf, requestsAmong, sendHint, sendOf, stillFit } from "./testSend";

const offer = (id: string, kind: TestOffer["kind"], over: Partial<TestOffer> = {}): TestOffer => ({ id, name: id, path: [], kind, from: "sample", send: { method: "GET", path: `/${id}`, port: 0, ...(kind === "message" && { messages: ["{}"] }) }, ...over });
const offers = [offer("no", "none"), offer("orders", "request"), offer("map", "request"), offer("position", "message")];

describe("what a test sends", () => {
  it("is for the first path that can be tested, until another is chosen", () => {
    expect([offerFor(offers)?.id, offerFor(offers, "position")?.id, offerFor(offers, "gone")?.id, offerFor([offers[0]])?.id, offerFor([])]).toEqual(["orders", "position", "orders", "no", undefined]);
  });
  it("is the server's offer with what was changed of it", () => {
    const drafts = changed(["position"], { messages: ["[1]"] }, offers, {});
    expect(sendOf("position", offers, drafts)).toEqual({ ...offers[3].send, messages: ["[1]"] });
    expect(sendOf("orders", offers, drafts)).toBe(offers[1].send);
  });
  it("changes one field for every picked path that a request goes into, and leaves the rest of each", () => {
    const ids = requestsAmong(["orders", "map", "position", "no"], offers), drafts = changed(ids, { method: "POST" }, offers, {});
    expect(ids).toEqual(["orders", "map"]);
    expect(["orders", "map", "position"].map((id) => { const s = sendOf(id, offers, drafts); return `${s.method} ${s.path}`; })).toEqual(["POST /orders", "POST /map", "GET /position"]);
  });
  it("forgets what was written for a path that takes something else by now, and keeps the rest", () => {
    const drafts = changed(["position"], { messages: ["[1]"] }, offers, changed(["orders", "map"], { body: "{}" }, offers, {}));
    const now = [offer("orders", "request"), offer("map", "none"), offer("position", "request")];
    expect(Object.keys(stillFit(drafts, offers, now))).toEqual(["orders"]);
    expect(Object.keys(stillFit(drafts, offers, offers)).sort()).toEqual(["map", "orders", "position"]);
    expect(sendOf("position", now, stillFit(drafts, offers, now))).toBe(now[2].send);
    expect(stillFit(drafts, offers, [offer("position", "message", { topic_label: "MQTT topic" })])).not.toHaveProperty("position");
    // Before the first offers came, the fields were those of a request.
    expect(Object.keys(stillFit({ orders: offers[1].send, position: offers[1].send }, [], offers))).toEqual(["orders"]);
  });
  it("finds the port by itself when the field is empty", () => {
    expect([portOf(""), portOf("8080"), portOf("80a")]).toEqual([0, 8080, 80]);
    expect(sendHint({ method: "GET", path: "/", port: 0 }, "request")).toBe("");
  });
  it("catches obvious slips", () => {
    expect(sendHint({ method: "GET", path: "orders", port: 0 }, "request")).toContain("starts with /");
    expect(sendHint({ method: "GET", path: "/a b", port: 0 }, "request")).toContain("spaces");
    expect(sendHint({ method: "GET", path: "/", port: 70000 }, "request")).toContain("65535");
    expect(sendHint({ method: "", path: "", port: 0, messages: [" "] }, "message")).not.toBe("");
    expect(sendHint({ method: "", path: "", port: 0, messages: ["plain text"] }, "message")).toBe("");
  });
  it("points out what is not JSON, and lets it be sent", () => {
    expect([jsonSlip(""), jsonSlip('{"lat": 1}')]).toEqual(["", ""]);
    expect(jsonSlip("{lat: 1}")).toMatch(/^This cannot be read as JSON: .*It can still be sent as it is\.$/);
  });
  it("knows the places that are filled in when it is sent", () => {
    expect(jsonSlip('{"at": {{now_ms}}, "id": "{{uuid}}"}')).toBe("");
    expect(openPlaces(['{"at": {{now_ms}}}', undefined])).toBe("{{now_ms}} becomes the time in milliseconds.");
    expect(openPlaces(["{}"])).toBe("");
  });
});
