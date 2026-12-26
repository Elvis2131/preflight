import { useEffect, useRef } from "react";
import { WorkloadTargets } from "./WorkloadTargets";
import { WorkloadTraffic } from "./WorkloadTraffic";
import { namesOf, pathGaps, type DrawnService, type WorkloadField, type WorkloadFormValue, type WorkloadTab } from "./workloadModel";

export { buildWorkload, workloadToFormValue, emptyWorkloadFormValue, type WorkloadFormValue } from "./workloadModel";

// The form over core.Workload. Two tabs, and every field says what it changes.

const TABS: Array<{ id: WorkloadTab; label: string }> = [{ id: "targets", label: "Targets" }, { id: "traffic", label: "Traffic and capacity" }];

export function WorkloadForm({ value, onChange, services = [], tab = "targets", onTab, focus = null, picking = null, onPick, notAStep = null, onProjectDetails }: {
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
  services?: DrawnService[];
  tab?: WorkloadTab;
  onTab?: (tab: WorkloadTab) => void;
  focus?: { field: WorkloadField } | null; // a new object moves the focus again
  picking?: number | null;
  onPick?: (index: number | null) => void;
  notAStep?: string | null; // the last thing clicked while picking, when traffic does not go through it
  onProjectDetails?: () => void;
}) {
  const buttons = useRef(new Map<WorkloadTab, HTMLButtonElement | null>());
  useEffect(() => {
    if (!focus) return;
    const element = document.getElementById(`workload-${focus.field}`);
    element?.focus();
    element?.scrollIntoView({ block: "center" });
  }, [focus]);
  const names = namesOf(services);
  const unfinished = value.journeyRows.filter((r) => pathGaps(r, names).length > 0).length;
  const move = (e: React.KeyboardEvent) => {
    if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(e.key)) return;
    e.preventDefault();
    const next = e.key === "Home" ? "targets" : e.key === "End" ? "traffic" : tab === "targets" ? "traffic" : "targets";
    onTab?.(next);
    buttons.current.get(next)?.focus();
  };
  return (
    <div className="workload-panel">
      <p className="workload-intro">Leave blank what you don't know. Preflight then says so instead of guessing.</p>
      <div className="workload-tabs" role="tablist" aria-label="Traffic and limits" onKeyDown={move}>
        {TABS.map((t) => <button key={t.id} role="tab" id={`workload-tab-${t.id}`} data-testid={`workload-tab-${t.id}`} aria-selected={tab === t.id} aria-controls="workload-tabpanel"
          tabIndex={tab === t.id ? 0 : -1} ref={(el) => { buttons.current.set(t.id, el); }} onClick={() => onTab?.(t.id)}>
          {t.label}{t.id === "traffic" && unfinished > 0 && <span className="workload-tab-note">{unfinished} to finish</span>}
        </button>)}
      </div>
      <div role="tabpanel" id="workload-tabpanel" aria-labelledby={`workload-tab-${tab}`}>
        {tab === "targets" ? <WorkloadTargets value={value} onChange={onChange} onProjectDetails={onProjectDetails} />
          : <WorkloadTraffic value={value} onChange={onChange} services={services} picking={picking} onPick={onPick} notAStep={notAStep} />}
      </div>
    </div>
  );
}
