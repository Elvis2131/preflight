import { describe, expect, it } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
import { emptyWorkloadFormValue, workloadToFormValue, WorkloadForm } from "./WorkloadForm";

const show = (value: ReturnType<typeof emptyWorkloadFormValue>) => renderToStaticMarkup(<WorkloadForm value={value} onChange={() => {}} />);

describe("the peak-rate inputs", () => {
  it("say that rates on shared components add up, and what 0 and blank mean", () => {
    const m = show(workloadToFormValue({ schema_version: "1.7.0", name: "w", regions: ["eu-west-1"], journeys: [{ id: "a", name: "A", path: ["internet", "lb"], protocol: "tcp", port: 443, criticality: "tier1", peak_rps: 0 }] }));
    expect(m).toContain("Where journeys share a component, their peak rates add up.");
    expect(m).toContain("A peak rate of 0 means the journey&#x27;s traffic is already counted in another journey.");
    expect(m).toContain("Leave it blank when the rate is not known.");
    expect(m).toMatch(/placeholder="peak_rps"[^>]*aria-describedby="rates-help"|aria-describedby="rates-help"[^>]*placeholder="peak_rps"/);
  });
  it("say nothing while there is no journey to give a rate to", () => {
    expect(show(emptyWorkloadFormValue())).not.toContain("rates-help");
  });
});
