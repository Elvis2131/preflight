// modes.ts (PC-104): the workspace's five modes and what each one is allowed to do.
//
// The workspace holds UI state only — no mode computes a verdict, fault result, cost, or
// flow in the browser; every mode calls the server. Authoring is Design's alone: the
// other four modes read what the server computed, so a verdict can never be "fixed" by
// editing the picture (CLAUDE.md §3's narrowed canvas rule). That is encoded here as data
// so it is testable, not left to the discipline of whoever edits App.tsx next.

export type Mode = "design" | "simulate" | "failure_lab" | "analyze" | "report";

// The three steps of the work have one name each, here and in the toolbar.
export const MODES: ReadonlyArray<{ id: Mode; label: string }> = [
  { id: "design", label: "Draw" },
  { id: "simulate", label: "Test" },
  { id: "failure_lab", label: "See what breaks" },
  { id: "analyze", label: "Analyze" },
  { id: "report", label: "Report" },
];

export interface ModeCapabilities {
  // The canvas (React Flow) is the main surface in this mode.
  showsCanvas: boolean;
  // May the architect change the design here: drop, move, connect, delete, edit nodes.
  canEditDesign: boolean;
  // Palette, inspector, NFR (workload) form, template picker.
  showsAuthoringPanels: boolean;
  // Run the no-fault baseline and read traffic flow / utilisation / latency.
  canRunBaseline: boolean;
  // Inject a fault.
  canInjectFaults: boolean;
  // The journey flow panel.
  showsJourneyPanel: boolean;
}

const NONE: ModeCapabilities = {
  showsCanvas: false,
  canEditDesign: false,
  showsAuthoringPanels: false,
  canRunBaseline: false,
  canInjectFaults: false,
  showsJourneyPanel: false,
};

export function capabilities(mode: Mode): ModeCapabilities {
  switch (mode) {
    case "design":
      return { ...NONE, showsCanvas: true, canEditDesign: true, showsAuthoringPanels: true };
    case "simulate":
      return { ...NONE, showsCanvas: true, canRunBaseline: true, showsJourneyPanel: true };
    case "failure_lab":
      return { ...NONE, showsCanvas: true, canInjectFaults: true, canRunBaseline: true, showsJourneyPanel: true };
    case "analyze":
    case "report":
      return NONE;
  }
}

// The line under the canvas in the two test modes: what the architect can do next, in this mode.
export function canvasHint(mode: Mode, hasPaths: boolean): string {
  if (capabilities(mode).canInjectFaults) {
    const next = "Select a service on the canvas and kill it, or put several faults together in the panel.";
    return hasPaths ? next : `${next} With no traffic path described, only connections are checked, not traffic.`;
  }
  return "Select an arrow to see its answer. To see what a failure does, go to See what breaks.";
}
