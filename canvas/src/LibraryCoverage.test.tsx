import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { LibraryCoverage, LibraryHint } from "./LibraryCoverage";

const render = (props: Partial<Parameters<typeof LibraryCoverage>[0]>) => renderToStaticMarkup(<LibraryCoverage status="ready" onRetry={() => {}} {...props} />);
const coverage = { cloud: "aws", listed: 269, reviewed: 75, simulated: 25 };

describe("the library's line of counts", () => {
  it("shows the server's numbers", () => {
    expect(render({ coverage })).toContain("269 services to draw · connections checked for 75 · failures and cost for 25");
  });
  it("never leaves the line empty when the numbers did not come", () => {
    for (const props of [{}, { status: "failed" as const }, { status: "failed" as const, coverage }]) expect(render(props)).toMatch(/Couldn.*t load.*Retry/);
    expect(render({ status: "loading" })).toContain("Loading");
  });
});

describe("looking for the internet in the library", () => {
  it("says where the internet is stated, and only then", () => {
    for (const query of ["internet", "the internet", "clients", "users"]) expect(renderToStaticMarkup(<LibraryHint query={query} />)).toContain("add a traffic path in Traffic and limits");
    for (const query of ["", "gateway", "sqs"]) expect(renderToStaticMarkup(<LibraryHint query={query} />)).toBe("");
  });
});
