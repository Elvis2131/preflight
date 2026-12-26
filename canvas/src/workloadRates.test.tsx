import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { emptyWorkloadFormValue, workloadToFormValue, WorkloadForm } from "./WorkloadForm";

const show = (value: ReturnType<typeof emptyWorkloadFormValue>) => renderToStaticMarkup(<WorkloadForm value={value} onChange={() => {}} tab="traffic" />);

describe("the peak-rate inputs", () => {
  it("say that rates on shared services add up, and what 0 and blank mean", () => {
    const m = show(workloadToFormValue({ schema_version: "1.7.0", name: "w", regions: ["eu-west-1"], journeys: [{ id: "a", name: "A", path: ["internet", "lb"], protocol: "tcp", port: 443, criticality: "tier1", peak_rps: 0 }] }));
    expect(m).toContain("Where paths share a service, their peak rates add up.");
    expect(m).toContain("Enter 0 if a path&#x27;s traffic is already counted in another.");
    expect(m).toContain("Leave the rest blank if you don&#x27;t know it");
    const peak = /<label for="([^"]+)">Requests per second at peak<\/label>/.exec(m)![1];
    const input = m.match(/<input[^>]*>/g)!.find((tag) => tag.includes(`id="${peak}"`))!;
    expect(input).toContain('aria-describedby="rates-help"');
    expect(input).toContain('placeholder="Not known"');
    expect(input).toContain('value="0"'); // a declared 0 is shown as 0, not as blank
  });
  it("say nothing while there is no path to give a rate to", () => {
    expect(show(emptyWorkloadFormValue())).not.toContain("rates-help");
  });
});
