import { useEffect, useRef, useState } from "react";
import { COPIES_ARE_NOT_CAPACITY, ServiceCapacity } from "./ServiceCapacity";
import { Field, TierSelect } from "./workloadFields";
import {
  addStep, amountProblem, capacityProblem, carriesTraffic, hasMissingStep, INTERNET, namesOf, newPath, pathGaps, pathName, pathTitle, removeStep,
  stepName, stepsOf, typeCapacityLabel, unshownFields, withPath, type DrawnService, type JourneyRow, type StepNames, type WorkloadFormValue,
} from "./workloadModel";

export const RATES_HELP = "Where paths share a service, their peak rates add up. Enter 0 if a path's traffic is already counted in another.";

interface Props {
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
  services: DrawnService[];
  picking: number | null; // the path that clicks on the drawing add to
  onPick?: (index: number | null) => void;
  notAStep?: string | null;
}

export function WorkloadTraffic({ value, onChange, services, picking, onPick, notAStep = null }: Props) {
  const names = namesOf(services);
  const [made, setMade] = useState<string | null>(null);
  const add = useRef<HTMLButtonElement>(null);
  const capacities = services.filter((s) => carriesTraffic(s, value));
  const alike = capacities.some((s) => / \(\d+\)$/.test(s.name));
  const also = unshownFields(value.loaded);
  return (
    <>
      <section>
        <h3>Traffic paths</h3>
        <p className="workload-note">The test works without this. Add traffic paths to check load, response time and ports.</p>
        {value.journeyRows.map((row, i) => (
          <PathCard key={row.id} row={row} index={i} value={value} onChange={onChange} services={services} names={names} isNew={row.id === made}
            picking={picking === i} onPick={onPick} notAStep={notAStep}
            onRemove={() => { onPick?.(null); onChange({ ...value, journeyRows: value.journeyRows.filter((_, k) => k !== i) }); add.current?.focus(); }} />
        ))}
        {value.journeyRows.length > 0 && <p className="workload-hint" id="rates-help">{RATES_HELP}</p>}
        <button id="workload-paths" ref={add} onClick={() => { const row = newPath(value); setMade(row.id); onChange({ ...value, journeyRows: [...value.journeyRows, row] }); }}>
          + Add a traffic path
        </button>
      </section>

      <section id="workload-capacity" tabIndex={-1}>
        <h3>How much can each service handle?</h3>
        <p className="workload-note">{COPIES_ARE_NOT_CAPACITY}</p>
        {value.capacityRows.map((row, i) => (
          <Field key={row.key} label={typeCapacityLabel(row.key) ?? `${row.key} (no check reads it)`} problem={capacityProblem(row.valueText)}>
            {(control) => <div className="workload-unit">
              <input {...control} inputMode="decimal" value={row.valueText} placeholder="Not known"
                onChange={(e) => onChange({ ...value, capacityRows: value.capacityRows.map((r, k) => (k === i ? { ...r, valueText: e.target.value } : r)) })} />
              {typeCapacityLabel(row.key) && <span>requests per second each</span>}
            </div>}
          </Field>
        ))}
        {capacities.length === 0 && <p className="workload-empty">The services you draw appear here.</p>}
        {alike && <p className="workload-hint">Some services share a name. Rename them, or click one on the drawing to set its value there.</p>}
        {capacities.map((s) => <ServiceCapacity key={s.id} service={s} value={value} onChange={onChange} />)}
      </section>

      {also.length > 0 && <section data-testid="workload-also">
        <h3>Also in this workload</h3>
        <p className="workload-note">Kept as it was loaded. It can't be edited here.</p>
        <Facts facts={also} />
      </section>}
    </>
  );
}

function Facts({ facts }: { facts: Array<{ label: string; value: string }> }) {
  return <dl className="workload-facts">{facts.map((f) => <div key={f.label}><dt>{f.label}</dt><dd>{f.value}</dd></div>)}</dl>;
}

// ---- One path --------------------------------------------------------------------------------------------------

function PathCard({ row, index, value, onChange, services, names, isNew, picking, onPick, notAStep, onRemove }: {
  row: JourneyRow;
  index: number;
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
  services: DrawnService[];
  names: StepNames;
  isNew: boolean;
  picking: boolean;
  onPick?: (index: number | null) => void;
  notAStep: string | null;
  onRemove: () => void;
}) {
  const steps = stepsOf(row);
  const title = pathTitle(row, names);
  const gaps = pathGaps(row, names);
  const [open, setOpen] = useState(isNew || steps.length < 2 || hasMissingStep(row, names));
  const set = (patch: Partial<JourneyRow>) => onChange(withPath(value, index, patch));
  const called = row.name.trim() || pathName(row, names);
  // Done disappears with the picking, so the keyboard goes back to the button that started it.
  const pick = useRef<HTMLButtonElement>(null);
  const wasPicking = useRef(picking);
  useEffect(() => {
    if (wasPicking.current && !picking && document.activeElement === document.body) pick.current?.focus();
    wasPicking.current = picking;
  }, [picking]);
  return (
    <article className="path-card" data-testid="traffic-path" data-path-id={row.id} data-picking={picking || undefined} aria-label={`Traffic path: ${called}`}>
      <header>
        <div>
          <strong>{title || "New path"}</strong>
          {row.name.trim() !== "" && <span>{row.name}</span>}
        </div>
        <button className="icon-action quiet-action" aria-label={`Remove traffic path: ${called}`} onClick={onRemove}>×</button>
      </header>
      {gaps.length > 0 && <p className="path-unused" data-testid="path-unused"><span aria-hidden>!</span>Not used yet: needs {inWords(gaps)}.</p>}

      <details open={open} onToggle={(e) => setOpen(e.currentTarget.open)} data-testid="path-steps">
        <summary>Steps and ports</summary>
        {services.length === 0 ? <p className="workload-hint">Draw your services first. Then pick them here or on the canvas.</p>
          : onPick && !picking && <button ref={pick} onClick={() => onPick(index)}>Pick on canvas</button>}
        {picking && <PickBar steps={steps} names={names} notAStep={notAStep} onInternet={() => onChange(addStep(value, index, INTERNET))}
          onUndo={() => onChange(removeStep(value, index, steps.length - 1))} onDone={() => onPick?.(null)} />}
        <ol>
          {[...steps, null].map((step, i) => (
            <li key={i}>
              <StepSelect step={step} at={i} services={services} names={names} before={steps[i - 1]} autoFocus={isNew && i === 0}
                onChoose={(next) => {
                  if (next === "") return onChange(removeStep(value, index, i));
                  set({ pathText: (step === null ? [...steps, next] : steps.map((s, k) => (k === i ? next : s))).join(", ") });
                }} />
              {step !== null && i > 0 && <input aria-label={`Port to ${stepName(step, names)}`} inputMode="numeric" placeholder={row.port ? row.port : "Port"}
                value={row.hopPorts?.[step] ?? ""} onChange={(e) => {
                  const { [step]: _old, ...rest } = row.hopPorts ?? {};
                  set({ hopPorts: e.target.value === "" ? rest : { ...rest, [step]: e.target.value } });
                }} />}
            </li>
          ))}
        </ol>
        {steps.length > 2 && <p className="workload-hint">A step with no port of its own uses the path's port.</p>}
      </details>

      <div className="path-numbers">
        <Field label="Port">
          {(control) => <input {...control} inputMode="numeric" value={row.port} placeholder="Such as 443" onChange={(e) => set({ port: e.target.value })} />}
        </Field>
        <Field label="Requests per second at peak" problem={amountProblem(row.peakRPSText)}>
          {(control) => <input {...control} aria-describedby={[control["aria-describedby"], "rates-help"].filter(Boolean).join(" ")} inputMode="decimal"
            value={row.peakRPSText} placeholder="Not known" onChange={(e) => set({ peakRPSText: e.target.value })} />}
        </Field>
      </div>

      <details data-testid="path-more">
        <summary>More</summary>
        <Field label="Name">{(control) => <input {...control} value={row.name} placeholder={pathName(row, names)} onChange={(e) => set({ name: e.target.value })} />}</Field>
        <Field label="Requests per second on average" hint="Needed for response times and traffic costs." problem={amountProblem(row.steadyRPSText)}>
          {(control) => <input {...control} inputMode="decimal" value={row.steadyRPSText} placeholder="Not known" onChange={(e) => set({ steadyRPSText: e.target.value })} />}
        </Field>
        <div className="path-numbers">
          <Field label="Request size, bytes" problem={amountProblem(row.requestBytesText ?? "")}>
            {(control) => <input {...control} inputMode="decimal" value={row.requestBytesText ?? ""} placeholder="Not known" onChange={(e) => set({ requestBytesText: e.target.value })} />}
          </Field>
          <Field label="Response size, bytes" problem={amountProblem(row.responseBytesText ?? "")}>
            {(control) => <input {...control} inputMode="decimal" value={row.responseBytesText ?? ""} placeholder="Not known" onChange={(e) => set({ responseBytesText: e.target.value })} />}
          </Field>
        </div>
        <p className="workload-hint">Sizes are used for traffic costs.</p>
        <Field label="Protocol">
          {(control) => <select {...control} value={row.protocol} onChange={(e) => set({ protocol: e.target.value })}>
            {[...new Set(["tcp", "udp", row.protocol])].map((p) => <option key={p} value={p}>{p === "" ? "Not stated" : ["tcp", "udp"].includes(p) ? p.toUpperCase() : p}</option>)}
          </select>}
        </Field>
        <Field label="Importance" hint="Recorded only.">
          {(control) => <TierSelect control={control} value={row.criticality} onChange={(criticality) => set({ criticality })} />}
        </Field>
        <LoadedFacts row={row} names={names} />
      </details>
    </article>
  );
}

const inWords = (list: string[]) => (list.length < 2 ? list.join("") : `${list.slice(0, -1).join(", ")} and ${list[list.length - 1]}`);

function PickBar({ steps, names, notAStep, onInternet, onUndo, onDone }: { steps: string[]; names: StepNames; notAStep: string | null; onInternet: () => void; onUndo: () => void; onDone: () => void }) {
  useEffect(() => {
    const stop = (e: KeyboardEvent) => { if (e.key === "Escape") onDone(); };
    window.addEventListener("keydown", stop);
    return () => window.removeEventListener("keydown", stop);
  });
  const bar = useRef<HTMLDivElement>(null);
  // The button that was pressed can be gone after the step it made or took back.
  useEffect(() => { if (document.activeElement === document.body) bar.current?.focus(); }, [steps.length]);
  const last = steps[steps.length - 1];
  return (
    <div className="path-picking" data-testid="path-picking" ref={bar} tabIndex={-1} role="group" aria-label="Picking a traffic path">
      <p role="status">{notAStep !== null ? `${notAStep} is a setting. Click a service that traffic goes to.` : last === undefined ? "Click services on the drawing, in the order traffic reaches them." : `Step ${steps.length}: ${stepName(last, names)}. Click the next service.`}</p>
      <div className="button-row">
        {last === undefined && <button onClick={onInternet}>Start at the internet</button>}
        {last !== undefined && <button onClick={onUndo}>Undo last step</button>}
        <button onClick={onDone}>Done</button>
      </div>
    </div>
  );
}

// StepSelect is one step of a path. The last one is empty, and choosing in it adds a step.
function StepSelect({ step, at, services, names, before, autoFocus, onChoose }: {
  step: string | null;
  at: number;
  services: DrawnService[];
  names: StepNames;
  before?: string;
  autoFocus: boolean;
  onChoose: (step: string) => void;
}) {
  const offered = services.filter((s) => s.isStep);
  const network = offered.filter((s) => s.nodeType === "network_boundary");
  const own = step !== null && step !== INTERNET && !offered.some((s) => s.id === step);
  const option = (s: DrawnService) => <option key={s.id} value={s.id} disabled={s.id === before}>{s.name}</option>;
  return (
    <select autoFocus={autoFocus} aria-label={step === null ? (at === 0 ? "Where traffic starts" : "Next step") : `Step ${at + 1}`} value={step ?? ""} onChange={(e) => onChoose(e.target.value)}>
      <option value="" disabled={step === null}>{step !== null ? "Remove this step" : at === 0 ? "Where does traffic start?" : at === 1 ? "Where does it go?" : "Add another step"}</option>
      {own && <option value={step}>{stepName(step, names)}</option>}
      <option value={INTERNET} disabled={before === INTERNET}>Internet</option>
      <optgroup label="Services">{offered.filter((s) => s.nodeType !== "network_boundary").map(option)}</optgroup>
      {network.length > 0 && <optgroup label="Network">{network.map(option)}</optgroup>}
    </select>
  );
}

const HELD = new Set(["id", "name", "path", "protocol", "port", "criticality", "peak_rps", "steady_rps", "avg_request_bytes", "avg_response_bytes", "hop_ports", "iam_check", "fallback"]);

// LoadedFacts shows what a loaded path states that this card has no field for.
function LoadedFacts({ row, names }: { row: JourneyRow; names: StepNames }) {
  const { iam_check: iam, fallback, ...rest } = row.loaded ?? {};
  const facts = [
    ...(fallback ? [{ label: "If this path fails", value: `${fallback.description}: ${fallback.path.map((s) => stepName(s, names)).join(" → ")}` }] : []),
    ...(iam ? [{ label: "Permission checked at the last step", value: `${iam.action} as ${names(iam.principal_id) ?? iam.principal_id}${iam.resource_arn ? ` on ${iam.resource_arn}` : ""}` }] : []),
    ...Object.entries(rest).filter(([k, v]) => !HELD.has(k) && v !== undefined).map(([label, v]) => ({ label, value: typeof v === "string" ? v : JSON.stringify(v) })),
  ];
  if (facts.length === 0) return null;
  return <div data-testid="path-loaded"><Facts facts={facts} /><p className="workload-hint">Kept as loaded. It can't be edited here.</p></div>;
}
