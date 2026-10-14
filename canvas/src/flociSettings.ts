// Wording and hints for the Floci setting (PC-181). The server decides what is allowed (and the
// runner decides whether a server really is Floci); these helpers only phrase answers and catch
// the obvious slips before a request is made.
import type { FlociCheck, FlociSettings } from "./api";

export type Mode = FlociSettings["mode"];

export const MODE_LABEL: Record<Mode, string> = {
  managed: "Run Floci on this machine",
  external: "Use a Floci server",
};

export const MODE_HELP: Record<Mode, string> = {
  managed: "Preflight starts and removes a Floci container itself, using Docker on this machine. This is the default.",
  external: "Preflight applies your design to a Floci server you run somewhere else and removes it again afterwards. It never starts a Floci of its own.",
};

// endpointHint says what is wrong with an address, if something obviously is, or "" when it looks
// plausible. A hint only: the server's answer is the one that counts.
export function endpointHint(raw: string): string {
  const v = raw.trim();
  if (v === "") return "Enter the address of the Floci server, like http://10.0.0.5:4566.";
  let u: URL;
  try { u = new URL(v); } catch { return "That is not a web address. Use scheme://host:port, like http://10.0.0.5:4566."; }
  if (u.protocol !== "http:" && u.protocol !== "https:") return "The address must start with http:// or https://.";
  if (u.username || u.password) return "Remove the username and password. Floci needs none; Preflight uses dummy credentials.";
  if (/(^|\.)amazonaws\.com(\.cn)?$/i.test(u.hostname) || /\.aws$/i.test(u.hostname)) return "That is an AWS address. Preflight's local environment never talks to real AWS.";
  // The browser's URL drops a default port (":443"), so look for an explicit port in the text itself.
  if (!/^[a-z][a-z0-9+.-]*:\/\/(\[[^\]]+\]|[^/:?#@]+):\d+/i.test(v)) return "Add the port, like :4566.";
  if ((u.pathname !== "" && u.pathname !== "/") || u.search || u.hash) return "Use only scheme://host:port, with no path or query.";
  return "";
}

export function isLoopbackHost(raw: string): boolean {
  try {
    const h = new URL(raw.trim()).hostname.replace(/^\[|\]$/g, "");
    return h === "localhost" || /^127\./.test(h) || h === "::1";
  } catch { return false; }
}

export type CheckView = "ok" | "managed" | "address" | "unreachable" | "not_floci";

// checkView names an outcome in one word for styling and tests.
export function checkView(c: FlociCheck): CheckView {
  if (c.ok) return c.managed ? "managed" : "ok";
  if (c.layer === "endpoint") return "address";
  if (c.layer === "reachability") return "unreachable";
  return "not_floci";
}

export const CHECK_TITLE: Record<CheckView, string> = {
  ok: "Connected",
  managed: "Nothing to test",
  address: "That address cannot be used",
  unreachable: "Cannot reach the server",
  not_floci: "That is not the Floci Preflight needs",
};

// summary says whether a saved setting differs from what is on screen.
export function isDirty(saved: FlociSettings, mode: Mode, endpoint: string): boolean {
  if (saved.mode !== mode) return true;
  return mode === "external" && (saved.endpoint ?? "") !== endpoint.trim().replace(/\/$/, "");
}
