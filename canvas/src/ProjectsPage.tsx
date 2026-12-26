import { useCallback, useEffect, useState } from "react";
import { DeleteProjectDialog } from "./DeleteProjectDialog";
import { OpenDesignDialog } from "./OpenDesignDialog";
import { PageShell } from "./PageShell";
import { ProjectPicture, servicesIn } from "./ProjectPicture";
import { hasCopy } from "./projectSaver";
import { listProjects, type ProjectSummary } from "./projects";
import { whyNot } from "./projectStart";
import { hashOf } from "./route";
import { regionName, useRegions } from "./useRegions";
import { browserStorage, lastSave } from "./useProjectSaving";
import { sinceThen } from "./whenChanged";

// The projects, the one changed last first. Without any, the page to make one is what is shown (none).
export function ProjectsPage({ none, onOpenFile }: { none: React.ReactNode; onOpenFile: (text: string) => Promise<void> }) {
  const [projects, setProjects] = useState<ProjectSummary[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<ProjectSummary | null>(null);
  const [opening, setOpening] = useState(false);
  const { list: regions } = useRegions();
  const load = useCallback(() => {
    setError(null);
    return lastSave().then(listProjects).then(setProjects, (e) => setError(whyNot(e)));
  }, []);
  useEffect(() => { void load(); }, [load]);

  if (projects?.length === 0) return none;
  return <PageShell>
    <div className="projects-head">
      <h1>Your projects</h1>
      <div className="button-row">
        <button className="quiet-action" onClick={() => setOpening(true)}>Open a file</button>
        <a className="button-link primary-action" href="#/new">New project</a>
      </div>
    </div>
    {error && <div className="page-problem" role="alert"><p>Your projects can't be shown. {error}</p><button onClick={() => void load()}>Try again</button></div>}
    {!projects && !error && <p className="page-wait">Loading your projects…</p>}
    {projects && <ul className="project-list">
      {projects.map((p) => {
        const n = servicesIn(p), where = p.regions.map((r) => regionName(regions, r)).join(", ");
        return <li key={p.id}>
          <a className="project-card row-action" href={hashOf({ page: "project", id: p.id })}>
            <ProjectPicture project={p} />
            <h2>{p.name}</h2>
            <p>{where}</p>
            <p>{n === 1 ? "1 service" : `${n} services`} · <time dateTime={p.changed_at} title={new Date(p.changed_at).toLocaleString()}>{sinceThen(p.changed_at)}</time></p>
            {hasCopy(browserStorage(), p.id) && <p className="project-unsaved">Has changes that are not saved yet. Open it to save them.</p>}
          </a>
          <button className="icon-action quiet-action" aria-label={`Delete ${p.name}`} title="Delete" onClick={() => setDeleting(p)}>
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5" /></svg>
          </button>
        </li>;
      })}
    </ul>}
    {deleting && <DeleteProjectDialog id={deleting.id} name={deleting.name} onClose={() => setDeleting(null)}
      onDeleted={() => { setDeleting(null); setProjects((all) => all?.filter((p) => p.id !== deleting.id) ?? null); }} />}
    {opening && <OpenDesignDialog onOpen={onOpenFile} onClose={() => setOpening(false)} />}
  </PageShell>;
}
