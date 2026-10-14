import { describe, expect, it } from "vitest";
import type { ExportView } from "./api";
import { branchHint, nextStep, repoHint, statusLine } from "./exportRepo";

const view = (status: ExportView["status"]): ExportView => ({ status, omitted: [], steps: [], unverified: [], checks: [], files: [] });

describe("what a status allows", () => {
  it("lets a repository out only when it is ready, and never from a failure", () => {
    expect(nextStep(view("ready"))).toBe("export");
    expect(nextStep(view("failed"))).toBe("fix");
    expect(nextStep(view("checking"))).toBe("wait");
    expect(nextStep(view("needs_acknowledgement"))).toBe("acknowledge_omitted");
    expect(nextStep(view("needs_unverified_acknowledgement"))).toBe("acknowledge_unverified");
    expect(statusLine(view("failed"))).toContain("nothing is exported");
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
