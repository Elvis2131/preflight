import { describe, expect, it } from "vitest";
import type { ConnectionCheck, ConnectionOption } from "./api";
import { type ArrowMeaning, EVERY_MEANING, arrowLabel, connectionChoices, explainOnce, inTwoSteps, meaningKey, requestOpener, saysMore, worksAsDrawn } from "./connectionChoices";

const option = (edge_type: ConnectionOption["edge_type"], purpose?: ConnectionOption["purpose"], more: Partial<ConnectionOption> = {}): ConnectionOption =>
  ({ edge_type, purpose, verdict: "possible", reason: "It calls it.", recommended: false, provenance: { kind: "derived", source: "t" }, ...more });
const names = { source: "App", target: "Database" };
const titles = (list: { title: string }[]) => list.map((c) => c.title);

// The order the server sends for an application and its database.
const offered = [
  option("routes_to", undefined, { recommended: true }), option("routes_to", "request", { recommended: true }), option("routes_to", "event", { recommended: true }),
  option("reads/writes", undefined, { recommended: true }), option("reads/writes", "request", { recommended: true }), option("reads/writes", "event", { recommended: true }),
  option("routes_to", "administration"), option("reads/writes", "administration"),
  option("routes_to", "replication"), option("replicates_to"), option("depends_on"), option("contained_in"), option("authenticates_via"),
];

describe("the choices of the connection card", () => {
  it("keeps the server's order, and offers what reads the same once", () => {
    const c = connectionChoices(offered, names);
    expect(titles(c.suggested)).toEqual(["Traffic in general", "Requests: App calls Database", "Events or messages"]);
    expect(titles(c.others)).toEqual(["Administration", "Copies of the data (replication)", "Depends on Database (not traffic)", "Signs in through Database"]);
    expect(titles(c.sameAgain)).toEqual(["Reads / writes data", "Reads / writes data: requests", "Reads / writes data: events or messages", "Reads / writes data: administration", "Replicates data to"]);
  });

  it("loses none of the server's options but being inside, which is no kind of arrow", () => {
    const keys = (current?: ArrowMeaning) => { const c = connectionChoices(offered, names, current); return [...c.suggested, ...c.others, ...c.sameAgain].map((x) => x.key).sort(); };
    expect(keys()).toEqual(offered.map(meaningKey).filter((k) => k !== "contained_in").sort());
    // An arrow of an old design that says it keeps saying it until somebody changes it.
    expect(keys({ edge_type: "contained_in" })).toEqual(offered.map(meaningKey).sort());
  });

  it("shows an arrow's own type and purpose as the current choice", () => {
    const c = connectionChoices(offered, names, { edge_type: "reads/writes", purpose: "request" });
    expect(c.suggested.map((x) => x.key)).toContain("reads/writes:request");
    expect(c.sameAgain.map((x) => x.key)).toContain("routes_to:request");
  });

  it("keeps a meaning the server does not offer visible", () => {
    const c = connectionChoices(offered, names, { edge_type: "replicates_to", purpose: "event" });
    expect(c.others.at(-1)).toMatchObject({ key: "replicates_to:event", title: "Replicates data to: events or messages" });
  });

  it("still offers every kind of arrow when the server cannot be asked, without an answer for any", () => {
    const c = connectionChoices(EVERY_MEANING, names);
    expect(c.suggested).toEqual([]);
    expect(c.others).toHaveLength(8);
    expect(c.others.map((x) => x.key)).not.toContain("contained_in");
    expect(c.others.every((x) => x.option.verdict === undefined)).toBe(true);
  });

  it("draws an arrow without a question only when the server says that it works as traffic in general", () => {
    expect(worksAsDrawn(offered, false)).toBe(true);
    for (const verdict of ["no_documented_path", "not_supported", "not_assessable", "not_traffic"] as const)
      expect(worksAsDrawn([option("routes_to", undefined, { verdict, recommended: true }), ...offered.slice(1)], false), verdict).toBe(false);
    // The server would not suggest it, or there is no answer.
    expect(worksAsDrawn([option("routes_to"), option("authenticates_via", undefined, { recommended: true })], false)).toBe(false);
    expect(worksAsDrawn([], false)).toBe(false);
    expect(worksAsDrawn(undefined, false)).toBe(false);
    // Between two databases of a kind it may as well be a copy, and that is another connection.
    const copies = [...offered.slice(0, 2), option("routes_to", "replication", { recommended: true })];
    expect([worksAsDrawn(copies, true), worksAsDrawn(copies, false), worksAsDrawn(offered, true)]).toEqual([false, true, true]);
  });

  it("offers signing in one step away, unless the server puts it first", () => {
    const idle = [option("depends_on", undefined, { verdict: "not_traffic" }), option("authenticates_via", undefined, { verdict: "not_traffic" })];
    const warned = [option("routes_to", undefined, { verdict: "no_documented_path" }), option("reads/writes", undefined, { verdict: "no_documented_path" })];
    const steps = (options: ConnectionOption[]) => { const s = inTwoSteps(connectionChoices(options, names)); return [s.first.length, s.more.length]; };
    expect(steps([...warned, ...idle])).toEqual([2, 2]);
    expect(steps([...idle, ...warned])).toEqual([3, 1]);
    expect(steps(idle)).toEqual([2, 0]);
    expect(steps(offered)).toEqual([3, 9]);
    expect(inTwoSteps(connectionChoices(EVERY_MEANING, names)).more).toEqual([]);
  });

  it("says who asks when the receiving side opens the connection", () => {
    const way = (opener: "source" | "target", purposes: string[]) => ({ opener, purposes }) as unknown as NonNullable<ConnectionCheck["ways"]>[number];
    const check = (...ways: NonNullable<ConnectionCheck["ways"]>) => ({ verdict: "possible", ways }) as unknown as ConnectionCheck;
    expect(requestOpener(check(way("target", ["request", "event"])))).toBe("target");
    expect(requestOpener(check(way("target", ["request"]), way("source", ["request"])))).toBeUndefined();
    expect(requestOpener(check(way("target", ["event"])))).toBeUndefined();
    expect(titles(connectionChoices([option("routes_to", "request")], { source: "Queue", target: "Worker", opener: "target" }).others)).toEqual(["Requests: Worker asks Queue"]);
  });

  it("explains neighbours with the same reason once", () => {
    const groups = explainOnce(connectionChoices([option("routes_to"), option("routes_to", "request"), option("routes_to", "event", { reason: "It sends events." })], names).others);
    expect(groups.map((g) => [g.reason, g.choices.length])).toEqual([["It calls it.", 2], ["It sends events.", 1]]);
  });

  it("labels an arrow with what it is for, or its type", () => {
    expect(arrowLabel("routes_to")).toBe("Routes traffic to");
    expect(arrowLabel("routes_to", "event")).toBe("Events or messages");
  });
});

describe("the words that always stand on an arrow", () => {
  it("leaves out what every arrow says: traffic, data, requests", () => {
    expect([saysMore("routes_to"), saysMore("reads/writes"), saysMore("routes_to", "request"), saysMore("reads/writes", "request")]).toEqual([false, false, false, false]);
  });

  it("keeps what is not the usual case", () => {
    for (const purpose of ["event", "replication", "administration", "log_or_export"] as const) expect(saysMore("routes_to", purpose), purpose).toBe(true);
    for (const type of ["replicates_to", "authenticates_via", "depends_on"] as const) expect(saysMore(type), type).toBe(true);
  });
});
