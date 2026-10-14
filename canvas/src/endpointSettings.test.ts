import { describe, expect, it } from "vitest";
import { endpointKind, imageHint, llmHint } from "./endpointSettings";

describe("imageHint", () => {
  it("accepts a pinned image and refuses what the runner would", () => {
    for (const ok of ["grafana/k6:2.3.0", "registry.example.com:5000/team/k6:1.2.3", "", `grafana/k6@sha256:${"a".repeat(64)}`]) expect(imageHint(ok)).toBe("");
    for (const bad of ["grafana/k6", "grafana/k6:latest", "-v/x:1", "grafana/k6:2.3.0 --privileged", "Grafana/K6:1", "a/../b:1", "x:1;rm"]) expect(imageHint(bad)).not.toBe("");
  });
});

describe("endpointKind", () => {
  it("tells NVIDIA's host, this machine and a remote one apart", () => {
    expect(endpointKind("")).toBe("nvidia");
    expect(endpointKind("https://integrate.api.nvidia.com/v1")).toBe("nvidia");
    expect(endpointKind("http://127.0.0.1:11434/v1")).toBe("local");
    expect(endpointKind("http://localhost:1234")).toBe("local");
    expect(endpointKind("https://llm.corp.example/v1")).toBe("custom");
    expect(endpointKind("nonsense")).toBe("invalid");
  });
});

describe("llmHint", () => {
  it("accepts the shapes people use", () => {
    expect(llmHint({})).toBe("");
    expect(llmHint({ model: "meta/llama-3.1-70b-instruct" })).toBe("");
    expect(llmHint({ baseUrl: "http://127.0.0.1:11434/v1", model: "llama3" })).toBe("");
    expect(llmHint({ baseUrl: "https://llm.corp.example/v1", model: "m", keyEnv: "PREFLIGHT_LLM_KEY_CORP" })).toBe("");
  });
  it("never lets the default provider's key near another address", () => {
    expect(llmHint({ baseUrl: "https://evil.example/v1", keyEnv: "NVIDIA_API_KEY" })).toContain("only ever sent");
    expect(llmHint({ baseUrl: "https://evil.example/v1" })).toContain("needs its own key");
    expect(llmHint({ baseUrl: "https://evil.example/v1", keyEnv: "HOME" })).toContain("PREFLIGHT_LLM_KEY_");
    expect(llmHint({ baseUrl: "https://u:p@evil.example/v1", keyEnv: "PREFLIGHT_LLM_KEY_X" })).toContain("username and password");
    expect(llmHint({ baseUrl: "http://llm.example/v1", keyEnv: "PREFLIGHT_LLM_KEY_X" })).toContain("https");
    expect(llmHint({ baseUrl: "http://169.254.169.254/v1" })).not.toBe("");
  });
});
