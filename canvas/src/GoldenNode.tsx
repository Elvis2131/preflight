import { NODE_STATE_LABEL } from "./localRun";
import { Handle, NodeResizer, Position, type NodeProps, type Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { NODE_TYPE_LABELS } from "./goldenVocabulary";
import { containerRank } from "./containment";
import { AwsIcon } from "./AwsIcon";
import { groupIcon, labelForService } from "./awsIcons";
import { ServiceMark } from "./ServiceMark";
import { AvailabilityLine } from "./ServiceAvailabilityNote";
import { APP_LINK_STATE_LABELS, appLinkState, isLinkable } from "./appLink";

// GoldenNode is the ONE custom node component every golden vocabulary type renders
// through — deliberately one component, not eleven. The palette restriction (PC-85's
// own first criterion) is a data/vocabulary decision, not a rendering one; giving
// each node type its own bespoke component would invite exactly the kind of
// per-service special-casing CLAUDE.md's own "giant service conditional" anti-pattern
// warns against, just moved into the canvas instead of the simulator.
export type GoldenNodeType = Node<CanvasNodeData, "golden">;

// simStateBorder/simStateBackground give the three post-simulation states (PC-88)
// visually distinct treatment: "killed" (the node the user targeted) gets a solid red
// border; "severed" (in /simulate's own severed_paths) gets greyed-out fill — this is
// the exact set PC-88's own acceptance criterion says the visual must match; "cascaded"
// (in cascade[] but not severed_paths — e.g. unreachable non-stateful infrastructure)
// gets a lighter grey, kept visually distinct so severed_paths' own boundary stays
// legible rather than blurred into a single "affected" look.
const SIM_STATE_WORDS: Record<string, string> = { killed: "Killed", severed: "Cut off", cascaded: "Affected" };
function simStateStyle(simState: string | undefined, selected: boolean | undefined) {
  switch (simState) {
    case "killed":
      return { border: "3px solid var(--danger-ink)", background: "var(--danger-soft)" };
    case "severed":
      return { border: "2px dashed var(--muted)", background: "var(--line)" };
    case "cascaded":
      return { border: "1px dashed var(--subtle)", background: "var(--surface-soft)" };
    default:
      return { border: selected ? "2px solid var(--accent)" : "1px solid var(--line)", background: "var(--surface)" };
  }
}

// utilizationColor picks a display band purely from the number /simulate already
// computed (core.ComponentLoad.Utilization) — never a threshold this app invents new
// meaning for, just a stoplight rendering of a ratio the server itself produced:
// green under 70%, amber up to 100%, red once a component is offered more load than
// its declared capacity.
function utilizationColor(utilization: number): string {
  if (utilization > 1) return "var(--danger-ink)";
  if (utilization >= 0.7) return "var(--warning-ink)";
  return "var(--success-ink)";
}

export function GoldenNode({ data, selected, isConnectable }: NodeProps<GoldenNodeType>) {
  const { border, background } = simStateStyle(data.simState, selected);
  // A VPC/subnet is drawn as a container (PC-105): a translucent dashed box that fills
  // the node's own width/height, so resources can be dropped inside it.
  const rank = containerRank(data.serviceID);
  if (rank > 0 && (!data.simState || data.simState === "normal")) {
    return (
      <div
        data-container={data.serviceID}
        data-service-id={data.serviceID}
        style={{
          width: "100%",
          height: "100%",
          boxSizing: "border-box",
          borderRadius: 8,
          border: `2px dashed ${selected ? "var(--accent)" : rank === 1 ? "#0f766e" : "var(--muted)"}`,
          background: rank === 1 ? "rgba(20,184,166,0.06)" : "rgba(100,116,139,0.08)",
          padding: "6px 10px",
          fontSize: 12,
          position: "relative",
        }}
      >
        <NodeResizer isVisible={!!selected && !!data.canResizeContainer} color={rank === 1 ? "#0f766e" : "var(--accent)"}
          minWidth={rank === 1 ? 320 : 240} minHeight={rank === 1 ? 200 : 140}
          handleClassName="container-resize-handle" lineClassName="container-resize-line" />
        <Handle type="target" position={Position.Top} isConnectable={isConnectable} />
        <div style={{ display: "flex", alignItems: "center", gap: 6 }}>
          {containerIcon(rank, data) && <AwsIcon src={containerIcon(rank, data)!} size={20} />}
          <div style={{ fontWeight: 600 }}>{data.label}</div>
        </div>
        <div style={{ color: "var(--muted)", fontSize: 11 }}>
          {rank === 1 ? "VPC" : `Subnet${data.availabilityZone ? ` · ${data.availabilityZone}` : ""}`}
          {data.cidrBlock ? ` · ${data.cidrBlock}` : ""}
        </div>
        {rank === 2 && data.subnetFact && <SubnetBadge fact={data.subnetFact} />}
        {selected && data.canResizeContainer && <span className="container-resize-hint">Drag a corner or border to resize</span>}
        <Handle type="source" position={Position.Bottom} isConnectable={isConnectable} />
      </div>
    );
  }
  // journeyOnPath (PC-127) is a highlight ADDED via box-shadow, never a border
  // override: PC-88/89's own killed/severed/cascaded border colors are the one true
  // fault signal (see simStateStyle's own doc comment on why they must stay
  // legible) — a journey highlight must never mask that a node is also killed.
  const journeyRing = data.journeyOnPath ? "0 0 0 3px var(--purple-ink)" : undefined;
  const baseShadow = journeyRing ?? "0 2px 0 var(--line), 0 3px 5px rgba(24,32,51,0.04)";
  // loadNote (PC-127): a diagonal hatch, distinct from any simState color, for a
  // component core.ComponentLoad gave no utilisation for (no declared capacity, or not
  // all of its traffic could be counted) — never silently shown as 0% utilized.
  const fill = data.loadNote && background === "var(--surface)"
    ? "repeating-linear-gradient(45deg, var(--surface-soft), var(--surface-soft) 6px, var(--surface) 6px, var(--surface) 12px)" : background;
  const service = data.serviceID ? labelForService(data.serviceID) : NODE_TYPE_LABELS[data.nodeType];
  return (
    <div
      data-service-id={data.serviceID}
      className={`service-node${data.trafficStep ? " traffic-active-node" : ""}`}
      data-traffic-step={data.trafficStep}
      style={{
        padding: "0",
        borderRadius: 10,
        border,
        background: fill,
        opacity: data.trafficDimmed && (!data.simState || data.simState === "normal") ? 0.4 : undefined,
        width: 220,
        boxSizing: "border-box",
        fontSize: 13,
        boxShadow: baseShadow,
        position: "relative",
      }}
    >
      <Handle type="target" position={Position.Top} isConnectable={isConnectable} />
      {data.trafficStep && <span className="traffic-node-step" aria-label={`Traffic hop ${data.trafficStep}`}>{data.trafficStep}</span>}
      {/* The state stands in the first line, so that a fault does not make the box taller and push it over an arrow. */}
      <div className="service-node-type">
        {NODE_TYPE_LABELS[data.nodeType]}
        {data.simState && data.simState !== "normal" && <strong className="node-sim-state">{SIM_STATE_WORDS[data.simState]}</strong>}
      </div>
      <div className="service-node-body" style={{ display: "flex", alignItems: "center", gap: 10 }}>
        {data.serviceID && <ServiceMark serviceID={data.serviceID} />}
        <div>
          <div style={{ fontWeight: 600, overflowWrap: "anywhere", lineHeight: 1.4 }}>{data.label}</div>
          {/* Said once when the box still has the name of its service. */}
          {data.label !== service && <div style={{ color: "var(--muted)", fontSize: 11, marginTop: 2 }}>{service}</div>}
        </div>
      </div>
      <AvailabilityLine availability={data.availability} className="on-node" />
      {!!data.configurationSummary?.length && (
        <div className="node-configuration-summary" title="Edit these settings in the service inspector">{data.configurationSummary.join(" · ")}</div>
      )}
      {/* "No app linked" is an offer, so it shows only where an app can be linked. */}
      {isLinkable(data.nodeType) && (isConnectable || data.appLink) && <AppLinkBadge data={data} />}
      {data.localRun && <LocalStateChip run={data.localRun} />}
      {typeof data.utilization === "number" && (
        <div className="node-load">
          <div><div style={{ width: `${Math.min(data.utilization, 1) * 100}%`, background: utilizationColor(data.utilization) }} /></div>
          {Math.round(data.utilization * 100)}% of what it can handle
        </div>
      )}
      {data.loadNote && (
        <div style={{ fontSize: 11, color: "var(--muted)", padding: "2px 12px 6px" }}>{data.loadNote}</div>
      )}
      <Handle type="source" position={Position.Bottom} isConnectable={isConnectable} />
      {data.trafficExternal && <Handle type="source" position={Position.Right} isConnectable={isConnectable} id="dns-query" />}
      {data.serviceID === "aws_route53_record" && <Handle type="target" position={Position.Left} isConnectable={isConnectable} id="dns-query" />}
    </div>
  );
}

// SubnetBadge (PC-105) shows a subnet's public/private classification. It is a DERIVED badge:
// the server decides it from the subnet's route table (a route to an internet gateway makes
// it public — AWS's own definition) and sends the answer; nothing is authored or computed
// here. "public or private?" means the subnet has no resolvable route table — never shown as
// private.
function SubnetBadge({ fact }: { fact: NonNullable<CanvasNodeData["subnetFact"]> }) {
  const style =
    fact.visibility === "public"
      ? { background: "var(--success-soft)", color: "var(--success-ink)", border: "1px solid var(--success-ink)" }
      : fact.visibility === "private"
        ? { background: "var(--accent-soft)", color: "var(--accent)", border: "1px solid var(--accent-line)" }
        : { background: "var(--surface-soft)", color: "var(--muted)", border: "1px dashed var(--subtle)" };
  return (
    <span
      data-testid="subnet-badge"
      data-visibility={fact.visibility}
      title={fact.reason}
      // Top-right of the subnet: the resources drawn inside sit under the header on the left,
      // and a badge in the flow of the text would be covered by them.
      style={{ ...style, position: "absolute", top: 6, right: 8, padding: "0 6px", borderRadius: 8, fontSize: 11, fontWeight: 600 }}
    >
      {fact.visibility === "not_assessable" ? "public or private?" : fact.visibility}
    </span>
  );
}

// containerIcon picks a VPC/subnet's group icon. A subnet's public/private icon follows the
// SERVER-derived classification (the same source as the badge) — a subnet whose visibility is
// unknown (no route table) gets no icon rather than a guess.
function containerIcon(rank: number, data: CanvasNodeData): string | null {
  if (rank === 1) return groupIcon("vpc");
  if (data.subnetFact?.visibility === "public") return groupIcon("publicSubnet");
  if (data.subnetFact?.visibility === "private") return groupIcon("privateSubnet");
  return null;
}

// AppLinkBadge (PC-168): "No app attached" is a quiet neutral note, never an error colour;
// only a server-reported failed build is styled as a failure.
function AppLinkBadge({ data }: { data: CanvasNodeData }) {
  const state = appLinkState(data.appLink, data.appBuild);
  const color = state === "failed" ? "var(--danger-ink)" : state === "built" ? "var(--success-ink)" : state === "unlinked" ? "var(--subtle)" : "var(--muted)";
  return (
    <div data-testid="app-link-badge" data-state={state} title={data.appLink ? data.appLink.dockerfile : undefined}
      style={{ fontSize: 11, margin: "2px 12px 6px", color, fontWeight: state === "failed" ? 600 : 400 }}>
      {state === "failed" ? "⚠ " : ""}{APP_LINK_STATE_LABELS[state]}
    </div>
  );
}

// LocalStateChip (PC-173): grey while the box waits for its turn, accent while it builds, green
// once it runs locally, red when it failed. The state is the server's; the title carries its
// words, so the colour is never the only signal.
function LocalStateChip({ run }: { run: NonNullable<CanvasNodeData["localRun"]> }) {
  const color = run.state === "failed" ? "var(--danger-ink)" : run.state === "ready" ? "var(--success-ink)" : run.state === "building" ? "var(--accent)" : "var(--subtle)";
  return (
    <div data-testid="local-state-chip" data-state={run.state} title={run.message}
      style={{ fontSize: 11, margin: "2px 12px 6px", color, fontWeight: run.state === "failed" ? 600 : 400 }}>
      {NODE_STATE_LABEL[run.state]}
    </div>
  );
}
