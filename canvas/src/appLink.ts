// App links (PC-168): which Dockerfile builds the service that runs in a compute or
// container box. UI-side model only until the backend contract exists — serialize.ts
// deliberately does NOT emit it yet (canvas.schema.json needs a version bump first,
// per contracts/CHANGELOG.md). The build result is server-reported; this file never
// decides that a build passed.

export type AppSource =
  | { kind: "local"; path: string }
  // tokenEnv is the NAME of an environment variable holding a private-repo token.
  // The token itself is never typed into, held by, or displayed in the UI.
  | { kind: "github"; repo: string; ref?: string; tokenEnv?: string };

export interface AppLink {
  source: AppSource;
  dockerfile: string; // path relative to the source root
  context: string; // build context relative to the source root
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

// "Unlinked" is a neutral state, never an error: a box with no app attached is valid.
export function appLinkState(link?: AppLink, build?: AppBuild): AppLinkState {
  if (!link) return "unlinked";
  return build?.status ?? "linked";
}

export const APP_LINK_STATE_LABELS: Record<AppLinkState, string> = {
  unlinked: "No app attached",
  linked: "App linked",
  building: "Building…",
  built: "Image built",
  failed: "Build failed",
};

const SECRET_SHAPES = [/ghp_[A-Za-z0-9]{10,}/, /github_pat_[A-Za-z0-9_]{10,}/, /gh[ousr]_[A-Za-z0-9]{10,}/, /\/\/[^/\s@]+:[^/\s@]+@/, /\/\/[^/\s@]{20,}@/];
const ENV_NAME = /^[A-Z_][A-Z0-9_]*$/;

export interface AppLinkErrors {
  path?: string;
  repo?: string;
  tokenEnv?: string;
  dockerfile?: string;
  context?: string;
}

function looksLikeSecret(value: string): boolean {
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
