import { Fragment, memo, useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import {
  ReactFlow,
  ReactFlowProvider,
  Background,
  Controls,
  MarkerType,
  addEdge,
  useNodesState,
  useEdgesState,
  useReactFlow,
  type Connection,
  type Edge,
  type Node,
  type NodeMouseHandler,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import "./placement.css";

import {
  NODE_TYPES,
  NODE_TYPE_LABELS,
  type NodeType,
} from "./goldenVocabulary";
import type { CanvasNodeData, CanvasEdgeData, CanvasSecurityGroupRule, CanvasRoute, CanvasNACLRule } from "./types";
import { serialize } from "./serialize";
import { flushSync } from "react-dom";
import { TemplateConfirmation } from "./TemplateConfirmation";
import { OpenDesignDialog } from "./OpenDesignDialog";
import { readSavedDesign, savedDesignText } from "./savedDesign";
import { ConnectionPicker, type CardAnchor } from "./ConnectionPicker";
import { ConnectionCounts } from "./ConnectionCounts";
import { arrowMark, countMarks } from "./connectionAnswers";
import { sticksOut, withRoutes } from "./drawnArrows";
import { keeper } from "./steady";
import { ArrowPreview, DotSize } from "./ArrowHandles";
import { arrowLabel, saysMore, type ArrowMeaning } from "./connectionChoices";
import { NotTested, type WarningToAccept } from "./warningAcceptance";
import { useConnectionAnswers } from "./useConnectionAnswers";
import { useServiceCatalog } from "./useServiceCatalog";
import { ThemeToggle } from "./ThemeToggle";
import { SettingsPanel } from "./SettingsPanel";
import { LocalRunPanel } from "./LocalRunPanel";
import { CodeAnalysisPanel } from "./CodeAnalysisPanel";
import { LiveJourneysSection } from "./LiveJourneysSection";
import { FaultTester } from "./FaultTester";
import { ExportRepoDialog } from "./ExportRepoDialog";
import { LoadTester } from "./LoadTester";
import { runLiveJourneys, type LiveJourney, type LiveRequest } from "./api";
import { cancelLocalRun, getLocalView, stopLocalRun, streamLocalView, submitLocalDesign, type LocalView } from "./api";
import { finishedTransition } from "./localRun";
import { GoldenNode } from "./GoldenNode";
import { Inspector } from "./Inspector";
import { CONTAINER_SIZE, containerRank, overlaps, rectOf } from "./containment";
import { arrange, openView, saveNetworkChoice, savedNetworkChoice, switchView } from "./arrange";
import { arrowWords, boxParts, dropsInWords, isRelation, placeInto, placeOf, relationShown, summaryOf, takes } from "./placement";
import { RelationEdge } from "./RelationEdge";
import { PAD, TITLE } from "./boxRoom";
import { usePlacing } from "./usePlacing";
import { templateToCanvasState } from "./templateLoader";
import { MODES, canvasHint, capabilities, type Mode } from "./modes";
import { AnalyzeView } from "./analyze/AnalyzeView";
import { CodePrivacyPanel } from "./CodePrivacyPanel";
import { listTemplates, getTemplate, simulateFaults, evaluateScenarios, type TemplateMeta, type Fault, type ScenarioResult } from "./api";
import { FailureLab } from "./FailureLab";
import { labelForService } from "./awsIcons";
import { ServiceMark } from "./ServiceMark";
import { LocalCoverageBadge } from "./LocalCoverageBadge";
import { connectionsUnchecked, type AWSServiceCatalogEntry } from "./awsCatalog";
import { bestFirst, fitOf, libraryOrder, matchesSearch } from "./serviceLibrary";
import { AvailabilityLine } from "./ServiceAvailabilityNote";
import { LibraryCoverage, LibraryHint } from "./LibraryCoverage";
import { killedTargets } from "./faultBuilder";
import { APIError, deriveCanvas, type Template } from "./api";
import { acceptRisk, withdrawRisk, assessCanvas, simulateNodeLoss, describeSimError, findFlowPaths, checkFlow, type FlowPath, type JourneyFlowResult, type CheckedConnection, type MissingSetting, type SimulateResponse } from "./api";
import { stateValue, type StatedSettings } from "./statedSettings";
import { ReportView } from "./ReportView";
import { WorkloadForm, buildWorkload, emptyWorkloadFormValue, workloadToFormValue } from "./WorkloadForm";
import { drawnServices, forgetServices, inFormWords, namesOf, onDrawing, refusedField, withStatedPort, type WorkloadField, type WorkloadFormValue } from "./workloadModel";
import { useWorkloadPanel } from "./useWorkloadPanel";
import { InspectorCapacity } from "./ServiceCapacity";
import { JourneyPanel } from "./JourneyPanel";
import { TestResults } from "./TestResults";
import { TestedEdge, withAnswers } from "./TestedEdge";
import { MoreMenu } from "./MoreMenu";
import { WorkspaceSteps } from "./WorkspaceSteps";
import { useDesignTest } from "./useDesignTest";
import { useFocusAfter } from "./useFocusAfter";
import { drawingRefusal } from "./refusedDrawing";
import { withAccepted, worstFirst } from "./designTest";
import { TrafficEdge } from "./TrafficEdge";
import { TrafficPlayer } from "./TrafficPlayer";
import { FlowTracePanel } from "./FlowTracePanel";
import type { DeclaredJourney, Workload } from "./workloadTypes";
import { FLOW_CHECK_JOURNEY_ID, flowNodeOptions, replayPath } from "./flowTrace";
import { SimulationStatus } from "./SimulationStatus";
import { DESIGN_CHANGED, drawingNames, faultHeadline, namesKept, loadNote } from "./simulationLabels";
import { useTrafficPlayback } from "./useTrafficPlayback";
import { dnsLookupForJourney, trafficHopKey } from "./trafficPlayback";
import { attachedResources, isConfigurationNode, outsideIn, replaceAttachment, visibleServiceNodes, type ConfigurationSpec } from "./serviceConfiguration";

const nodeTypes = { golden: memo(GoldenNode) };
const edgeTypes = { traffic: memo(TrafficEdge), tested: memo(TestedEdge), relation: memo(RelationEdge) };
const sameCards = keeper<Node<CanvasNodeData>>(), sameArrows = keeper<Edge<CanvasEdgeData>>();
const DELETE_KEYS = ["Backspace", "Delete"];

let nextID = 1;
// A design that was opened has ids of its own, and those are never given out again.
function freshID(prefix: string, taken: { id: string }[]): string {
  let id: string;
  do id = `${prefix}-${nextID++}`; while (taken.some((t) => t.id === id));
  return id;
}

// The design as every result is keyed on it: the drawing and the workload that go to the server.
const designKey = (nodes: Node<CanvasNodeData>[], edges: Edge<CanvasEdgeData>[], workload: WorkloadFormValue) =>
  JSON.stringify([serialize(nodes, edges), buildWorkload(onDrawing(workload, namesOf(drawnServices(nodes))))]);

const inTextField = (target: EventTarget | null) => target instanceof Element && !!target.closest("input, select, textarea, [contenteditable]");

const SMALL_WINDOW = window.matchMedia("(max-width: 900px)");
const onWindowSize = (changed: () => void) => { SMALL_WINDOW.addEventListener("change", changed); return () => SMALL_WINDOW.removeEventListener("change", changed); };
const useSmallWindow = () => useSyncExternalStore(onWindowSize, () => SMALL_WINDOW.matches);

// A file on this computer. The name is only a name: a browser takes no folders from it.
function saveDesign(name: string, text: string) {
  const link = document.createElement("a");
  link.href = URL.createObjectURL(new Blob([text], { type: "application/json" }));
  link.download = `${name.trim().replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "").toLowerCase() || "design"}.preflight.json`;
  link.click();
  URL.revokeObjectURL(link.href);
}

// Room for the hint above the drawing and the count line below it, so that neither lies over a service or an arrow, and
// clear of the view buttons, also when that line takes two rows.
const VIEW_PADDING = { left: 24, right: 24, top: 72, bottom: 118 };
// An arrow or its words beside the last service are part of the drawing too, and get their room.
const roomAround = (more = { left: 0, right: 0, top: 0, bottom: 0 }) => {
  const at = (side: keyof typeof VIEW_PADDING) => `${VIEW_PADDING[side] + more[side]}px` as const;
  return { left: at("left"), right: at("right"), top: at("top"), bottom: at("bottom") };
};

// Core types organise the library; only services can be placed. The directory
// supplies design choices while the backend registry supplies actual model coverage.
const librarySearch = () => document.querySelector<HTMLInputElement>('[data-testid="library-search"]');

function Palette({ children, hidden, onPlace, onDrag }: { children: React.ReactNode; hidden: boolean; onPlace: (nodeType: NodeType, serviceID: string) => void;
  onDrag: (service: { nodeType: NodeType; serviceID: string } | null) => void }) {
  const { entries: services, coverage, status, retry } = useServiceCatalog();
  const [query, setQuery] = useState("");

  const onDragStart = (event: React.DragEvent, nodeType: NodeType, serviceID: string) => {
    event.dataTransfer.setData("application/preflight-node-type", nodeType);
    event.dataTransfer.setData("application/preflight-service-id", serviceID);
    event.dataTransfer.effectAllowed = "move";
    // The browser does not say what is dragged until it is dropped.
    onDrag({ nodeType, serviceID });
  };

  const sortedServices = libraryOrder(services);
  const normalizedQuery = query.trim().toLowerCase();
  const componentGroups = NODE_TYPES.map((nt) => {
    const coreMatches = NODE_TYPE_LABELS[nt].toLowerCase().includes(normalizedQuery);
    const groupServices = sortedServices.filter((svc) => svc.node_type === nt);
    const services = bestFirst(groupServices.filter((svc) => matchesSearch(svc, normalizedQuery)), normalizedQuery);
    return { nodeType: nt, coreMatches, services, fit: services.length ? fitOf(services[0], normalizedQuery) : 9 };
  }).filter((g) => !normalizedQuery || g.coreMatches || g.services.length > 0);
  if (normalizedQuery) componentGroups.sort((a, b) => a.fit - b.fit);

  return (
    <aside className="workspace-panel service-library" hidden={hidden} aria-label="AWS service library" onDragEnd={() => onDrag(null)}>
      <div className="library-title"><h2>Service library</h2></div>
      {children}
      <h3 className="library-provider"><span className="provider-dot" />AWS services</h3>
      <LibraryCoverage coverage={coverage} status={status} onRetry={retry} />
      <p className="library-drag-hint">Drag a service onto the canvas to add it, or press Enter on it.</p>
      <input
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="Search AWS services…"
        aria-label="Search AWS services"
        data-testid="library-search"
        style={{ width: "100%", boxSizing: "border-box", padding: "8px 10px", marginBottom: 16, border: "1px solid var(--line)", borderRadius: 8, background: "var(--surface-soft)" }}
      />
      <LibraryHint query={normalizedQuery} />
      <div data-testid="service-palette">
        {componentGroups.map((group) => (
          <ComponentServiceGroup
            key={group.nodeType}
            nodeType={group.nodeType}
            services={group.services}
            searching={!!normalizedQuery}
            onDragStart={onDragStart}
            onPlace={onPlace}
          />
        ))}
      </div>
      {componentGroups.length === 0 && <div style={{ color: "var(--subtle)", fontSize: 11, padding: "4px 0 12px" }}>No service matches.</div>}
    </aside>
  );
}

function ComponentServiceGroup({
  nodeType,
  services,
  searching,
  onDragStart,
  onPlace,
}: {
  nodeType: NodeType;
  services: AWSServiceCatalogEntry[];
  searching: boolean;
  onDragStart: (e: React.DragEvent, nodeType: NodeType, serviceID: string) => void;
  onPlace: (nodeType: NodeType, serviceID: string) => void;
}) {
  const serviceCards = (items: AWSServiceCatalogEntry[]) => items.map((svc) => (<Fragment key={svc.resource_type}>
    <div
      draggable
      onDragStart={(e) => onDragStart(e, svc.node_type as NodeType, svc.resource_type)}
      className="library-service row-action"
      data-service={svc.resource_type}
      tabIndex={0}
      role="button"
      aria-describedby={svc.availability && `availability-${svc.resource_type}`}
      onKeyDown={(e) => { if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onPlace(svc.node_type as NodeType, svc.resource_type); } }}
      title={`${labelForService(svc.resource_type)} · Drag to place${svc.capability_level === "UNMODELED" ? " · Service-specific checks not available yet" : ""}`}
    >
      <ServiceMark serviceID={svc.resource_type} size={22} />
      <span>{labelForService(svc.resource_type)}</span>
      <LocalCoverageBadge coverage={svc.local_coverage} compact />
      {connectionsUnchecked(svc) && <small className="library-unchecked">Connections not checked yet</small>}
    </div>
    {/* Under the card and not in it: a link cannot stand inside something that is pressed as a whole. */}
    <AvailabilityLine availability={svc.availability} id={`availability-${svc.resource_type}`} className="in-library" />
  </Fragment>));
  const supportingGroups = Array.from(new Set(services.map((svc) => svc.category ?? "Other services"))).sort();
  return (
    <details key={`${nodeType}-${searching}`} open={searching} className="palette-component-group" data-group={nodeType}>
      <summary
        draggable={false}
        className="palette-group-heading row-action"
        data-component={nodeType}
      >
        <span>{NODE_TYPE_LABELS[nodeType]}</span>
        <span className="palette-count">{services.length}</span>
      </summary>
      {services.length > 0 && (
        <div className="palette-service-list">
          {nodeType === "external_dependency" ? supportingGroups.map((category) => (
            <details key={`${category}-${searching}`} open={searching} className="palette-supporting-group">
              <summary title={category}>{category}</summary>
              {serviceCards(services.filter((svc) => (svc.category ?? "Other services") === category))}
            </details>
          )) : serviceCards(services)}
        </div>
      )}
    </details>
  );
}

// The words React Flow says for the drawing and its buttons.
const READ_ONLY_LABELS = {
  "controls.ariaLabel": "View", "controls.zoomIn.ariaLabel": "Zoom in", "controls.zoomOut.ariaLabel": "Zoom out",
  "controls.fitView.ariaLabel": "Show the whole design", "controls.interactive.ariaLabel": "Lock or unlock the drawing",
  "node.a11yDescription.default": "Press Enter to select this service.", "node.a11yDescription.keyboardDisabled": "Press Enter to select this service.",
  "edge.a11yDescription.default": "Press Enter to open the answer for this arrow.",
};
const DRAWING_LABELS = {
  ...READ_ONLY_LABELS,
  "node.a11yDescription.keyboardDisabled": "Press Enter to open its settings. The arrow keys then move it, and Delete removes it.",
  "edge.a11yDescription.default": "Press Enter to open this connection.",
};

function CanvasInner() {
  const [nodes, setNodes] = useNodesState<Node<CanvasNodeData>>([]);
  const [edges, setEdges, onEdgesChange] = useEdgesState<Edge<CanvasEdgeData>>([]);
  const [connectionPicker, setConnectionPicker] = useState<{
    connection: Connection; edgeID?: string; newID?: string; anchor: CardAnchor;
  } | null>(null);
  const [showJSON, setShowJSON] = useState(false);
  const [layoutVersion, setLayoutVersion] = useState(0);
  // Whether the VPCs and subnets are on the drawing. It is a view: the design is the same with and without.
  const [network, setNetwork] = useState(() => savedNetworkChoice() ?? true);
  const wrapperRef = useRef<HTMLDivElement>(null);
  const { screenToFlowPosition, fitView, getZoom, getViewport, setViewport } = useReactFlow();

  // PC-88: click a node, kill it, see what /simulate says breaks. sessionID is
  // generated once per page load — one canvas session per browser tab, good enough
  // for this ticket's own scope (no persistence, no multi-tab story exists yet).
  const sessionIDRef = useRef(crypto.randomUUID());
  const [showLibrary, setShowLibrary] = useState(() => window.innerWidth > 640);
  // mode (PC-104): one workspace, five modes (Design / Simulate / Failure Lab / Analyze /
  // Report). Authoring is Design's alone (modes.ts encodes who may do what); the others
  // only read what the server computed. Every mode shares THIS component's state — the
  // canvas, the workload form, the session id and latestVersion below — so switching
  // modes can never lose the design or which session/version is being looked at.
  const [mode, setMode] = useState<Mode>("design");
  const [showSettings, setShowSettings] = useState(false);
  // PC-173: the local environment. The view is the server's projection of the run; this holds
  // nothing but the latest copy of it and whether the panel is open.
  const [localOpen, setLocalOpen] = useState(false);
  const [localView, setLocalView] = useState<LocalView | null>(null);
  const [localError, setLocalError] = useState<string | null>(null);
  const [localToast, setLocalToast] = useState<string | null>(null);
  const localActive = localView?.active ?? false;
  const [showExport, setShowExport] = useState(false);
  const [showOpen, setShowOpen] = useState(false);
  const [liveReport, setLiveReport] = useState<{ inputKey: string; journeys: LiveJourney[] } | null>(null);
  const [liveBusy, setLiveBusy] = useState(false);
  const [liveError, setLiveError] = useState<string | null>(null);
  const localPrevStatus = useRef<string | undefined>(undefined);
  const localSubmittedKey = useRef<string | null>(null);
  const caps = capabilities(mode);
  const { workloadForm, setWorkloadForm, replaceWorkload, showWorkloadForm, setShowWorkloadForm, openWorkload: openWorkloadAt, services, pickingPath, pickStep, pickedSteps, formProps: workloadFormProps } =
    useWorkloadPanel(nodes, caps.canEditDesign);
  // latestVersion is the newest version this session has stored (set whenever a mode
  // assesses the current design); null until something has been assessed.
  const [latestVersion, setLatestVersion] = useState<number | null>(null);
  // The design the latest version was made from. A warning is accepted for it, and one path is checked in it.
  const testedRef = useRef<{ key: string; version: number } | null>(null);
  const [selectedNodeID, setSelectedNodeID] = useState<string | null>(null);
  const [focusedID, setFocusedID] = useState<string | null>(null);
  const inspectorOpen = selectedNodeID !== null && caps.showsAuthoringPanels;
  // A small window has no room for the library next to an open panel.
  const smallWindow = useSmallWindow();
  const libraryShown = showLibrary && !(smallWindow && (inspectorOpen || showWorkloadForm));
  const [simBusy, setSimBusy] = useState(false);
  const [simError, setSimError] = useState<string | null>(null);
  const [simSummary, setSimSummary] = useState<SimulateResponse | null>(null);
  const [simInputKey, setSimInputKey] = useState<string | null>(null);
  // "Test design": the server's answers for every connection and path. simSummary is only what a fault did.
  const { test, failed: testFailed, busy: testBusy, run: runTest, drop: dropTest } = useDesignTest(sessionIDRef.current);
  useFocusAfter(testBusy || simBusy);
  const { entries: catalogEntries } = useServiceCatalog();
  const outside = useMemo(() => outsideIn(catalogEntries), [catalogEntries]);
  // The arrow whose answer is open in the results.
  const [resultEdgeID, setResultEdgeID] = useState<string | null>(null);
  // Somebody picked it, so it is brought into view. The one a test opens by itself leaves the headline in view.
  const [resultPicked, setResultPicked] = useState(false);
  const [scenarioResults, setScenarioResults] = useState<{ inputKey: string; version: number; results: ScenarioResult[] } | null>(null);
  const [trafficEnabled, setTrafficEnabled] = useState(false);
  // "Check one path": a path the user picked on the spot. UI state only; the path and the verdict come from the
  // server, and nothing here is saved to the workload. inputKey ties it to the design it was checked against.
  const [flowOpen, setFlowOpen] = useState(false);
  const flowButtonRef = useRef<HTMLButtonElement>(null);
  const [flowCheck, setFlowCheck] = useState<{ inputKey: string; journey: DeclaredJourney; flow: JourneyFlowResult } | null>(null);
  // Counts replaced designs. The trace panel is keyed on it, so a new design starts with an empty panel. A test
  // reads the ref when it starts: an answer that arrives after its design was replaced is dropped.
  const [designCount, setDesignCount] = useState(0);
  const designRef = useRef(0);
  // selectedJourneyID (PC-127): which declared journey the JourneyPanel/canvas
  // highlight currently reflects — independent of selectedNodeID (killing a node and
  // inspecting a journey's flow are separate concerns).
  const [selectedJourneyID, setSelectedJourneyID] = useState<string | null>(null);
  const simulationInputKey = JSON.stringify([serialize(nodes, edges), buildWorkload(workloadForm)]);
  // The last thing that removed or moved work, and the design before it. It is offered back until the design changes
  // again. Without a design before, there is only something to say. inView: what was undone is on the screen already.
  const [removed, setRemoved] = useState<{ what: string; key: string; before: { nodes: typeof nodes; edges: typeof edges; workload: WorkloadFormValue; template: TemplateMeta | null; network: boolean } | null; inView?: boolean } | null>(null);
  const undoOffer = removed?.key === simulationInputKey && caps.canEditDesign ? removed : null;
  // A result belongs to the design it was made on. For any other design it is out of date and is not shown.
  const currentTest = test?.inputKey === simulationInputKey ? test : null;
  const currentSimulation = simInputKey === simulationInputKey ? simSummary : null;
  const simulationStale = simSummary !== null && currentSimulation === null;
  const testStale = test !== null && currentTest === null || testFailed !== null && testFailed.inputKey !== simulationInputKey;
  // Traffic as the mode on screen shows it: after a fault in the Failure Lab, else as the design was tested.
  const inFailureLab = caps.canInjectFaults;
  const simulationShown = (inFailureLab ? currentSimulation : null) ?? currentTest?.simulation ?? null;
  const flowsShown = inFailureLab ? simulationShown?.flow_detail : currentTest?.result.journeys;
  const checkedFlow = selectedJourneyID === FLOW_CHECK_JOURNEY_ID && flowCheck?.inputKey === simulationInputKey ? flowCheck : null;
  const selectedFlow = checkedFlow?.flow ?? flowsShown?.find((f) => f.JourneyID === selectedJourneyID) ?? null;
  // The services of the path that is being played, or "" for the whole design.
  const playedServices = (() => {
    const hops = trafficEnabled && caps.showsJourneyPanel ? selectedFlow?.Hops : undefined;
    if (!hops?.length) return "";
    const [canvas, workload] = JSON.parse(simulationInputKey);
    const dns = dnsLookupForJourney(canvas.nodes, selectedJourneyID === FLOW_CHECK_JOURNEY_ID ? flowCheck?.journey : workload.journeys?.find((j: { id: string }) => j.id === selectedJourneyID));
    return JSON.stringify([...new Set([...hops.flatMap((h) => [h.From, h.To]), ...(dns ? [dns.To] : [])])].filter(Boolean));
  })();
  // An open connection card stands beside its arrow, also after the view has moved.
  const besideArrow = useCallback(({ source, target }: { source: string; target: string }, point?: { x: number; y: number }): CardAnchor => {
    const [from, to] = [source, target].map((id) => wrapperRef.current?.querySelector(`.react-flow__node[data-id="${CSS.escape(id)}"]`)?.getBoundingClientRect());
    if (!from || !to) return point ?? { x: window.innerWidth / 2, y: window.innerHeight / 2 };
    return { x: to.right, y: to.top, ...point, left: Math.min(from.left, to.left), right: Math.max(from.right, to.right) };
  }, []);
  const roomRef = useRef(roomAround());
  // The canvas shows the whole design until somebody zooms or moves the view. From then on the view is theirs.
  const ownView = useRef(false);
  const fitCanvas = useCallback(async () => {
    ownView.current = false;
    await fitView({ nodes: playedServices ? (JSON.parse(playedServices) as string[]).map((id) => ({ id: id === "internet" ? "traffic-display:internet" : id })) : undefined,
      padding: roomRef.current, maxZoom: 1, duration: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 250 });
    setConnectionPicker((open) => open && { ...open, anchor: besideArrow(open.connection) });
  }, [fitView, playedServices, besideArrow]);

  // Brings the service the settings are about in sight, by the shortest way, when a part of it is not. Somebody's own
  // view keeps its zoom. The view of the whole design goes on showing all of it.
  const showSelected = useCallback(async () => {
    const stage = wrapperRef.current?.getBoundingClientRect(), at = wrapperRef.current?.querySelector(".react-flow__node.selected")?.getBoundingClientRect();
    if (!stage || !at) return;
    const over = (room: typeof VIEW_PADDING) => ({ x: Math.max(stage.left + room.left - at.left, Math.min(0, stage.right - room.right - at.right)), y: Math.max(stage.top + room.top - at.top, Math.min(0, stage.bottom - room.bottom - at.bottom)) });
    const cut = over({ left: 0, right: 0, top: 44, bottom: 44 });
    if (!cut.x && !cut.y) return;
    if (!ownView.current) return fitCanvas();
    const by = over(VIEW_PADDING), { x, y, zoom } = getViewport();
    await setViewport({ x: x + by.x, y: y + by.y, zoom }, { duration: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 250 });
  }, [fitCanvas, getViewport, setViewport]);

  // A panel that opens or a window that changes size moves the drawing only when that shows more of it. A service
  // that was just dropped stays where it was put.
  const fitIfCut = useCallback(async () => {
    if (ownView.current) return inspectorOpen ? showSelected() : undefined;
    const stage = wrapperRef.current?.getBoundingClientRect();
    const boxes = [...wrapperRef.current?.querySelectorAll(".react-flow__node, .react-flow__edge-path, .arrow-words > *") ?? []].map((n) => n.getBoundingClientRect());
    const whole = !!stage && getZoom() >= 1 && boxes.every((b) => b.left >= stage.left && b.right <= stage.right && b.top >= stage.top && b.bottom <= stage.bottom - 40);
    if (!whole) await fitCanvas();
  }, [fitCanvas, getZoom, inspectorOpen, showSelected]);

  // Fit after measuring a changed layout. Selecting a different service or editing a field does not disturb the
  // current viewport.
  const fitted = useRef({ layoutVersion, mode, fitCanvas });
  useEffect(() => {
    let secondFrame = 0;
    const before = fitted.current, fit = before.layoutVersion !== layoutVersion || before.mode !== mode || before.fitCanvas !== fitCanvas ? fitCanvas : fitIfCut;
    const firstFrame = requestAnimationFrame(() => {
      secondFrame = requestAnimationFrame(() => { fitted.current = { layoutVersion, mode, fitCanvas }; void fit(); });
    });
    return () => { cancelAnimationFrame(firstFrame); cancelAnimationFrame(secondFrame); };
  }, [layoutVersion, fitCanvas, fitIfCut, inspectorOpen, showWorkloadForm, mode]);

  // What was just added can have gone aside to make room, out of sight.
  const [added, setAdded] = useState(0);
  useEffect(() => {
    if (!added) return;
    let frame = requestAnimationFrame(() => { frame = requestAnimationFrame(() => void showSelected()); });
    return () => cancelAnimationFrame(frame);
  }, [added, showSelected]);

  useEffect(() => {
    const stage = wrapperRef.current;
    if (!stage) return;
    let frame = 0;
    const observer = new ResizeObserver(() => {
      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => void fitIfCut());
    });
    observer.observe(stage);
    // The line under the drawing takes more rows in a narrow window. The zoom buttons stand above it.
    const line = stage.querySelector<HTMLElement>(".toolbar-context-row");
    const lineObserver = new ResizeObserver(() => stage.style.setProperty("--canvas-line", `${line?.offsetHeight ?? 0}px`));
    if (line) lineObserver.observe(line);
    return () => { observer.disconnect(); lineObserver.disconnect(); cancelAnimationFrame(frame); };
  }, [fitIfCut, mode]);

  const onNodeClick = useCallback<NodeMouseHandler>(
    (_event, node) => {
      if (node.data.trafficExternal) return;
      if (pickStep(node.id)) return;
      setSelectedNodeID(node.id);
      if (caps.showsAuthoringPanels) setShowWorkloadForm(false);
    },
    [pickStep, setShowWorkloadForm, caps.showsAuthoringPanels],
  );

  // STEP_DELAY_MS (PC-89) is a fixed UI pacing interval between reveal steps — purely
  // a legibility choice for how fast the animation advances on screen. It is NOT a
  // modeled propagation time: /simulate computes no duration, rate, or velocity for
  // failure propagation anywhere (Layer 2/3 remain P2 per PRD §5.5's own demotion,
  // undisturbed by this ticket — reviewed explicitly against that reasoning, not just
  // for visual polish, per this ticket's own third acceptance criterion). The UI only
  // ever displays a step COUNT ("step 2 of 4" — see animStep below), never a time,
  // duration, or rate, so nothing here implies a measured or simulated value the
  // engine never computed.
  const STEP_DELAY_MS = 500;
  const animationTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [animStep, setAnimStep] = useState<{ index: number; total: number } | null>(null);

  const stopAnimation = useCallback(() => {
    if (animationTimerRef.current !== null) {
      clearTimeout(animationTimerRef.current);
      animationTimerRef.current = null;
    }
    setAnimStep(null);
  }, []);

  useEffect(() => stopAnimation, [stopAnimation]);

  // Templates (PC-108): a reference architecture loads into the SAME node/edge/workload
  // state a hand-drawn design lives in. Nothing here assesses anything — the architect
  // runs the ordinary assessment afterwards, through the ordinary canvas pipeline.
  const [templateList, setTemplateList] = useState<TemplateMeta[]>([]);
  const [templateError, setTemplateError] = useState<string | null>(null);
  const [templateListError, setTemplateListError] = useState<string | null>(null);
  const [templatesFetching, setTemplatesFetching] = useState(true);
  const [templateLoading, setTemplateLoading] = useState(false);
  const [pendingTemplate, setPendingTemplate] = useState<TemplateMeta | null>(null);
  const [templateRetry, setTemplateRetry] = useState(0);
  const [loadedTemplate, setLoadedTemplate] = useState<TemplateMeta | null>(null);
  useEffect(() => {
    let cancelled = false;
    listTemplates()
      .then((l) => { if (!cancelled) setTemplateList(l); })
      .catch((error) => { if (!cancelled) setTemplateListError(error instanceof Error ? error.message : "Could not load templates."); })
      .finally(() => { if (!cancelled) setTemplatesFetching(false); });
    return () => {
      cancelled = true;
    };
  }, [templateRetry]);

  // A workload value the server refused, by the name of its field.
  const refusalInWords = useCallback((message: string) => inFormWords(message, workloadForm, namesOf(services)), [workloadForm, services]);

  const clearSimulation = useCallback(() => {
    stopAnimation();
    setNodes((nds) =>
      nds.map((n) => ({ ...n, data: { ...n.data, simState: undefined } })),
    );
    setEdges((eds) =>
      eds.map((e) => ({ ...e, data: { ...e.data!, severed: undefined } })),
    );
    setSimSummary(null);
    setSimInputKey(null);
    setTrafficEnabled(false);
    setSimError(null);
  }, [setNodes, setEdges, stopAnimation]);

  // T5: a result belongs to the design it was run on. Replacing the whole design drops every result with it.
  // (An edit keeps them, marked out of date: see currentSimulation.)
  const dropResults = useCallback(() => {
    clearSimulation();
    dropTest();
    setResultEdgeID(null);
    setConnectionPicker(null);
    setFlowCheck(null);
    testedRef.current = null;
    setScenarioResults(null);
    setLiveReport(null);
    setLiveError(null);
    setLatestVersion(null);
    designRef.current += 1;
    setDesignCount(designRef.current);
  }, [clearSimulation, dropTest]);

  // Every assessment of the design on screen goes through here. A version made for a design that has been
  // replaced meanwhile never becomes the new design's latest version.
  const assessDesign = useCallback(async (doc: ReturnType<typeof serialize>, workload: ReturnType<typeof buildWorkload>, again = false) => {
    const design = designRef.current;
    const assessed = await assessCanvas(sessionIDRef.current, doc, workload, again);
    if (designRef.current === design) {
      setLatestVersion(assessed.version_number);
      testedRef.current = { key: JSON.stringify([doc, workload]), version: assessed.version_number };
    }
    return assessed;
  }, []);

  // Another design takes the place of the one on screen, which can be brought back.
  const typedWorkload = workloadFormProps.value;
  // What a drop did to the place of something, in one line that can be undone.
  const sayPlaced = (what: string, after: { nodes: typeof nodes; edges: typeof edges }, before?: { nodes: typeof nodes; edges: typeof edges }) =>
    setRemoved({ what, key: designKey(after.nodes, after.edges, typedWorkload), inView: true,
      before: before ? { ...before, workload: typedWorkload, template: loadedTemplate, network } : null });
  const placing = usePlacing({ nodes, edges, setNodes, setEdges, network, outside, onPlaced: sayPlaced });
  const { cancel: cancelDrag } = placing;

  const rememberDesign = useCallback((what: string, key: string) => {
    if (nodes.length + edges.length > 0) setRemoved({ what, key, before: { nodes, edges, workload: typedWorkload, template: loadedTemplate, network } });
  }, [nodes, edges, typedWorkload, loadedTemplate, network]);
  const replaceDesign = useCallback((t: Pick<Template, "canvas" | "layout"> & { workload?: Workload }, meta: TemplateMeta | null, what: string) => {
    const { nodes: tn, edges: te } = templateToCanvasState(t);
    const { nodes: drawn, network: shown } = openView(tn, te, savedNetworkChoice(), outside);
    const workload = t.workload ? workloadToFormValue(t.workload) : emptyWorkloadFormValue();
    rememberDesign(what, designKey(drawn, te, workload));
    cancelDrag();
    dropResults();
    setSelectedNodeID(null);
    setSelectedJourneyID(null);
    setNodes(drawn);
    setEdges(te);
    setNetwork(shown);
    setLoadedTemplate(meta);
    setLayoutVersion((v) => v + 1);
    replaceWorkload(workload);
  }, [rememberDesign, cancelDrag, dropResults, setNodes, setEdges, replaceWorkload, outside]);

  // A saved design is read here and judged by the server: what it refuses is not opened.
  const openSavedDesign = async (text: string) => {
    const saved = readSavedDesign(text);
    if (!saved.canvas) {
      const workload = workloadToFormValue(saved.workload!);
      rememberDesign("Workload opened.", designKey(nodes, edges, workload));
      replaceWorkload(workload);
      setDesignCount((designRef.current += 1));
      return;
    }
    try {
      await deriveCanvas(saved.canvas);
    } catch (e) {
      throw new Error(e instanceof APIError ? `Preflight can't open this design. ${drawingRefusal(e.message, drawingNames(saved.canvas.nodes.map((n) => ({ id: n.id, data: n })), []))}` : "The server did not answer, so the design was not opened. Try again.", { cause: e });
    }
    replaceDesign({ canvas: saved.canvas, workload: saved.workload, layout: {} }, null, "Saved design opened.");
  };

  const undoRemoval = () => {
    if (!undoOffer?.before) return;
    const { before, inView } = undoOffer;
    cancelDrag();
    setRemoved(null);
    setNodes(before.nodes);
    setEdges(before.edges);
    setNetwork(before.network);
    setSelectedNodeID((id) => before.nodes.some((n) => n.id === id) ? id : null);
    if (!inView) {
      setLoadedTemplate(before.template);
      replaceWorkload(before.workload);
      setDesignCount((designRef.current += 1));
      setLayoutVersion((v) => v + 1);
    }
    requestAnimationFrame(() => wrapperRef.current?.focus());
  };

  // The usual keys for undo. In a text field they belong to the field.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!undoOffer?.before || e.key.toLowerCase() !== "z" || !(e.metaKey || e.ctrlKey) || e.shiftKey || inTextField(e.target)) return;
      e.preventDefault();
      undoRemoval();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  // The design is only in this page, so leaving with one asks first.
  const hasDesign = nodes.length > 0;
  useEffect(() => {
    if (!hasDesign) return;
    const onLeave = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", onLeave);
    return () => window.removeEventListener("beforeunload", onLeave);
  }, [hasDesign]);

  const loadTemplate = useCallback(
    async (id: string) => {
      if (!id) return;
      setTemplateLoading(true);
      setTemplateError(null);
      try {
        const t = await getTemplate(id);
        replaceDesign(t, t.meta, `${t.meta.name} opened.`);
        setTemplateError(null);
      } catch (err) {
        setTemplateError(err instanceof Error ? err.message : String(err));
      } finally {
        setTemplateLoading(false);
      }
    },
    [replaceDesign],
  );

  const requestTemplate = (id: string) => {
    if (!id || templateLoading) return;
    const template = templateList.find((item) => item.id === id);
    if (!template) return;
    if (nodes.length || edges.length || loadedTemplate) setPendingTemplate(template);
    else void loadTemplate(id);
  };

  const clearArchitecture = () => {
    rememberDesign("Design cleared.", designKey([], [], emptyWorkloadFormValue()));
    dropResults();
    setNodes([]);
    setEdges([]);
    setSelectedNodeID(null);
    setSelectedJourneyID(null);
    setLoadedTemplate(null);
    setTemplateError(null);
    setNetwork(savedNetworkChoice() ?? true);
    replaceWorkload(emptyWorkloadFormValue());
  };

  // applySimResult paints the /simulate response onto the current graph — presentation
  // only (PC-88's own Conversation: "the underlying verdict, severed_paths, and cascade
  // data are exactly what /simulate already returns, not reinterpreted or summarised
  // differently for the canvas"). PC-89 adds the animation itself: cascade[] is now
  // real hop-distance order from the point of failure (core.Simulate/CascadeOrder) —
  // this reveals exactly one cascade[] member per step, in cascade[]'s own returned
  // order, nothing invented or interpolated between steps (this ticket's own first
  // acceptance criterion, verbatim). severed_paths and cascade remain visually
  // DISTINCT states, not merged into one "affected" look, so the exact set PC-88's own
  // acceptance criterion checks (severed_paths) stays a legible, separate signal.
  const applySimResult = useCallback(
    (sim: SimulateResponse, killedIDs: string | string[], inputKey: string) => {
      const killed = new Set(Array.isArray(killedIDs) ? killedIDs : [killedIDs]);
      stopAnimation();
      const severed = new Set(sim.severed_paths ?? []);
      const order = sim.cascade ?? [];
      setSimSummary(sim);
      setSimInputKey(inputKey);

      // Clean slate before animating — a second kill must not inherit stale
      // simState/severed flags a prior run left behind.
      setNodes((nds) => nds.map((n) => ({ ...n, data: { ...n.data, simState: undefined } })));
      setEdges((eds) => eds.map((e) => ({ ...e, data: { ...e.data!, severed: undefined } })));

      if (order.length === 0) return; // nothing to animate (e.g. an unaffected verdict)

      const revealed = new Set<string>();
      const revealStep = (i: number) => {
        if (i >= order.length) {
          setAnimStep(null);
          return;
        }
        revealed.add(order[i]);
        setAnimStep({ index: i + 1, total: order.length });
        setNodes((nds) =>
          nds.map((n) => {
            if (!revealed.has(n.id)) return n;
            let simState: CanvasNodeData["simState"] = "cascaded";
            if (killed.has(n.id)) simState = "killed";
            else if (severed.has(n.id)) simState = "severed";
            return { ...n, data: { ...n.data, simState } };
          }),
        );
        setEdges((eds) =>
          eds.map((e) => ({
            ...e,
            data: { ...e.data!, severed: revealed.has(e.source) || revealed.has(e.target) },
          })),
        );
        animationTimerRef.current = setTimeout(() => revealStep(i + 1), STEP_DELAY_MS);
      };
      revealStep(0);
    },
    [setNodes, setEdges, stopAnimation],
  );

  const killSelectedNode = useCallback(async () => {
    if (!selectedNodeID) return;
    const design = designRef.current;
    setSimBusy(true);
    setSimError(null);
    try {
      // Send the CURRENT canvas state on every kill, deliberately — this always
      // simulates against what's on screen right now rather than risking a stale
      // version_number from an earlier edit. The server keeps the version it has when
      // nothing changed (no client-side fault logic either way: assessCanvas/
      // simulateNodeLoss are both thin wrappers, see api.ts).
      const doc = serialize(nodes, edges);
      const workload = buildWorkload(workloadForm);
      const assessed = await assessDesign(doc, workload);
      const sim = await simulateNodeLoss(
        sessionIDRef.current,
        assessed.version_number,
        selectedNodeID,
      );
      if (designRef.current !== design) return;
      applySimResult(sim, selectedNodeID, JSON.stringify([doc, workload]));
    } catch (err) {
      if (designRef.current === design) setSimError(describeSimError(err));
    } finally {
      setSimBusy(false);
    }
  }, [selectedNodeID, nodes, edges, workloadForm, assessDesign, applySimResult]);

  // Test design: one click checks every connection and path of the drawing on screen, and then the load of the traffic
  // it describes. The server answers all of it, for one version. typed: the workload when it has only just changed.
  const testNow = async (typed = workloadForm, drawn = nodes) => {
    const canvas = serialize(drawn, edges), workload = buildWorkload(typed), key = JSON.stringify([canvas, workload]);
    goTo("simulate");
    setFlowOpen(false);
    setResultPicked(false);
    const done = await runTest(canvas, workload, key, { inWords: (message) => inFormWords(message, typed, namesOf(services)), names: nameOrArrow });
    if (!done) return;
    const { version_number: version, connections } = done.result;
    if (version > 0) { setLatestVersion(version); testedRef.current = { key, version }; }
    // Open the worst answer, unless the one that is open still has one.
    const worst = worstFirst(connections)[0];
    setResultEdgeID((id) => id && connections.some((c) => c.edge_id === id) ? id : worst && worst.status !== "works" ? worst.edge_id : null);
  };

  // A port the design does not say: it becomes a traffic path of one step in the workload, and the design is tested again.
  const statePort = (c: CheckedConnection, port: number) => {
    const state = withStatedPort(workloadForm, c, port);
    setWorkloadForm(state);
    void testNow(onDrawing(state(workloadForm), namesOf(services)));
  };

  // A setting the design does not say, stated in the results. It goes where the catalogue keeps it.
  const stateSetting = (nodeID: string, setting: MissingSetting, value: string) => {
    const drawn = nodes.map((n) => {
      if (n.id !== nodeID) return n;
      const option = catalogEntries.find((e) => e.resource_type === n.data.serviceID)?.settings?.find((o) => o.key === setting.key) ?? setting;
      return { ...n, data: { ...n.data, ...stateValue(n.data, option, value) } };
    });
    setNodes(drawn);
    void testNow(workloadForm, drawn);
  };

  // The answer is opened in the results. The canvas only moves when the arrow cannot be seen or read where it is.
  const openAnswer = (edgeID: string | null) => {
    const listed = [...currentTest?.result.connections ?? [], ...currentTest?.result.not_checked_as_traffic ?? []];
    if (edgeID && !listed.some((c) => c.edge_id === edgeID)) return; // the results have nothing to open for it
    setResultEdgeID(edgeID);
    setResultPicked(true);
    setFlowOpen(false);
    const edge = edges.find((e) => e.id === edgeID);
    const line = edge && wrapperRef.current?.querySelector(`.react-flow__edge[data-id="${CSS.escape(edge.id)}"]`)?.getBoundingClientRect();
    if (!edge || !line) return;
    const stage = wrapperRef.current!.getBoundingClientRect();
    const seen = line.left >= stage.left && line.right <= stage.right && line.top >= stage.top && line.bottom <= stage.bottom - 45;
    if (seen && getZoom() >= 0.6) return;
    void fitView({ nodes: [{ id: edge.source }, { id: edge.target }], padding: 0.3, maxZoom: 1, duration: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 250 });
  };

  // Failure Lab scenarios (PC-131). Running assesses the CURRENT design (a new version
  // only when it changed), then asks the server to simulate the declared faults against it — the
  // canvas only ever names faults, never decides what they break.
  const runFaults = useCallback(
    async (faults: Fault[]) => {
      const design = designRef.current;
      setSimBusy(true);
      setSimError(null);
      try {
        const doc = serialize(nodes, edges);
        const workload = buildWorkload(workloadForm);
        const assessed = await assessDesign(doc, workload);
        const sim = await simulateFaults(sessionIDRef.current, assessed.version_number, faults);
        if (designRef.current !== design) return;
        applySimResult(sim, killedTargets(faults), JSON.stringify([doc, workload]));
      } catch (err) {
        if (designRef.current === design) setSimError(describeSimError(err));
      } finally {
        setSimBusy(false);
      }
    },
    [nodes, edges, workloadForm, assessDesign, applySimResult],
  );

  // rerunAllScenarios re-evaluates every SAVED scenario against the design as it is now:
  // assess the current canvas (a new version when it changed), then have the server run each saved
  // definition against that version. Nothing here replays an earlier result.
  const rerunAllScenarios = useCallback(async () => {
    const design = designRef.current;
    setSimBusy(true);
    setSimError(null);
    try {
      const doc = serialize(nodes, edges);
      const workload = buildWorkload(workloadForm);
      const assessed = await assessDesign(doc, workload);
      const results = await evaluateScenarios(sessionIDRef.current, assessed.version_number);
      if (designRef.current !== design) return;
      setScenarioResults({ inputKey: JSON.stringify([doc, workload]), version: assessed.version_number, results });
    } catch (err) {
      if (designRef.current === design) setSimError(describeSimError(err));
    } finally {
      setSimBusy(false);
    }
  }, [nodes, edges, workloadForm, assessDesign]);

  // repriceCurrentDesign (PC-123) re-runs assessCanvas against the CURRENT canvas
  // state, no explicit price_snapshot_id — the server's own already-documented
  // resolution rule (server/assess.go) then prices against whatever snapshot is
  // ACTIVE right now. This creates a brand new version; it never mutates any
  // previously-stored report (server/report.go/GetReport only ever reads a version
  // back, it has no update path at all).
  const repriceCurrentDesign = useCallback(async (): Promise<number> => {
    const doc = serialize(nodes, edges);
    const workload = buildWorkload(workloadForm);
    try {
      return (await assessDesign(doc, workload, true)).version_number;
    } catch (e) {
      throw new Error(refusalInWords(describeSimError(e)), { cause: e });
    }
  }, [nodes, edges, workloadForm, assessDesign, refusalInWords]);

  const selectedNodeLabel = useMemo(
    () => nodes.find((n) => n.id === selectedNodeID)?.data.label,
    [nodes, selectedNodeID],
  );

  const selectedNode = useMemo(
    () => nodes.find((n) => n.id === selectedNodeID) ?? null,
    [nodes, selectedNodeID],
  );

  // updateNodeSizing (PC-110) is the Inspector's own write path — mirrors every
  // other node-data update in this file (setNodes with an immutable map), never a
  // default substituted for a field the architect left blank (Inspector itself
  // already deletes a key on blank input; this just stores whatever it hands back).
  const updateNodeSizing = useCallback(
    (nodeID: string, sizing: Record<string, string>) => {
      setNodes((nds) => nds.map((n) => (n.id === nodeID ? { ...n, data: { ...n.data, sizing } } : n)));
    },
    [setNodes],
  );

  const updateNodeSettings = useCallback((nodeID: string, settings: StatedSettings) => {
    setNodes((nds) => nds.map((n) => (n.id === nodeID ? { ...n, data: { ...n.data, ...settings } } : n)));
  }, [setNodes]);

  const renameNode = useCallback((nodeID: string, label: string) => {
    setNodes((nds) => nds.map((n) => n.id === nodeID ? { ...n, data: { ...n.data, label } } : n));
  }, [setNodes]);

  const attachResources = (nodeID: string, spec: ConfigurationSpec, resourceIDs: string[]) =>
    placing.set({ nodes, edges: replaceAttachment(nodeID, spec, resourceIDs, nodes, edges) });

  const createResource = (nodeID: string, spec: ConfigurationSpec, label: string): string => {
    const owner = nodes.find((n) => n.id === nodeID);
    const id = freshID("config", nodes);
    const size = CONTAINER_SIZE[spec.serviceID];
    const rank = containerRank(spec.serviceID);
    const resource: Node<CanvasNodeData> = {
      id, type: "golden",
      position: { x: (owner?.position.x ?? 0) + 320, y: owner?.position.y ?? 0 },
      ...(size ? { style: { width: size.width, height: size.height }, zIndex: -(4 - rank) } : {}),
      data: { nodeType: spec.nodeType, serviceID: spec.serviceID, label, capability: {} },
    };
    const nextNodes = [...nodes, resource];
    const assigned = attachedResources(nodeID, spec, nodes, edges).map((n) => n.id);
    placing.set({ nodes: nextNodes, edges: replaceAttachment(nodeID, spec, spec.multiple ? [...assigned, id] : [id], nextNodes, edges) });
    return id;
  };

  const arrangeCanvas = useCallback(() => {
    cancelDrag();
    setNodes((nds) => arrange(nds, edges, network, outside));
    setLayoutVersion((v) => v + 1);
  }, [cancelDrag, edges, setNodes, network, outside]);

  const showNetwork = (shown: boolean) => {
    cancelDrag();
    saveNetworkChoice(shown);
    setNetwork(shown);
    setNodes((nds) => switchView(nds, edges, shown, outside));
    setLayoutVersion((v) => v + 1);
  };

  // updateNodeServiceID (PC-136) is the Inspector's Service picker's own write
  // path — same immutable-map pattern as updateNodeSizing above. An empty selection
  // stores undefined (not ""), matching serialize.ts's own "omitted, not blank"
  // convention for service_id.
  const updateNodeServiceID = useCallback(
    (nodeID: string, serviceID: string) => {
      const next = nodes.map((n) => {
        if (n.id !== nodeID) return n;
        const rank = containerRank(serviceID);
        // A VPC/subnet becomes a drawn container (PC-105): sized, and layered behind
        // the nodes dropped inside it (VPC furthest back). Any other service — or none —
        // returns the node to its ordinary size and layer.
        const size = CONTAINER_SIZE[serviceID];
        const { style: _style, zIndex: _z, width: _width, height: _height, measured: _measured, ...rest } = n;
        void _style;
        void _z;
        void _width;
        void _height;
        void _measured;
        return {
          ...rest,
          ...(rank > 0 && size ? { style: { width: size.width, height: size.height }, zIndex: -(4 - rank) } : {}),
          data: {
            ...n.data,
            serviceID: serviceID || undefined,
            // The settings describe the service they were entered for.
            serviceSettings: serviceID === n.data.serviceID ? n.data.serviceSettings : undefined,
            placedOnCanvas: true,
            label: serviceID && n.data.label === (n.data.serviceID ? labelForService(n.data.serviceID) : NODE_TYPE_LABELS[n.data.nodeType])
              ? labelForService(serviceID) : n.data.label,
          },
        };
      });
      placing.set({ nodes: next, edges });
    },
    [nodes, edges, placing],
  );

  // PC-138/PC-139: the Inspector's route and NACL editors' own write paths — same
  // immutable-map pattern as the other inspector write paths.
  const updateNodeRoutes = useCallback(
    (nodeID: string, routes: CanvasRoute[]) => {
      setNodes((nds) => nds.map((n) => (n.id === nodeID ? { ...n, data: { ...n.data, routes } } : n)));
    },
    [setNodes],
  );
  const updateNodeNACLRules = useCallback(
    (nodeID: string, naclRules: CanvasNACLRule[]) => {
      setNodes((nds) => nds.map((n) => (n.id === nodeID ? { ...n, data: { ...n.data, naclRules } } : n)));
    },
    [setNodes],
  );
  // Route targets the engine models: internet-gateway and NAT-gateway nodes on the canvas.
  const routeTargets = useMemo(
    () =>
      nodes
        .filter((n) => n.data.serviceID === "aws_internet_gateway" || n.data.serviceID === "aws_nat_gateway")
        .map((n) => ({ id: n.id, label: `${n.data.label} (${n.data.serviceID === "aws_nat_gateway" ? "NAT gateway" : "internet gateway"})` })),
    [nodes],
  );

  // updateNodePlacement (PC-105) is the Inspector's CIDR/AZ fields' write path — same
  // immutable-map pattern as the other inspector write paths.
  const updateNodePlacement = useCallback(
    (nodeID: string, patch: { availabilityZone?: string; cidrBlock?: string }) => {
      setNodes((nds) =>
        nds.map((n) =>
          n.id === nodeID
            ? {
                ...n,
                data: {
                  ...n.data,
                  ...("availabilityZone" in patch ? { availabilityZone: patch.availabilityZone || undefined } : {}),
                  ...("cidrBlock" in patch ? { cidrBlock: patch.cidrBlock || undefined } : {}),
                },
              }
            : n,
        ),
      );
    },
    [setNodes],
  );


  // updateNodeSecurityGroupRules (PC-137) is the Inspector's SecurityGroupRulesEditor
  // own write path — same immutable-map pattern as updateNodeSizing/updateNodeServiceID.
  const updateNodeSecurityGroupRules = useCallback(
    (nodeID: string, rules: CanvasSecurityGroupRule[]) => {
      setNodes((nds) =>
        nds.map((n) => (n.id === nodeID ? { ...n, data: { ...n.data, securityGroupRules: rules } } : n)),
      );
    },
    [setNodes],
  );

  // updateNodeAppLink (PC-168): UI-side link of a compute/container box to its Dockerfile.
  const updateNodeAppLink = useCallback(
    (nodeID: string, appLink: CanvasNodeData["appLink"]) => {
      setNodes((nds) => nds.map((n) => (n.id === nodeID ? { ...n, data: { ...n.data, appLink, appBuild: undefined } } : n)));
    },
    [setNodes],
  );

  const onConnect = (connection: Connection) => {
    // A drag that is let go where it began is no arrow.
    if (!caps.canEditDesign || connection.source === connection.target) return;
    const ends = [connection.source, connection.target].map((id) => nodes.find((n) => n.id === id)), rank = (n?: Node<CanvasNodeData>) => containerRank(n?.data.serviceID);
    // An arrow means that data flows. One that ends at a box says that the part is in it, so that is what happens.
    const box = ends.filter((n) => rank(n) > 0).sort((a, b) => rank(a) - rank(b))[0], part = ends.find((n) => n !== box);
    if (box && part) {
      const { what, dropped, place } = putInto(part, box, nodes), after = { nodes, edges: dropped.edges };
      if (dropped.into.length) place();
      else sayPlaced(what ?? arrowWords(part, box, after), after);
      return;
    }
    // Which dot it was drawn from says nothing about the connection, so the same two services are the same arrow.
    const existing = edges.find((edge) => edge.source === connection.source && edge.target === connection.target);
    setConnectionPicker({ connection: { ...connection, sourceHandle: null, targetHandle: null }, edgeID: existing?.id, newID: freshID("connection", edges), anchor: besideArrow(connection) });
  };

  // What an arrow means is its type and its purpose together: choosing one meaning replaces both.
  const chooseConnection = ({ edge_type: edgeType, purpose }: ArrowMeaning) => {
    if (!connectionPicker || !caps.canEditDesign) return;
    const { connection, edgeID, newID } = connectionPicker;
    if (edgeID) {
      setEdges((current) => current.map((edge) => edge.id === edgeID ? { ...edge, label: arrowLabel(edgeType, purpose), data: { ...edge.data!, edgeType, purpose } } : edge));
      return;
    }
    setEdges((current) => addEdge({ ...connection, id: newID!, label: arrowLabel(edgeType, purpose), data: { edgeType, purpose } }, current));
    setConnectionPicker(null);
  };

  const selectArrow = (edgeID: string) => setEdges((current) => current.map((item) => ({ ...item, selected: item.id === edgeID })));

  const editConnection = (edge: Edge<CanvasEdgeData>, anchor: { x: number; y: number }) => {
    if (!caps.canEditDesign || !edges.some((stored) => stored.id === edge.id)) return;
    selectArrow(edge.id);
    setConnectionPicker({ edgeID: edge.id, connection: { source: edge.source, target: edge.target,
      sourceHandle: edge.sourceHandle ?? null, targetHandle: edge.targetHandle ?? null }, anchor: besideArrow(edge, anchor) });
  };

  const pickedEdge = edges.find((edge) => edge.id === connectionPicker?.edgeID);
  // What the delete key takes away. The arrows of a service go with it.
  const rememberRemoval = (gone: { id: string }[], lines: { id: string }[]) => {
    const ids = new Set(gone.map((n) => n.id)), arrows = new Set(lines.map((e) => e.id));
    const first = nodes.find((n) => ids.has(n.id));
    const boxOnly = ids.size === 1 && containerRank(first?.data.serviceID) > 0 && edges.some((e) => ids.has(e.target) && e.data?.edgeType === "contained_in");
    rememberDesign(ids.size > 1 ? `${ids.size} services deleted.` : first ? `${first.data.label || "Service"} deleted.${boxOnly ? " What was in it stays." : ""}` : arrows.size > 1 ? `${arrows.size} connections deleted.` : "Connection deleted.",
      designKey(nodes.filter((n) => !ids.has(n.id)), edges.filter((e) => !arrows.has(e.id) && !ids.has(e.source) && !ids.has(e.target)), forgetServices(typedWorkload, ids)));
  };
  const deleteService = (id: string) => {
    const gone = nodes.filter((n) => n.id === id);
    rememberRemoval(gone, []);
    placing.onNodesChange([{ type: "remove", id }]);
    onNodesDelete(gone);
    requestAnimationFrame(() => wrapperRef.current?.focus());
  };
  const deletePickedConnection = () => {
    if (pickedEdge) rememberRemoval([], [pickedEdge]);
    setEdges((current) => current.filter((edge) => edge.id !== connectionPicker?.edgeID));
    setConnectionPicker(null);
    // The arrow the card came from is gone, so the focus goes to the canvas it was on.
    requestAnimationFrame(() => wrapperRef.current?.focus());
  };
  const arrowElement = (edgeID: string) => wrapperRef.current?.querySelector<SVGElement>(`.react-flow__edge[data-id="${CSS.escape(edgeID)}"]`);
  const openArrow = (edgeID: string) => {
    const edge = edges.find((item) => item.id === edgeID), box = arrowElement(edgeID)?.getBoundingClientRect();
    if (edge && box) editConnection(edge, { x: box.x + box.width / 2, y: box.y + box.height / 2 });
  };
  const showArrow = (edgeID: string) => {
    const edge = edges.find((item) => item.id === edgeID);
    if (!edge) return;
    selectArrow(edgeID);
    ownView.current = true;
    void fitView({ nodes: [{ id: edge.source }, { id: edge.target }], padding: 0.3, maxZoom: 1,
      duration: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 250 });
  };
  const acceptWarning = async (warning: WarningToAccept, testFirst: boolean) => {
    // A test of a design that lacks something keeps no version. Asking for one makes the server say what it lacks.
    if (testFirst || currentTest && testedRef.current?.key !== simulationInputKey) await assessDesign(serialize(nodes, edges), buildWorkload(workloadForm));
    if (testedRef.current?.key !== simulationInputKey) throw new NotTested();
    await acceptRisk(sessionIDRef.current, { ...warning, version_number: testedRef.current.version });
    connections.refresh();
  };
  const withdrawAcceptance = (findingID: string) => withdrawRisk(sessionIDRef.current, findingID).then(connections.refresh);

  const dragged = useRef<{ nodeType: NodeType; serviceID: string } | null>(null);
  const onDragOver = (event: React.DragEvent) => {
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    if (!dragged.current) return;
    const point = screenToFlowPosition({ x: event.clientX, y: event.clientY });
    placing.over(newService(dragged.current.nodeType, dragged.current.serviceID, point), point);
  };

  const newService = (nodeType: NodeType, serviceID: string, position: { x: number; y: number }): Node<CanvasNodeData> => {
    const rank = containerRank(serviceID);
    const containerSize = CONTAINER_SIZE[serviceID];
    return {
      id: `${nodeType}-new`,
      type: "golden",
      position,
      // A VPC / subnet dropped from the palette becomes a drawn container straight away,
      // exactly as choosing that service in the Inspector does.
      ...(rank > 0 && containerSize ? { style: { width: containerSize.width, height: containerSize.height }, zIndex: -(4 - rank) } : {}),
      data: { nodeType, label: labelForService(serviceID), capability: {}, placedOnCanvas: true, serviceID },
    };
  };
  // Without a mouse, a part goes into the box that is selected, and a subnet into the VPC of what is selected.
  const boxFor = (part: Node<CanvasNodeData>, drawn: Node<CanvasNodeData>[]) => {
    const chosen = drawn.find((n) => n.id === selectedNodeID), kind = takes(part), rank = containerRank(chosen?.data.serviceID);
    if (!chosen || kind === "nothing" || outside(part)) return undefined;
    if (kind !== "vpc") return rank === 2 ? chosen : undefined;
    return rank === 1 ? chosen : drawn.find((n) => n.id === placeOf(chosen.id, { nodes, edges }).vpc);
  };
  const putInto = (part: Node<CanvasNodeData>, box: Node<CanvasNodeData>, all: Node<CanvasNodeData>[]) => {
    const dropped = placeInto(part, box, { nodes: all, edges }, outside), after = { nodes: all, edges: dropped.edges };
    const what = dropsInWords([{ node: part, dropped }], (id) => all.find((n) => n.id === id)?.data.label ?? id);
    return { what, dropped, place: () => sayPlaced(what!, placing.set(after), { nodes, edges }) };
  };

  // at is where the mouse let it go. Without a mouse and a box, a service goes to the right of what is drawn already, and
  // the drawing moves to show it. What was added is selected, because the settings are about it.
  const placeService = (nodeType: NodeType, serviceID: string, at?: { x: number; y: number }) => {
    const id = freshID(nodeType, nodes);
    // A box from the library is there to be seen. When the network was hidden, the mouse pointed at another drawing.
    const opens = containerRank(serviceID) > 0 && !network, now = opens ? switchView(nodes, edges, true, outside) : nodes;
    const drawn = visibleServiceNodes(now, network || opens), pointed = opens && drawn.some((n) => containerRank(n.data.serviceID) > 0) ? undefined : at;
    if (opens) { setNetwork(true); setNodes(now); }
    setNodes((current) => current.some((n) => n.selected) ? current.map((n) => n.selected ? { ...n, selected: false } : n) : current);
    const last = drawn.map(rectOf).reduce<ReturnType<typeof rectOf> | undefined>((most, r) => !most || r.x + r.w > most.x + most.w ? r : most, undefined);
    const part = { ...newService(nodeType, serviceID, pointed ?? (last ? { x: last.x + last.w + 100, y: last.y } : { x: 0, y: 0 })), id, selected: true };
    const box = at || opens ? undefined : boxFor(part, drawn);
    if (box) {
      const corner = { x: box.position.x + PAD, y: box.position.y + TITLE };
      putInto(part, box, [...nodes.map((n) => n.selected ? { ...n, selected: false } : n), { ...part, position: corner }]).place();
    } else placing.add(part, now, pointed);
    if (pointed || box) setAdded((n) => n + 1);
    else setLayoutVersion((v) => v + 1);
    setSelectedNodeID(id);
    setShowWorkloadForm(false);
  };

  const onDrop = (event: React.DragEvent) => {
      event.preventDefault();
      dragged.current = null;
      const nodeType = event.dataTransfer.getData("application/preflight-node-type") as NodeType;
      if (!NODE_TYPES.includes(nodeType)) return;
      // Reject plain component types: only an AWS service can be placed.
      const serviceID = event.dataTransfer.getData("application/preflight-service-id");
      if (!serviceID.startsWith("aws_")) return;

      placeService(nodeType, serviceID, screenToFlowPosition({ x: event.clientX, y: event.clientY }));
  };

  const onNodesDelete = useCallback((deleted: Node<CanvasNodeData>[]) => {
    const ids = new Set(deleted.map((n) => n.id));
    // React Flow only sees rendered edges; also remove hidden settings relationships.
    setEdges((eds) => eds.filter((e) => !ids.has(e.source) && !ids.has(e.target)));
    setSelectedNodeID((id) => id && ids.has(id) ? null : id);
    setWorkloadForm((v) => forgetServices(v, ids));
  }, [setEdges, setWorkloadForm]);

  const doc = serialize(nodes, edges);
  const journeys = useMemo(() => buildWorkload(workloadForm).journeys ?? [], [workloadForm]);

  // Default to the first declared journey once one exists and nothing is selected
  // yet — a convenience only; it never invents a selection when the architect has
  // declared no journeys at all.
  useEffect(() => {
    if (selectedJourneyID !== FLOW_CHECK_JOURNEY_ID && !journeys.some((j) => j.id === selectedJourneyID)) {
      setSelectedJourneyID(journeys[0]?.id ?? null);
    }
  }, [journeys, selectedJourneyID]);

  // selectedFlow/journeyNodeIDs/journeyHopKeys (PC-127) project the selected
  // journey's own Hops (from /simulate's flow_detail — never recomputed) onto the
  // current canvas: which node IDs and which from/to edge pairs to highlight. Purely
  // a lookup against server-returned hop pairs, not a flow computation of its own.
  const playerJourneys = useMemo(() => flowCheck ? [...journeys, flowCheck.journey] : journeys, [journeys, flowCheck]);
  const trafficVisible = trafficEnabled && caps.showsJourneyPanel;
  const declaredDns = dnsLookupForJourney(doc.nodes, playerJourneys.find((j) => j.id === selectedJourneyID));
  const dnsNodeID = declaredDns?.To;
  const dnsAliasID = declaredDns?.ResolvesTo;
  const dnsLookup = useMemo(() => dnsNodeID && dnsAliasID ? { From: "internet" as const, To: dnsNodeID, ResolvesTo: dnsAliasID } : null, [dnsNodeID, dnsAliasID]);
  const architectureDns = dnsLookupForJourney(doc.nodes, journeys.find((j) => j.path[0] === "internet"));
  const traffic = useTrafficPlayback(selectedFlow, trafficVisible && !simBusy, dnsLookup);
  const labelForNode = useMemo(() => drawingNames(services.map((s) => ({ id: s.id, data: { label: s.name } })), journeys), [services, journeys]);
  // An earlier version can be about a service or a traffic path that is gone from the drawing since. It keeps the name it had.
  const [namesSeen, setNamesSeen] = useState<Record<string, string>>({});
  useEffect(() => setNamesSeen((seen) => ({ ...seen, ...Object.fromEntries([...services.map((s) => [s.id, s.name]), ...journeys.map((j) => [`"${j.id}"`, j.name])]) })), [services, journeys]);
  const nameInAnyVersion = namesKept(labelForNode, namesSeen);
  const arrowName = (edgeID: string) => {
    const edge = edges.find((item) => item.id === edgeID);
    return edge ? `${labelForNode(edge.source)} → ${labelForNode(edge.target)}. ${markOf(edgeID)?.name ?? ""}` : "";
  };
  // The server can also refuse an arrow, which has no name of its own.
  const nameOrArrow = (id: string) => { const edge = edges.find((e) => e.id === id); return edge ? `${labelForNode(edge.source)} → ${labelForNode(edge.target)}` : labelForNode(id); };
  const journeyLabel = (id: string) => journeys.find((j) => j.id === id)?.name || id;
  const selectTrafficJourney = (id: string) => { traffic.pause(); setSelectedJourneyID(id); };
  // In Draw the arrow keys and Delete are about every service with an outline. So the one the settings are about has it,
  // and no other keeps it from before.
  const outline = (id: string | null) => setNodes((now) => now.some((n) => !!n.selected !== (n.id === id)) ? now.map((n) => !!n.selected === (n.id === id) ? n : { ...n, selected: n.id === id }) : now);
  // Another step of the work: a replay on the canvas ends, and with it the path that was picked for it. So does picking
  // the steps of a traffic path.
  const goTo = (next: Mode) => {
    traffic.pause();
    if (next !== mode) {
      if (next === "design") outline(selectedNodeID);
      workloadFormProps.onPick(null);
      setTrafficEnabled(false);
      setSelectedJourneyID((id) => id === FLOW_CHECK_JOURNEY_ID ? journeys[0]?.id ?? null : id);
    }
    setMode(next);
  };
  const follow = (flow: JourneyFlowResult) => {
    setSelectedJourneyID(flow.JourneyID);
    setTrafficEnabled(true);
    traffic.start(flow, true);
    setLayoutVersion((v) => v + 1);
  };
  // A path of the test is not one the workload describes, so it is played the way a checked path is.
  const followResult = ({ id, name, nodes: path, flow }: { id: string; name: string; nodes: string[]; flow: JourneyFlowResult }) => {
    if (id === FLOW_CHECK_JOURNEY_ID) setFlowCheck({ inputKey: simulationInputKey, flow, journey: { id, name, path, protocol: "tcp", port: 0, criticality: "" } });
    follow(flow);
  };
  const openWorkload = (field: WorkloadField) => {
    goTo("design");
    setSelectedNodeID(null);
    outline(null);
    setConnectionPicker(null);
    openWorkloadAt(field);
  };
  const openSettings = (nodeID: string) => {
    goTo("design");
    setConnectionPicker(null);
    setShowWorkloadForm(false);
    setSelectedNodeID(nodeID);
    outline(nodeID);
    requestAnimationFrame(() => document.getElementById("service-settings-title")?.focus());
  };
  const openConnection = (edgeID: string) => {
    const edge = edges.find((e) => e.id === edgeID);
    if (!edge) return;
    goTo("design");
    setSelectedNodeID(null);
    outline(null);
    setShowWorkloadForm(false);
    selectArrow(edgeID);
    // The button that was pressed goes with the results, so the card gives the focus back to the arrow.
    arrowElement(edgeID)?.focus({ preventScroll: true });
    setConnectionPicker({ edgeID, connection: { source: edge.source, target: edge.target, sourceHandle: edge.sourceHandle ?? null, targetHandle: edge.targetHandle ?? null },
      anchor: besideArrow(edge) });
  };
  // Check one path: the design must be assessed once so the server has a version to answer from. An unchanged
  // design reuses the version it already made.
  const assessForFlow = async () => {
    if (testedRef.current?.key === simulationInputKey) return testedRef.current.version;
    return (await assessDesign(serialize(nodes, edges), buildWorkload(workloadForm))).version_number;
  };
  const findPathsForFlow = async (start: string, end: string) => {
    setSimBusy(true);
    try { return await findFlowPaths(sessionIDRef.current, await assessForFlow(), start, end); } finally { setSimBusy(false); }
  };
  const checkChosenFlow = async (path: FlowPath, protocol: string, ports: Record<string, number>) => {
    const design = designRef.current;
    setSimBusy(true);
    let res;
    try { res = await checkFlow(sessionIDRef.current, await assessForFlow(), path.nodes, protocol, ports); } finally { setSimBusy(false); }
    if (designRef.current !== design) return res;
    const ends = `${labelForNode(path.nodes[0])} → ${labelForNode(path.nodes[path.nodes.length - 1])}`;
    const journey: DeclaredJourney = { id: FLOW_CHECK_JOURNEY_ID, name: `Checked path: ${ends}`, protocol, port: Object.values(res.ports)[0] ?? 0, criticality: "",
      path: replayPath(path.nodes, path.hops), hop_ports: res.ports };
    setFlowCheck({ inputKey: simulationInputKey, journey, flow: res.flow });
    setMode("simulate");
    // A path that ends where a name is looked up sends no traffic there, so there is none to play.
    if (!path.hops.at(-1)?.name_lookup) follow(res.flow);
    return res;
  };
  // The test colours arrows by their answers, so one path only stands out there while it is being played.
  const highlightedFlow = inFailureLab || trafficVisible ? selectedFlow : null;
  const journeyNodeIDs = useMemo(() => {
    const ids = new Set<string>();
    for (const hop of highlightedFlow?.Hops ?? []) {
      ids.add(hop.From);
      ids.add(hop.To);
    }
    if (highlightedFlow && dnsLookup) { ids.add(dnsLookup.From); ids.add(dnsLookup.To); }
    return ids;
  }, [highlightedFlow, dnsLookup]);
  const journeyHopKeys = useMemo(() => {
    const keys = new Set<string>();
    for (const hop of highlightedFlow?.Hops ?? []) {
      keys.add(trafficHopKey(hop.From, hop.To));
    }
    if (highlightedFlow && dnsLookup) keys.add(trafficHopKey(dnsLookup.From, dnsLookup.To));
    return keys;
  }, [highlightedFlow, dnsLookup]);
  const loadByNodeID = useMemo(() => {
    const loadEntries = simulationShown?.load ?? [];
    const m = new Map<string, (typeof loadEntries)[number]>();
    for (const l of loadEntries) m.set(l.NodeID, l);
    return m;
  }, [simulationShown]);

  // Derived, read-only facts about the design (PC-105): each subnet's AZ, region and route-
  // derived public/private classification, asked of the server (POST /canvas/derive — pure,
  // stores nothing, works on a half-drawn design) whenever the document changes. The picture
  // draws exactly what comes back; no mode derives any of it in the browser.
  // The same answer says, for each arrow, whether the provider documents it.
  const docKey = JSON.stringify(doc);
  const connections = useConnectionAnswers(doc, sessionIDRef.current);
  const factByNode = useMemo(() => new Map(connections.subnets.map((f) => [f.node_id, f])), [connections.subnets]);

  // displayNodes overlays journey highlight + utilization presentation at render
  // time only, same "never written back into node state" discipline displayEdges
  // below already applies to severed.
  const authoredVisibleNodes = visibleServiceNodes(nodes, network);
  // A card on its way goes on saying what it said before. What the drop will do is said by the boxes.
  const still = placing.dragFrom && visibleServiceNodes(placing.dragFrom, network);
  const internetHop = trafficVisible ? selectedFlow?.Hops?.find((h) => h.From === "internet") : undefined;
  const internetTarget = authoredVisibleNodes.find((n) => n.id === internetHop?.To);
  const dnsTarget = authoredVisibleNodes.find((n) => n.id === architectureDns?.To);
  // The client represents the workload's internet sentinel. Saved DNS intent also
  // makes it visible in Design; it is never submitted as a cloud resource.
  const internetDisplayID = "traffic-display:internet";
  const clientAnchor = dnsTarget ?? internetTarget;
  const boxesDrawn = authoredVisibleNodes.some((n) => containerRank(n.data.serviceID) > 0);
  const clientHeight = boxesDrawn ? 64 : 93; // a card says less in the view with the network
  // Above the first service when that stands beside the network, else to the left, and never on top of anything.
  const clientAt = (() => {
    if (!clientAnchor) return { x: 0, y: 0 };
    const at = { x: clientAnchor.position.x, y: clientAnchor.position.y - 120, w: 220, h: clientHeight }, over = () => authoredVisibleNodes.map(rectOf).find((r) => overlaps(at, r, 12));
    if (boxesDrawn && !over() && !authoredVisibleNodes.some((n) => containerRank(n.data.serviceID) > 0 && overlaps(rectOf(n), rectOf(clientAnchor)))) return { x: at.x, y: at.y };
    at.x -= 320;
    at.y += 120;
    for (let r = over(); r; r = over()) at.x = r.x - 84 - at.w;
    return { x: at.x, y: at.y };
  })();
  const visibleNodes: Node<CanvasNodeData>[] = clientAnchor ? [...authoredVisibleNodes, {
    id: internetDisplayID, type: "golden", position: clientAt,
    data: { nodeType: "external_dependency", label: "Internet clients", capability: {}, trafficExternal: true },
    width: 220, height: clientHeight, measured: { width: 220, height: clientHeight },
    selectable: false, draggable: false, connectable: false, deletable: false, style: { pointerEvents: "none" },
  }] : authoredVisibleNodes;
  const visibleIDs = new Set(visibleNodes.map((n) => n.id));
  const displayID = (id: string) => id === "internet" ? internetDisplayID : id;
  const activeEndpoints = traffic.active?.dns ? [traffic.active.dns.From, traffic.active.dns.To] : traffic.active?.hops.flatMap((h) => [h.From, h.To]) ?? [];
  const activeNodeIDs = new Set(activeEndpoints.map(displayID));
  const displayNodes = sameCards([
    ...visibleNodes.map((n) => {
      // While drawing, a box says what is drawn. The load belongs to the results.
      const load = caps.canEditDesign ? undefined : loadByNodeID.get(n.id);
      return {
        ...n,
        // After Draw, the service with the outline is the one the buttons are about.
        selected: caps.canEditDesign ? n.selected : n.id === selectedNodeID,
        data: {
          ...n.data,
          // The marks a fault left on the picture belong to the design it was run on.
          simState: inFailureLab && currentSimulation ? n.data.simState : undefined,
          canResizeContainer: caps.canEditDesign && containerRank(n.data.serviceID) > 0,
          localRun: localActive || localView?.timeline.status !== "idle" ? localView?.timeline.nodes[n.id] : undefined,
          journeyOnPath: journeyNodeIDs.has(n.data.trafficExternal ? "internet" : n.id),
          trafficStep: trafficVisible && activeNodeIDs.has(n.id) ? traffic.index + 1 : pickedSteps.get(n.id),
          trafficDimmed: trafficVisible && !!selectedFlow && !journeyNodeIDs.has(n.data.trafficExternal ? "internet" : n.id),
          utilization: load ? load.Utilization : undefined,
          loadNote: loadNote(load),
          subnetFact: factByNode.get(n.id),
          summary: summaryOf(still?.find((s) => s.id === n.id) ?? n, { nodes, edges }, still ?? authoredVisibleNodes, network, outside),
          boxParts: boxParts(n, { nodes, edges }, authoredVisibleNodes),
          boxAround: containerRank(n.data.serviceID) === 2 ? nodes.find((v) => v.id === placeOf(n.id, { nodes, edges }).vpc)?.data.label : undefined,
          dropHint: placing.hints.get(n.id),
          compact: boxesDrawn,
          availability: catalogEntries.find((e) => e.resource_type === n.data.serviceID)?.availability,
        },
      };
    }),
  ] as unknown as Node<CanvasNodeData>[]);

  // displayEdges applies severed styling at render time only — edges' own stored
  // `data.severed` (set by applySimResult) never becomes a React Flow `style`/
  // `animated` prop directly, so serialize.ts's own field whitelist stays the single
  // source of truth for what's UI-only vs. wire-shape.
  // An arrow means that data flows, or that one service needs another. Which box or security group a part belongs to is
  // no arrow: the card says it, and a thin line shows it while one of the two is looked at.
  const joined = edges.filter((e) => visibleIDs.has(e.source) && visibleIDs.has(e.target));
  const visibleEdges = joined.filter((e) => !isRelation(e, nodes));
  const looked = new Set([selectedNodeID, focusedID, ...displayNodes.filter((n) => n.selected).map((n) => n.id)].filter((id) => id !== null));
  const relations: Edge<CanvasEdgeData>[] = joined.filter((e) => isRelation(e, nodes) && relationShown(e, nodes, looked))
    .map((e) => ({ ...e, id: `relation:${e.id}`, type: "relation", label: undefined, selectable: false, focusable: false, deletable: false, reconnectable: false }));
  const supplementalEdges: Edge<CanvasEdgeData>[] = [];
  if (dnsTarget && architectureDns) {
    supplementalEdges.push({ id: "traffic-display:dns-lookup", source: internetDisplayID, target: dnsTarget.id,
      data: { edgeType: "routes_to" }, label: "DNS lookup", selectable: false, deletable: false });
    if (visibleIDs.has(architectureDns.ResolvesTo)) supplementalEdges.push({ id: "traffic-display:https-request", source: internetDisplayID, target: architectureDns.ResolvesTo,
      data: { edgeType: "routes_to" }, label: "HTTPS request", selectable: false, deletable: false });
  }
  if (trafficVisible) {
    for (const hop of selectedFlow?.Hops ?? []) {
      const source = displayID(hop.From), target = displayID(hop.To);
      if (!visibleIDs.has(source) || !visibleIDs.has(target) || [...visibleEdges, ...supplementalEdges].some((e) => e.source === source && e.target === target)) continue;
      supplementalEdges.push({ id: `traffic-display:${trafficHopKey(source, target)}`, source, target,
        data: { edgeType: "routes_to" }, label: "Traffic", selectable: false, deletable: false });
    }
  }
  const markOf = (edgeID: string) => caps.canEditDesign && !edgeID.startsWith("traffic-display:") ? arrowMark(connections.byEdge.get(edgeID), connections.state) : undefined;
  const displayEdges = [...visibleEdges, ...supplementalEdges].map((edge) => {
    const from = edge.source === internetDisplayID ? "internet" : edge.source;
    const key = trafficHopKey(from, edge.target);
    const onPath = journeyHopKeys.has(key);
    const severed = inFailureLab && !!currentSimulation && !!edge.data?.severed;
    const activeHop = trafficVisible ? traffic.active?.hops.find((h) => trafficHopKey(h.From, h.To) === key) : undefined;
    const activeDns = trafficVisible && traffic.active?.dns && trafficHopKey(traffic.active.dns.From, traffic.active.dns.To) === key;
    const dnsEdge = edge.id === "traffic-display:dns-lookup";
    const aliasEdge = nodes.find((n) => n.id === edge.source)?.data.capability.design_alias === edge.target;
    const hop = activeHop ?? selectedFlow?.Hops?.findLast((h) => trafficHopKey(h.From, h.To) === key);
    const step = traffic.steps.findIndex((s) => s.dns ? trafficHopKey(s.dns.From, s.dns.To) === key : s.hops.some((h) => trafficHopKey(h.From, h.To) === key));
    const label = aliasEdge ? "Resolves to ALB address" : edge.id.startsWith("traffic-display:") ? edge.label : edge.data?.edgeType ? arrowLabel(edge.data.edgeType, edge.data.purpose) : edge.label;
    // While drawing, an arrow shows the server's answer about it. The other modes show what a test found.
    const mark = markOf(edge.id);
    const says = aliasEdge || edge.id.startsWith("traffic-display:") || !edge.data?.edgeType || saysMore(edge.data.edgeType, edge.data.purpose) ? String(label ?? "") : "";
    const number = trafficVisible && onPath ? `${activeHop || activeDns ? traffic.index + 1 : step + 1}` : "";
    const color = severed || mark?.kind === "refused" ? "var(--danger-ink)" : mark?.kind === "warning" || mark?.kind === "accepted" ? "var(--warning-ink)" : dnsEdge ? "var(--cyan-ink)" : onPath && hop && !hop.Allowed ? hop.NotAssessable ? "var(--muted)" : "var(--warning-ink)" : onPath ? "var(--purple-ink)" : "var(--subtle)";
    return { ...edge, type: "traffic", animated: false,
      ariaLabel: [`${labelForNode(from)} to ${labelForNode(edge.target)}`, label, mark?.name].filter(Boolean).join(". "),
      label: number ? `${number}. ${label}` : label,
      markerEnd: { type: MarkerType.ArrowClosed, color, width: 18, height: 18 },
      style: { stroke: color, strokeWidth: activeHop || activeDns ? 3.5 : onPath || edge.selected ? 2.5 : 1.7,
        strokeDasharray: dnsEdge || aliasEdge || severed || mark?.kind === "accepted" || onPath && hop && !hop.Allowed ? "6 4" : undefined,
        opacity: trafficVisible && !onPath && !severed ? 0.25 : 1 },
      data: { ...edge.data!, mark, says: number && says ? `${number}. ${says}` : number || says || undefined, traffic: activeHop || activeDns ? { active: true, allowed: activeHop?.Allowed, unchecked: activeHop?.NotAssessable, kind: activeDns ? "dns" as const : undefined, playing: traffic.playing,
        reducedMotion: traffic.reducedMotion, duration: traffic.duration, packetKey: traffic.packetKey } : undefined } };
  });
  const simulationStatus = !simError && simulationShown && <SimulationStatus result={simulationShown} runKind={currentSimulation ? "fault" : "baseline"} labelForNode={labelForNode} animationStep={animStep} journeyLabel={journeyLabel}
    onSetCapacity={() => openWorkload("capacity")} />;
  // The answer for a fault stands at the top of the panel, so a new one is brought into view.
  const labRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (currentSimulation) labRef.current?.scrollTo(0, 0); }, [currentSimulation]);
  // A warning can be accepted after the test. The answers about the drawing say what is accepted now.
  const testShown = currentTest && connections.state === "ready" ? { ...currentTest, result: withAccepted(currentTest.result, connections.byEdge) } : currentTest;
  // In Test every arrow shows the server's answer for it, unless traffic is being played over the arrows.
  const answersShown = mode === "simulate" && !trafficVisible ? testShown : null;
  const answeredEdges = answersShown ? withAnswers(displayEdges, answersShown.result, resultEdgeID, labelForNode, (id) => edges.some((e) => e.id === id)) : displayEdges;
  // The arrow that is being added shows where it will run.
  const shownEdges = withRoutes(connectionPicker && !connectionPicker.edgeID ? [...answeredEdges, {
    ...connectionPicker.connection, id: "connection-preview", type: "traffic", label: "New connection", data: { edgeType: "routes_to", says: "New connection" },
    selectable: false, deletable: false, style: { stroke: "var(--accent)", strokeWidth: 2, strokeDasharray: "5 4" },
  }] : answeredEdges, displayNodes, placing.walking || undefined);
  const drawnEdges = sameArrows([...relations, ...shownEdges]);
  const room = roomAround(sticksOut(shownEdges, displayNodes));
  useEffect(() => { roomRef.current = room; });

  // ---- PC-173: following and feeding the local run ----------------------------------------
  useEffect(() => {
    if (!localOpen && !localActive) return;
    let closed = false;
    void getLocalView(sessionIDRef.current).then((v) => { if (!closed) setLocalView(v); }).catch(() => undefined);
    const close = streamLocalView(sessionIDRef.current, (v) => { if (!closed) setLocalView(v); });
    return () => { closed = true; close(); };
  }, [localOpen, localActive]);

  useEffect(() => {
    const status = localView?.timeline.status;
    if (!status) return;
    const done = finishedTransition(localPrevStatus.current as never, status);
    localPrevStatus.current = status;
    if (!done) return;
    const text = done === "ready" ? "Your local environment is ready." : "The local build failed. Open the local environment panel for the reason.";
    setLocalToast(text);
    try { if (typeof Notification !== "undefined" && Notification.permission === "granted" && document.hidden) new Notification("Preflight", { body: text }); } catch { /* notifications are a convenience */ }
  }, [localView?.timeline.status]);

  // While the environment is up, every edit to the design is sent on (the server builds when the
  // person pauses, and tells us "changes pending" until then).
  useEffect(() => {
    if (!localActive || nodes.length === 0) return;
    if (localSubmittedKey.current === null || localSubmittedKey.current === docKey) return;
    const timer = setTimeout(() => {
      localSubmittedKey.current = docKey;
      submitLocalDesign(sessionIDRef.current, serialize(nodes, edges)).catch((e) => setLocalError(e instanceof Error ? e.message : String(e)));
    }, 600);
    return () => clearTimeout(timer);
    // docKey is the whole serialized design; nodes/edges only feed it.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [localActive, docKey]);

  // Live journeys (PC-172): assess the design as it is now (so the static answer is for this very
  // design), then ask the server to run the chosen journeys and compare.
  const runJourneysLive = async (ids: string[], request: LiveRequest) => {
    const design = designRef.current;
    setLiveBusy(true);
    setLiveError(null);
    try {
      const inputKey = simulationInputKey;
      const assessed = await assessDesign(serialize(nodes, edges), buildWorkload(workloadForm));
      const out = await runLiveJourneys(sessionIDRef.current, assessed.version_number, ids.map((id) => ({ id, request })));
      if (designRef.current !== design) return;
      setLiveReport({ inputKey, journeys: out.journeys });
    } catch (e) {
      if (designRef.current !== design) return;
      setLiveError(refusalInWords(e instanceof Error ? e.message : String(e)));
    } finally {
      setLiveBusy(false);
    }
  };

  const buildLocally = () => {
    setLocalError(null);
    try { if (typeof Notification !== "undefined" && Notification.permission === "default") void Notification.requestPermission(); } catch { /* optional */ }
    localSubmittedKey.current = docKey;
    submitLocalDesign(sessionIDRef.current, serialize(nodes, edges))
      .then(() => { setLocalOpen(true); })
      .catch((e) => { setLocalError(e instanceof Error ? e.message : String(e)); });
  };

  return (
    <div className="app-shell">
      <a href="#main-content" className="skip-link button-link">Skip to workspace</a>
      <aside className="app-navigation" aria-label="Workspace navigation">
        <button className="workspace-brand icon-action" aria-label="Preflight home" title="Preflight home" onClick={() => goTo("design")}>
          <svg aria-hidden width="23" height="23" viewBox="0 0 24 24" fill="none"><path d="M5 18V6h7a4 4 0 010 8H9" stroke="currentColor" strokeWidth="2" strokeLinecap="round"/><path d="M15 16l3 3 4-5" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round"/></svg>
        </button>
        <div className="navigation-label">Architect workspace</div>
        <nav data-testid="mode-bar" aria-label="Workspace modes">
          {MODES.map((m) => (
            <button key={m.id} data-mode={m.id} aria-label={m.label} title={m.label} onClick={() => goTo(m.id)}
              aria-current={mode === m.id ? "page" : undefined}
              className={`mode-button icon-action quiet-action${mode === m.id ? " active" : ""}`}>
              <WorkspaceIcon mode={m.id} /><span className="navigation-tooltip" aria-hidden>{m.label}</span>
            </button>
          ))}
        </nav>
        <div className="navigation-footer">
          <button className="icon-action quiet-action" data-testid="open-settings" aria-label="Settings" title="Settings" onClick={() => setShowSettings(true)}>
            <svg width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="3" /><path d="M19.4 15a1.7 1.7 0 00.3 1.9l.1.1a2 2 0 11-2.8 2.8l-.1-.1a1.7 1.7 0 00-1.9-.3 1.7 1.7 0 00-1 1.5V21a2 2 0 11-4 0v-.1a1.7 1.7 0 00-1.1-1.5 1.7 1.7 0 00-1.9.3l-.1.1a2 2 0 11-2.8-2.8l.1-.1a1.7 1.7 0 00.3-1.9 1.7 1.7 0 00-1.5-1H3a2 2 0 110-4h.1a1.7 1.7 0 001.5-1.1 1.7 1.7 0 00-.3-1.9l-.1-.1a2 2 0 112.8-2.8l.1.1a1.7 1.7 0 001.9.3h0a1.7 1.7 0 001-1.5V3a2 2 0 114 0v.1a1.7 1.7 0 001 1.5h0a1.7 1.7 0 001.9-.3l.1-.1a2 2 0 112.8 2.8l-.1.1a1.7 1.7 0 00-.3 1.9v0a1.7 1.7 0 001.5 1H21a2 2 0 110 4h-.1a1.7 1.7 0 00-1.5 1z" /></svg>
          </button>
          <ThemeToggle />
        </div>
      </aside>
      <main className="workspace-main" id="main-content" tabIndex={-1}>
        <header className="workspace-header">
          <div className="workspace-breadcrumb"><span className="header-product">Preflight</span><span aria-hidden>/</span><strong>Architecture workspace</strong></div><span className="header-mode">{MODES.find((m) => m.id === mode)?.label}</span>
          <span className="session-pill" data-testid="session-label" title="A test or a fault keeps the design as a version. Analyze and Report show them.">{latestVersion === null ? "No version yet" : `Version ${latestVersion}`}</span>
        </header>
      {showSettings && <SettingsPanel onClose={() => setShowSettings(false)} />}
      {showOpen && <OpenDesignDialog replaces={nodes.length > 0} onOpen={openSavedDesign} onClose={() => setShowOpen(false)} />}
      {showExport && <ExportRepoDialog sessionID={sessionIDRef.current} canvas={serialize(nodes, edges)} name={workloadForm.name || "Preflight design"} version={latestVersion} onClose={() => setShowExport(false)} />}
      {localToast && <div className="local-toast" role="status" data-testid="local-toast"><span>{localToast}</span><button className="icon-action quiet-action" onClick={() => setLocalToast(null)} aria-label="Dismiss">×</button></div>}
      {localOpen && (
        <LocalRunPanel view={localView} error={localError} onBuild={buildLocally}
          onCancel={() => { cancelLocalRun(sessionIDRef.current).catch((e) => setLocalError(e instanceof Error ? e.message : String(e))); }}
          onStop={() => { stopLocalRun(sessionIDRef.current).then(() => { localSubmittedKey.current = null; }).catch((e) => setLocalError(e instanceof Error ? e.message : String(e))); }}
          onClose={() => setLocalOpen(false)}
          onJumpToNode={(id) => setSelectedNodeID(id)}>
          <LiveJourneysSection
            journeys={(buildWorkload(workloadForm).journeys ?? []).map((j) => ({ id: j.id, name: j.name ?? j.id }))}
            ready={!!localView?.timeline.hasEnvironment && localView.timeline.status === "ready"}
            busy={liveBusy} report={liveReport?.journeys ?? null} stale={!!liveReport && liveReport.inputKey !== simulationInputKey} error={liveError}
            onRun={(ids, request) => void runJourneysLive(ids, request)}
            onJumpToNode={(id) => setSelectedNodeID(id)} />
          <details data-testid="local-faults" style={{ borderTop: "1px solid var(--line)", marginTop: 10, paddingTop: 8 }}>
            <summary>Faults on your machine</summary>
            {!localView?.timeline.hasEnvironment ? <p style={{ fontSize: 12 }}>Build the environment first.</p>
              : nodes.filter((n) => n.data.appLink).length === 0 ? <p style={{ fontSize: 12 }}>Link an app to a service first.</p>
              : <FaultTester sessionID={sessionIDRef.current} apps={nodes.filter((n) => n.data.appLink).map((n) => ({ id: n.id, label: n.data.label }))} />}
          </details>
          <details data-testid="local-loads" style={{ borderTop: "1px solid var(--line)", marginTop: 10, paddingTop: 8 }}>
            <summary>Load test on your machine</summary>
            {!localView?.timeline.hasEnvironment ? <p style={{ fontSize: 12 }}>Build the environment first.</p>
              : nodes.filter((n) => n.data.appLink).length === 0 ? <p style={{ fontSize: 12 }}>Link an app to a service first.</p>
              : <LoadTester sessionID={sessionIDRef.current} apps={nodes.filter((n) => n.data.appLink).map((n) => ({ id: n.id, label: n.data.label }))} />}
          </details>
        </LocalRunPanel>
      )}
      {mode === "report" ? (
        <ReportView sessionID={sessionIDRef.current} onReprice={repriceCurrentDesign} nameOf={nameInAnyVersion} journeyName={(id) => journeys.find((j) => j.id === id)?.name || namesSeen[`"${id}"`] || id} />
      ) : mode === "analyze" ? (
        <div className="analyze-page">
          <AnalyzeView sessionID={sessionIDRef.current} latestVersion={latestVersion} nameOf={nameInAnyVersion} />
          <CodePrivacyPanel sessionID={sessionIDRef.current} />
          <CodeAnalysisPanel sessionID={sessionIDRef.current} canvas={serialize(nodes, edges)} />
        </div>
      ) : (
    <>
      <div className="canvas-toolbar" role="toolbar" aria-label="Architecture tools">
        <div className="toolbar-main-row">
          <WorkspaceSteps mode={mode} onGo={goTo} />
          {caps.canEditDesign && <>
            <button className="library-toggle" onClick={() => {
              if (showLibrary && !libraryShown) { setSelectedNodeID(null); setShowWorkloadForm(false); } else setShowLibrary(!showLibrary);
            }} aria-pressed={libraryShown} title="Show or hide the service library">Library</button>
            <button
              id="open-workload"
              onClick={() => { if (!showWorkloadForm) setSelectedNodeID(null); setShowWorkloadForm((v) => !v); }}
              aria-pressed={showWorkloadForm}
              title="Set traffic, capacity and requirements for your design"
            >Workload</button>
            <MoreMenu actions={[
              { testID: "save-design", label: "Save design", disabled: nodes.length === 0, onSelect: () => saveDesign(workloadForm.name, savedDesignText(serialize(nodes, edges), buildWorkload(workloadForm))) },
              { testID: "open-design", label: "Open a saved design", onSelect: () => setShowOpen(true) },
              { testID: "canvas-json-toggle", label: "View JSON", on: showJSON, onSelect: () => setShowJSON((v) => !v) },
              { testID: "open-export", label: "Export as code", disabled: nodes.length === 0, onSelect: () => setShowExport(true) },
              { testID: "open-local-run", label: "Local environment", onSelect: () => { setLocalOpen(true); setSelectedNodeID(null); setShowWorkloadForm(false); } },
              { testID: "arrange-canvas", label: "Arrange", disabled: nodes.length === 0, onSelect: arrangeCanvas },
              { testID: "clear-architecture", label: "Clear design", disabled: templateLoading || simBusy || nodes.length === 0, onSelect: clearArchitecture },
            ]} />
          </>}
          <button onClick={() => showNetwork(!network)} aria-pressed={network} data-testid="show-network" title="Show or hide the VPCs and subnets. The design stays the same.">Show network</button>
          {selectedNodeID && <span className={inFailureLab ? "toolbar-selection" : "visually-hidden"} role="status">Selected: <strong>{selectedNodeLabel ?? selectedNodeID}</strong></span>}
          {caps.canInjectFaults && <>
            <button onClick={killSelectedNode} disabled={!selectedNodeID || simBusy} className="danger-action">
              {simBusy ? "Simulating..." : "Kill selected service"}
            </button>
            {simSummary && <button onClick={clearSimulation} disabled={simBusy} data-testid="clear-result">Clear result</button>}
          </>}
          {mode === "simulate" && <button ref={flowButtonRef} onClick={() => setFlowOpen((v) => !v)} disabled={nodes.length === 0} aria-pressed={flowOpen} data-testid="open-flow-trace" title="Pick where traffic starts and ends, and check that one path">Check one path</button>}
          {(caps.canEditDesign || mode === "simulate") && <>
            {nodes.length === 0 && <span className="toolbar-why" id="test-why">Draw something to test</span>}
            <button className="primary-action toolbar-test-action" disabled={testBusy || simBusy || nodes.length === 0} aria-describedby={nodes.length === 0 ? "test-why" : undefined}
              data-testid={mode === "simulate" ? "run-baseline" : "test-design"} onClick={() => void testNow()}>
              {testBusy ? "Testing…" : mode === "simulate" && (test || testFailed) ? "Test again" : "Test design"}
            </button>
          </>}
        </div>
        {templateError && <div className="toolbar-error" role="alert">{templateError}</div>}
      </div>
      {/* What was typed stays while the design is edited. */}
      {trafficVisible && <TrafficPlayer journeys={playerJourneys} selectedJourneyID={selectedJourneyID} onSelectJourney={selectTrafficJourney}
        flow={selectedFlow} playback={traffic} labelForNode={labelForNode} busy={simBusy}
        stale={selectedJourneyID === FLOW_CHECK_JOURNEY_ID ? !!flowCheck : simulationStale || testStale}
        onFocus={() => void fitCanvas()}
        onClose={() => { traffic.pause(); setTrafficEnabled(false); }} />}
    <div className="workspace">
      {caps.showsAuthoringPanels && showLibrary && <Palette hidden={!libraryShown} onPlace={(nodeType, serviceID) => placeService(nodeType, serviceID)} onDrag={(service) => { dragged.current = service; if (!service) placing.clearHints(); }}>
        <div className="library-template">              <label className="toolbar-field template-field">
                <span>Start from a template</span>
                <select
                  value=""
                  aria-label="Start from a template"
                  disabled={templatesFetching || templateLoading || templateList.length === 0}
                  onChange={(e) => requestTemplate(e.target.value)}
                  data-testid="template-picker"
                >
                  <option value="">{templatesFetching ? "Loading templates…" : templateLoading ? "Opening the template…" : templateList.length ? "Choose a template…" : "No templates available"}</option>
                  {templateList.map((t) => <option key={t.id} value={t.id} title={t.description}>{t.label ? `${t.name} (${t.label})` : t.name}</option>)}
                </select>
              </label>
</div>
        {templateListError && <div className="template-load-error" role="alert"><p>{templateListError}</p><button onClick={() => { setTemplatesFetching(true); setTemplateListError(null); setTemplateRetry((value) => value + 1); }}>Retry templates</button></div>}
        {loadedTemplate && <div className="template-context" data-testid="loaded-template"><strong>{loadedTemplate.name}</strong><details><summary>About this template</summary><p>{loadedTemplate.description}</p>{loadedTemplate.note && <p data-testid="template-note">{loadedTemplate.note}</p>}</details></div>}
      </Palette>}
      <div className="canvas-column">
        {inFailureLab && simError ? <div className="status-strip mode-error" role="alert">
          <span>Couldn't run this failure. {refusalInWords(simError)}</span>
          {refusalInWords(simError) !== simError && <button onClick={() => openWorkload(refusedField(simError))}>Open Workload</button>}
        </div>
          : mode !== "simulate" && (simulationStale || testStale && !currentSimulation) && !simBusy ? <div className="status-strip results-stale" role="status" data-testid="results-stale">{DESIGN_CHANGED}</div>
          : null}
        <div className="canvas-stage" data-editable={caps.canEditDesign}
          onKeyDownCapture={(event) => {
            if (event.key !== "Enter" || !(caps.canEditDesign || answersShown) || !(event.target instanceof Element)) return;
            const service = caps.canEditDesign ? event.target.closest(".react-flow__node")?.getAttribute("data-id") : null;
            if (service && pickStep(service)) { event.preventDefault(); event.stopPropagation(); return; }
            const focused = caps.canEditDesign && event.target.classList.contains("react-flow__node") ? event.target.getAttribute("data-id") : null;
            if (focused && nodes.some((n) => n.id === focused)) { setSelectedNodeID(focused); setShowWorkloadForm(false); return; }
            const element = event.target.closest(".react-flow__edge");
            const edge = edges.find((item) => item.id === element?.getAttribute("data-id"));
            if (!element || !edge) return;
            event.preventDefault(); event.stopPropagation();
            if (answersShown) { openAnswer(edge.id); return; }
            const bounds = element.getBoundingClientRect();
            editConnection(edge, { x: bounds.x + bounds.width / 2, y: bounds.y + bounds.height / 2 });
          }} ref={wrapperRef} tabIndex={-1} onDragOver={caps.canEditDesign ? onDragOver : undefined} onDrop={caps.canEditDesign ? onDrop : undefined}
          onDragLeave={(event) => { if (!event.currentTarget.contains(event.relatedTarget as globalThis.Node | null)) placing.clearHints(); }}
          onFocusCapture={(event) => setFocusedID((event.target as Element).closest(".react-flow__node")?.getAttribute("data-id") ?? null)}
          onBlurCapture={() => setFocusedID(null)}>
          <ReactFlow
            nodes={displayNodes}
            edges={drawnEdges}
            nodeTypes={nodeTypes}
            edgeTypes={edgeTypes}
            onNodesChange={placing.onNodesChange}
            onEdgesChange={onEdgesChange}
            onConnect={onConnect}
            // An arrow can be let go anywhere on a box, not only on its dots.
            onConnectEnd={(event, { isValid, fromNode }) => {
              if (isValid || !fromNode || !("clientX" in event)) return;
              const onto = document.elementFromPoint(event.clientX, event.clientY)?.closest(".react-flow__node")?.getAttribute("data-id");
              if (onto && onto !== fromNode.id && containerRank(nodes.find((n) => n.id === onto)?.data.serviceID) > 0) onConnect({ source: fromNode.id, target: onto, sourceHandle: null, targetHandle: null });
            }}
            connectOnClick={false} // else a click on a dot waits, unseen, for a second click
            connectionLineComponent={ArrowPreview}
            onEdgeClick={(event, edge) => {
              if (answersShown) { openAnswer(edge.id); return; }
              const bounds = event.currentTarget.getBoundingClientRect();
              editConnection(edge, { x: event.clientX || bounds.x + bounds.width / 2, y: event.clientY || bounds.y + bounds.height / 2 });
            }}
            onNodeClick={onNodeClick}
            onNodesDelete={onNodesDelete}
            onDelete={({ nodes: gone, edges: lines }) => rememberRemoval(gone, lines)}
            onPaneClick={() => setSelectedNodeID(null)}
            // A selected container must stay BEHIND the resources drawn inside it (PC-105):
            // React Flow's default raises a selected node, which would cover its own
            // children and make them unclickable.
            elevateNodesOnSelect={false}
            // Authoring is Design's alone (PC-104): in every other mode the canvas is a
            // read-only picture of what the server computed — selectable, never editable.
            nodesDraggable={caps.canEditDesign}
            nodesConnectable={caps.canEditDesign}
            // A click that adds a step to a traffic path must not also select the service, ready to be deleted.
            elementsSelectable={pickingPath === null}
            deleteKeyCode={caps.canEditDesign && pickingPath === null ? DELETE_KEYS : null}
            ariaLabelConfig={caps.canEditDesign ? DRAWING_LABELS : READ_ONLY_LABELS}
            minZoom={0.25} // so that a tall design still fits beside the results on a small screen
            onMove={(event) => { if (event) ownView.current = true; }}
          >
            <DotSize />
            <Background gap={12} size={1} color="var(--line-strong)" />
            <Controls fitViewOptions={{ padding: room, maxZoom: 1 }} onZoomIn={() => { ownView.current = true; }} onZoomOut={() => { ownView.current = true; }} onFitView={() => { ownView.current = false; }} />
          </ReactFlow>
          {nodes.length === 0 && caps.canEditDesign && <div className="canvas-empty">
            <div className="empty-diagram" aria-hidden><span /><i /><span /><i /><span /></div>
            <h1>Draw your design</h1>
            <p>Drag services here from the library, join them with arrows, then press Test design.</p>
            <button onClick={() => { flushSync(() => setShowLibrary(true)); librarySearch()?.focus(); }}>Find a service</button>
            <small>Or start from a template in the library.</small>
          </div>}
          {nodes.length > 0 && caps.canEditDesign && (
            <div className="canvas-view-hint">{pickingPath !== null ? "Click services in the order traffic reaches them." : "Click a service to see its settings, or an arrow to change it."}</div>
          )}
        {/* Always in the page, so that a screen reader hears the offer. */}
        <div className="undo-offer" role="status" data-testid="undo-offer" data-shown={!!undoOffer}>
          {undoOffer && <><span>{undoOffer.what}</span>{undoOffer.before && <button onClick={undoRemoval}>Undo</button>}<button className="icon-action quiet-action" aria-label="Dismiss" onClick={() => setRemoved(null)}>×</button></>}
        </div>
        <div className="toolbar-context-row">
          {caps.canEditDesign ? (
            <span id="connection-guide">
              <span className="connection-guide-arrow" aria-hidden>↗</span>
              Drag from a dot on one service to another to draw an arrow. Arrows show where data flows.
            </span>
          ) : (
            <span data-testid="canvas-hint">{canvasHint(mode, journeys.length > 0, journeyNodeIDs.size > 0)}</span>
          )}
          <ConnectionCounts services={authoredVisibleNodes.filter((n) => !isConfigurationNode(n)).length} connections={caps.canEditDesign ? visibleEdges.length : null} state={caps.canEditDesign ? connections.state : "empty"}
            marks={countMarks(visibleEdges.map((edge) => ({ id: edge.id, mark: markOf(edge.id) })))} nameOf={arrowName}
            onShow={showArrow} onOpen={openArrow} onRetry={connections.retry} />
        </div>
          {showJSON && caps.canEditDesign && <button className="json-close" onClick={() => setShowJSON(false)}>Close JSON</button>}
          {showJSON && caps.canEditDesign && (
            <pre
              style={{
                position: "absolute",
                right: 8,
                top: 44,
                maxWidth: 420,
                maxHeight: "80%",
                overflow: "auto",
                background: "var(--ink)",
                color: "var(--line)",
                padding: 12,
                borderRadius: 6,
                fontSize: 11,
                zIndex: 10,
              }}
            >
              {JSON.stringify(doc, null, 2)}
            </pre>
          )}
        </div>
      </div>
      {caps.showsAuthoringPanels && showWorkloadForm && (
        <aside className="workspace-panel workload-drawer" aria-label="Workload">
          <div className="drawer-heading"><h2>Workload</h2><button className="icon-action quiet-action" onClick={() => { setShowWorkloadForm(false); document.getElementById("open-workload")?.focus(); }} aria-label="Close workload">×</button></div>
          <WorkloadForm key={designCount} {...workloadFormProps} />
        </aside>
      )}
      {selectedNode && caps.showsAuthoringPanels && !showWorkloadForm && (
        <Inspector
          key={selectedNode.id}
          node={selectedNode}
          onClose={() => setSelectedNodeID(null)}
          onDelete={() => deleteService(selectedNode.id)}
          nodes={nodes.map((n) => ({ ...n, data: { ...n.data, subnetFact: factByNode.get(n.id) } }))}
          edges={edges}
          onRename={renameNode}
          onAttach={attachResources}
          onCreateResource={createResource}
          onChange={updateNodeSizing}
          onSettingsChange={updateNodeSettings}
          connectable={caps.canEditDesign ? authoredVisibleNodes.filter((n) => n.id !== selectedNode.id && !isConfigurationNode(n)).map((n) => ({ id: n.id, label: n.data.label })) : []}
          onConnectTo={(target) => onConnect({ source: selectedNode.id, target, sourceHandle: null, targetHandle: null })}
          onServiceChange={updateNodeServiceID}
          onSecurityGroupRulesChange={updateNodeSecurityGroupRules}
          onAppLinkChange={updateNodeAppLink}
          canEdit={caps.canEditDesign}
          onPlacementChange={updateNodePlacement}
          routeTargets={routeTargets}
          onRoutesChange={updateNodeRoutes}
          onNACLRulesChange={updateNodeNACLRules}
          workloadRegions={buildWorkload(workloadForm).regions ?? []}
          capacity={<InspectorCapacity service={services.find((s) => s.id === selectedNode.id)} value={workloadFormProps.value} onChange={workloadFormProps.onChange} />}
        />
      )}
      {flowOpen && <aside className="test-results" aria-label="Check one path" hidden={mode !== "simulate"}><FlowTracePanel key={designCount} options={flowNodeOptions(doc.nodes)} busy={simBusy} designKey={simulationInputKey} onFindPaths={findPathsForFlow} onCheck={checkChosenFlow} inWords={refusalInWords} onClose={() => { setFlowOpen(false); flowButtonRef.current?.focus(); }} /></aside>}
      {mode === "simulate" && !flowOpen && <TestResults test={testShown ?? test} failed={testFailed} stale={testStale} busy={testBusy} empty={nodes.length === 0} journeys={journeys}
        names={labelForNode} typeName={(id) => { const drawn = edges.find((e) => e.id === id)?.data; return drawn && arrowLabel(drawn.edgeType, drawn.purpose); }}
        shownEdges={new Set(visibleEdges.map((e) => e.id))} selectedEdge={resultEdgeID} picked={resultPicked} onSelectEdge={openAnswer} onTest={() => void testNow()} onOpenConnection={openConnection}
        drawnAnswer={(id) => connections.byEdge.get(id)} onAccept={acceptWarning} onWithdraw={withdrawAcceptance} onStatePort={statePort} onStateSetting={stateSetting} onOpenWorkload={openWorkload} onDraw={() => goTo("design")} onOpenSettings={openSettings} onBreak={() => goTo("failure_lab")} onFollow={followResult} />}
      {inFailureLab && (
        <div className="failure-lab-column" ref={labRef}>
          <span className="visually-hidden" role="status">{currentSimulation ? faultHeadline(currentSimulation).text : ""}</span>
          {currentSimulation && simulationStatus}
          <FailureLab
            sessionID={sessionIDRef.current}
            nodes={nodes}
            edges={edges}
            regions={buildWorkload(workloadForm).regions ?? []}
            busy={simBusy}
            onRun={(f) => void runFaults(f)}
            onRerunAll={() => void rerunAllScenarios()}
            results={scenarioResults?.results ?? null}
            resultsVersion={scenarioResults?.version ?? null}
            resultsStale={!!scenarioResults && scenarioResults.inputKey !== simulationInputKey}
            labelForNode={labelForNode}
            journeyLabel={journeyLabel}
          />
          {!currentSimulation && simulationStatus}
          <JourneyPanel
            journeys={journeys}
            flowDetail={simulationShown ? simulationShown.flow_detail ?? [] : null}
            stale={simulationStale || testStale}
            latency={simulationShown?.latency}
            load={simulationShown?.load ?? null}
            labelForNode={labelForNode}
            selectedJourneyID={selectedJourneyID}
            onSelectJourney={selectTrafficJourney}
            onFollow={follow}
          />
        </div>
      )}
    </div>
    </>
      )}
      </main>
      {pendingTemplate && <TemplateConfirmation name={pendingTemplate.name}
        onCancel={() => setPendingTemplate(null)}
        onProceed={() => { const id = pendingTemplate.id; setPendingTemplate(null); void loadTemplate(id); }} />}
      {connectionPicker && caps.canEditDesign && (!connectionPicker.edgeID || pickedEdge) && <ConnectionPicker
        doc={doc} sessionID={sessionIDRef.current} nodes={nodes} labelForNode={labelForNode} anchor={connectionPicker.anchor}
        edge={{ id: connectionPicker.edgeID ?? connectionPicker.newID!, from: connectionPicker.connection.source, to: connectionPicker.connection.target,
          meaning: pickedEdge && { edge_type: pickedEdge.data!.edgeType, purpose: pickedEdge.data!.purpose } }}
        onChoose={chooseConnection} onSettings={updateNodeSettings} onAccept={acceptWarning}
        onWithdraw={withdrawAcceptance} onOpenWorkload={openWorkload}
        onDelete={deletePickedConnection} onClose={() => setConnectionPicker(null)} />}

    </div>
  );
}

export default function App() {
  return (
    <ReactFlowProvider>
      <CanvasInner />
    </ReactFlowProvider>
  );
}

function WorkspaceIcon({ mode }: { mode: Mode }) {
  const paths: Record<Mode, string> = {
    design: "M3 3h6v6H3z M15 3h6v6h-6z M3 15h6v6H3z M15 15h6v6h-6z M9 6h6 M6 9v6 M18 9v6 M9 18h6",
    simulate: "M8 4l12 8-12 8z",
    failure_lab: "M9 3h6 M10 3v6L4 19a1 1 0 001 2h14a1 1 0 001-2L14 9V3 M7 15h10",
    analyze: "M4 20V12 M10 20V4 M16 20V9 M22 20H2",
    report: "M14 3H5v18h14V8z M14 3v5h5 M8 12h8 M8 16h6",
  };
  return <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[mode]} /></svg>;
}
