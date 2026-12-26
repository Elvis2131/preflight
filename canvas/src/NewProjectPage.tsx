import { useEffect, useRef, useState } from "react";
import { listTemplates, type TemplateMeta } from "./api";
import { OpenDesignDialog } from "./OpenDesignDialog";
import { PageShell } from "./PageShell";
import { ProjectFields } from "./ProjectFields";
import { checkForm, newProjectForm, useFormAnswer, type ProjectForm } from "./projectForm";
import { createProject, InvalidProject } from "./projects";
import { contentFor, whyNot, type Start } from "./projectStart";
import { go } from "./route";
import type { SavedDesign } from "./savedDesign";
import { outsideIn } from "./serviceConfiguration";
import { lastRegion, rememberRegion } from "./useRegions";
import { useServiceCatalog } from "./useServiceCatalog";

export interface FromFile { form: ProjectForm; saved: SavedDesign }

// Everything a project needs before the drawing begins: a name, a region, and what to start with. Enter makes it.
export function NewProjectPage({ first = false, file, onOpenFile }: { first?: boolean; file: FromFile | null; onOpenFile: (text: string) => Promise<void> }) {
  const [form, setForm] = useState<ProjectForm>(() => file?.form ?? newProjectForm(lastRegion()));
  const [start, setStart] = useState<Start["kind"]>(file ? "file" : "network");
  const [zones, setZones] = useState<2 | 3>(2);
  const [databases, setDatabases] = useState(false);
  const [templates, setTemplates] = useState<TemplateMeta[] | null>(null);
  const [template, setTemplate] = useState("");
  const [asked, setAsked] = useState(false), [busy, setBusy] = useState(false), [opening, setOpening] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [answer, setAnswer] = useFormAnswer(form);
  const { entries, status } = useServiceCatalog();
  const page = useRef<HTMLFormElement>(null);
  useEffect(() => { page.current?.querySelector<HTMLInputElement>("#project-name")?.focus(); }, []);
  useEffect(() => { listTemplates().then(setTemplates, () => setTemplates([])); }, []);

  const showProblem = () => requestAnimationFrame(() => page.current?.querySelector<HTMLElement>("[aria-invalid]")?.focus());
  const create = async () => {
    setAsked(true);
    setError(null);
    setBusy(true);
    try {
      const said = await checkForm(form);
      setAnswer(said);
      if (said.problems.size > 0) return showProblem();
      if (start === "template" && !template) {
        setError("Choose a template first.");
        return page.current?.querySelector<HTMLElement>('[aria-label="Template"]')?.focus();
      }
      const from: Start = start === "network" ? { kind: start, zones, databases } : start === "template" ? { kind: start, id: template } : start === "file" && file ? { kind: "file", saved: file.saved } : { kind: "blank" };
      const project = await createProject(await contentFor(form, from, outsideIn(entries)));
      rememberRegion(form.regions[0].region);
      go({ page: "project", id: project.id });
    } catch (e) {
      if (e instanceof InvalidProject) setAnswer(await checkForm(form).catch(() => answer));
      setError(whyNot(e));
    } finally {
      setBusy(false);
    }
  };

  const choice = (kind: Start["kind"], title: string, says: string, more?: React.ReactNode) => <div className="start-choice" data-chosen={start === kind || undefined}>
    <label><input type="radio" name="start" value={kind} checked={start === kind} onChange={() => { setStart(kind); setError(null); }} aria-describedby={`start-${kind}`} /><span>{title}</span></label>
    <p id={`start-${kind}`}>{says}</p>
    {start === kind && more}
  </div>;
  const parts = file?.saved.canvas?.nodes.length ?? 0;

  return <PageShell back={!first}>
    <form ref={page} className="new-project" noValidate onSubmit={(e) => { e.preventDefault(); if (!busy) void create(); }}>
      <div className="new-project-fields">
        <h1>New project</h1>
        <p className="page-intro">{file ? "Your file does not say all of this. Fill in the rest and it opens." : "A name and a region are enough. You can change all of it later."}</p>
        <ProjectFields form={form} onChange={setForm} answer={answer} asked={asked} more={form.regions.length > 1} />
        <fieldset className="start-with">
          <legend>Start with</legend>
          {file && choice("file", "Your file", parts === 0 ? "What it says about traffic and limits." : parts === 1 ? "The design in it has 1 part." : `The design in it has ${parts} parts.`)}
          {choice("network", "Ready-made network", `A VPC with ${start === "network" ? zones : 2} zones, public${start === "network" && databases ? ", private and database" : " and private"} subnets, internet and NAT gateway.`, <div className="start-options">
            <span role="radiogroup" aria-label="Zones">{([2, 3] as const).map((n) => <label key={n}><input type="radio" name="zones" checked={zones === n} onChange={() => setZones(n)} /><span>{n} zones</span></label>)}</span>
            <label><input type="checkbox" checked={databases} onChange={(e) => setDatabases(e.target.checked)} /><span>Add database subnets, with no way to the internet</span></label>
          </div>)}
          {choice("blank", "Blank canvas", "Nothing on it. You draw everything.")}
          {choice("template", "A template", "A finished design to change.", <div className="start-options">
            <select aria-label="Template" value={template} onChange={(e) => { setTemplate(e.target.value); setError(null); }}>
              <option value="">{templates === null ? "Loading the templates…" : templates.length === 0 ? "There are no templates" : "Choose a template"}</option>
              {templates?.map((t) => <option key={t.id} value={t.id}>{t.label ? `${t.name} (${t.label})` : t.name}</option>)}
            </select>
            {templates?.find((t) => t.id === template)?.description && <p>{templates.find((t) => t.id === template)!.description}</p>}
          </div>)}
        </fieldset>
      </div>
      <div className="new-project-end">
        {error && <p className="notice-error" role="alert">{error}</p>}
        <div className="button-row">
          <button type="submit" className="primary-action" disabled={busy || status === "loading"}>{busy ? "Creating…" : "Create project"}</button>
          {!file && <button type="button" className="quiet-action" onClick={() => setOpening(true)}>Open a file instead</button>}
        </div>
      </div>
    </form>
    {opening && <OpenDesignDialog onOpen={onOpenFile} onClose={() => setOpening(false)} />}
  </PageShell>;
}
