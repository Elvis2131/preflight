import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { LibraryCoverage } from "./LibraryCoverage";

const render = (props: Partial<Parameters<typeof LibraryCoverage>[0]>) => renderToStaticMarkup(<LibraryCoverage status="ready" onRetry={() => {}} {...props} />);
const coverage = { cloud: "aws", listed: 269, reviewed: 75, simulated: 25 };

describe("the library's line of counts", () => {
  it("shows the server's numbers", () => {
    expect(render({ coverage })).toContain("269 services · 75 with connection rules · 25 fully simulated");
  });
  it("never leaves the line empty when the numbers did not come", () => {
    for (const props of [{}, { status: "failed" as const }, { status: "failed" as const, coverage }]) expect(render(props)).toMatch(/Couldn.*t load.*Retry/);
    expect(render({ status: "loading" })).toContain("Loading");
  });
});
