// Presentation helpers for the local run timeline (PC-173). Pure functions over the server's
// projection (api.ts Timeline): wording, durations, and the two rules the canvas owns — when a
// finished run deserves a notification, and which failed step opens by itself. Nothing here
// decides what happened.
import type { RunStatus, StepState, Timeline, TimelineStep } from "./api";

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
  skipped: "Skipped",
};

export const RUN_STATUS_LABEL: Record<RunStatus, string> = {
  idle: "Nothing is running",
  running: "Building your environment…",
  ready: "Environment ready",
  failed: "The build failed",
  cancelling: "Cancelling…",
  cancelled: "Cancelled",
  stopped: "Environment stopped",
};

// The time line for one step: what it took, or an estimate that comes from a real earlier run.
// A step that never ran has no time at all — nothing is made up.
export function stepTiming(s: TimelineStep): string {
  if (s.status === "done" || s.status === "failed") return s.durationMs !== undefined ? formatDuration(s.durationMs) : "";
  if (s.status === "running") return s.estimateMs !== undefined ? `usually about ${formatDuration(s.estimateMs)}` : "";
  if (s.status === "waiting") return s.estimateMs !== undefined ? `about ${formatDuration(s.estimateMs)}` : "";
  return "";
}

// The step a person should see first: the earliest failed one, otherwise nothing opens itself.
export function stepToOpen(t: Timeline): string | undefined {
  return t.steps.find((s) => s.status === "failed")?.id;
}

export function isBusy(status: RunStatus): boolean {
  return status === "running" || status === "cancelling";
}

// finishedTransition says whether moving from one status to another is worth a notification:
// only a build that was running and ended up ready or failed. A page that loads on a finished
// run does not announce it again.
export function finishedTransition(prev: RunStatus | undefined, next: RunStatus): "ready" | "failed" | undefined {
  if (prev !== "running") return undefined;
  if (next === "ready" || next === "failed") return next;
  return undefined;
}

// Box colours: grey while waiting, an accent while building, green when ready, red when failed.
export const NODE_STATE_LABEL = { waiting: "Waiting", building: "Building…", ready: "Running locally", failed: "Failed to build", left_out: "Not in the local environment", partly: "Partly running locally" } as const;
