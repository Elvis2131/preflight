import { nodeStateLabel } from "./localRun";
import { NodeResizer, type NodeProps, type Node } from "@xyflow/react";
import type { CanvasNodeData } from "./types";
import { NODE_TYPE_LABELS } from "./goldenVocabulary";
import { containerRank } from "./containment";
import { MARK_WORDS, boxTitle } from "./boxTitle";
import { isConfigurationNode } from "./serviceConfiguration";
import { ArrowHandles } from "./ArrowHandles";
import { AwsIcon } from "./AwsIcon";
import { EndpointMark } from "./EndpointMark";
import { groupIcon, labelForService } from "./awsIcons";
import { ServiceMark } from "./ServiceMark";
import { StatusIcon } from "./StatusMark";
import { AvailabilityLine } from "./ServiceAvailabilityNote";
import { APP_LINK_STATE_LABELS, appLinkState, isLinkable } from "./appLink";
import { problemWords } from "./liveFeed";
import type { TrafficProblem } from "./liveTraffic";
import { useLivePart } from "./useLiveTraffic";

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
const SIM_STATE_WORDS: Record<string, string> = { killed: "Stopped", severed: "Cut off", cascaded: "Affected" };
function simStateStyle(simState: string | undefined) {
  switch (simState) {
    case "killed":
      return { border: "3px solid var(--danger-ink)", background: "var(--danger-soft)" };
    case "severed":
      return { border: "2px dashed var(--muted)", background: "var(--line)" };
    case "cascaded":
      return { border: "1px dashed var(--subtle)", background: "var(--surface-soft)" };
    default:
      return { border: "1px solid var(--line)", background: "var(--surface)" };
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

// A thicker border grows outwards, so that a card that has failed is as large as before: its words stay where they are, and
// nothing on the drawing has to make room for it.
function outwards(border: string, width: number) {
  const more = parseInt(border) - 1;
  return { border, width: width + 2 * more, margin: -more };
}

export function GoldenNode({ id, data, selected, isConnectable, width }: NodeProps<GoldenNodeType>) {
  const live = useLivePart(data.trafficExternal ? "internet" : id);
  const { border, background } = simStateStyle(data.simState);
  // A VPC/subnet is drawn as a container (PC-105): a translucent dashed box that fills
  // the node's own width/height, so resources can be dropped inside it.
  const rank = containerRank(data.serviceID);
  const state = data.simState && data.simState !== "normal" ? SIM_STATE_WORDS[data.simState] : undefined;
  // The state stands on the border, so that a fault moves nothing on the drawing.
  const statePill = state && <strong className="node-sim-state node-state-pill">{state}</strong>;
  const problemMark = data.problem && <span className="part-mark" role="img" aria-label={`To fix: ${data.problem}`} title={data.problem} data-testid="part-mark">!</span>;
  if (rank > 0) {
    const title = boxTitle(data, width ?? 0), mark = rank === 2 && data.subnetFact && <SubnetBadge fact={data.subnetFact} />;
    return (
      <div
        data-container={data.serviceID}
        data-service-id={data.serviceID}
        className="network-box"
        data-drop={data.dropHint && !data.dropHint.startsWith("Out of") && data.dropHint !== "Stays outside" ? "in" : data.dropHint ? "out" : undefined}
        style={{
          width: "100%",
          height: "100%",
          boxSizing: "border-box",
          borderRadius: 8,
          border: state ? border : `${rank === 1 ? 2 : 1}px ${rank === 1 ? "solid" : "dashed"} ${selected ? "var(--accent)" : rank === 1 ? "#0f766e" : "var(--muted)"}`,
          background: rank === 1 ? "rgba(20,184,166,0.04)" : "rgba(100,116,139,0.08)",
          padding: `${5 + (data.nameBelow ?? 0)}px 10px 5px`,
          fontSize: 12,
          position: "relative",
        }}
      >
        <NodeResizer isVisible={!!selected && !!data.canResizeContainer} color="var(--accent)"
          minWidth={rank === 1 ? 320 : 240} minHeight={rank === 1 ? 200 : 140}
          handleClassName="container-resize-handle" lineClassName="container-resize-line" />
        <ArrowHandles isConnectable={isConnectable} box />
        <div className="network-box-title" title={[data.label, boxTitle(data, Infinity).line].join("\n")}>
          {title.icon && <AwsIcon src={containerIcon(rank, data)!} size={18} />}
          <div className="network-box-name">{title.name}</div>
          {title.markBeside === "name" && mark}
        </div>
        <div className="network-box-title">
          <div className="network-box-line">{title.line}</div>
          {title.markBeside === "line" && mark}
        </div>
        {data.dropHint && <span className="drop-hint">{data.dropHint}</span>}
        {statePill}
        {problemMark}
        {selected && data.canResizeContainer && <span className="container-resize-hint">Drag a corner or border to resize</span>}
      </div>
    );
  }
  // A part that a service uses, put on the drawing by hand: there to be seen, and quieter than the services.
  if (isConfigurationNode({ data } as Node<CanvasNodeData>)) {
    const { endpoint } = data, kind = endpoint?.kind_name ? endpoint.kind_name.charAt(0).toUpperCase() + endpoint.kind_name.slice(1) : labelForService(data.serviceID!);
    return <div data-service-id={data.serviceID} className="part-card" data-selected={selected} title={endpoint?.says ?? data.summary?.all} style={{ ...(state && outwards(border, 180)), opacity: live.aside ? ASIDE : undefined }}>
      {statePill}
      {problemMark}
      <ArrowHandles isConnectable={isConnectable} />
      <ServiceMark serviceID={data.serviceID!} size={20} />
      <div><div className="part-card-name">{data.label}</div>
        {data.label !== kind && <div className="part-card-kind">{kind}</div>}
        {data.summary?.place && <div className="part-card-kind">{data.summary.place}</div>}
        {endpoint && <EndpointMark endpoint={endpoint} />}</div>
    </div>;
  }
  // journeyOnPath (PC-127) is a highlight ADDED via box-shadow, never a border
  // override: PC-88/89's own killed/severed/cascaded border colors are the one true
  // fault signal (see simStateStyle's own doc comment on why they must stay
  // legible) — a journey highlight must never mask that a node is also killed.
  // The ring of a card that is picked is a shadow too. A thicker border would make the card larger, and the browser would
  // measure it again in the middle of a drag.
  const ring = !state && selected, around = live.problem ? "var(--danger-ink)" : data.journeyOnPath ? "var(--purple-ink)" : undefined;
  const journeyRing = around && `0 0 0 ${ring ? 4 : 3}px ${around}`;
  const baseShadow = [ring && "0 0 0 1px var(--accent)", journeyRing ?? "0 2px 0 var(--line), 0 3px 5px rgba(24,32,51,0.04)"].filter(Boolean).join(", ");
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
        ...outwards(ring ? "1px solid var(--accent)" : border, 220),
        background: fill,
        opacity: data.trafficDimmed && !state ? 0.4 : live.aside ? ASIDE : undefined,
        boxSizing: "border-box",
        fontSize: 13,
        boxShadow: baseShadow,
        position: "relative",
      }}
    >
      <ArrowHandles isConnectable={isConnectable} />
      {problemMark}
      {data.trafficStep && <span className="traffic-node-step" aria-label={`Traffic hop ${data.trafficStep}`}>{data.trafficStep}</span>}
      {data.compact ? statePill : <div className="service-node-type">
        {NODE_TYPE_LABELS[data.nodeType]}
        {state && <strong className="node-sim-state">{state}</strong>}
      </div>}
      <div className="service-node-body" style={{ display: "flex", alignItems: "center", gap: 10 }}>
        {data.serviceID && <ServiceMark serviceID={data.serviceID} />}
        <div>
          <div style={{ fontWeight: 600, overflowWrap: "anywhere", lineHeight: 1.4 }}>{data.label}</div>
          {/* Said once when the box still has the name of its service. */}
          {data.label !== service && <div style={{ color: "var(--muted)", fontSize: 11, marginTop: 2 }}>{service}</div>}
        </div>
      </div>
      <AvailabilityLine availability={data.availability} className="on-node" />
      {data.summary && (
        <div className="node-configuration-summary" title={data.summary.all}>
          {data.summary.place && <div className="node-place">{data.summary.place}</div>}
          {data.summary.parts && <div>{data.summary.parts}</div>}
        </div>
      )}
      {/* That an app can be linked is said in the settings, not on every card. */}
      {isLinkable(data.nodeType) && data.appLink && <AppLinkBadge data={data} />}
      {/* In the place of the line that says that it runs, so that nothing on the drawing moves. */}
      {live.problem ? <LiveProblemChip problem={live.problem} /> : data.localRun && <LocalStateChip run={data.localRun} />}
      {typeof data.utilization === "number" && (
        <div className="node-load">
          <div><div style={{ width: `${Math.min(data.utilization, 1) * 100}%`, background: utilizationColor(data.utilization) }} /></div>
          {Math.round(data.utilization * 100)}% of what it can handle
        </div>
      )}
      {data.loadNote && (
        <div style={{ fontSize: 11, color: "var(--muted)", padding: "2px 12px 6px" }}>{data.loadNote}</div>
      )}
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
      : fact.visibility === "private" || fact.visibility === "isolated"
        ? { background: "var(--accent-soft)", color: "var(--accent)", border: "1px solid var(--accent-line)" }
        : { background: "var(--surface-soft)", color: "var(--muted)", border: "1px dashed var(--subtle)" };
  return (
    <span
      data-testid="subnet-badge"
      data-visibility={fact.visibility}
      title={fact.reason}
      style={{ ...style, flex: "none", padding: "0 6px", borderRadius: 8, fontSize: 11, lineHeight: "15px", fontWeight: 600 }}
    >
      {MARK_WORDS[fact.visibility]}
    </span>
  );
}

// containerIcon picks a VPC/subnet's group icon. A subnet's public/private icon follows the
// SERVER-derived classification (the same source as the badge) — a subnet whose visibility is
// unknown (no route table) gets no icon rather than a guess.
function containerIcon(rank: number, data: CanvasNodeData): string | null {
  if (rank === 1) return groupIcon("vpc");
  if (data.subnetFact?.visibility === "public") return groupIcon("publicSubnet");
  if (data.subnetFact?.visibility === "private" || data.subnetFact?.visibility === "isolated") return groupIcon("privateSubnet");
  return null;
}

// AppLinkBadge (PC-168): only a server-reported failed build is styled as a failure.
function AppLinkBadge({ data }: { data: CanvasNodeData }) {
  const state = appLinkState(data.appLink, data.appBuild);
  const color = state === "failed" ? "var(--danger-ink)" : state === "built" ? "var(--success-ink)" : "var(--muted)";
  return (
    <div data-testid="app-link-badge" data-state={state} title={data.appLink ? data.appLink.dockerfile : undefined}
      style={{ fontSize: 11, margin: "2px 12px 6px", color, fontWeight: state === "failed" ? 600 : 400 }}>
      {state === "failed" ? "⚠ " : ""}{APP_LINK_STATE_LABELS[state]}
    </div>
  );
}

// During a test, what is not on its path steps back.
const ASIDE = 0.45;

// The part that is the cause, in the server's words. All of them are in the settings of the part.
function LiveProblemChip({ problem }: { problem: TrafficProblem }) {
  return <div className="live-problem-chip" data-testid="live-problem-chip" data-kind={problem.kind} title={problem.says}><StatusIcon shape="bad" /><span>{problemWords(problem)}</span></div>;
}

// LocalStateChip (PC-173): grey while the box waits for its turn, accent while it builds, green
// once it runs locally, red when it failed, and grey again when the local AWS did not create it, or not
// all of it. The state is the server's; the title carries its words, so the colour is never the only signal.
function LocalStateChip({ run }: { run: NonNullable<CanvasNodeData["localRun"]> }) {
  const color = run.state === "failed" ? "var(--danger-ink)" : run.state === "ready" ? "var(--success-ink)" : run.state === "building" ? "var(--accent)" : "var(--subtle)";
  return (
    <div data-testid="local-state-chip" data-state={run.state} title={run.message}
      style={{ fontSize: 11, margin: "2px 12px 6px", color, fontWeight: run.state === "failed" ? 600 : 400 }}>
      {nodeStateLabel(run)}
    </div>
  );
}
