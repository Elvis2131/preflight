import { useState } from "react";
import { APP_LINK_STATE_LABELS, appLinkState, emptyLink, hasErrors, validateAppLink, type AppBuild, type AppLink } from "./appLink";

const labelStyle: React.CSSProperties = { display: "block", fontSize: 11, fontWeight: 600, marginTop: 10, marginBottom: 2 };
const inputStyle: React.CSSProperties = { width: "100%", fontSize: 12, padding: "4px 6px", boxSizing: "border-box" };
const errorStyle: React.CSSProperties = { fontSize: 11, color: "var(--danger-ink)", margin: "2px 0 0" };

// AppLinkPanel (PC-168) links a compute/container box to the Dockerfile that builds the
// service running there. Editing is a draft until "Link app" validates it, so a half-typed
// path never becomes a link. Build status is read-only input from the server.
export function AppLinkPanel({
  link,
  build,
  editable,
  onUseSample,
  onChange,
}: {
  link?: AppLink;
  build?: AppBuild;
  editable: boolean;
  onUseSample?: () => void; // there is sample code for this part
  onChange: (link: AppLink | undefined) => void;
}) {
  const [draft, setDraft] = useState<AppLink | null>(null);
  const [showErrors, setShowErrors] = useState(false);
  const state = appLinkState(link, build);
  const editing = draft !== null;
  const errors = draft ? validateAppLink(draft) : {};

  const start = (kind: "local" | "github") => { setDraft(link && link.source.kind === kind ? structuredClone(link) : emptyLink(kind)); setShowErrors(false); };
  const cancel = () => { setDraft(null); setShowErrors(false); };
  const save = () => {
    if (!draft) return;
    if (hasErrors(errors)) { setShowErrors(true); return; }
    onChange({ ...draft, dockerfile: draft.dockerfile.trim(), context: draft.context.trim() || "." });
    cancel();
  };
  const patch = (p: Partial<AppLink>) => draft && setDraft({ ...draft, ...p });

  return (
    <section data-testid="app-link-panel" aria-labelledby="app-link-heading" style={{ marginTop: 12, paddingTop: 8, borderTop: "1px solid var(--line)" }}>
      <h3 id="app-link-heading" style={{ fontSize: 12, margin: "0 0 4px" }}>App code</h3>
      <p data-testid="app-link-state" data-state={state} role="status" style={{ fontSize: 11, margin: "0 0 4px", color: state === "failed" ? "var(--danger-ink)" : state === "built" ? "var(--success-ink)" : "var(--muted)" }}>
        {APP_LINK_STATE_LABELS[state]}
      </p>

      {!link && !editing && (
        <p style={{ fontSize: 11, color: "var(--subtle)", margin: "0 0 6px" }}>
          {onUseSample && editable ? "There is sample code for this part." : "This is fine as it is. Link a Dockerfile if you want Preflight to build and run the service that runs here."}
        </p>
      )}

      {link && !editing && (
        <dl style={{ fontSize: 11, margin: "0 0 6px" }} data-testid="app-link-summary">
          <dt style={{ fontWeight: 600, marginTop: 6 }}>{link.source.kind === "local" ? "Folder" : "GitHub"}</dt>
          <dd style={{ margin: 0, overflowWrap: "anywhere" }}>{link.source.kind === "local" ? link.source.path : link.source.repo}{link.source.kind === "github" && link.source.ref ? ` @ ${link.source.ref}` : ""}</dd>
          {link.source.kind === "github" && link.source.tokenEnv && (<><dt style={{ fontWeight: 600, marginTop: 6 }}>Token variable</dt><dd style={{ margin: 0 }}>{link.source.tokenEnv}</dd></>)}
          <dt style={{ fontWeight: 600, marginTop: 6 }}>Dockerfile</dt>
          <dd style={{ margin: 0, overflowWrap: "anywhere" }}>{link.dockerfile}</dd>
          <dt style={{ fontWeight: 600, marginTop: 6 }}>Build context</dt>
          <dd style={{ margin: 0, overflowWrap: "anywhere" }}>{link.context}</dd>
        </dl>
      )}

      {build?.status === "failed" && !editing && (
        <div data-testid="app-build-log">
          <label style={labelStyle} htmlFor="app-build-log-text">Build log</label>
          <pre id="app-build-log-text" tabIndex={0} style={{ fontSize: 11, maxHeight: 160, overflow: "auto", whiteSpace: "pre-wrap", background: "var(--danger-soft)", border: "1px solid var(--danger-line)", padding: 6, margin: 0 }}>{build.log}</pre>
        </div>
      )}

      {editable && !editing && (
        <div className="button-row" style={{ marginTop: 8 }}>
          {!link && onUseSample && <button onClick={onUseSample}>Use the sample code</button>}
          <button onClick={() => start(link?.source.kind ?? "local")}>{link ? "Edit link" : "Link local folder"}</button>
          {!link && <button onClick={() => start("github")}>Link GitHub repo</button>}
          {link && <button onClick={() => onChange(undefined)}>Unlink</button>}
        </div>
      )}

      {editable && editing && draft && (
        <form onSubmit={(e) => { e.preventDefault(); save(); }} noValidate data-testid="app-link-form">
          <div role="group" aria-label="Source" className="button-row">
            {(["local", "github"] as const).map((k) => (
              <button type="button" key={k} aria-pressed={draft.source.kind === k} onClick={() => draft.source.kind !== k && setDraft({ ...emptyLink(k), dockerfile: draft.dockerfile, context: draft.context })}>
                {k === "local" ? "Local folder" : "GitHub"}
              </button>
            ))}
          </div>

          {draft.source.kind === "local" ? (
            <>
              <label style={labelStyle} htmlFor="app-link-path">Folder path</label>
              <input id="app-link-path" style={inputStyle} placeholder="/Users/me/code/my-app" value={draft.source.path} aria-invalid={showErrors && !!errors.path} aria-describedby="app-link-path-err"
                onChange={(e) => patch({ source: { kind: "local", path: e.target.value } })} />
              {showErrors && errors.path && <p id="app-link-path-err" style={errorStyle}>{errors.path}</p>}
            </>
          ) : (
            <>
              <label style={labelStyle} htmlFor="app-link-repo">Repository</label>
              <input id="app-link-repo" style={inputStyle} placeholder="owner/name" value={draft.source.repo} aria-invalid={showErrors && !!errors.repo} aria-describedby="app-link-repo-err"
                onChange={(e) => draft.source.kind === "github" && patch({ source: { ...draft.source, repo: e.target.value } })} />
              {showErrors && errors.repo && <p id="app-link-repo-err" style={errorStyle}>{errors.repo}</p>}
              <label style={labelStyle} htmlFor="app-link-ref">Branch or tag (optional)</label>
              <input id="app-link-ref" style={inputStyle} placeholder="main" value={draft.source.ref ?? ""}
                onChange={(e) => draft.source.kind === "github" && patch({ source: { ...draft.source, ref: e.target.value || undefined } })} />
              <label style={labelStyle} htmlFor="app-link-token-env">Token variable for private repos (optional)</label>
              <input id="app-link-token-env" style={inputStyle} placeholder="GITHUB_TOKEN" autoComplete="off" spellCheck={false} value={draft.source.tokenEnv ?? ""} aria-invalid={showErrors && !!errors.tokenEnv} aria-describedby="app-link-token-note"
                onChange={(e) => draft.source.kind === "github" && patch({ source: { ...draft.source, tokenEnv: e.target.value.trim() || undefined } })} />
              <p id="app-link-token-note" style={{ fontSize: 11, color: showErrors && errors.tokenEnv ? "var(--danger-ink)" : "var(--subtle)", margin: "2px 0 0" }}>
                {showErrors && errors.tokenEnv ? errors.tokenEnv : "Enter the variable's name. Preflight reads the token from your environment and never asks for or stores it."}
              </p>
            </>
          )}

          <label style={labelStyle} htmlFor="app-link-dockerfile">Dockerfile path</label>
          <input id="app-link-dockerfile" style={inputStyle} value={draft.dockerfile} aria-invalid={showErrors && !!errors.dockerfile} aria-describedby="app-link-dockerfile-err"
            onChange={(e) => patch({ dockerfile: e.target.value })} />
          {showErrors && errors.dockerfile && <p id="app-link-dockerfile-err" style={errorStyle}>{errors.dockerfile}</p>}
          <label style={labelStyle} htmlFor="app-link-context">Build context</label>
          <input id="app-link-context" style={inputStyle} value={draft.context} aria-invalid={showErrors && !!errors.context} aria-describedby="app-link-context-err"
            onChange={(e) => patch({ context: e.target.value })} />
          {showErrors && errors.context && <p id="app-link-context-err" style={errorStyle}>{errors.context}</p>}

          <div className="button-row" style={{ marginTop: 10 }}>
            <button type="submit" className="primary-action">Link app</button>
            <button type="button" onClick={cancel}>Cancel</button>
          </div>
        </form>
      )}

      {!editable && <p style={{ fontSize: 11, color: "var(--subtle)" }}>Switch to Design to change the link.</p>}
    </section>
  );
}
