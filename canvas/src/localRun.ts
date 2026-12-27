// Words and order for the local environment (PC-173). Pure functions over the server's projection (api.ts Timeline)
// and its list of what this computer lacks. The server decided what happened and what helps next; this file only says
// it in one line, and chooses the button that stands out.
import type { LocalNeed, NodeRunState, OpenApp, RunStatus, StepFailure, StepState, Timeline, TimelineStep } from "./api";

export function formatDuration(ms: number): string {
  if (ms < 1000) return "under a second";
  const s = Math.round(ms / 1000);
  if (s < 60) return `${s}s`;
  return `${Math.floor(s / 60)}m ${String(s % 60).padStart(2, "0")}s`;
}

export const STEP_STATE_LABEL: Record<StepState, string> = {
  waiting: "Waiting",
  running: "In progress",
  done: "Done",
  failed: "Failed",
  skipped: "Not needed",
};

const at = (t: Timeline, status: StepState) => {
  const i = t.steps.findIndex((s) => s.status === status);
  return i < 0 ? undefined : { step: t.steps[i], where: `${i + 1} of ${t.steps.length}` };
};

export const STOPPING = "Stopping the environment."; // it was asked for, and the timeline does not know yet

// One line that says where the run is.
export function statusLine(t: Timeline): string {
  switch (t.status) {
    case "idle": return "Nothing is running yet.";
    case "running": {
      const now = at(t, "running"), p = now?.step.progress;
      if (!now) return "Getting ready to build.";
      return `Step ${now.where}: ${now.step.label}${p && p.total > 0 ? `, ${p.done} of ${p.total}` : ""}`;
    }
    case "ready": return t.pendingChanges ? "Running. Your changes are built when you pause." : "Your environment is running.";
    case "failed": {
      const stop = at(t, "failed");
      if (stop?.step.id === "check_design") return "This design cannot be built yet.";
      return stop ? `Stopped at step ${stop.where}: ${stop.step.label}` : "The build stopped.";
    }
    case "cancelling": return "Stopping the build.";
    case "cancelled": return "The build was cancelled.";
    case "stopped": return "The environment is stopped.";
  }
}

// The time line for one step: what it took, or an estimate that comes from a real earlier run.
// A step that never ran has no time at all — nothing is made up.
export function stepTiming(s: TimelineStep): string {
  if (s.status === "done" || s.status === "failed") return s.durationMs !== undefined ? formatDuration(s.durationMs) : "";
  if (s.status === "running") return s.estimateMs !== undefined ? `usually about ${formatDuration(s.estimateMs)}` : "";
  if (s.status === "waiting") return s.estimateMs !== undefined ? `about ${formatDuration(s.estimateMs)}` : "";
  return "";
}

export function isBusy(status: RunStatus): boolean {
  return status === "running" || status === "cancelling";
}

export const failuresOf = (t: Timeline): StepFailure[] => t.steps.flatMap((s) => s.failures ?? []);

// The one button that stands out: what helps next. A failure in the design is put right at its service first; once the
// design has changed since that build, building again is next. While something runs, nothing has to be pressed.
export type MainAction = { is: "build" | "settings" | "none" } | { is: "show"; nodeId: string };
export function mainAction(t: Timeline, needs: LocalNeed[], changed: boolean, drawn: (nodeId: string) => boolean): MainAction {
  if (isBusy(t.status)) return { is: "none" };
  if (needs.length > 0) return { is: needs.every((n) => n.next === "settings") ? "settings" : "build" };
  if (t.status === "ready") return { is: "none" };
  if (t.status !== "failed" || changed) return { is: "build" };
  const failures = failuresOf(t);
  if (failures.some((f) => f.next === "settings")) return { is: "settings" };
  const wrong = failures.find((f) => f.next === "design" && f.nodeId && drawn(f.nodeId));
  return wrong ? { is: "show", nodeId: wrong.nodeId! } : { is: "build" };
}

// finishedTransition says whether moving from one status to another is worth a notification:
// only a build that was running and ended up ready or failed. A page that loads on a finished
// run does not announce it again.
export function finishedTransition(prev: RunStatus | undefined, next: RunStatus): "ready" | "failed" | undefined {
  if (prev !== "running") return undefined;
  if (next === "ready" || next === "failed") return next;
  return undefined;
}

// Two services can have the same name. Where it is one of those, the kind is said as well.
export function namesWithKind(services: { id: string; name: string; kind: string }[]): (id: string) => string | undefined {
  const count = new Map<string, number>();
  for (const s of services) count.set(s.name, (count.get(s.name) ?? 0) + 1);
  const names = new Map(services.map((s) => [s.id, count.get(s.name)! > 1 && s.kind && s.kind !== s.name ? `${s.name} (${s.kind})` : s.name]));
  return (id) => names.get(id);
}

// Box colours: grey while waiting, an accent while building, green when ready, red when failed, and grey again for what the
// local AWS did not create, or not all of.
export const NODE_STATE_LABEL: Record<NodeRunState["state"], string> = { waiting: "Waiting to be built", building: "Building", ready: "Running locally", failed: "Not built", left_out: "Not in the local environment", partly: "Partly running locally" };

// Where the apps can be opened. Only an address on this computer becomes a link, whatever the answer has.
export const onThisComputer = (url: string): boolean => {
  try {
    const u = new URL(url);
    return (u.protocol === "http:" || u.protocol === "https:") && (u.hostname === "127.0.0.1" || u.hostname === "localhost") && !u.username && !u.password;
  } catch { return false; }
};
export const openAppsOf = (t: Timeline): OpenApp[] => (t.open ?? []).filter((a) => onThisComputer(a.url));

export const nodeStateLabel = (n: NodeRunState) => n.state === "ready" && n.function ? "Running as a function" : NODE_STATE_LABEL[n.state];

// The functions of the finished environment that run linked code, each in the server's sentence.
export const functionsOf = (t: Timeline) => t.status !== "ready" ? [] : Object.values(t.nodes).flatMap((n) => n.state === "ready" && n.function && n.message ? [n.message] : []);

// What the local AWS did not create, in the order of the server. The build went on without it.
export const leftOutOf = (t: Timeline) => Object.entries(t.nodes).flatMap(([nodeId, n]) => (n.state === "left_out" || n.state === "partly") && n.message ? [{ nodeId, message: n.message }] : []);
