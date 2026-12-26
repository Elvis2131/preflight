import { useCallback, useEffect, useRef, useState } from "react";
import { DisclosureChangedError, getCodeRun, getCodePrivacy, listCodeRuns, setCodeConsent, type CodePrivacyState, type SentRun, type SentRunSummary } from "./api";
import { CODE_PRIVACY_CHANGED, CONSENT_COPY, consentView, destinationLine, redactionSummary, runSummary, staleLine } from "./codePrivacy";

// CodePrivacyPanel (PC-170): the opt-in for sending snippets of the user's code to an AI
// provider, what that means in plain words, and a log of exactly what was sent. Default is off.
// The panel decides nothing: the disclosure, the recorded consent and the log are the server's.
export function CodePrivacyPanel({ sessionID }: { sessionID: string }) {
  const [state, setState] = useState<CodePrivacyState | null>(null);
  const [runs, setRuns] = useState<SentRunSummary[]>([]);
  const [opened, setOpened] = useState<Record<string, SentRun | "loading" | "error">>({});
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // Set when a grant was refused because the description changed while the user was reading it.
  const [changedNotice, setChangedNotice] = useState<string | null>(null);
  const disclosureRef = useRef<HTMLDivElement>(null);

  const refresh = useCallback(async () => {
    try {
      const [s, r] = await Promise.all([getCodePrivacy(sessionID), listCodeRuns(sessionID)]);
      setState(s);
      setRuns(r);
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  }, [sessionID]);
  useEffect(() => { void refresh(); }, [refresh]);
  // A code-analysis run can be refused (consent_required) or add to the log: re-read both.
  useEffect(() => {
    const onChanged = () => void refresh();
    window.addEventListener(CODE_PRIVACY_CHANGED, onChanged);
    return () => window.removeEventListener(CODE_PRIVACY_CHANGED, onChanged);
  }, [refresh]);
  useEffect(() => { if (changedNotice) disclosureRef.current?.focus(); }, [changedNotice]);

  const decide = async (granted: boolean) => {
    setBusy(true);
    try {
      setState(await setCodeConsent(sessionID, granted, state?.disclosure?.version));
      setError(null);
      setChangedNotice(null);
    } catch (e) {
      if (e instanceof DisclosureChangedError) {
        // Nothing was recorded. Show what is in force now and make the user agree to that.
        setState((s) => (s ? { ...s, disclosure: e.disclosure, covered: false } : s));
        setChangedNotice("The description of what is sent changed while you were reading it. Nothing was recorded. Read the updated description below, then agree again.");
        setError(null);
      } else {
        setError(e instanceof Error ? e.message : String(e));
      }
    } finally {
      setBusy(false);
    }
  };

  // The list carries no code; a run's snippets are read when its row is opened.
  const openRun = async (runId: string) => {
    if (opened[runId] && opened[runId] !== "error") return; // an errored row is retried by its button
    setOpened((o) => ({ ...o, [runId]: "loading" }));
    try {
      const run = await getCodeRun(sessionID, runId);
      setOpened((o) => ({ ...o, [runId]: run }));
    } catch {
      setOpened((o) => ({ ...o, [runId]: "error" }));
    }
  };

  if (!state) return <section data-testid="code-privacy-panel" aria-labelledby="code-privacy-heading">
    <h2 id="code-privacy-heading" style={{ fontSize: 15, margin: "0 0 4px" }}>Code analysis and privacy</h2>
    {error ? <p role="alert" className="toolbar-error">{error} <button onClick={() => void refresh()}>Retry</button></p> : <p role="status">Loading…</p>}
  </section>;
  const view = consentView(state);
  const d = state.disclosure;

  return (
    <section data-testid="code-privacy-panel" aria-labelledby="code-privacy-heading">
      <h2 id="code-privacy-heading" style={{ fontSize: 15, margin: "0 0 4px" }}>Code analysis and privacy</h2>
      <p data-testid="code-privacy-state" data-state={view} role="status" style={{ fontSize: 12, margin: "0 0 8px", fontWeight: 600 }}>{CONSENT_COPY[view]}</p>
      {view === "needs_renewal" && staleLine(state) && <p data-testid="code-privacy-stale" style={{ fontSize: 12, margin: "0 0 8px" }}>{staleLine(state)}</p>}
      <p data-testid="code-privacy-changed" role="status" style={{ fontSize: 12, margin: changedNotice ? "0 0 8px" : 0, fontWeight: 600 }}>{changedNotice}</p>
      {!state.available && state.unavailableReason && <p data-testid="code-privacy-unavailable" style={{ fontSize: 12, color: "var(--muted)" }}>{state.unavailableReason}</p>}

      {d && (
        <div data-testid="code-privacy-disclosure" ref={disclosureRef} tabIndex={-1} aria-label="What would be sent" style={{ fontSize: 12, outline: "none" }}>
          <p style={{ margin: "0 0 6px" }} data-leaves-machine={String(d.leavesMachine)}><strong>{destinationLine(d)}</strong></p>
          <h3 style={{ fontSize: 12, margin: "8px 0 2px" }}>What would be sent</h3>
          <ul style={{ margin: 0, paddingLeft: 18 }}>{d.willSend.map((t) => <li key={t}>{t}</li>)}</ul>
          <h3 style={{ fontSize: 12, margin: "8px 0 2px" }}>What is never sent</h3>
          <ul style={{ margin: 0, paddingLeft: 18 }}>{d.neverSent.map((t) => <li key={t}>{t}</li>)}</ul>
        </div>
      )}

      <div style={{ margin: "12px 0" }}>
        {view === "on" ? (
          <button data-testid="code-privacy-withdraw" disabled={busy} onClick={() => decide(false)}>Turn code analysis off</button>
        ) : (
          <button data-testid="code-privacy-grant" disabled={busy || !state.available} onClick={() => decide(true)}>
            {changedNotice || view === "needs_renewal" ? "Agree to the updated description" : view === "withdrawn" ? "Turn back on" : "Allow code analysis"}
          </button>
        )}
      </div>
      {error && <p role="alert" data-testid="code-privacy-error" style={{ fontSize: 12, color: "var(--danger-ink)" }}>{error}</p>}

      <h3 style={{ fontSize: 13, margin: "16px 0 4px" }}>What was sent</h3>
      <div data-testid="sent-code-log">
        {runs.length === 0 && <p style={{ fontSize: 12, color: "var(--muted)" }} data-testid="sent-code-empty">Nothing has been sent from this project.</p>}
        {runs.map((r) => (
          <details key={r.runId} data-testid="sent-run" data-sent={r.snippetCount} onToggle={(e) => { if ((e.target as HTMLDetailsElement).open) void openRun(r.runId); }} style={{ fontSize: 12, borderTop: "1px solid var(--line)", padding: "6px 0" }}>
            <summary>{new Date(r.startedAt).toLocaleString()} — {runSummary(r)}</summary>
            {opened[r.runId] === "loading" && <p role="status" style={{ margin: "6px 0 6px 12px" }}>Loading what was sent…</p>}
            {opened[r.runId] === "error" && <p role="alert" data-testid="sent-run-error" style={{ margin: "6px 0 6px 12px" }}>This run could not be loaded. <button onClick={() => void openRun(r.runId)}>Try again</button></p>}
            {typeof opened[r.runId] === "object" && (opened[r.runId] as SentRun).snippets.map((s) => (
              <div key={s.seq} data-testid="sent-snippet" style={{ margin: "6px 0 6px 12px" }}>
                <div><strong>{s.path}:{s.startLine}-{s.endLine}</strong> — {s.purpose} <span style={{ color: "var(--muted)" }}>({redactionSummary(s.redactions)})</span></div>
                <pre style={{ margin: "4px 0", padding: 8, overflowX: "auto", background: "var(--surface-soft)" }}>{s.content}</pre>
              </div>
            ))}
          </details>
        ))}
      </div>
    </section>
  );
}
