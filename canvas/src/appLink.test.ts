import { describe, it, expect } from "vitest";
import { appLinkState, emptyLink, hasErrors, isLinkable, validateAppLink } from "./appLink";

const local = (path: string, dockerfile = "Dockerfile", context = ".") => ({ ...emptyLink("local"), source: { kind: "local" as const, path }, dockerfile, context });
const gh = (repo: string, tokenEnv?: string) => ({ ...emptyLink("github"), source: { kind: "github" as const, repo, tokenEnv } });

describe("app link (PC-168)", () => {
  it("only compute and container boxes can be linked", () => {
    expect(isLinkable("compute")).toBe(true);
    expect(isLinkable("container_workload")).toBe(true);
    expect(isLinkable("managed_database")).toBe(false);
  });
  it("an unlinked box is a neutral state, not a failure", () => {
    expect(appLinkState(undefined, undefined)).toBe("unlinked");
    expect(appLinkState(local("/a"), undefined)).toBe("linked");
    expect(appLinkState(local("/a"), { status: "failed", log: "x" })).toBe("failed");
  });
  it("accepts a valid local link and GitHub link", () => {
    expect(hasErrors(validateAppLink(local("/Users/me/app", "svc/Dockerfile")))).toBe(false);
    expect(hasErrors(validateAppLink(gh("owner/name", "GITHUB_TOKEN")))).toBe(false);
    expect(hasErrors(validateAppLink(gh("https://github.com/owner/name.git")))).toBe(false);
  });
  it("rejects empty and escaping paths", () => {
    expect(validateAppLink(local("")).path).toBeTruthy();
    expect(validateAppLink(local("/a", "../Dockerfile")).dockerfile).toBeTruthy();
    expect(validateAppLink(local("/a", "Dockerfile", "/etc")).context).toBeTruthy();
  });
  it("never accepts a token pasted into the repo or token-variable field", () => {
    expect(validateAppLink(gh("https://x:ghp_abcdefghijklmnop1234@github.com/o/r")).repo).toBeTruthy();
    expect(validateAppLink(gh("o/r", "ghp_abcdefghijklmnop1234")).tokenEnv).toBeTruthy();
    expect(validateAppLink(gh("o/r", "github_pat_abcdefghijklmnop")).tokenEnv).toBeTruthy();
    expect(validateAppLink(gh("o/r", "not a name")).tokenEnv).toBeTruthy();
  });
});

import { fromWire, toWire, type AppLink } from "./appLink";

describe("app link wire shape (canvas.schema.json 1.7.0, PC-168)", () => {
  const local: AppLink = { source: { kind: "local", path: "/Users/dev/app" }, dockerfile: "services/api/Dockerfile", context: "." };
  const github: AppLink = { source: { kind: "github", repo: "acme/payments", ref: "main", tokenEnv: "GITHUB_TOKEN" }, dockerfile: "Dockerfile", context: "services" };

  it("round-trips a local and a GitHub link unchanged", () => {
    expect(fromWire(toWire(local))).toEqual(local);
    expect(fromWire(toWire(github))).toEqual(github);
  });
  it("sends the token variable as a NAME (token_env) and omits the default context", () => {
    expect(toWire(github).source).toEqual({ kind: "github", repo: "acme/payments", ref: "main", token_env: "GITHUB_TOKEN" });
    expect(toWire(local)).toEqual({ source: { kind: "local", path: "/Users/dev/app" }, dockerfile: "services/api/Dockerfile" });
  });
  it("has no field that could carry a token or a build result", () => {
    const keysOf = (v: unknown): string[] => (v && typeof v === "object" ? Object.entries(v).flatMap(([k, x]) => [k, ...keysOf(x)]) : []);
    const keys = keysOf(toWire(github));
    expect(keys.sort()).toEqual(["context", "dockerfile", "kind", "ref", "repo", "source", "token_env"]);
    for (const k of keys) expect(k).not.toMatch(/^(token|secret|password|build|status|log|image)$/i);
  });
});

import { isReservedEnvName, validateAppName, withRename } from "./appLink";

describe("env_map (PC-169)", () => {
  const base: AppLink = { source: { kind: "local", path: "/x" }, dockerfile: "Dockerfile", context: "." };
  it("round-trips through the contract shape", () => {
    const l: AppLink = { ...base, envMap: { PREFLIGHT_QUEUE_JOBS_URL: "JOBS_QUEUE_URL" } };
    expect(toWire(l).env_map).toEqual({ PREFLIGHT_QUEUE_JOBS_URL: "JOBS_QUEUE_URL" });
    expect(fromWire(toWire(l))).toEqual(l);
    expect("env_map" in toWire(base)).toBe(false);
    expect("envMap" in fromWire(toWire(base))).toBe(false);
  });
  it("adds, changes and removes a rename, dropping the map when it empties", () => {
    const a = withRename(base, "PREFLIGHT_A", "APP_A");
    expect(a.envMap).toEqual({ PREFLIGHT_A: "APP_A" });
    expect(withRename(a, "PREFLIGHT_A", "OTHER").envMap).toEqual({ PREFLIGHT_A: "OTHER" });
    const cleared = withRename(a, "PREFLIGHT_A", "  ");
    expect(cleared.envMap).toBeUndefined();
    expect("envMap" in cleared).toBe(false);
  });
  it("refuses names Preflight or the platform owns, bad shapes and duplicates", () => {
    expect(validateAppName("JOBS_QUEUE_URL", [])).toBe("");
    for (const bad of ["AWS_REGION", "aws_endpoint_url", "PREFLIGHT_X", "PATH", "HOME", "LD_PRELOAD", "DYLD_X"]) expect(isReservedEnvName(bad)).toBe(true);
    expect(validateAppName("AWS_REGION", [])).toMatch(/reserved/);
    expect(validateAppName("1BAD", [])).toMatch(/not starting with a digit/);
    expect(validateAppName("has space", [])).not.toBe("");
    expect(validateAppName("DUP", ["DUP"])).toMatch(/already/);
  });
});
