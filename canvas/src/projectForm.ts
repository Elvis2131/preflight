import { useEffect, useMemo, useState } from "react";
import { checkProject, type FieldProblem, type ProjectCheck } from "./projects";
import type { Workload } from "./workloadTypes";
import { listIn, type WorkloadFormValue } from "./workloadModel";

// What a person says about a project, on the New project page and in Project details. The server says what is wrong with
// it and what a range has room for.

export interface ProjectForm {
  name: string;
  description: string;
  owner: string;
  criticality: string;
  regions: Array<{ region: string; cidr: string }>; // the first is the one the drawing starts in
}

export const USUAL_RANGE = "10.0.0.0/12";

export const newProjectForm = (region: string): ProjectForm => ({ name: "", description: "", owner: "", criticality: "", regions: [{ region, cidr: USUAL_RANGE }] });

type Details = Pick<WorkloadFormValue, "name" | "description" | "owner" | "criticality" | "regionsText" | "networkRanges">;

export function projectFormOf(w: Details): ProjectForm {
  const regions = listIn(w.regionsText);
  const rows = (regions.length > 0 ? regions : [""]).map((region) => ({ region, cidr: w.networkRanges.find((r) => r.region === region)?.cidr ?? "" }));
  return { name: w.name, description: w.description, owner: w.owner, criticality: w.criticality, regions: rows };
}

// detailsOf is the reverse. A range of a region that is on no row stays.
export function detailsOf(f: ProjectForm, before: Details["networkRanges"] = []): Details {
  const rows = f.regions.map((r) => ({ region: r.region.trim(), cidr: r.cidr.trim() }));
  return {
    name: f.name.trim(), description: f.description.trim(), owner: f.owner.trim(), criticality: f.criticality,
    regionsText: rows.map((r) => r.region).filter(Boolean).join(", "),
    networkRanges: [...rows.filter((r) => r.region && r.cidr), ...before.filter((b) => !rows.some((r) => r.region === b.region))],
  };
}

// toCheck is what the server is asked about. Its answer names a range by its number among those that are stated.
function toCheck(f: ProjectForm): { workload: Partial<Workload>; rows: number[] } {
  const rows = f.regions.flatMap((r, i) => r.cidr.trim() ? [i] : []);
  return {
    rows,
    workload: { schema_version: "1.0.0", name: f.name, regions: f.regions.map((r) => r.region), network_ranges: rows.map((i) => ({ region: f.regions[i].region, cidr: f.regions[i].cidr })) },
  };
}

export interface FormAnswer { problems: Map<string, string>; room: Map<number, string> }

// answerFor puts what the server says at the fields of the form: name, region 0, range 0 and so on.
export function answerFor(f: ProjectForm, check: Pick<ProjectCheck, "fields" | "network_ranges">): FormAnswer {
  const { rows } = toCheck(f), problems = new Map<string, string>(), room = new Map<number, string>();
  const at = ({ field }: FieldProblem) => {
    const [what, n] = field.split(".");
    return what === "regions" ? `region ${n ?? 0}` : what === "network_ranges" ? `range ${rows[Number(n)] ?? 0}` : what;
  };
  for (const p of check.fields) if (!problems.has(at(p))) problems.set(at(p), p.message);
  // The ranges that cannot be read are not in the list. The others are, in their order.
  const readable = rows.filter((i) => !problems.has(`range ${i}`));
  check.network_ranges.forEach((r, i) => { if (readable[i] !== undefined) room.set(readable[i], r.says); });
  return { problems, room };
}

export const checkForm = async (f: ProjectForm): Promise<FormAnswer> => answerFor(f, await checkProject(toCheck(f).workload));

// useFormAnswer asks a moment after the last key. Until the answer is there the one before stays.
export function useFormAnswer(f: ProjectForm): [FormAnswer, (answer: FormAnswer) => void] {
  const [answer, setAnswer] = useState<FormAnswer>({ problems: new Map(), room: new Map() });
  const asked = useMemo(() => JSON.stringify(toCheck(f).workload), [f]);
  useEffect(() => {
    let old = false;
    const wait = setTimeout(() => checkForm(f).then((a) => { if (!old) setAnswer(a); }, () => undefined), 250);
    return () => { old = true; clearTimeout(wait); };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- asked is all of the form that is sent
  }, [asked]);
  return [answer, setAnswer];
}
