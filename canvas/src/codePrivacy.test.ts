import { describe, expect, it } from "vitest";
import type { CodePrivacyState, SentRunSummary } from "./api";
import { consentView, destinationLine, redactionSummary, runSummary, staleLine } from "./codePrivacy";

const disclosure = { version: "v1", provider: "nvidia" as const, destination: "https://x/v1", leavesMachine: true, willSend: [], neverSent: [] };
const state = (p: Partial<CodePrivacyState>): CodePrivacyState => ({ available: true, disclosure, consent: null, covered: false, consentStale: [], ...p });

describe("consent view (PC-170)", () => {
  it("is off by default and unavailable without a provider", () => {
    expect(consentView(state({}))).toBe("off");
    expect(consentView(state({ available: false, disclosure: undefined }))).toBe("unavailable");
  });
  it("is on only when the server says the consent covers the current disclosure", () => {
    expect(consentView(state({ consent: { sessionId: "s", granted: true }, covered: true }))).toBe("on");
  });
  it("asks again when consent was given but no longer covers a send", () => {
    expect(consentView(state({ consent: { sessionId: "s", granted: true }, covered: false }))).toBe("needs_renewal");
  });
});

describe("withdrawn and stale consent", () => {
  it("tells a recorded withdrawal apart from never having been asked", () => {
    expect(consentView(state({ consent: { sessionId: "s", granted: false } }))).toBe("withdrawn");
    expect(consentView(state({ consent: null }))).toBe("off");
  });
  it("names the most significant reason consent went stale, and says nothing when none", () => {
    expect(staleLine(state({ consentStale: ["provider", "disclosure"] }))).toContain("provider changed");
    expect(staleLine(state({ consentStale: ["destination"] }))).toContain("place your code would be sent");
    expect(staleLine(state({ consentStale: ["something_new"] }))).toContain("description");
    expect(staleLine(state({ consentStale: [] }))).toBeNull();
  });
});

describe("wording", () => {
  it("says plainly whether code leaves the machine", () => {
    expect(destinationLine({ destination: "https://x/v1", leavesMachine: true })).toContain("over the internet");
    expect(destinationLine({ destination: "http://127.0.0.1:11434/v1", leavesMachine: false })).toContain("stay on this machine");
  });
  it("describes a refused run as not sent, and a sent run by its snippet count", () => {
    const base: SentRunSummary = { runId: "r", sessionId: "s", provider: "nvidia", destination: "https://x/v1", startedAt: "2026-10-14T00:00:00Z", snippetCount: 0 };
    expect(runSummary({ ...base, error: { code: "consent_required", detail: "off" } })).toMatch(/^Not sent/);
    expect(runSummary({ ...base, snippetCount: 1 })).toBe("1 snippet sent to https://x/v1");
    expect(runSummary({ ...base, snippetCount: 1, error: { code: "provider_failed", detail: "x" } })).toContain("did not return an answer");
  });
  it("counts redactions without values", () => {
    expect(redactionSummary(undefined)).toBe("nothing redacted");
    expect(redactionSummary({ password: 1, aws_access_key: 2 })).toBe("2 aws access key, 1 password redacted");
  });
});
