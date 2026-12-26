import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ExportStep, ExportView } from "./api";
import { branchHint, failures, followExport, inRepository, leftOut, nextStep, notChecked, notInCode, openValuesLine, repoHint, statusLine, stillNeeds } from "./exportRepo";
import type { CanvasNode } from "./types";

const view = (status: ExportView["status"], more: Partial<ExportView> = {}): ExportView =>
  ({ status, included: [], omitted: [], openValues: [], steps: [], unverified: [], checks: [], files: [], ...more });
const node = (id: string, service_id: string, label: string) => ({ id, service_id, label }) as CanvasNode;

describe("what a status allows", () => {
  it("lets a repository out only when it is ready, and never from a failure", () => {
    expect(nextStep(view("planned"))).toBe("check");
    expect(nextStep(view("ready"))).toBe("export");
    expect(nextStep(view("failed"))).toBe("fix");
    expect(nextStep(view("checking"))).toBe("wait");
    expect(nextStep(view("needs_acknowledgement"))).toBe("check");
    expect(nextStep(view("needs_unverified_acknowledgement"))).toBe("acknowledge_unverified");
    expect(statusLine(view("failed"))).toContain("nothing is exported");
  });
  it("does not call a repository checked when a part of the check could not run", () => {
    expect(statusLine(view("ready"))).toBe("The code passed its checks.");
    for (const status of ["ready", "needs_unverified_acknowledgement"] as const) expect(statusLine(view(status, { unverified: ["tflint"] }))).toBe("Everything that could be checked here passed.");
  });
});

describe("repoHint and branchHint", () => {
  it("accept the usual addresses and refuse credentials in them", () => {
    for (const ok of ["https://github.com/o/r.git", "ssh://git@github.com/o/r.git", "git@github.com:o/r.git"]) expect(repoHint(ok)).toBe("");
    expect(repoHint("https://x:ghp_abc@github.com/o/r.git")).toContain("Remove the username and password");
    expect(repoHint("https://alice@github.com/o/r.git")).toContain("Remove the username and password");
    expect(repoHint("ftp://x/y")).not.toBe("");
    expect(repoHint("")).not.toBe("");
  });
  it("catches bad branch names", () => {
    expect(branchHint("preflight-export")).toBe("");
    for (const bad of ["", "-x", "a..b", "x.lock", "a b", "end/"]) expect(branchHint(bad)).not.toBe("");
  });
});

describe("what the repository holds and lacks", () => {
  const nodes = [
    node("config-24", "aws_security_group", "ELB"), node("config-26", "aws_security_group", " Compute "), node("rt1", "aws_route_table", "Private"),
    node("rt2", "aws_route_table", "Private"), node("vpc", "aws_vpc", "VPC"), node("compute-25", "aws_instance", "Compute A"),
    node("compute-28", "aws_instance", "Compute B"), node("db", "aws_rds_cluster", ""), node("lb", "aws_lb", "Front"), node("note", "", "Old server"),
  ];
  const of = (id: string) => ({ node_id: id, service_id: nodes.find((n) => n.id === id)?.service_id });

  it("names each part once, by its label, under its service", () => {
    const included = ["config-24", "config-26", "lb", "rt1", "rt2", "vpc"].map(of) as ExportView["included"];
    expect(inRepository(view("planned", { included }), nodes)).toEqual([
      { service_id: "aws_lb", service: "Elastic Load Balancing", names: "Front" },
      { service_id: "aws_route_table", service: "Route table", names: "Private (2)" },
      { service_id: "aws_security_group", service: "Security group", names: "ELB, Compute" },
      { service_id: "aws_vpc", service: "VPC", names: "" }, // it has the name of its service
    ]);
  });
  it("puts parts that are left out for the same reason in one line", () => {
    const reason = "Preflight cannot write Terraform for this service yet";
    const omitted = [...["compute-25", "compute-28", "db"].map((id) => ({ ...of(id), reason })), { ...of("lb"), reason: "a subnet", incomplete: true }, { node_id: "note", reason: "nothing uses it" }];
    expect(leftOut(view("planned", { omitted }), nodes)).toEqual([
      { names: "Compute A (Amazon EC2), Compute B (Amazon EC2) and Amazon Aurora", why: `${reason}.` },
      { names: "Old server", why: "nothing uses it." },
    ]);
  });
  it("tells a part that is in the code and needs more, with everything it needs", () => {
    const omitted = [{ ...of("lb"), reason: "its listener. Add it", incomplete: true }, { ...of("lb"), reason: "one VPC", incomplete: true }, { ...of("db"), reason: "x" }];
    expect(stillNeeds(view("planned", { omitted }), nodes)).toEqual([{ name: "Front", needs: ["its listener. Add it.", "one VPC."] }]);
  });
  it("tells what the drawing says and the code does not, apart from what a part needs", () => {
    const why = "Its allocated storage (GB), 100, is not in the code. AWS takes no size for it";
    const v = view("planned", { omitted: [{ ...of("db"), reason: why, incomplete: true, not_in_code: true }, { ...of("lb"), reason: "one VPC", incomplete: true }] });
    expect(notInCode(v, nodes)).toEqual([{ name: "Amazon Aurora", says: [`${why}.`] }]);
    expect(stillNeeds(v, nodes)).toEqual([{ name: "Front", needs: ["one VPC."] }]);
    expect(leftOut(v, nodes)).toEqual([]);
  });
  it("says how many values are left to fill in, and nothing when there are none", () => {
    const value = { name: "region", what: "The AWS region." };
    expect(openValuesLine(view("planned"))).toBe("");
    expect(openValuesLine(view("planned", { openValues: [value] }))).toContain("one value");
    expect(openValuesLine(view("planned", { openValues: [value, value] }))).toContain("2 values");
  });
});

describe("what the checks found", () => {
  const step = (id: string, label: string, status: ExportStep["status"], more: Partial<ExportStep> = {}): ExportStep => ({ id, label, status, ...more });
  it("says a failure and what to do about it, and what to do only once", () => {
    const todo = "Open the settings of Compute.";
    const steps = [step("a", "OpenTofu: the tests of the code", "failed", { detail: "It failed in OpenTofu.", todo, output: "Error: x" }), step("b", "T", "failed", { detail: "It failed in Terraform.", todo }), step("c", "L", "passed")];
    expect(failures(view("failed", { steps }))).toEqual({ found: [{ id: "a", detail: "It failed in OpenTofu.", output: "Error: x" }, { id: "b", detail: "It failed in Terraform.", output: "" }], todo: [todo] });
  });
  it("still says something about a step a runner sent without words", () => {
    expect(failures(view("failed", { steps: [step("a", "tflint", "failed")] })).found).toEqual([{ id: "a", detail: "This did not pass: tflint.", output: "" }]);
  });
  it("gives one reason for everything that could not run because of it", () => {
    const why = "Terraform is not installed on this computer.";
    const steps = [step("a", "Terraform: the code is valid", "not_verified", { detail: why }), step("b", "Terraform: the tests of the code", "not_verified", { detail: why }), step("c", "A build in a local AWS (Floci)", "not_verified", { detail: "Docker is not running.", output: "Cannot connect" }), step("d", "x", "passed")];
    expect(notChecked(view("ready", { steps }))).toEqual([
      { what: "Terraform: the code is valid, the tests of the code", why, output: "" },
      { what: "A build in a local AWS (Floci)", why: "Docker is not running.", output: "Cannot connect" },
    ]);
  });
});

describe("following a check", () => {
  beforeEach(() => { vi.useFakeTimers(); });
  afterEach(() => { vi.useRealTimers(); });
  const answers = (...all: (ExportView | Error)[]) => vi.fn(async () => { const next = all.shift()!; if (next instanceof Error) throw next; return next; });
  it("asks again after an answer that did not come, and takes its message away when one does", async () => {
    const said: string[] = [];
    const ask = answers(view("checking"), new Error("The server did not answer."), view("checking"), view("ready"));
    followExport(ask, { view: (v) => said.push(v.status), error: (e) => { if (e || said[said.length - 1] === "The server did not answer.") said.push(e ?? "no message"); } });
    await vi.advanceTimersByTimeAsync(60_000);
    expect(said).toEqual(["checking", "The server did not answer.", "no message", "checking", "ready"]);
    expect(ask).toHaveBeenCalledTimes(4);
  });
  it("stops when the dialog is closed, also while an answer is on its way", async () => {
    let answer = (_: ExportView) => {};
    const ask = vi.fn(() => new Promise<ExportView>((resolve) => { answer = resolve; }));
    const seen = vi.fn();
    const stop = followExport(ask, { view: seen, error: seen });
    await vi.advanceTimersByTimeAsync(500);
    stop();
    answer(view("checking"));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ask).toHaveBeenCalledTimes(1);
    expect(seen).not.toHaveBeenCalled();
  });
});
