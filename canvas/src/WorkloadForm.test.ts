import { describe, it, expect } from "vitest";
import { buildWorkload, workloadToFormValue, emptyWorkloadFormValue, capacityProblem, COMPLIANCE_FRAMEWORK_OPTIONS } from "./WorkloadForm";
import { NUMERIC_REQUIREMENT_IDS, type Workload } from "./workloadTypes";
import requirementSource from "../../core/workload.go?raw";
import costSource from "../../core/cost.go?raw";

const templateWorkloads = import.meta.glob<Workload>("../../golden/templates/*/workload.json", { eager: true, import: "default" });

// PC-87's own acceptance criteria, verbatim: (1) "form output validates against the
// same workload.schema.json contract" — buildWorkload must never invent a field the
// contract doesn't have; (2) "a capacity field left blank produces capacity_unknown
// downstream" — this test proves the FORM's own half of that: a blank value never
// becomes a 0 entry in the output map; (3) "hard and preference requirements are...
// functionally distinct" — a hard requirement must never carry a rank key at all.

describe("buildWorkload", () => {
  it("preserves template hop ports through the form instead of tracing every service on 443", () => {
    const workload = buildWorkload(emptyWorkloadFormValue());
    workload.journeys = [{ id: "request", name: "Application request", path: ["internet", "lb", "app", "db"], protocol: "tcp", port: 443, criticality: "tier1", hop_ports: { app: 8443, db: 5432 } }];
    const form = workloadToFormValue(workload);
    expect(buildWorkload(form).journeys).toEqual(workload.journeys);
    form.journeyRows[0].hopPorts!.app = 9443;
    expect(buildWorkload(form).journeys![0].hop_ports).toEqual({ app: 9443, db: 5432 });
    expect(workload.journeys[0].hop_ports!.app).toBe(8443);
  });

  it("uses only overrides for current hop destinations after a path edit", () => {
    const workload = buildWorkload(emptyWorkloadFormValue());
    workload.journeys = [{ id: "request", name: "Application request", path: ["internet", "lb", "app", "db"], protocol: "tcp", port: 443, criticality: "tier1", hop_ports: { app: 8443, db: 5432 } }];
    const form = workloadToFormValue(workload);
    form.journeyRows[0].pathText = "internet, lb, app";
    expect(buildWorkload(form).journeys![0].hop_ports).toEqual({ app: 8443 });
    form.journeyRows[0].pathText = "internet, lb";
    expect(buildWorkload(form).journeys![0].hop_ports).toBeUndefined();
  });
  it("maps basic fields and splits comma-separated lists", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      name: "payments",
      criticality: "tier1",
      dataClassification: "PCI",
      regionsText: "eu-west-1, eu-west-2",
      complianceProfiles: ["pci_dss_4", "soc2"],
      capacityRows: [],
    });

    expect(w.name).toBe("payments");
    expect(w.criticality).toBe("tier1");
    expect(w.data_classification).toBe("PCI");
    expect(w.regions).toEqual(["eu-west-1", "eu-west-2"]);
    expect(w.compliance_profiles).toEqual(["pci_dss_4", "soc2"]);
    expect(w.schema_version).toBe("1.0.0");
  });

  it("compliance_profiles only ever carries implemented-framework ids selected via checkboxes, never free text", () => {
    const w = buildWorkload({ ...emptyWorkloadFormValue(), complianceProfiles: ["cis_aws"] });
    expect(w.compliance_profiles).toEqual(["cis_aws"]);
  });

  it("omits a capacity key entirely when its value is left blank — never sends 0", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      capacityRows: [
        { key: "app_node_rps", valueText: "" },
        { key: "db_iops", valueText: "500" },
      ],
    });

    expect(w.capacity).toEqual({ db_iops: 500 });
    // Explicit negative check, not just a shape match — prove the blank key is
    // genuinely ABSENT, not merely 0 and unchecked.
    expect(Object.prototype.hasOwnProperty.call(w.capacity, "app_node_rps")).toBe(false);
  });

  it("omits the capacity field entirely when every row is blank", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      capacityRows: [{ key: "app_node_rps", valueText: "" }],
    });
    expect(w.capacity).toBeUndefined();
  });

  it("never attaches a rank to a hard requirement, even if rankText was somehow set", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      requirementRows: [{ id: "rto", value: "4h", priority: "hard", rankText: "1" }],
    });
    expect(w.requirements).toEqual([{ id: "rto", value: "4h", priority: "hard" }]);
    expect(Object.prototype.hasOwnProperty.call(w.requirements![0], "rank")).toBe(false);
  });

  it("attaches a numeric rank to a preference requirement", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      requirementRows: [{ id: "latency", value: "p99<200ms", priority: "preference", rankText: "2" }],
    });
    expect(w.requirements).toEqual([{ id: "latency", value: "p99<200ms", priority: "preference", rank: 2 }]);
  });

  it("only offers frameworks with a real, implemented core.ComplianceFramework id as selectable", () => {
    // These ids mirror core/compliance_catalog.go's own real constants
    // (FrameworkCISAWS/FrameworkPCIDSS4/FrameworkSOC2) — cross-checked by name, not
    // guessed. A "coming soon" entry must be visibly non-selectable (PC-110's own
    // explicit instruction), never silently offered.
    const implemented = new Set(["cis_aws", "pci_dss_4", "soc2"]);
    for (const fw of COMPLIANCE_FRAMEWORK_OPTIONS) {
      if (implemented.has(fw.id)) {
        expect(fw.comingSoon).toBeUndefined();
      } else {
        expect(fw.comingSoon).toBeTruthy();
      }
    }
    // At least one real "coming soon, not yet selectable" example must exist —
    // otherwise this branch of the UI is dead code nothing ever exercises.
    expect(COMPLIANCE_FRAMEWORK_OPTIONS.some((fw) => fw.comingSoon)).toBe(true);
  });

  it("maps a complete journey row and never defaults a blank peak_rps/steady_rps", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      journeyRows: [
        { id: "checkout", name: "Checkout", pathText: "internet, lb-1, db-1", protocol: "tcp", port: "443", criticality: "tier1", peakRPSText: "800", steadyRPSText: "" },
      ],
    });
    expect(w.journeys).toEqual([
      { id: "checkout", name: "Checkout", path: ["internet", "lb-1", "db-1"], protocol: "tcp", port: 443, criticality: "tier1", peak_rps: 800 },
    ]);
    expect(Object.prototype.hasOwnProperty.call(w.journeys![0], "steady_rps")).toBe(false);
  });

  it("drops an incomplete journey row (e.g. a path with fewer than two hops)", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      journeyRows: [
        { id: "bad", name: "Bad", pathText: "only-one-node", protocol: "tcp", port: "443", criticality: "tier1", peakRPSText: "", steadyRPSText: "" },
      ],
    });
    expect(w.journeys).toBeUndefined();
  });

  it("omits journeys entirely when none are declared", () => {
    const w = buildWorkload(emptyWorkloadFormValue());
    expect(w.journeys).toBeUndefined();
  });

  it("drops a requirement row with no id — an empty row is not a real requirement", () => {
    const w = buildWorkload({
      ...emptyWorkloadFormValue(),
      requirementRows: [{ id: "", value: "x", priority: "hard", rankText: "" }],
    });
    expect(w.requirements).toEqual([]);
  });
});

describe("a workload survives the form unchanged", () => {
  it.each(Object.entries(templateWorkloads))("%s", (_path, workload) => {
    expect(buildWorkload(workloadToFormValue(workload))).toEqual(workload);
  });

  it("covers every template", () => {
    expect(Object.keys(templateWorkloads).length).toBeGreaterThanOrEqual(6);
  });

  // Everything the contract allows, including what the form does not show and a field it has never heard of.
  const full = {
    schema_version: "1.7.0", name: "shop", criticality: "tier1", data_classification: "internal", regions: ["eu-west-1"],
    compliance_profiles: [],
    requirements: [
      { id: "rpo_seconds", value: 0, priority: "hard" },
      { id: "rto_seconds", value: "60s", priority: "hard" },
      { id: "monthly_cost_budget_usd", value: 1234.5, priority: "preference" },
      { id: "encrypted", value: true, priority: "hard" },
      { id: "windows", value: { from: 1, to: 5 }, priority: "preference", rank: 0 },
      { id: "version", value: "3", priority: "hard" },
    ],
    capacity: { app_node_rps: 0.5 },
    node_capacity_rps: { db: 80 },
    service_time_scv: { managed_database_rps: 0 },
    service_time_ms: { managed_database_rps: 4 },
    journeys: [{
      id: "checkout", name: "Checkout", path: ["internet", "a|b", "db"], protocol: "tcp", port: 443, criticality: "tier1",
      peak_rps: 0, steady_rps: 0, hop_ports: { "a|b": 8080 }, avg_request_bytes: 10, avg_response_bytes: 0,
      iam_check: { principal_id: "role", action: "s3:GetObject", resource_arn: "arn:x" },
      fallback: { description: "queued", path: ["internet", "queue"] },
      added_later: "kept",
    }],
    added_later: { kept: true },
  } as unknown as Workload;

  it("keeps fields the form does not show", () => {
    expect(buildWorkload(workloadToFormValue(full))).toEqual(full);
  });

  it("keeps them when something else is edited", () => {
    const form = workloadToFormValue(full);
    form.name = "store";
    form.journeyRows[0].peakRPSText = "900";
    const w = buildWorkload(form);
    expect(w).toEqual({ ...full, name: "store", journeys: [{ ...full.journeys![0], peak_rps: 900 }] });
  });

  it("does not carry them into a new design", () => {
    expect(buildWorkload(emptyWorkloadFormValue()).node_capacity_rps).toBeUndefined();
  });
});

describe("requirement values", () => {
  const typed = (id: string, value: string) =>
    buildWorkload({ ...emptyWorkloadFormValue(), requirementRows: [{ id, value, priority: "hard", rankText: "" }] }).requirements![0].value;

  it("sends a number for a target that is compared as a number", () => {
    expect(typed("rpo_seconds", "0")).toBe(0);
    expect(typed("availability.target", " 99.95 ")).toBe(99.95);
    expect(typed("monthly_cost_budget_usd", "500")).toBe(500);
  });

  it("sends text as typed when it is not a number, so the server can say so", () => {
    expect(typed("rpo_seconds", "60s")).toBe("60s");
    expect(typed("rto_seconds", "")).toBe("");
    expect(typed("latency", "200")).toBe("200");
  });

  it("uses the edited value, not the loaded one", () => {
    const w = { ...buildWorkload(emptyWorkloadFormValue()), requirements: [{ id: "rpo_seconds", value: 0, priority: "hard" as const }] };
    const form = workloadToFormValue(w);
    form.requirementRows[0].value = "5";
    expect(buildWorkload(form).requirements![0].value).toBe(5);
    form.requirementRows[0] = { ...form.requirementRows[0], id: "note", value: "0" };
    expect(buildWorkload(form).requirements![0].value).toBe("0");
  });

  it("knows the same numeric targets as the server", () => {
    const list = /NumericRequirementIDs = \[\]string\{([^}]*)\}/.exec(requirementSource)![1];
    const budget = /CostBudgetRequirementID = ("[^"]+")/.exec(costSource)![1];
    const ids = list.replace("CostBudgetRequirementID", budget).split(",").map((s) => JSON.parse(s.trim()));
    expect([...NUMERIC_REQUIREMENT_IDS].sort()).toEqual(ids.sort());
  });
});

describe("a blank field is never sent as 0", () => {
  it("omits a blank rank", () => {
    const w = buildWorkload({ ...emptyWorkloadFormValue(), requirementRows: [{ id: "rpo_seconds", value: "5", priority: "preference", rankText: " " }] });
    expect(w.requirements).toEqual([{ id: "rpo_seconds", value: 5, priority: "preference" }]);
  });

  it("treats a journey with no port as incomplete", () => {
    const row = { id: "j", name: "J", pathText: "a, b", protocol: "tcp", port: " ", criticality: "tier1", peakRPSText: "", steadyRPSText: "" };
    expect(buildWorkload({ ...emptyWorkloadFormValue(), journeyRows: [row] }).journeys).toBeUndefined();
    expect(buildWorkload({ ...emptyWorkloadFormValue(), journeyRows: [{ ...row, port: "443" }] }).journeys![0].port).toBe(443);
  });

  it("leaves out a criticality and data classification that are not stated", () => {
    const w = JSON.parse(JSON.stringify(buildWorkload({ ...emptyWorkloadFormValue(), name: "w", regionsText: "eu-west-1" })));
    expect("criticality" in w).toBe(false);
    expect("data_classification" in w).toBe(false);
  });
});

describe("capacityProblem", () => {
  it("explains a value that cannot be a capacity, and accepts blank as unknown", () => {
    for (const bad of ["0", "-5", "fast", "Infinity", "1e999"]) expect(capacityProblem(bad)).toContain("greater than 0");
    for (const ok of ["", " ", "0.5", "800"]) expect(capacityProblem(ok)).toBeNull();
  });
});
