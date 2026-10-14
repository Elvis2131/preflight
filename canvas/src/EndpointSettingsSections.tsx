import { useEffect, useState } from "react";
import { checkK6Image, checkLLMEndpoint, getK6Settings, getLLMSettings, putK6Settings, putLLMSettings, type K6Check, type K6SettingsView, type LLMCheck, type LLMSettingsView } from "./api";
import { endpointKind, imageHint, KEY_ENV_PREFIX, KIND_LABEL, llmHint } from "./endpointSettings";

const msg = (e: unknown) => (e instanceof Error ? e.message : String(e));

// K6Settings: the image the load generator runs from. It always runs on this machine's Docker, next
// to the app containers; the screen says why there is no remote option. The server and the runner
// decide whether an image is allowed.
export function K6SettingsSection() {
  const [view, setView] = useState<K6SettingsView | null>(null);
  const [image, setImage] = useState("");
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [check, setCheck] = useState<K6Check | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  useEffect(() => { getK6Settings().then((v) => { setView(v); setImage(v.image); }).catch((e) => setError(msg(e))); }, []);

  const hint = imageHint(image) || (image.trim() === "" ? "" : "");
  const dirty = view ? image.trim() !== view.image : false;
  const save = async (value: string) => {
    setShow(true);
    if (imageHint(value)) return;
    setBusy(true); setError(null); setCheck(null);
    try { const v = await putK6Settings(value.trim()); setView(v); setImage(v.image); setSaved(true); }
    catch (e) { setError(msg(e)); setSaved(false); }
    finally { setBusy(false); }
  };
  const test = async () => {
    setBusy(true); setError(null); setCheck(null);
    try { setCheck(await checkK6Image()); } catch (e) { setError(msg(e)); } finally { setBusy(false); }
  };

  return (
    <section aria-labelledby="k6-heading" data-testid="k6-settings">
      <h3 id="k6-heading">Load tests (k6)</h3>
      <p className="setting-help">The k6 image load tests run from. It runs on this machine's Docker, next to your app containers, which it reaches by name on their private network.</p>
      <div className="endpoint-field">
        <label htmlFor="k6-image">k6 image</label>
        <input id="k6-image" data-testid="k6-image" value={image} spellCheck={false} autoComplete="off" placeholder="grafana/k6:2.3.0"
          aria-invalid={show && !!hint} onChange={(e) => { setImage(e.target.value); setCheck(null); setSaved(false); }} />
        <p data-testid="k6-image-note" className="setting-help" style={{ color: show && hint ? "var(--danger-ink)" : undefined }}>
          {show && hint ? hint : `A fixed tag or digest. The default is ${view?.defaultImage ?? "the pinned image"}.`}
        </p>
        <div className="settings-inline-actions">
          <button type="button" data-testid="k6-save" onClick={() => void save(image)} disabled={busy || !dirty}>Save image</button>
          <button type="button" data-testid="k6-test" onClick={() => void test()} disabled={busy || dirty}>{busy ? "Working…" : "Test image (pulls it if needed)"}</button>
          {view && !view.isDefault && <button type="button" data-testid="k6-reset" onClick={() => void save("")} disabled={busy}>Use the default</button>}
        </div>
        {check && <div role="status" data-testid="k6-check" data-ok={String(check.ok)} className="check-result"><strong>{check.ok ? "The image can be used" : "The image cannot be used"}</strong><div>{check.message}</div></div>}
      </div>
      {view?.notes.map((n) => <p key={n} data-testid="k6-note" className="setting-help">{n}</p>)}
      {error && <p role="alert" data-testid="k6-error" className="setting-error">{error}</p>}
      {saved && !dirty && <p role="status" data-testid="k6-saved" className="setting-help">Saved. Load tests will use {view?.image}.</p>}
    </section>
  );
}

// LLMSettingsSection: the language-model endpoint. The key is never typed here: only the NAME of the
// variable that holds it, which the reason worker reads from its own environment.
export function LLMSettingsSection() {
  const [view, setView] = useState<LLMSettingsView | null>(null);
  const [form, setForm] = useState({ baseUrl: "", model: "", keyEnv: "" });
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const [check, setCheck] = useState<LLMCheck | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const adopt = (v: LLMSettingsView) => { setView(v); setForm({ baseUrl: v.settings.baseUrl ?? "", model: v.settings.model ?? "", keyEnv: v.settings.keyEnv ?? "" }); };
  useEffect(() => { getLLMSettings().then(adopt).catch((e) => setError(msg(e))); }, []);

  const hint = llmHint(form);
  const kind = endpointKind(form.baseUrl);
  const dirty = view ? form.baseUrl.trim() !== (view.settings.baseUrl ?? "") || form.model.trim() !== (view.settings.model ?? "") || form.keyEnv.trim() !== (view.settings.keyEnv ?? "") : false;
  const change = (patch: Partial<typeof form>) => { setForm({ ...form, ...patch }); setCheck(null); setSaved(false); };
  const save = async (value: typeof form) => {
    setShow(true);
    if (llmHint(value)) return;
    setBusy(true); setError(null); setCheck(null);
    try { adopt(await putLLMSettings({ baseUrl: value.baseUrl.trim(), model: value.model.trim(), keyEnv: value.keyEnv.trim() })); setSaved(true); }
    catch (e) { setError(msg(e)); setSaved(false); }
    finally { setBusy(false); }
  };
  const test = async () => {
    setBusy(true); setError(null); setCheck(null);
    try { setCheck(await checkLLMEndpoint()); } catch (e) { setError(msg(e)); } finally { setBusy(false); }
  };

  return (
    <section aria-labelledby="llm-heading" data-testid="llm-settings">
      <h3 id="llm-heading">Language model</h3>
      <p className="setting-help">Where Preflight's AI explanations and code analysis go. Leave it empty to use NVIDIA's hosted API.</p>
      <div className="endpoint-field">
        <label htmlFor="llm-url">Endpoint address (OpenAI-compatible)</label>
        <input id="llm-url" data-testid="llm-url" value={form.baseUrl} spellCheck={false} autoComplete="off" placeholder={view?.defaultBaseUrl ?? "https://host/v1"}
          onChange={(e) => change({ baseUrl: e.target.value })} />
        <label htmlFor="llm-model">Model</label>
        <input id="llm-model" data-testid="llm-model" value={form.model} spellCheck={false} autoComplete="off" placeholder="the reason worker's default"
          onChange={(e) => change({ model: e.target.value })} />
        <label htmlFor="llm-keyenv">Name of the variable that holds the key</label>
        <input id="llm-keyenv" data-testid="llm-keyenv" value={form.keyEnv} spellCheck={false} autoComplete="off" placeholder={kind === "custom" ? `${KEY_ENV_PREFIX}MYGATEWAY` : "not needed here"}
          disabled={kind === "nvidia"} onChange={(e) => change({ keyEnv: e.target.value })} />
        <p data-testid="llm-note" className="setting-help" style={{ color: show && hint ? "var(--danger-ink)" : undefined }}>
          {show && hint ? hint : "The key itself is never entered here: set it in the reason worker's environment under that name. For a remote address the name must start with " + KEY_ENV_PREFIX + "."}
        </p>
        <div className="settings-inline-actions">
          <button type="button" data-testid="llm-save" onClick={() => void save(form)} disabled={busy || !dirty}>Save endpoint</button>
          <button type="button" data-testid="llm-test" onClick={() => void test()} disabled={busy || dirty}>{busy ? "Working…" : "Test the saved endpoint"}</button>
          {view && view.settings.baseUrl && <button type="button" data-testid="llm-reset" onClick={() => void save({ baseUrl: "", model: "", keyEnv: "" })} disabled={busy}>Use the default</button>}
        </div>
        {check && <div role="status" data-testid="llm-check" data-ok={String(check.ok)} className="check-result"><strong>{check.ok ? "The endpoint answered" : "The endpoint did not answer"}</strong><div>{check.message}</div></div>}
      </div>
      {view && <p data-testid="llm-kind" data-kind={view.kind} className="setting-help"><strong>{KIND_LABEL[view.kind]}</strong>: {view.destination}</p>}
      {view?.notes?.map((n) => <p key={n} className="setting-help">{n}</p>)}
      {error && <p role="alert" data-testid="llm-error" className="setting-error">{error}</p>}
      {saved && !dirty && <p role="status" data-testid="llm-saved" className="setting-help">Saved.</p>}
    </section>
  );
}
