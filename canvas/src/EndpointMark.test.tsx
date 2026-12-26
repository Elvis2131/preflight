import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { EndpointMark } from "./EndpointMark";
import type { DrawnEndpoint } from "./vpcEndpointsApi";

const drawn = (over: Partial<DrawnEndpoint>): DrawnEndpoint => ({ node_id: "endpoint-1", used_by: [], unfinished: false, says: "", ...over });

describe("the line on the card of a VPC endpoint", () => {
  it("says what the server found, the worst first", () => {
    const line = (over: Partial<DrawnEndpoint>) => renderToStaticMarkup(<EndpointMark endpoint={drawn(over)} />).replace(/<[^>]+>/g, "");
    expect(line({ refused: true, fix: "Put it right" })).toBe("AWS refuses this");
    expect(line({ refused: true })).toBe("AWS refuses this");
    expect(line({ unfinished: true, fix: "Fill in the rest" })).toBe("Not finished yet");
    expect(line({ fix: "Put it right" })).toBe("Needs a change");
  });
  it("is not there when nothing is wrong", () => expect(renderToStaticMarkup(<EndpointMark endpoint={drawn({ says: "Orders uses it." })} />)).toBe(""));
});
