// Wording for the injected-variables panel (PC-169). Names and values are the server's
// (POST /canvas/wiring); this file only decides how to show them.
import type { WiredVar } from "./api";

export const PENDING_TEXT = "(known after the local environment is built)";
export const SECRET_TEXT = "hidden";

// displayValue is what the inspector shows for a variable. A secret is never shown, and a value
// that does not exist yet says so rather than showing a blank.
export function displayValue(v: WiredVar): string {
  if (v.secret) return SECRET_TEXT;
  if (v.pending) return PENDING_TEXT;
  return v.value;
}

// isPreflightName: the variables a user may rename for their own app (the PREFLIGHT_* ones).
// The AWS_* set is fixed so SDKs find the local endpoint.
export const isRenamable = (v: WiredVar) => v.name.startsWith("PREFLIGHT_");

// otherAppNames lists the names already chosen for the app's OTHER variables.
export function otherAppNames(vars: WiredVar[], except: string): string[] {
  return vars.filter((v) => v.name !== except && v.alias).map((v) => v.alias as string);
}
