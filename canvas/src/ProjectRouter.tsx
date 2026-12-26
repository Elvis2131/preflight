import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { APIError, deriveCanvas } from "./api";
import { NewProjectPage, type FromFile } from "./NewProjectPage";
import { PageShell } from "./PageShell";
import { openContent } from "./projectContent";
import { projectFormOf } from "./projectForm";
import { createProject, getProject, InvalidProject, NoSuchProject, type Project } from "./projects";
import { DeletedWithChanges } from "./ProjectNotices";
import { dropCopies, dropCopy, lastCopy, openingOf } from "./projectSaver";
import { ProjectsPage } from "./ProjectsPage";
import { contentFor, whyNot } from "./projectStart";
import { drawingRefusal } from "./refusedDrawing";
import { go, useRoute } from "./route";
import { readSavedDesign, type SavedDesign } from "./savedDesign";
import { outsideIn } from "./serviceConfiguration";
import { drawingNames } from "./simulationLabels";
import { browserStorage, lastSave, type OpenedProject } from "./useProjectSaving";
import { useServiceCatalog } from "./useServiceCatalog";
import { emptyWorkloadFormValue, workloadToFormValue } from "./workloadModel";
import "./projects.css";

type OpenFile = (text: string) => Promise<void>;

// ProjectRouter shows the projects, the page to make one, or one project in its workspace, as the address says.
export function ProjectRouter({ workspace }: { workspace: (opened: OpenedProject, openFile: OpenFile) => ReactNode }) {
  const route = useRoute();
  const { entries } = useServiceCatalog();
  const [file, setFile] = useState<FromFile | null>(null);
  useEffect(() => { if (route.page !== "new") setFile(null); }, [route.page]);
  useEffect(() => { if (route.page !== "project") document.title = route.page === "new" ? "New project — Preflight" : "Your projects — Preflight"; }, [route.page]);

  // A file that says its name and region is a project at once. Otherwise the page asks for what is missing.
  const openFile = useCallback(async (text: string) => {
    const saved = readSavedDesign(text);
    if (saved.canvas) await seenByTheServer(saved);
    const form = projectFormOf(saved.workload ? workloadToFormValue(saved.workload) : emptyWorkloadFormValue());
    if (form.name && form.regions[0].region) {
      try {
        go({ page: "project", id: (await createProject(await contentFor(form, { kind: "file", saved }, outsideIn(entries)))).id });
        return;
      } catch (e) { if (!(e instanceof InvalidProject)) throw e; }
    }
    setFile({ form, saved });
    go({ page: "new" });
  }, [entries]);

  if (route.page === "project") return <OpenProject key={route.id} id={route.id}>{(opened) => workspace(opened, openFile)}</OpenProject>;
  const make = (first: boolean) => <NewProjectPage key={file ? "file" : "new"} first={first} file={file} onOpenFile={openFile} />;
  return route.page === "new" ? make(false) : <ProjectsPage none={make(true)} onOpenFile={openFile} />;
}

// What the server refuses to draw is not opened.
async function seenByTheServer({ canvas }: SavedDesign) {
  try {
    await deriveCanvas(canvas!);
  } catch (e) {
    throw new Error(e instanceof APIError ? `Preflight can't open this design. ${drawingRefusal(e.message, drawingNames(canvas!.nodes.map((n) => ({ id: n.id, data: n })), []))}` : "The server did not answer, so the design was not opened. Try again.", { cause: e });
  }
}

// OpenProject reads a project and what this browser kept of it. The drawing waits for the catalogue, which says how a
// design without places is laid out.
function OpenProject({ id, children }: { id: string; children: (opened: OpenedProject) => ReactNode }) {
  const [project, setProject] = useState<Project | null>(null);
  const [problem, setProblem] = useState<{ gone: boolean; text: string } | null>(null);
  const [tries, setTries] = useState(0);
  const { entries, status } = useServiceCatalog();
  useEffect(() => {
    let left = false;
    void lastSave().then(() => getProject(id)).then((p) => { if (!left) setProject(p); }, (e) => { if (!left) setProblem({ gone: e instanceof NoSuchProject, text: whyNot(e) }); });
    return () => { left = true; };
  }, [id, tries]);
  const ready = status !== "loading";
  const opened = useMemo<OpenedProject | null>(() => {
    if (!project || !ready) return null;
    const { content, ...rest } = openingOf(browserStorage(), project);
    return { id: project.id, ...rest, design: openContent(content, outsideIn(entries)), latestVersion: project.latest_version };
    // The catalogue only matters for the first look.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [project, ready]);

  if (opened) return children(opened);
  if (!problem) return <PageShell back><p className="page-wait">Opening the project…</p></PageShell>;
  const storage = browserStorage(), kept = problem.gone && lastCopy(storage, id);
  if (kept) return <PageShell back><DeletedWithChanges kept={kept} onDrop={() => { dropCopies(storage, id); go({ page: "projects" }); }}
    onKeep={async () => { const { id: made } = await createProject(kept.content); dropCopy(storage, kept); go({ page: "project", id: made }); }} /></PageShell>;
  return <PageShell back>
    <div className="page-problem" role="alert">
      <h1>{problem.gone ? "This project is not there" : "The project can't be opened"}</h1>
      <p>{problem.gone ? "It may have been deleted, or the link is not complete." : problem.text}</p>
      {problem.gone ? <button className="primary-action" onClick={() => go({ page: "projects" })}>All projects</button>
        : <button className="primary-action" onClick={() => { setProblem(null); setTries((n) => n + 1); }}>Try again</button>}
    </div>
  </PageShell>;
}
