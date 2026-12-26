import { MODES, type Mode } from "./modes";

// The five steps of the work, in the bar at the top. They are the one way around a project.
export function WorkspaceSteps({ mode, onGo }: { mode: Mode; onGo: (mode: Mode) => void }) {
  return <nav className="workspace-steps" data-testid="mode-bar" aria-label="Steps"><ol>
    {MODES.map((s, i) => <li key={s.id}><button data-mode={s.id} aria-current={mode === s.id ? "step" : undefined} onClick={() => onGo(s.id)}><span>{i + 1}</span> {s.label}</button></li>)}
  </ol></nav>;
}
