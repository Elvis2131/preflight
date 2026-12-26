import { useState } from "react";
import { RATES_ADD_UP } from "./simulationLabels";
import type { Requirement, RequirementPriority, Workload, DeclaredJourney } from "./workloadTypes";
import { NUMERIC_REQUIREMENT_IDS, WORKLOAD_SCHEMA_VERSION } from "./workloadTypes";

// WorkloadForm is PC-87's own scope: "a UI over the existing workload.yaml schema —
// not a new or looser schema." Every field below maps 1:1 onto core.Workload; there is
// no field here that doesn't exist in workload.schema.json, and no relaxation of what
// that schema requires.

interface CapacityRow {
  key: string;
  // Stored as text, deliberately: an EMPTY string here means "not declared" (the
  // form's own version of core/workload.go's "no declared capacity ->
  // capacity_unknown" rule). Coercing this to 0 at any point before submit would
  // silently turn "left blank" into a fabricated zero value — exactly what PC-87's own
  // Conversation warns against ("must not make it easier to accidentally skip this
  // than a YAML file already makes it").
  valueText: string;
}

interface RequirementRow {
  id: string;
  value: string;
  priority: RequirementPriority;
  rankText: string; // only meaningful when priority === "preference"
  loaded?: Requirement; // as it was loaded, so a value that was not edited is sent back exactly
}

function emptyRequirementRow(): RequirementRow {
  return { id: "", value: "", priority: "hard", rankText: "" };
}

// IMPLEMENTED_FRAMEWORKS is PC-110's own explicit list — a framework selectable here
// must have a real, implemented control catalog (core/compliance_*.go), never an
// aspirational one. Identifiers are core.ComplianceFramework's own real string
// values (core/compliance_catalog.go), not invented for this form, so a value
// written here is directly usable by whatever future report/compliance consumer
// filters by compliance_profiles. "comingSoon" entries are shown, visibly
// non-selectable — the Card's own explicit instruction — rather than omitted, so an
// architect knows a framework exists on the roadmap without being able to pick it
// before this engine can actually assess it.
interface FrameworkOption {
  id: string;
  label: string;
  comingSoon?: string; // reason shown when disabled; absent means selectable
}
export const COMPLIANCE_FRAMEWORK_OPTIONS: FrameworkOption[] = [
  { id: "cis_aws", label: "CIS AWS Foundations Benchmark" },
  { id: "pci_dss_4", label: "PCI DSS v4.0.1" },
  { id: "soc2", label: "SOC 2" },
  { id: "hipaa", label: "HIPAA", comingSoon: "no control catalog implemented yet" },
];

// JourneyRow (PC-127) — pathText is comma-separated IR node IDs (or "internet" as
// the first hop). peakRPSText/steadyRPSText are text, same "blank means not
// declared, never coerced to 0" discipline as CapacityRow.valueText above.
interface JourneyRow {
  id: string;
  name: string;
  pathText: string;
  protocol: string;
  port: string;
  criticality: string;
  peakRPSText: string;
  steadyRPSText: string;
  hopPorts?: Record<string, number>;
  loaded?: DeclaredJourney; // as it was loaded; carries the fields this row does not show
}

function emptyJourneyRow(): JourneyRow {
  return { id: "", name: "", pathText: "", protocol: "tcp", port: "", criticality: "", peakRPSText: "", steadyRPSText: "" };
}

export interface WorkloadFormValue {
  name: string;
  criticality: string;
  dataClassification: string;
  regionsText: string; // comma-separated
  complianceProfiles: string[]; // PC-110: only IMPLEMENTED_FRAMEWORKS ids, never free text
  capacityRows: CapacityRow[];
  requirementRows: RequirementRow[];
  journeyRows: JourneyRow[];
  loaded?: Workload; // as it was loaded; carries the fields this form does not show
}

export function emptyWorkloadFormValue(): WorkloadFormValue {
  return {
    name: "",
    criticality: "",
    dataClassification: "",
    regionsText: "",
    complianceProfiles: [],
    capacityRows: [{ key: "app_node_rps", valueText: "" }],
    requirementRows: [],
    journeyRows: [],
  };
}

// valueText shows a declared value in a text field; requirementValue reads the field back. A target the
// server compares as a number is sent as one. Anything else, including text typed for such a target, is
// sent as typed, so the server can say what is wrong with it.
function valueText(value: unknown): string {
  return typeof value === "string" ? value : JSON.stringify(value) ?? "";
}

function requirementValue(row: RequirementRow): unknown {
  const id = row.id.trim();
  if (row.loaded && row.loaded.id === id && valueText(row.loaded.value) === row.value) return row.loaded.value;
  const num = Number(row.value);
  return NUMERIC_REQUIREMENT_IDS.includes(id) && row.value.trim() !== "" && Number.isFinite(num) ? num : row.value;
}

// capacityProblem says why a typed capacity cannot be used, or null. Blank is fine: it means unknown.
export function capacityProblem(text: string): string | null {
  if (text.trim() === "" || (Number.isFinite(Number(text)) && Number(text) > 0)) return null;
  return "Enter a number greater than 0, or leave it blank if you do not know it.";
}

// workloadToFormValue is buildWorkload's inverse for loading a template's workload into
// the form (PC-108). Journeys a template declares are carried over verbatim (a template
// that declares none leaves journeyRows empty, never guessed); a rate or capacity the
// template does not declare stays blank — never a defaulted number. What the form cannot
// show travels in `loaded`, so nothing declared is lost.
export function workloadToFormValue(w: Workload): WorkloadFormValue {
  const capacityRows = Object.entries(w.capacity ?? {}).map(([key, v]) => ({ key, valueText: String(v) }));
  return {
    name: w.name,
    criticality: w.criticality ?? "",
    dataClassification: w.data_classification ?? "",
    regionsText: (w.regions ?? []).join(", "),
    complianceProfiles: w.compliance_profiles ?? [],
    capacityRows: capacityRows.length > 0 ? capacityRows : [{ key: "app_node_rps", valueText: "" }],
    requirementRows: (w.requirements ?? []).map((r) => ({
      id: r.id,
      value: valueText(r.value),
      priority: r.priority,
      rankText: r.rank === undefined ? "" : String(r.rank),
      loaded: r,
    })),
    journeyRows: (w.journeys ?? []).map((j) => ({
      id: j.id,
      name: j.name,
      pathText: j.path.join(", "),
      protocol: j.protocol,
      port: String(j.port),
      criticality: j.criticality,
      peakRPSText: j.peak_rps === undefined ? "" : String(j.peak_rps),
      steadyRPSText: j.steady_rps === undefined ? "" : String(j.steady_rps),
      ...(j.hop_ports ? { hopPorts: { ...j.hop_ports } } : {}),
      loaded: j,
    })),
    loaded: w,
  };
}

function splitCommaList(text: string): string[] {
  return text
    .split(",")
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
}

// buildWorkload turns the form's own free-text working state into a real
// core.Workload-shaped object — the ONE function permitted to do this, same
// discipline serialize.ts already established for CanvasDocument. A capacity row with
// a blank valueText is DROPPED from the output map entirely, never sent as 0; a
// requirement row with priority "hard" never carries a rank key at all, matching
// core.Requirement's own excluded_if tag rather than relying on the server to reject
// a value this form could simply not send.
export function buildWorkload(v: WorkloadFormValue): Workload {
  const capacity: Record<string, number> = {};
  for (const row of v.capacityRows) {
    const key = row.key.trim();
    if (!key || row.valueText.trim() === "") continue;
    const num = Number(row.valueText);
    if (Number.isFinite(num)) capacity[key] = num;
  }

  const requirements: Requirement[] = v.requirementRows
    .filter((r) => r.id.trim() !== "")
    .map((r) => {
      const req: Requirement = { id: r.id.trim(), value: requirementValue(r), priority: r.priority };
      if (r.priority === "preference" && r.rankText.trim() !== "") {
        const rank = Number(r.rankText);
        if (Number.isFinite(rank)) req.rank = rank;
      }
      return req;
    });

  // journeys (PC-127): a row missing id/name/a real 2+ node path/protocol/port/
  // criticality is dropped — same "an empty row is not a real declaration" rule
  // requirementRows already applies. peak_rps/steady_rps stay omitted (never 0) when
  // their own text field is blank.
  const journeys: DeclaredJourney[] = v.journeyRows
    .map((r) => {
      const path = splitCommaList(r.pathText);
      const port = Number(r.port);
      if (!r.id.trim() || !r.name.trim() || path.length < 2 || !r.protocol.trim() || r.port.trim() === "" || !Number.isFinite(port) || !r.criticality.trim()) {
        return null;
      }
      const { hop_ports: _hopPorts, peak_rps: _peak, steady_rps: _steady, ...unshown } = r.loaded ?? {};
      const j: DeclaredJourney = {
        ...unshown,
        id: r.id.trim(), name: r.name.trim(), path, protocol: r.protocol.trim(), port, criticality: r.criticality.trim(),
      };
      const hopPorts = Object.fromEntries(Object.entries(r.hopPorts ?? {}).filter(([destination]) => path.slice(1).includes(destination)));
      if (Object.keys(hopPorts).length) j.hop_ports = hopPorts;
      const peak = Number(r.peakRPSText);
      if (r.peakRPSText.trim() !== "" && Number.isFinite(peak)) j.peak_rps = peak;
      const steady = Number(r.steadyRPSText);
      if (r.steadyRPSText.trim() !== "" && Number.isFinite(steady)) j.steady_rps = steady;
      return j;
    })
    .filter((j): j is DeclaredJourney => j !== null);

  const criticality = v.criticality.trim();
  const dataClassification = v.dataClassification.trim();
  // An empty list the loaded workload did not declare stays undeclared.
  const declares = (list: unknown[], key: "compliance_profiles" | "requirements") => list.length > 0 || !v.loaded || v.loaded[key] != null;
  return {
    schema_version: WORKLOAD_SCHEMA_VERSION,
    ...v.loaded,
    name: v.name.trim(),
    criticality: criticality || undefined,
    data_classification: dataClassification || undefined,
    regions: splitCommaList(v.regionsText),
    compliance_profiles: declares(v.complianceProfiles, "compliance_profiles") ? v.complianceProfiles : undefined,
    requirements: declares(requirements, "requirements") ? requirements : undefined,
    capacity: Object.keys(capacity).length > 0 ? capacity : undefined,
    journeys: journeys.length > 0 ? journeys : undefined,
  };
}

const inputStyle: React.CSSProperties = { fontSize: 12, width: "100%", boxSizing: "border-box" };
const rowStyle: React.CSSProperties = { display: "flex", gap: 6, alignItems: "center", marginBottom: 4 };
const labelStyle: React.CSSProperties = { fontSize: 11, color: "var(--ink-secondary)", display: "block", marginBottom: 2 };

export function WorkloadForm({
  value,
  onChange,
  pickingPathForRow = null,
  onStartPickPath,
  onStopPickPath,
  nodeLabels = {},
}: {
  value: WorkloadFormValue;
  onChange: (v: WorkloadFormValue) => void;
  nodeLabels?: Record<string, string>;
  // pickingPathForRow/onStartPickPath/onStopPickPath (PC-124's own stated
  // acceptance criterion: "journey paths can be picked on the canvas by clicking
  // components in order") — App.tsx owns node-click handling, so path-picking mode
  // lives there; this form only starts/stops it and shows which row (if any) is
  // currently being picked. Optional so existing callers/tests that don't need
  // canvas picking (e.g. buildWorkload unit tests) need no changes.
  pickingPathForRow?: number | null;
  onStartPickPath?: (rowIndex: number) => void;
  onStopPickPath?: () => void;
}) {
  const [showRequirementHelp, setShowRequirementHelp] = useState(true);

  const update = (patch: Partial<WorkloadFormValue>) => onChange({ ...value, ...patch });

  const hardReqs = value.requirementRows
    .map((r, i) => ({ r, i }))
    .filter(({ r }) => r.priority === "hard");
  const preferenceReqs = value.requirementRows
    .map((r, i) => ({ r, i }))
    .filter(({ r }) => r.priority === "preference");

  function updateRow(i: number, patch: Partial<RequirementRow>) {
    const rows = value.requirementRows.slice();
    rows[i] = { ...rows[i], ...patch };
    update({ requirementRows: rows });
  }
  function removeRow(i: number) {
    update({ requirementRows: value.requirementRows.filter((_, idx) => idx !== i) });
  }

  return (
    <div className="workload-panel" style={{ padding: 16, fontSize: 12 }}>
      <h3 style={{ fontSize: 13, margin: "0 0 8px" }}>Workload</h3>
      <div className="guide-card">
        Tell Preflight what this architecture must survive, what it should optimize
        for, and how much traffic it needs to carry. Blank numeric fields mean
        "unknown", so the backend will ask for evidence instead of guessing.
      </div>

      <label style={labelStyle}>name</label>
      <input style={inputStyle} value={value.name} onChange={(e) => update({ name: e.target.value })} />

      <label style={{ ...labelStyle, marginTop: 8 }}>criticality (e.g. tier1)</label>
      <input
        style={inputStyle}
        value={value.criticality}
        onChange={(e) => update({ criticality: e.target.value })}
      />

      <label style={{ ...labelStyle, marginTop: 8 }}>data_classification</label>
      <input
        style={inputStyle}
        value={value.dataClassification}
        onChange={(e) => update({ dataClassification: e.target.value })}
      />

      <label style={{ ...labelStyle, marginTop: 8 }}>regions (comma-separated)</label>
      <input
        style={inputStyle}
        value={value.regionsText}
        onChange={(e) => update({ regionsText: e.target.value })}
        placeholder="eu-west-1"
      />

      <label style={{ ...labelStyle, marginTop: 8 }}>compliance_profiles</label>
      <p style={{ fontSize: 10, color: "var(--subtle)", margin: "0 0 4px" }}>
        Only frameworks with an implemented control catalog are selectable — never
        offer one this engine cannot actually assess.
      </p>
      {COMPLIANCE_FRAMEWORK_OPTIONS.map((fw) => (
        <label
          key={fw.id}
          style={{
            display: "flex",
            alignItems: "center",
            gap: 6,
            fontSize: 11,
            marginBottom: 2,
            color: fw.comingSoon ? "var(--subtle)" : "var(--ink)",
            cursor: fw.comingSoon ? "not-allowed" : "pointer",
          }}
        >
          <input
            type="checkbox"
            disabled={!!fw.comingSoon}
            checked={value.complianceProfiles.includes(fw.id)}
            onChange={(e) =>
              update({
                complianceProfiles: e.target.checked
                  ? [...value.complianceProfiles, fw.id]
                  : value.complianceProfiles.filter((id) => id !== fw.id),
              })
            }
          />
          {fw.label}
          {fw.comingSoon && <span style={{ fontStyle: "italic" }}> — coming soon ({fw.comingSoon})</span>}
        </label>
      ))}

      <h4 style={{ fontSize: 12, margin: "14px 0 4px" }}>Capacity</h4>
      <div className="guide-card compact">
        Capacity is the amount of traffic the remaining healthy components can handle.
        Example: <strong>app_node_rps = 800</strong> declares 800 requests per second
        for each application workload instance, based on testing. The engine checks
        what survives. Instance count alone is not capacity. Leave it blank when unknown.
      </div>
      {value.capacityRows.map((row, i) => (
        <div key={i} style={rowStyle}>
          <input
            style={{ ...inputStyle, flex: 1 }}
            value={row.key}
            placeholder="app_node_rps"
            onChange={(e) => {
              const rows = value.capacityRows.slice();
              rows[i] = { ...rows[i], key: e.target.value };
              update({ capacityRows: rows });
            }}
          />
          <input
            style={{ ...inputStyle, width: 80 }}
            value={row.valueText}
            placeholder="e.g. 800"
            onChange={(e) => {
              const rows = value.capacityRows.slice();
              rows[i] = { ...rows[i], valueText: e.target.value };
              update({ capacityRows: rows });
            }}
          />
          <button
            onClick={() => update({ capacityRows: value.capacityRows.filter((_, idx) => idx !== i) })}
          >
            ×
          </button>
          {capacityProblem(row.valueText) && <span role="alert" style={{ color: "var(--danger-ink)", fontSize: 11 }}>{capacityProblem(row.valueText)}</span>}
        </div>
      ))}
      <button onClick={() => update({ capacityRows: [...value.capacityRows, { key: "", valueText: "" }] })}>
        + capacity field
      </button>

      <h4 style={{ fontSize: 12, margin: "14px 0 4px" }}>
        Constraints and preferences{" "}
        <button style={{ fontSize: 10 }} onClick={() => setShowRequirementHelp((v) => !v)}>
          {showRequirementHelp ? "Hide guide" : "Show guide"}
        </button>
      </h4>
      {showRequirementHelp && (
        <div className="guide-card compact">
          <strong>Constraints</strong> are must-haves, like "RTO under 4 hours" or
          "customer data encrypted". Missing one becomes a failing finding.{" "}
          <strong>Preferences</strong> are ranked goals, like "lower latency before
          lower cost"; give rank 1 to the most important preference.
        </div>
      )}

      <div style={{ display: "flex", gap: 10 }}>
        <div style={{ flex: 1, border: "1px solid var(--danger-line)", borderRadius: 4, padding: 6, background: "var(--danger-soft)" }}>
          <div style={{ fontSize: 11, fontWeight: 700, color: "var(--danger-ink)", marginBottom: 4 }}>
            Constraints
          </div>
          {hardReqs.map(({ r, i }) => (
            <RequirementRowEditor key={i} row={r} onChange={(patch) => updateRow(i, patch)} onRemove={() => removeRow(i)} />
          ))}
          <button onClick={() => update({ requirementRows: [...value.requirementRows, { ...emptyRequirementRow(), priority: "hard" }] })}>
            + constraint
          </button>
        </div>
        <div style={{ flex: 1, border: "1px solid var(--accent-line)", borderRadius: 4, padding: 6, background: "var(--accent-soft)" }}>
          <div style={{ fontSize: 11, fontWeight: 700, color: "var(--accent)", marginBottom: 4 }}>
            Preferences
          </div>
          {preferenceReqs.map(({ r, i }) => (
            <RequirementRowEditor key={i} row={r} onChange={(patch) => updateRow(i, patch)} onRemove={() => removeRow(i)} />
          ))}
          <button
            onClick={() =>
              update({ requirementRows: [...value.requirementRows, { ...emptyRequirementRow(), priority: "preference" }] })
            }
          >
            + preference
          </button>
        </div>
      </div>

      <h4 style={{ fontSize: 12, margin: "14px 0 4px" }}>User journeys</h4>
      <div className="guide-card compact">
        A journey is the path traffic follows, such as internet, load balancer, app,
        database. Use "Pick path on canvas" to click the nodes in order, then add
        peak traffic if you know it.
      </div>
      {value.journeyRows.length > 0 && <p className="setting-help" id="rates-help">
        <strong>Peak rate</strong> is requests per second. {RATES_ADD_UP} Leave it blank when the rate is not known.
      </p>}
      {value.journeyRows.map((row, i) => (
        <div key={i} style={{ marginBottom: 6, paddingBottom: 6, borderBottom: "1px dashed var(--line-strong)" }}>
          <div style={rowStyle}>
            <input
              style={{ ...inputStyle, flex: 1 }}
              placeholder="id"
              value={row.id}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], id: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <input
              style={{ ...inputStyle, flex: 1 }}
              placeholder="name"
              value={row.name}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], name: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <button onClick={() => update({ journeyRows: value.journeyRows.filter((_, idx) => idx !== i) })}>×</button>
          </div>
          <div style={rowStyle}>
            <input
              style={{ ...inputStyle, flex: 1, marginBottom: 4 }}
              placeholder="path (e.g. internet, lb-1, db-1)"
              value={row.pathText}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], pathText: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <button
              title='Prepend "internet" as the first hop — core.JourneyInternetSentinel, for an internet-originated journey'
              onClick={() => {
                const rows = value.journeyRows.slice();
                const hops = row.pathText.split(",").map((h) => h.trim()).filter((h) => h !== "");
                if (hops[0] !== "internet") hops.unshift("internet");
                rows[i] = { ...rows[i], pathText: hops.join(", ") };
                update({ journeyRows: rows });
              }}
              style={{ fontSize: 11, whiteSpace: "nowrap" }}
            >
              + internet start
            </button>
            {onStartPickPath &&
              onStopPickPath &&
              (pickingPathForRow === i ? (
                <button
                  onClick={onStopPickPath}
                  style={{ fontSize: 11, background: "var(--success-soft)", border: "1px solid var(--success-ink)", whiteSpace: "nowrap" }}
                >
                  Done picking
                </button>
              ) : (
                <button
                  onClick={() => onStartPickPath(i)}
                  disabled={pickingPathForRow !== null}
                  style={{ fontSize: 11, whiteSpace: "nowrap" }}
                >
                  Pick path on canvas
                </button>
              ))}
          </div>
          {splitCommaList(row.pathText).length > 1 && <details className="journey-hop-ports">
            <summary>Ports along this journey</summary>
            <p className="setting-help">Set the destination port for each hop. Leave it blank to use the journey's default port ({row.port || "not set"}).</p>
            {Array.from(new Set(splitCommaList(row.pathText).slice(1))).map((destination) => <label key={destination}>
              <span>{destination.split("|").map((id) => nodeLabels[id] ?? id).join(" / ")}</span>
              <input type="number" min={1} max={65535} aria-label={`Port to ${nodeLabels[destination] ?? destination}`} placeholder={row.port || "Default"}
                value={row.hopPorts?.[destination] ?? ""} onChange={(e) => {
                  const hopPorts = { ...row.hopPorts };
                  if (e.target.value === "") delete hopPorts[destination];
                  else hopPorts[destination] = Number(e.target.value);
                  const rows = value.journeyRows.slice();
                  rows[i] = { ...row, hopPorts };
                  update({ journeyRows: rows });
                }} />
            </label>)}
          </details>}
          {pickingPathForRow === i && (
            <p style={{ fontSize: 10, color: "var(--purple-ink)", margin: "0 0 4px" }}>
              Click canvas nodes in order to append them to this path. Click "Done
              picking" when finished.
            </p>
          )}
          <div style={rowStyle}>
            <input
              style={{ ...inputStyle, width: 70 }}
              placeholder="protocol"
              value={row.protocol}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], protocol: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <input
              style={{ ...inputStyle, width: 60 }}
              placeholder="port"
              value={row.port}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], port: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <input
              style={{ ...inputStyle, width: 70 }}
              placeholder="criticality"
              value={row.criticality}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], criticality: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <input
              style={{ ...inputStyle, width: 80 }}
              placeholder="peak_rps"
              title="Peak rate, in requests per second"
              aria-label="Peak rate, in requests per second"
              aria-describedby="rates-help"
              value={row.peakRPSText}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], peakRPSText: e.target.value };
                update({ journeyRows: rows });
              }}
            />
            <input
              style={{ ...inputStyle, width: 80 }}
              placeholder="steady_rps"
              value={row.steadyRPSText}
              onChange={(e) => {
                const rows = value.journeyRows.slice();
                rows[i] = { ...rows[i], steadyRPSText: e.target.value };
                update({ journeyRows: rows });
              }}
            />
          </div>
        </div>
      ))}
      <button onClick={() => update({ journeyRows: [...value.journeyRows, emptyJourneyRow()] })}>+ journey</button>
    </div>
  );
}

function RequirementRowEditor({
  row,
  onChange,
  onRemove,
}: {
  row: RequirementRow;
  onChange: (patch: Partial<RequirementRow>) => void;
  onRemove: () => void;
}) {
  return (
    <div style={{ marginBottom: 6, paddingBottom: 6, borderBottom: "1px dashed var(--line-strong)" }}>
      <div style={rowStyle}>
        <input
          style={{ ...inputStyle, flex: 1 }}
          placeholder="short name"
          value={row.id}
          onChange={(e) => onChange({ id: e.target.value })}
        />
        <button onClick={onRemove}>×</button>
      </div>
      <input
        style={{ ...inputStyle, marginBottom: 4 }}
        placeholder={row.priority === "hard" ? "must be true, e.g. RTO under 4h" : "goal, e.g. lowest latency"}
        value={row.value}
        onChange={(e) => onChange({ value: e.target.value })}
      />
      {row.priority === "preference" && (
        <input
          style={inputStyle}
          type="number"
          placeholder="rank, 1 = most important"
          value={row.rankText}
          onChange={(e) => onChange({ rankText: e.target.value })}
        />
      )}
    </div>
  );
}
