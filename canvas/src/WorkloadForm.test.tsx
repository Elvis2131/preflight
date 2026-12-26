import { describe, expect, it } from "vitest";
import { ProjectFields } from "./ProjectFields";
import { projectFormOf } from "./projectForm";
import { renderToStaticMarkup } from "react-dom/server";
import { WorkloadForm, workloadToFormValue, emptyWorkloadFormValue, type WorkloadFormValue } from "./WorkloadForm";
import { InspectorCapacity } from "./ServiceCapacity";
import { drawnServices, namesOf, stepName, withServiceCapacity, type DrawnService, type WorkloadTab } from "./workloadModel";
import type { NodeType } from "./goldenVocabulary";
import type { Workload } from "./workloadTypes";
import goldenIR from "../../golden/fixtures/aws.ir.json";
import goldenWorkload from "../../golden/fixtures/workload.json";

interface Drawing { nodes: Array<{ id: string; type: string; label: string; service_id?: string }> }
const templates = import.meta.glob<Workload>("../../golden/templates/*/workload.json", { eager: true, import: "default" });
const canvases = import.meta.glob<Drawing>("../../golden/templates/*/canvas.json", { eager: true, import: "default" });

const services = (nodes: Drawing["nodes"]): DrawnService[] => drawnServices(nodes.map((n) => ({ id: n.id, data: { label: n.label, nodeType: n.type as NodeType, serviceID: n.service_id } })));
const cases: Array<[string, Workload, DrawnService[]]> = [
  ...Object.entries(templates).map(([file, w]): [string, Workload, DrawnService[]] => [file.split("/")[4], w, services(canvases[file.replace("workload.json", "canvas.json")].nodes)]),
  ["the golden payments workload", goldenWorkload as unknown as Workload, services((goldenIR as unknown as { nodes: Array<{ id: string; type: string }> }).nodes.map((n, i) => ({ ...n, label: `Part ${i + 1}` })))],
];

const show = (value: WorkloadFormValue, tab: WorkloadTab, drawn: DrawnService[] = []) => renderToStaticMarkup(<WorkloadForm value={value} onChange={() => {}} tab={tab} services={drawn} />);
const plain = (html: string) => html.replace(/&#x27;/g, "'").replace(/&amp;/g, "&").replace(/&gt;/g, ">").replace(/&lt;/g, "<").replace(/&quot;/g, '"');
// words is what a person can read or hear: the text, the placeholders and the spoken labels.
const words = (html: string) => plain([html.replace(/<[^>]*>/g, "\n"), ...[...html.matchAll(/(?:placeholder|aria-label|title)="([^"]*)"/g)].map((m) => m[1])].join("\n"));
const values = (html: string) => [...html.matchAll(/<input[^>]* value="([^"]*)"/g), ...html.matchAll(/<option value="([^"]*)" selected=""/g)].map((m) => plain(m[1]));

describe("the workload form", () => {
  it("starts with what a blank field means", () => {
    for (const tab of ["targets", "traffic"] as const) {
      const first = /<p[^>]*>([^<]*)<\/p>/.exec(show(emptyWorkloadFormValue(), tab))![1];
      expect(plain(first)).toBe("Leave blank what you don't know. Preflight then says so instead of guessing.");
    }
  });

  // They belong to the project and are asked once, when it is made.
  it("asks for no name, region or importance, and says where they are", () => {
    const html = show(emptyWorkloadFormValue(), "targets");
    expect(words(html)).toContain("Name, region and importance are set for the whole project.");
    expect(html).toMatch(/<button[^>]*>Project details<\/button>/);
    expect(words(html)).not.toMatch(/Choose a region|Business importance/);
  });

  it("says what each target is for, and which ones no test checks", () => {
    const text = words(show(emptyWorkloadFormValue(), "targets"));
    for (const line of ["Checked by the test", "Recorded, not checked yet", "Data you can afford to lose (RPO)", "Monthly budget", "US dollars", "Time to recover (RTO)", "Availability"]) expect(text).toContain(line);
    expect(text.indexOf("Checked by the test")).toBeLessThan(text.indexOf("Data you can afford"));
    expect(text.indexOf("Recorded, not checked yet")).toBeLessThan(text.indexOf("Time to recover"));
  });

  it("asks what happens when a target is missed only where the test checks it", () => {
    const priority = (id: string) => (show({ ...emptyWorkloadFormValue(), requirementRows: [{ id, value: "60", priority: "preference", rankText: "4" }] }, "targets").match(/aria-label="If missed: [^"]*"/g) ?? []).length;
    expect(["rpo_seconds", "monthly_cost_budget_usd", "rto_seconds", "availability.target"].map(priority)).toEqual([1, 1, 0, 0]);
    const html = show({ ...emptyWorkloadFormValue(), requirementRows: [{ id: "rpo_seconds", value: "60", priority: "preference", rankText: "4" }] }, "targets");
    expect(html).toContain('<option value="preference" selected="">Just tell me</option>');
    expect(words(html)).toContain("Fail the design");
    expect(words(html)).not.toMatch(/\brank/i);
  });

  it("shows a requirement it has no field for with its value, and never as something to type in", () => {
    const html = show({ ...emptyWorkloadFormValue(), requirementRows: [{ id: "cost_optimisation", value: "minimize", priority: "preference", rankText: "1" }] }, "targets");
    expect(html).toMatch(/<strong>cost_optimisation<\/strong>minimize · nice to have/);
    expect(html).toContain('aria-label="Remove cost_optimisation"');
    expect(values(html)).not.toContain("minimize");
  });

  it("keeps a stored framework it does not know visible", () => {
    expect(words(show({ ...emptyWorkloadFormValue(), complianceProfiles: ["PCI"] }, "targets"))).toContain("PCI (as stated)");
  });

  it("keeps an unfinished path and says what it needs", () => {
    const drawn = services([{ id: "aws_db_instance.a", type: "managed_database", label: "Orders" }, { id: "aws_dynamodb_table.b", type: "managed_database", label: "Sessions" }]);
    const html = show({ ...emptyWorkloadFormValue(), journeyRows: [{ id: "path-1", name: "", pathText: "aws_db_instance.a, aws_dynamodb_table.b", protocol: "tcp", port: "", criticality: "", peakRPSText: "", steadyRPSText: "" }] }, "traffic", drawn);
    expect(words(html)).toContain("Orders → Sessions");
    expect(words(html)).toContain("Not used yet: needs a port.");
    expect(words(html)).toContain("1 to finish");
    expect(words(html)).toContain("The test works without this. Add traffic paths to check load, response time and ports.");
  });

  it("has one capacity row per service, and says which value counts when the type has one too", () => {
    const drawn = services([{ id: "a", type: "managed_database", label: "Orders" }, { id: "b", type: "managed_database", label: "Sessions" }]);
    const html = show({ ...withServiceCapacity(emptyWorkloadFormValue(), "a", "800"), capacityRows: [{ key: "managed_database_rps", valueText: "300" }] }, "traffic", drawn);
    const row = (id: string) => words(html.slice(html.indexOf(`data-testid="capacity-${id}"`)).split("</div></div></div>")[0]);
    expect(words(html)).toContain("For every database");
    expect(row("a")).toContain("Used instead of the 300 set for every database.");
    expect(row("b")).toContain("Uses 300, set for every database.");
    expect(words(html).match(/number of copies is not capacity/g)).toHaveLength(1);
  });

  it("offers the same field in a service's settings, and none for a setting", () => {
    const [db, group] = services([{ id: "a", type: "managed_database", label: "Orders" }, { id: "g", type: "network_boundary", label: "Group", service_id: "aws_security_group" }]);
    const at = (service: DrawnService) => renderToStaticMarkup(<InspectorCapacity service={service} value={withServiceCapacity(emptyWorkloadFormValue(), "a", "800")} onChange={() => {}} />);
    expect(values(at(db))).toEqual(["800"]);
    expect(at(group)).toBe("");
  });
});

describe.each(cases)("%s on the form", (_name, workload, drawn) => {
  const form = workloadToFormValue(workload);
  const targets = show(form, "targets", drawn);
  const traffic = show(form, "traffic", drawn);
  const names = namesOf(drawn);

  it("shows everything the workload declares, the project's own part in Project details", () => {
    const project = renderToStaticMarkup(<ProjectFields form={projectFormOf(form)} onChange={() => {}} answer={{ problems: new Map(), room: new Map() }} asked={false} more />);
    expect(values(project)).toEqual(expect.arrayContaining([workload.name, workload.criticality]));
    expect(projectFormOf(form).regions.map((r) => r.region)).toEqual(workload.regions);
    expect(values(targets)).toContain(workload.data_classification);
    for (const r of workload.requirements ?? []) {
      const seconds = typeof r.value === "number" && r.value > 0 && r.value % 60 === 0 && r.id.endsWith("_seconds") ? r.value / 60 : r.value;
      expect(values(targets).includes(String(seconds)) || words(targets).includes(`${r.value} ·`)).toBe(true);
    }
    for (const n of [...Object.values(workload.capacity ?? {}), ...Object.values(workload.node_capacity_rps ?? {})]) expect(values(traffic)).toContain(String(n));
    for (const j of workload.journeys ?? []) {
      const card = traffic.slice(traffic.indexOf(`data-path-id="${j.id}"`)).split("</article>")[0];
      expect(plain(card)).toContain(j.name);
      expect(plain(card)).toContain(j.path.map((s) => stepName(s, names)).join(" → "));
      expect(j.path.every((s) => !stepName(s, names).includes("Missing service"))).toBe(true);
      for (const n of [j.port, j.criticality, j.peak_rps, j.steady_rps, j.avg_request_bytes, j.avg_response_bytes, ...Object.values(j.hop_ports ?? {})]) if (n !== undefined) expect(values(card)).toContain(String(n));
      if (j.fallback) expect(plain(card)).toContain(j.fallback.description);
      if (j.iam_check) expect(plain(card)).toContain(j.iam_check.action);
    }
  });

  it("speaks no ids, field names or contract words", () => {
    // Names the person gave are theirs.
    const own = (text: string) => [workload.name, ...(workload.journeys ?? []).map((j) => j.name)].reduce((t, n) => t.replaceAll(n, ""), text);
    for (const text of [own(words(targets)), own(words(traffic))]) {
      expect(text).not.toMatch(/aws_|_rps|_seconds|_usd|\btier\d|schema|\bjourney|\bnode\b|\bNFR|criticality|constraint|\bhop\b|\brank\b/i);
    }
  });

  it("has no paragraph longer than two short lines", () => {
    const paragraphs = [...targets.matchAll(/<p[^>]*>(.*?)<\/p>/g), ...traffic.matchAll(/<p[^>]*>(.*?)<\/p>/g)].map((m) => plain(m[1].replace(/<[^>]*>/g, "")));
    for (const p of paragraphs) expect(p.length, p).toBeLessThanOrEqual(115);
  });
});
