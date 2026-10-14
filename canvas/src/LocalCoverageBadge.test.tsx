import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { LOCAL_COVERAGE_COPY, LocalCoverageBadge, localCoverageOf } from "./LocalCoverageBadge";

describe("local coverage badge (PC-178)", () => {
  it("words each level the server can send, and exposes it to tests and assistive tech as text", () => {
    for (const level of ["real_backend", "api_only", "not_emulated"] as const) {
      const html = renderToStaticMarkup(<LocalCoverageBadge coverage={level} />);
      expect(html).toContain(`data-coverage="${level}"`);
      expect(html).toContain(LOCAL_COVERAGE_COPY[level].label);
    }
  });
  it("shows nothing when the server did not say, instead of inventing a level", () => {
    for (const v of [undefined, "", "mostly_works"]) {
      expect(renderToStaticMarkup(<LocalCoverageBadge coverage={v} />)).toBe("");
      expect(localCoverageOf(v)).toBeUndefined();
    }
  });
  it("never words api_only as working: it says configuration only", () => {
    expect(LOCAL_COVERAGE_COPY.api_only.help).toMatch(/not that it worked/);
    expect(LOCAL_COVERAGE_COPY.api_only.label).not.toMatch(/runs/i);
  });
});
