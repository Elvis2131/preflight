import { APIError, type AcceptRiskRequest } from "./api";
import { refusedField, type WorkloadField } from "./workloadModel";

// Accepting a warning needs a stored version of the design that has it, so the design must have been tested as it is.

export type WarningToAccept = Omit<AcceptRiskRequest, "version_number">;

export class NotTested extends Error {
  constructor() { super("Test the design first."); this.name = "NotTested"; }
}

export type AcceptProblem = { kind: "test_first" } | { kind: "workload"; text: string; field: WorkloadField } | { kind: "other"; text: string };

// acceptProblem says what stands in the way, in words a person can act on.
export function acceptProblem(error: unknown): AcceptProblem {
  if (error instanceof NotTested) return { kind: "test_first" };
  if (error instanceof APIError) {
    if (error.code === "session_not_found" || error.code === "version_not_found") return { kind: "test_first" };
    if (error.code === "invalid_workload") return { kind: "workload", field: refusedField(error.message), text: /Workload\.(Name|Regions)/.test(error.message)
      ? "To accept a warning, the project needs a name and a region first."
      : "A value in Traffic and limits can't be used. Correct it there, then test the design." };
    if (error.code === "insufficient_model") return { kind: "other", text: `A warning can be accepted once the design is more complete. ${error.message}` };
    return { kind: "other", text: error.message };
  }
  return { kind: "other", text: "The server did not answer. Nothing was changed. Try again." };
}

// An end date counts to the end of that day.
export const endOfDay = (date: string) => date ? `${date}T23:59:59Z` : undefined;
