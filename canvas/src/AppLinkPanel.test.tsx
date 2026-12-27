import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { AppLinkPanel } from "./AppLinkPanel";
import type { AppBuild, AppLink } from "./appLink";

const link: AppLink = { source: { kind: "local", path: "/Users/dev/app" }, dockerfile: "services/api/Dockerfile", context: "." };
const render = (l?: AppLink, build?: AppBuild) => renderToStaticMarkup(<AppLinkPanel link={l} build={build} editable onChange={() => {}} />);

// PC-168: a build that fails shows on the box it belongs to, with its log; an unlinked box is
// neutral, never an error.
describe("app link panel states (PC-168)", () => {
  it("shows a failed build with its log, as read-only server state", () => {
    const html = render(link, { status: "failed", log: "#5 ERROR: failed to compute cache key: \"/missing\": not found" });
    expect(html).toContain('data-state="failed"');
    expect(html).toContain("Build failed");
    expect(html).toContain('data-testid="app-build-log"');
    expect(html).toContain("failed to compute cache key");
  });
  it("shows no log for a build that has not failed", () => {
    for (const build of [undefined, { status: "building" as const }, { status: "built" as const, image: "preflight-app-x:abc" }]) {
      expect(render(link, build)).not.toContain('data-testid="app-build-log"');
    }
    expect(render(link, { status: "built", image: "i" })).toContain("Image built");
    expect(render(link, { status: "building" })).toContain("Building");
  });
  it("offers the sample code for a part that has no code, and only there", () => {
    const offered = (l?: AppLink, editable = true) => renderToStaticMarkup(<AppLinkPanel link={l} editable={editable} onUseSample={() => {}} onChange={() => {}} />).includes("Use the sample code");
    expect(offered()).toBe(true);
    expect(offered(link)).toBe(false);
    expect(offered(undefined, false)).toBe(false);
    expect(render()).not.toContain("sample code");
  });
  it("treats an unlinked box as neutral: not an error and not a failure", () => {
    const html = render(undefined);
    expect(html).toContain('data-state="unlinked"');
    expect(html).toContain("No app linked");
    expect(html).toContain("This is fine as it is");
    expect(html).not.toContain("failed");
  });
});
