import { describe, it, expect } from "vitest";
import {
  addStep, AVAILABILITY, BUDGET, buildWorkload, capacityProblem, carriesTraffic, COMPLIANCE_FRAMEWORK_OPTIONS, drawnServices, durationParts, emptyWorkloadFormValue,
  forgetServices, inFormWords, namesOf, newPath, onDrawing, otherRequirements, pathGaps, pathName, pathTitle, percentProblem, refusedField, removeStep, RPO, RTO, secondsIn, target, typeCapacity,
  typeCapacityLabel, typeKey, unshownFields, withPath, withServiceCapacity, withStatedPort, withTarget, workloadToFormValue, type JourneyRow, type WorkloadFormValue,
} from "./workloadModel";
import { AWS_REGIONS } from "./awsRegions";
import { NODE_TYPES } from "./goldenVocabulary";
import { NUMERIC_REQUIREMENT_IDS, type Workload } from "./workloadTypes";
import requirementSource from "../../core/workload.go?raw";
import costSource from "../../core/cost.go?raw";
import journeySource from "../../core/journey.go?raw";
import contract from "../../contracts/workload.schema.json";
import goldenWorkload from "../../golden/fixtures/workload.json";
import sampleWorkload from "../../contracts/samples/workload.sample.json";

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

// leaves lists every single value in a workload with its place, for example "journeys.0.hop_ports.db".
function leaves(value: unknown, at: string[] = []): Array<[string, unknown]> {
  if (typeof value !== "object" || value === null) return [[at.join("."), value]];
  return Object.entries(value).flatMap(([k, v]) => leaves(v, [...at, k]));
}

describe("a workload survives the form unchanged", () => {
  const declared: Array<[string, Workload]> = [
    ...Object.entries(templateWorkloads),
    ["golden/workload.yaml", goldenWorkload as unknown as Workload],
    ["contracts/samples/workload.sample.json", sampleWorkload as unknown as Workload],
  ];

  it.each(declared)("%s", (_path, workload) => {
    expect(buildWorkload(workloadToFormValue(workload))).toEqual(workload);
  });

  // One field at a time, so a loss is reported by name, and with every other part of the form edited.
  it.each(declared)("%s, field by field, while other things are edited", (_path, workload) => {
    let form = workloadToFormValue(workload);
    form = { ...form, journeyRows: [...form.journeyRows, { ...newPath(form), pathText: "internet, new", port: "1" }] };
    form = withTarget(withServiceCapacity(form, "new", "7"), "added", "x", "preference");
    const sent = new Map(leaves(buildWorkload(form)));
    for (const [field, value] of leaves(workload)) expect({ field, value: sent.get(field) }).toEqual({ field, value });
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

  it("is tried with every field the contract has", () => {
    const { DeclaredJourney, JourneyFallback, JourneyIAMCheck, Requirement } = contract.$defs;
    const j = full.journeys![0];
    expect(Object.keys(full)).toEqual(expect.arrayContaining(Object.keys(contract.properties)));
    expect(Object.keys(j)).toEqual(expect.arrayContaining(Object.keys(DeclaredJourney.properties)));
    expect(Object.keys(j.fallback!)).toEqual(expect.arrayContaining(Object.keys(JourneyFallback.properties)));
    expect(Object.keys(j.iam_check!)).toEqual(expect.arrayContaining(Object.keys(JourneyIAMCheck.properties)));
    expect(full.requirements!.flatMap((r) => Object.keys(r))).toEqual(expect.arrayContaining(Object.keys(Requirement.properties)));
  });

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

// ---- Targets ---------------------------------------------------------------------------------------------------

const blank = emptyWorkloadFormValue();
const requirement = (id: string, value: string, priority: "hard" | "preference" = "hard", rankText = "") => ({ id, value, priority, rankText });

describe("durations", () => {
  it("shows stored seconds in the largest unit that fits, and stores what is typed as seconds", () => {
    for (const [seconds, text, unit] of [["60", "1", "minutes"], ["90", "90", "seconds"], ["5400", "90", "minutes"], ["7200", "2", "hours"], ["0", "0", "seconds"], ["", "", "seconds"]] as const) {
      expect(durationParts(seconds)).toEqual({ text, unit });
      expect(secondsIn(text, unit)).toBe(seconds);
    }
    expect(secondsIn("0.1", "hours")).toBe("360");
    expect(secondsIn("1.1", "minutes")).toBe("66"); // not 66.00000000000001
  });

  it("leaves text that is not a number for the server to refuse", () => {
    expect(durationParts("60s")).toEqual({ text: "60s", unit: "seconds" });
    expect(secondsIn("soon", "hours")).toBe("soon");
  });
});

describe("targets", () => {
  it("are stated, changed and taken out", () => {
    const stated = withTarget(blank, RPO, "300", "preference");
    expect(buildWorkload(stated).requirements).toEqual([{ id: "rpo_seconds", value: 300, priority: "preference" }]);
    expect(buildWorkload(withTarget(stated, RPO, "60", "hard")).requirements).toEqual([{ id: "rpo_seconds", value: 60, priority: "hard" }]);
    expect(buildWorkload(withTarget(stated, RPO, "", "hard")).requirements).toEqual([]);
    expect(withTarget(blank, RPO, " ", "hard")).toBe(blank);
  });

  // core.decidingRequirement: the first hard one, otherwise the first.
  it("edit the one the server goes by when a workload states a target twice, and still show the other", () => {
    const v = { ...blank, requirementRows: [requirement(RPO, "900", "preference", "2"), requirement(RPO, "60"), requirement("latency", "200ms")] };
    expect(target(v, RPO)!.value).toBe("60");
    expect(otherRequirements(v).map(({ row }) => row.value)).toEqual(["900", "200ms"]);
    expect(buildWorkload(withTarget(v, RPO, "30", "hard")).requirements).toEqual([
      { id: "rpo_seconds", value: 900, priority: "preference", rank: 2 }, { id: "rpo_seconds", value: 30, priority: "hard" }, { id: "latency", value: "200ms", priority: "hard" },
    ]);
    const soft = { ...blank, requirementRows: [requirement(BUDGET, "10", "preference"), requirement(BUDGET, "20", "preference")] };
    expect(target(soft, BUDGET)!.value).toBe("10");
  });

  it("list as other every requirement that has no field of its own", () => {
    const v = { ...blank, requirementRows: [RPO, RTO, BUDGET, AVAILABILITY, "cost_optimisation"].map((id) => requirement(id, "1")) };
    expect(otherRequirements(v).map(({ row, index }) => [row.id, index])).toEqual([["cost_optimisation", 4]]);
  });

  it("keep a rank that was loaded, also after an edit", () => {
    const w: Workload = { schema_version: "1.0.0", name: "w", regions: ["eu-west-1"], requirements: [{ id: "monthly_cost_budget_usd", value: 5, priority: "preference", rank: 3 }] };
    expect(buildWorkload(withTarget(workloadToFormValue(w), BUDGET, "9", "preference")).requirements).toEqual([{ id: "monthly_cost_budget_usd", value: 9, priority: "preference", rank: 3 }]);
  });

  it("explain an availability that is not a percentage", () => {
    for (const bad of ["101", "-1", "high"]) expect(percentProblem(bad)).toContain("0 to 100");
    for (const ok of ["", "0", "99.95", "100"]) expect(percentProblem(ok)).toBeNull();
  });
});

describe("the region list", () => {
  it("has the 34 regions of the page it was copied from, each once", () => {
    const codes = AWS_REGIONS.flatMap((g) => g.regions.map((r) => r.code));
    expect(codes).toHaveLength(34);
    expect(new Set(codes).size).toBe(34);
    for (const code of codes) expect(code).toMatch(/^[a-z]{2}-[a-z]+-\d$/);
  });
});

// ---- Traffic paths ---------------------------------------------------------------------------------------------

const drawn = drawnServices([
  { id: "rds", data: { label: "Orders database", nodeType: "managed_database", serviceID: "aws_db_instance" } },
  { id: "ddb", data: { label: "Sessions table", nodeType: "managed_database", serviceID: "aws_dynamodb_table" } },
  { id: "lb", data: { label: "Load balancer", nodeType: "load_balancer" } },
  { id: "app1", data: { label: "App", nodeType: "compute" } },
  { id: "app2", data: { label: "App", nodeType: "compute" } },
  { id: "sg", data: { label: "Web security group", nodeType: "network_boundary", serviceID: "aws_security_group" } },
  { id: "hub", data: { label: "Transit gateway", nodeType: "network_boundary", serviceID: "aws_ec2_transit_gateway" } },
  { id: "zone", data: { label: "Zone", nodeType: "dns", serviceID: "aws_route53_zone" } },
]);
const names = namesOf(drawn);
const path = (pathText: string, rest: Partial<JourneyRow> = {}): JourneyRow => ({ ...newPath(blank), pathText, port: "443", ...rest });
const withPaths = (...journeyRows: JourneyRow[]): WorkloadFormValue => ({ ...blank, journeyRows });

describe("traffic paths", () => {
  it("are written with names, never with ids", () => {
    expect(pathTitle(path("internet, lb, app1|app2, rds"), names)).toBe("Internet → Load balancer → App (1) / App (2) → Orders database");
    expect(pathTitle(path("lb, gone"), names)).toBe("Load balancer → Missing service");
  });

  it("offer services as steps, not settings", () => {
    expect(drawn.filter((s) => !s.isStep).map((s) => s.id)).toEqual(["sg"]);
  });

  it("get an id nobody types: unique, also against a path that was loaded and removed", () => {
    const loaded = workloadToFormValue({ schema_version: "1.0.0", name: "w", regions: [], journeys: Array.from({ length: 50 }, (_, i) => ({ id: `path-${i + 1}`, name: "x", path: ["a", "b"], protocol: "tcp", port: 1 })) });
    const v = { ...loaded, journeyRows: [] };
    const first = newPath(v);
    expect(v.loaded!.journeys!.map((j) => j.id)).not.toContain(first.id);
    expect(newPath({ ...v, journeyRows: [first] }).id).not.toBe(first.id);
    const row = { ...first, pathText: "internet, lb", port: "443" };
    expect(buildWorkload(withPath({ ...v, journeyRows: [row] }, 0, { pathText: "internet, rds", port: "5432" })).journeys![0].id).toBe(first.id);
  });

  it("take steps in order, ignore a double click, and give the last one back", () => {
    let v = withPaths(path(""));
    for (const step of ["internet", "lb", "lb", "app1", "lb"]) v = addStep(v, 0, step);
    expect(v.journeyRows[0].pathText).toBe("internet, lb, app1, lb");
    expect(removeStep(v, 0, 3).journeyRows[0].pathText).toBe("internet, lb, app1");
    expect(addStep(v, 5, "lb")).toBe(v);
  });

  it("say what is missing in exactly the cases in which they are not sent", () => {
    const cases: Array<[JourneyRow, string[]]> = [
      [path("", { port: "" }), ["a start", "an end", "a port"]],
      [path("rds"), ["an end"]],
      [path("rds, ddb", { port: "" }), ["a port"]],
      [path("rds, ddb", { port: "0" }), ["a port from 1 to 65535"]],
      [path("rds, ddb", { port: "443.5" }), ["a port from 1 to 65535"]],
      [path("rds, ddb", { port: "70000" }), ["a port from 1 to 65535"]],
      [path("rds, ddb", { protocol: "" }), ["a protocol"]],
      [path("rds, ddb", { hopPorts: { ddb: "abc" } }), ["a port from 1 to 65535 for Sessions table"]],
      [path("lb, app1, lb, app1", { hopPorts: { app1: "8080" } }), ["one port for App (1), which is on the path twice: clear its own port"]],
      [path("rds, gone"), ["another service in place of the missing one"]],
      [path("lb, app1|gone"), ["another service in place of the missing one"]],
      [path("rds, ddb"), []],
      [path("internet, lb", { hopPorts: { lb: "8443" } }), []],
    ];
    for (const [row, gaps] of cases) {
      expect(pathGaps(row, names)).toEqual(gaps);
      expect(buildWorkload(onDrawing(withPaths(row), names)).journeys?.length ?? 0).toBe(gaps.length === 0 ? 1 : 0);
    }
  });

  it("keep an unfinished path in the form while the finished ones are sent", () => {
    const v = withPaths(path("rds, ddb", { port: "" }), path("internet, lb"));
    expect(buildWorkload(v).journeys!.map((j) => j.path)).toEqual([["internet", "lb"]]);
    expect(v.journeyRows).toHaveLength(2);
  });

  it("send a port typed for one step as a number", () => {
    expect(buildWorkload(withPaths(path("internet, lb, app1", { hopPorts: { app1: "8080", lb: " " } }))).journeys![0].hop_ports).toEqual({ app1: 8080 });
  });

  it("leave out what is not stated: importance, rates and sizes", () => {
    expect(buildWorkload(withPaths(path("rds, ddb", { id: "p", name: "Copy" }))).journeys).toEqual([{ id: "p", name: "Copy", path: ["rds", "ddb"], protocol: "tcp", port: 443 }]);
  });

  it("are named after their two ends until the person names them, and never alike", () => {
    const v = onDrawing(withPaths(path("internet, lb, app1"), path("internet, app1"), path("internet, app1"), path("rds, ddb", { name: "Nightly copy" })), names);
    expect(v.journeyRows.map((r) => r.name)).toEqual(["Internet to App (1)", "Internet to App (1) (2)", "Internet to App (1) (3)", "Nightly copy"]);
    expect(pathName(path("internet, lb, app1"), names, new Set(["Internet to App (1)"]))).toBe("Internet to App (1) through Load balancer");
  });
});

// ---- Capacity --------------------------------------------------------------------------------------------------

describe("capacity", () => {
  it("is each service's own: two databases hold two values, and a deleted one takes its value along", () => {
    const v = withServiceCapacity(withServiceCapacity(blank, "rds", "800"), "ddb", "4000");
    expect(buildWorkload(v).node_capacity_rps).toEqual({ rds: 800, ddb: 4000 });
    expect(buildWorkload(forgetServices(v, new Set(["ddb"]))).node_capacity_rps).toEqual({ rds: 800 });
    expect(forgetServices(v, new Set(["lb"]))).toBe(v);
  });

  it("is left out when blank, never sent as 0", () => {
    const v = withServiceCapacity(withServiceCapacity(blank, "rds", "800"), "rds", "");
    expect(v.nodeCapacity).toEqual({});
    expect("node_capacity_rps" in JSON.parse(JSON.stringify(buildWorkload(v)))).toBe(false);
  });

  it("falls back to a value for the whole type in the server's order", () => {
    const v = { ...blank, capacityRows: [{ key: "app_node_rps", valueText: "500" }, { key: "compute_rps", valueText: "200" }, { key: "managed_database_rps", valueText: "300" }] };
    expect(typeCapacity(v, "compute")?.valueText).toBe("200");
    expect(typeCapacity(v, "container_workload")?.valueText).toBe("500");
    expect(typeCapacity(v, "managed_database")?.valueText).toBe("300");
    expect(typeCapacity(v, "cache")).toBeUndefined();
    // The keys and the order are core's.
    expect(/func JourneyCapacityKey[^}]*return ([^\n]+)/.exec(journeySource)![1]).toContain('"_rps"');
    expect(/appNodeCapacityKey\s*=\s*"([^"]+)"/.exec(journeySource)![1]).toBe("app_node_rps");
    expect(/func isAppTier[^}]*return ([^\n]+)/.exec(journeySource)![1]).toBe("t == NodeTypeCompute || t == NodeTypeContainerWorkload");
  });

  it("has words for every type, and none for a key no check reads", () => {
    for (const t of NODE_TYPES) expect(typeCapacityLabel(typeKey(t))).toMatch(/^For every [^_]+$/);
    expect(typeCapacityLabel("app_node_rps")).toBe("For every server, function and container service");
    expect(typeCapacityLabel("db_iops")).toBeUndefined();
  });

  it("is asked for where traffic goes: not for settings or name lookups, for a network part only on a path", () => {
    const asked = (v: WorkloadFormValue) => drawn.filter((s) => carriesTraffic(s, v)).map((s) => s.id);
    expect(asked(blank)).toEqual(["rds", "ddb", "lb", "app1", "app2"]);
    expect(asked(withPaths(path("app1, hub, internet")))).toContain("hub");
    expect(asked(withServiceCapacity(blank, "zone", "5"))).toContain("zone");
  });
});

describe("what the form has no field for", () => {
  it("is listed in words", () => {
    expect(unshownFields({ schema_version: "1.0.0", name: "w", regions: [], service_time_ms: { managed_database_rps: 4 }, service_time_scv: { app_node_rps: 0 }, later: { a: 1 } } as unknown as Workload)).toEqual([
      { label: "Service time, in milliseconds, for every database", value: "4" },
      { label: "How much the service time varies, for every server, function and container service", value: "0" },
      { label: "later", value: '{"a":1}' },
    ]);
    expect(unshownFields(undefined)).toEqual([]);
  });
});

describe("a value the server refuses", () => {
  const refused = (message: string) => inFormWords(`server: load workload: inline workload does not satisfy the frozen workload schema: ${message}`, withPaths(path("rds, ddb", { id: "p-1" })), names);

  it("is named by its field, with the server's reason", () => {
    expect(refused('node_capacity_rps "rds" must be a number greater than 0 (got 0)')).toBe("How much Orders database can handle must be a number greater than 0 (got 0)");
    expect(refused('capacity "managed_database_rps" must be a number greater than 0 (got 0)')).toBe("What you entered for every database must be a number greater than 0 (got 0)");
    expect(refused('requirement "rpo_seconds" must be 0 or more (got -1)')).toBe("Data you can afford to lose (RPO) must be 0 or more (got -1)");
    expect(refused('journey "p-1": peak_rps must be a number, 0 or more (got -1)')).toBe("Traffic path Orders database to Sessions table: requests per second at peak must be a number, 0 or more (got -1)");
    expect(refused("Key: 'Workload.Name' Error:Field validation for 'Name' failed on the 'required' tag\nKey: 'Workload.Regions' Error:Field validation for 'Regions' failed on the 'min' tag")).toBe("The workload needs a name and a region.");
    expect(refused("Key: 'Workload.Regions' Error:Field validation for 'Regions' failed on the 'min' tag")).toBe("The workload needs a region.");
  });

  it("says where the form can be put right", () => {
    const at = (message: string) => refusedField(`server: load workload: inline workload does not satisfy the frozen workload schema: ${message}`);
    expect(at('node_capacity_rps "rds" must be a number greater than 0 (got 0)')).toBe("capacity");
    expect(at('capacity "managed_database_rps" must be a number greater than 0 (got 0)')).toBe("capacity");
    expect(at('requirement "rpo_seconds" must be 0 or more (got -1)')).toBe("limits");
    expect(at('journey "p-1": peak_rps must be a number, 0 or more (got -1)')).toBe("paths");
    expect(at("Key: 'Workload.Regions' Error:Field validation for 'Regions' failed on the 'min' tag")).toBe("region");
    expect(at("Key: 'Workload.Name' Error:Field validation\nKey: 'Workload.Regions' Error:Field validation")).toBe("name");
    expect(at("something new")).toBe("name");
  });

  it("is left alone when it is about something else", () => {
    for (const message of ["This design is too small to check.", 'journey "p-1": peak_rps']) expect(inFormWords(message, blank, names)).toBe(message);
    expect(refused("something new")).toBe("something new");
  });
});

describe("a port somebody states for one arrow", () => {
  const names = (id: string) => ({ app: "App", "aws_db_instance.db": "Orders database" })[id];
  const arrow = { from: "app", to: "aws_db_instance.db" };

  it("becomes a traffic path of one step, with an id nobody has to type and that is not taken", () => {
    const form = emptyWorkloadFormValue(), stated = withStatedPort(form, arrow, 6432)(form);
    const [made] = buildWorkload(onDrawing(stated, names)).journeys!;
    expect(made).toMatchObject({ name: "App to Orders database", path: ["app", "aws_db_instance.db"], protocol: "tcp", port: 6432 });
    expect(made.criticality).toBeUndefined(); // nobody said how important it is
    const loaded = workloadToFormValue({ ...buildWorkload(form), journeys: [{ ...made, id: made.id.replace(/\d+$/, (n) => String(Number(n) + 1)) }] });
    expect(new Set(withStatedPort(loaded, arrow, 5432)(loaded).journeyRows.map((r) => r.id)).size).toBe(2);
  });
  it("is the same path whenever it is applied, and leaves what was typed meanwhile alone", () => {
    const form = emptyWorkloadFormValue(), state = withStatedPort(form, arrow, 6432);
    expect(state(form)).toEqual(state(form));
    expect(state({ ...form, name: "typed meanwhile" }).name).toBe("typed meanwhile");
  });
  it("keeps its name with the drawing, because nobody typed one", () => {
    const form = emptyWorkloadFormValue(), stated = withStatedPort(form, arrow, 6432)(form);
    expect(stated.journeyRows[0].name).toBe("");
    expect(onDrawing(stated, (id) => id === "app" ? "Checkout" : names(id)).journeyRows[0].name).toBe("Checkout to Orders database");
  });
  it("finishes the path along that arrow that only lacks its port, and no other", () => {
    let form = emptyWorkloadFormValue();
    form = { ...form, journeyRows: [newPath(form)] };
    form = addStep(addStep(form, 0, "app"), 0, "aws_db_instance.db");
    const stated = withStatedPort(form, arrow, 5432)(form);
    expect(stated.journeyRows).toEqual([{ ...form.journeyRows[0], port: "5432" }]);
    expect(withStatedPort(stated, arrow, 6432)(stated).journeyRows.map((r) => r.port)).toEqual(["5432", "6432"]);
  });
});
