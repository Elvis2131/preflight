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
