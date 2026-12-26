// App links (PC-168): which Dockerfile builds the service that runs in a compute or
// container box. The canvas contract carries the link since canvas.schema.json 1.7.0
// (toWire/fromWire below are the only translation between this model and that shape).
// The build result is server-reported and never serialized; this file never decides that
// a build passed.

export type AppSource =
  | { kind: "local"; path: string }
  // tokenEnv is the NAME of an environment variable holding a private-repo token.
  // The token itself is never typed into, held by, or displayed in the UI.
  | { kind: "github"; repo: string; ref?: string; tokenEnv?: string };

export interface AppLink {
  source: AppSource;
  dockerfile: string; // path relative to the source root
  context: string; // build context relative to the source root
  // envMap (PC-169): Preflight's injected variable name -> the name this app already reads.
  // Names only; the app receives both.
  envMap?: Record<string, string>;
}

export type AppBuild =
  | { status: "building" }
  | { status: "built"; image?: string }
  | { status: "failed"; log: string };

export type AppLinkState = "unlinked" | "linked" | "building" | "built" | "failed";

export const LINKABLE_NODE_TYPES = ["compute", "container_workload"] as const;

export function isLinkable(nodeType: string): boolean {
  return (LINKABLE_NODE_TYPES as readonly string[]).includes(nodeType);
}

// "Unlinked" is a neutral state, never an error: a box with no app linked is valid.
export function appLinkState(link?: AppLink, build?: AppBuild): AppLinkState {
  if (!link) return "unlinked";
  return build?.status ?? "linked";
}

export const APP_LINK_STATE_LABELS: Record<AppLinkState, string> = {
  unlinked: "No app linked",
  linked: "App linked",
  building: "Building…",
  built: "Image built",
  failed: "Build failed",
};

const SECRET_SHAPES = [/ghp_[A-Za-z0-9]{10,}/, /github_pat_[A-Za-z0-9_]{10,}/, /gh[ousr]_[A-Za-z0-9]{10,}/, /\/\/[^/\s@]+:[^/\s@]+@/, /\/\/[^/\s@]{20,}@/, /AKIA[A-Z0-9]{16}/, /bearer\s+[A-Za-z0-9._~+/=-]{10,}/i];
const ENV_NAME = /^[A-Z_][A-Z0-9_]*$/;

export interface AppLinkErrors {
  path?: string;
  repo?: string;
  tokenEnv?: string;
  dockerfile?: string;
  context?: string;
}

export function looksLikeSecret(value: string): boolean {
  return SECRET_SHAPES.some((re) => re.test(value));
}

// validateAppLink checks shape only. Whether the folder/repo/Dockerfile really exists is
// the backend's call; the UI just refuses input that can't be a path and anything that
// looks like a pasted credential (the standing secrets rule).
export function validateAppLink(link: AppLink): AppLinkErrors {
  const errors: AppLinkErrors = {};
  const { source } = link;
  if (source.kind === "local") {
    if (!source.path.trim()) errors.path = "Enter the folder that contains your app.";
    else if (looksLikeSecret(source.path)) errors.path = "That looks like a credential, not a folder path.";
  } else {
    const repo = source.repo.trim();
    if (!repo) errors.repo = "Enter a GitHub repository, like owner/name or its HTTPS URL.";
    else if (looksLikeSecret(repo)) errors.repo = "Remove the token from the URL. Private repos use an environment variable instead.";
    else if (!/^(https:\/\/github\.com\/)?[\w.-]+\/[\w.-]+?(\.git)?\/?$/.test(repo)) errors.repo = "Use owner/name or an https://github.com/… URL.";
    if (source.tokenEnv) {
      if (looksLikeSecret(source.tokenEnv)) errors.tokenEnv = "Enter the variable's name, never the token itself.";
      else if (!ENV_NAME.test(source.tokenEnv)) errors.tokenEnv = "Use an environment variable name, like GITHUB_TOKEN.";
    }
  }
  if (!link.dockerfile.trim()) errors.dockerfile = "Enter the Dockerfile path, like Dockerfile or services/api/Dockerfile.";
  else if (/^\/|(^|\/)\.\.(\/|$)/.test(link.dockerfile.trim())) errors.dockerfile = "Use a path inside the app folder.";
  if (/^\/|(^|\/)\.\.(\/|$)/.test(link.context.trim())) errors.context = "Use a path inside the app folder.";
  return errors;
}

export const hasErrors = (e: AppLinkErrors) => Object.keys(e).length > 0;

export function emptyLink(kind: AppSource["kind"]): AppLink {
  return {
    source: kind === "local" ? { kind: "local", path: "" } : { kind: "github", repo: "" },
    dockerfile: "Dockerfile",
    context: ".",
  };
}

// WireAppLink mirrors core.CanvasAppLink (canvas.schema.json 1.7.0) field for field.
export interface WireAppLink {
  source: { kind: "local" | "github"; path?: string; repo?: string; ref?: string; token_env?: string };
  dockerfile: string;
  context?: string;
  env_map?: Record<string, string>;
}

// toWire is the one place a link becomes document JSON. The token variable crosses as its NAME
// (token_env); no field here can hold a token. A context of "." is the default and is omitted.
export function toWire(link: AppLink): WireAppLink {
  const s = link.source;
  const source: WireAppLink["source"] = s.kind === "local"
    ? { kind: "local", path: s.path }
    : { kind: "github", repo: s.repo, ...(s.ref ? { ref: s.ref } : {}), ...(s.tokenEnv ? { token_env: s.tokenEnv } : {}) };
  const context = link.context.trim();
  const envMap = link.envMap && Object.keys(link.envMap).length > 0 ? { env_map: link.envMap } : {};
  return { source, dockerfile: link.dockerfile, ...(context && context !== "." ? { context } : {}), ...envMap };
}

export function fromWire(w: WireAppLink): AppLink {
  const s = w.source;
  const source: AppSource = s.kind === "local"
    ? { kind: "local", path: s.path ?? "" }
    : { kind: "github", repo: s.repo ?? "", ...(s.ref ? { ref: s.ref } : {}), ...(s.token_env ? { tokenEnv: s.token_env } : {}) };
  return { source, dockerfile: w.dockerfile, context: w.context || ".", ...(w.env_map && Object.keys(w.env_map).length > 0 ? { envMap: w.env_map } : {}) };
}

// ---- env_map (PC-169) --------------------------------------------------------------------
// These mirror core.ReservedEnvName and the env_map rules in core/canvas_applink.go. They are
// hints so a bad name is refused before it is sent; the server decides.

const APP_ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

export function isReservedEnvName(n: string): boolean {
  const u = n.toUpperCase();
  return u.startsWith("AWS_") || u.startsWith("PREFLIGHT_") || u.startsWith("LD_") || u.startsWith("DYLD_") || ["PATH", "HOME", "SHELL", "USER"].includes(u);
}

// validateAppName says why `name` cannot be the name an app reads for a Preflight variable, or
// "" if it can. `others` are the names already mapped for the app's other variables.
export function validateAppName(name: string, others: string[]): string {
  if (!APP_ENV_NAME.test(name)) return "Use a variable name: letters, digits and underscores, not starting with a digit.";
  if (isReservedEnvName(name)) return "That name is reserved (AWS_*, PREFLIGHT_*, PATH, HOME, LD_*).";
  if (others.includes(name)) return "Another variable is already renamed to that.";
  return "";
}

// withRename returns the link with `preflightName` mapped to `appName`; an empty appName removes it.
export function withRename(link: AppLink, preflightName: string, appName: string): AppLink {
  const next = { ...(link.envMap ?? {}) };
  if (appName.trim() === "") delete next[preflightName];
  else next[preflightName] = appName.trim();
  const { envMap: _drop, ...rest } = link;
  void _drop;
  return Object.keys(next).length > 0 ? { ...rest, envMap: next } : rest;
}
