import { useEffect, useRef, useState } from "react";
import { checkFlociConnection, getFlociSettings, putFlociSettings, type FlociCheck, type FlociSettings } from "./api";
import { K6SettingsSection, LLMSettingsSection } from "./EndpointSettingsSections";
import { CHECK_TITLE, checkView, endpointHint, isDirty, isLoopbackHost, MODE_HELP, MODE_LABEL, type Mode } from "./flociSettings";

// SettingsPanel (PC-181): where Preflight's local AWS (Floci) runs. Managed by Preflight on this
// machine (the default), or a Floci server the user names. The server stores the choice and
// shape-checks it; "Test connection" is run by the runner and says whether the address really is
// the Floci Preflight needs. Nothing here decides what is safe.
export function SettingsPanel({ onClose }: { onClose: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [saved, setSaved] = useState<FlociSettings | null>(null);
  const [mode, setMode] = useState<Mode>("managed");
  const [endpoint, setEndpoint] = useState("");
  const [showHint, setShowHint] = useState(false);
  const [check, setCheck] = useState<FlociCheck | null>(null);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [justSaved, setJustSaved] = useState(false);

  useEffect(() => {
    const el = dialog.current!, before = document.activeElement;
    el.showModal();
    return () => { el.close(); (before as HTMLElement | null)?.focus({ preventScroll: true }); };
  }, []);

  useEffect(() => {
    let cancelled = false;
    getFlociSettings()
      .then((s) => { if (!cancelled) { setSaved(s); setMode(s.mode); setEndpoint(s.endpoint ?? ""); } })
      .catch((e) => { if (!cancelled) setError(e instanceof Error ? e.message : String(e)); });
    return () => { cancelled = true; };
  }, []);

  const known = saved !== null || error !== null;
  const hint = mode === "external" ? endpointHint(endpoint) : "";
  const dirty = saved ? isDirty(saved, mode, endpoint) : false;

  const test = async () => {
    setShowHint(true);
    if (hint) return;
    setChecking(true);
    setCheck(null);
    try {
      setCheck(await checkFlociConnection(endpoint.trim()));
      setError(null);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally {
      setChecking(false);
    }
  };

  const save = async () => {
    setShowHint(true);
    if (hint) return;
    setSaving(true);
    try {
      const s = await putFlociSettings({ mode, ...(mode === "external" ? { endpoint: endpoint.trim() } : {}) });
      setSaved(s);
      setEndpoint(s.endpoint ?? "");
      setError(null);
      setJustSaved(true);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setJustSaved(false);
    } finally {
      setSaving(false);
    }
  };

  const view = check ? checkView(check) : null;
  const warnings = (dirty ? undefined : saved?.warnings) ?? [];
  const showLoopbackNote = mode === "external" && endpoint.trim() !== "" && isLoopbackHost(endpoint);

  return (
    <dialog ref={dialog} className="settings-dialog" data-testid="settings-dialog" aria-labelledby="settings-title" onCancel={onClose}>
      <span className="eyebrow">PREFLIGHT</span>
      <h2 id="settings-title">Settings</h2>

      <section aria-labelledby="floci-heading" data-testid="floci-settings">
        <h3 id="floci-heading">Local AWS (Floci)</h3>
        <p className="setting-help">Where your design is built when you run it locally.</p>

        {/* Not before the stored choice is here: it would replace what was picked meanwhile, and none is shown as chosen. */}
        <fieldset className="mode-choice" disabled={!known}>
          <legend className="visually-hidden">Where Floci runs</legend>
          {(["managed", "external"] as const).map((m) => (
            <label key={m} className="mode-option">
              <input type="radio" name="floci-mode" value={m} checked={known && mode === m} data-testid={`floci-mode-${m}`}
                onChange={() => { setMode(m); setCheck(null); setJustSaved(false); }} />
              <span><strong>{MODE_LABEL[m]}</strong><br /><span className="setting-help">{MODE_HELP[m]}</span></span>
            </label>
          ))}
        </fieldset>

        {mode === "external" && (
          <div className="endpoint-field">
            <label htmlFor="floci-endpoint">Floci server address</label>
            <input id="floci-endpoint" data-testid="floci-endpoint" value={endpoint} spellCheck={false} autoComplete="off" placeholder="http://10.0.0.5:4566"
              aria-invalid={showHint && !!hint} aria-describedby="floci-endpoint-note"
              onChange={(e) => { setEndpoint(e.target.value); setCheck(null); setJustSaved(false); }} />
            <p id="floci-endpoint-note" data-testid="floci-endpoint-note" className="setting-help" style={{ color: showHint && hint ? "var(--danger-ink)" : undefined }}>
              {showHint && hint ? hint : "Include the port. Floci needs no username or password."}
            </p>
            {showLoopbackNote && <p role="note" data-testid="floci-loopback-note" className="setting-help">This address is on this machine. Inside an app's container, localhost is the container itself, so apps Preflight starts cannot reach it. Use an address the containers can reach, such as host.docker.internal.</p>}
            <button type="button" data-testid="floci-test" onClick={test} disabled={checking}>{checking ? "Testing…" : "Test connection"}</button>
            {view && check && (
              <div role="status" data-testid="floci-check" data-view={view} className="check-result">
                <strong>{CHECK_TITLE[view]}</strong>
                <div>{check.message}</div>
              </div>
            )}
          </div>
        )}

        {warnings.length > 0 && (
          <ul data-testid="floci-warnings" className="settings-warnings">{warnings.map((w) => <li key={w}>{w}</li>)}</ul>
        )}
        {error && <p role="alert" data-testid="settings-error" className="setting-error">{error}</p>}
        {justSaved && !dirty && <p role="status" data-testid="settings-saved" className="setting-help">Saved. {mode === "managed" ? "Preflight will start Floci itself." : "Preflight will use the server above."}</p>}
      </section>

      <K6SettingsSection />
      <LLMSettingsSection />

      <div className="settings-actions">
        <button type="button" onClick={onClose} data-testid="settings-close">Close</button>
        <button type="button" className="primary-action" data-testid="settings-save" onClick={save} disabled={saving || !dirty}>{saving ? "Saving…" : "Save"}</button>
      </div>
    </dialog>
  );
}
