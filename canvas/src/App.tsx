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
import "./networkHelp.css";
import "./vpcEndpoints.css";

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
import { contentOf, openContent, storedOf, withParts, type OpenDesign } from "./projectContent";
import { ProjectBar } from "./ProjectBar";
import { ProjectDetails, type ProjectField } from "./ProjectDetails";
import { detailsOf, projectFormOf } from "./projectForm";
import { ProjectNotices } from "./ProjectNotices";
import { ProjectRouter } from "./ProjectRouter";
import { createProject, getProject, type ProjectContent } from "./projects";
import { dropCopy } from "./projectSaver";
import { movedTo, whyNot } from "./projectStart";
import { go } from "./route";
import { browserStorage, useProjectSaving, type OpenedProject } from "./useProjectSaving";
import { ConnectionPicker, type CardAnchor } from "./ConnectionPicker";
import { ConnectionCounts } from "./ConnectionCounts";
import { arrowMark, countMarks } from "./connectionAnswers";
import { sticksOut, withRoutes } from "./drawnArrows";
import { keeper } from "./steady";
import { ArrowPreview, DotSize } from "./ArrowHandles";
import { arrowLabel, saysMore, type ArrowMeaning } from "./connectionChoices";
import { NotTested, type WarningToAccept } from "./warningAcceptance";
import { useConnectionAnswers } from "./useConnectionAnswers";
import { VPCEndpointDialog, type EndpointAsk } from "./VPCEndpointDialog";
import { PrivateWayOffer } from "./PrivateWayOffer";
import type { EndpointPlan } from "./vpcEndpointsApi";
import { useServiceCatalog } from "./useServiceCatalog";
import { useTheme } from "./ThemeToggle";
import { SettingsPanel } from "./SettingsPanel";
import { LocalProblem, LocalRunPanel } from "./LocalRunPanel";
import { sampleLinked, useSampleCode, withSampleCode } from "./sampleCode";
import { CodeAnalysisPanel } from "./CodeAnalysisPanel";
import { LiveJourneysSection } from "./LiveJourneysSection";
import { FaultTester } from "./FaultTester";
import { ExportRepoDialog } from "./ExportRepoDialog";
import { LoadTester } from "./LoadTester";
import { FINISHED, useLocalRun } from "./useLocalRun";
import { isBusy, namesWithKind, statusLine, STOPPING } from "./localRun";
import { LiveBar } from "./LiveBar";
import { LiveHeads } from "./LiveArrow";
import { LivePartNote } from "./LivePartNote";
import { LiveTrafficContext, NO_TRAFFIC, useLiveTraffic } from "./useLiveTraffic";
import { useTestTraffic } from "./useTestTraffic";
import { GoldenNode } from "./GoldenNode";
import { Inspector } from "./Inspector";
import { boundsOf, boxesAt, CARD_WIDTH, CONTAINER_SIZE, containerRank, NAME_LINE, overlaps, rectOf } from "./containment";
import { arrange, saveNetworkChoice, savedNetworkChoice, switchView } from "./arrange";
import { arrowWords, boxParts, chosenWords, dropsInWords, isRelation, nameBelow, placeInto, placeOf, relationShown, summaryOf, takes, type Design } from "./placement";
import { RelationEdge } from "./RelationEdge";
import { PAD, TITLE } from "./boxRoom";
import { usePlacing } from "./usePlacing";
import { coveredBelow, KEY, typing, useParts, type More } from "./useParts";
import { keepingMoves } from "./moves";
import { PartsBar } from "./PartsBar";
import { PartsMenu } from "./PartsMenu";
import { SnapLines } from "./SnapLines";
import { RulerLines, Rulers } from "./Rulers";
import { useRulers } from "./useRulers";
import { canvasHint, capabilities, type Mode } from "./modes";
import { DRAW_AN_ARROW, nextStep } from "./nextStep";
import { AnalyzeView } from "./analyze/AnalyzeView";
import { CodePrivacyPanel } from "./CodePrivacyPanel";
import { listTemplates, getTemplate, simulateFaults, evaluateScenarios, type TemplateMeta, type Fault, type ScenarioResult } from "./api";
import { FailureLab } from "./FailureLab";
import { nextName, unnamed } from "./copyParts";
import { labelForService } from "./awsIcons";
import { ServiceMark } from "./ServiceMark";
import { connectionsUnchecked, type AWSServiceCatalogEntry } from "./awsCatalog";
import { searchOrder } from "./serviceLibrary";
import { AvailabilityLine } from "./ServiceAvailabilityNote";
import { LibraryCoverage, LibraryHint } from "./LibraryCoverage";
import { killedTargets } from "./faultBuilder";
import { APIError, acceptRisk, withdrawRisk, assessCanvas, describeSimError, findFlowPaths, checkFlow, type FlowPath, type JourneyFlowResult, type CheckedConnection, type DesignFix, type MissingSetting, type SimulateResponse } from "./api";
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
import { PreflightMark } from "./PreflightMark";
import { WorkspaceSteps } from "./WorkspaceSteps";
import { useDesignTest } from "./useDesignTest";
import { breaksRules } from "./refusedDrawing";
import { useFocusAfter } from "./useFocusAfter";
import { alongArrows, endsOf, serverText, withAccepted } from "./designTest";
import { applyChange } from "./canvasChange";
import { useFreshFix } from "./useFreshFix";
import { NetworkHelpContext, hintFixes, marks } from "./networkHelp";
import { useFilledIn } from "./useFilledIn";
import { INTERNET_DISPLAY_ID, TrafficEdge } from "./TrafficEdge";
import { TrafficPlayer } from "./TrafficPlayer";
import { FlowTracePanel } from "./FlowTracePanel";
import type { DeclaredJourney, Workload } from "./workloadTypes";
import { FLOW_CHECK_JOURNEY_ID, flowNodeOptions, replayPath } from "./flowTrace";
import { CapacityNote, SimulationStatus } from "./SimulationStatus";
import { DESIGN_CHANGED, drawingNames, namesKept, loadNote } from "./simulationLabels";
import { useTrafficPlayback } from "./useTrafficPlayback";
import { dnsLookupForJourney, trafficHopKey } from "./trafficPlayback";
import { SPECS, attachedResources, isConfigurationNode, outsideIn, replaceAttachment, visibleServiceNodes, type ConfigurationSpec } from "./serviceConfiguration";

const nodeTypes = { golden: memo(GoldenNode) };
const edgeTypes = { traffic: memo(TrafficEdge), tested: memo(TestedEdge), relation: memo(RelationEdge) };
const sameCards = keeper<Node<CanvasNodeData>>(), sameArrows = keeper<Edge<CanvasEdgeData>>();
const DELETE_KEYS = ["Backspace", "Delete"];
const SEVERAL_KEYS = ["Shift", "Meta", "Control"];
const SNAP = 6; // px on the screen

let nextID = 1;
// A design that was opened has ids of its own, and those are never given out again.
function freshID(prefix: string, taken: { id: string }[]): string {
  let id: string;
  do id = `${prefix}-${nextID++}`; while (taken.some((t) => t.id === id));
  return id;
}

// The design as every result is keyed on it: the drawing and the workload that go to the server. What the project is
// called, what it is for and whose it is change no result.
const inputKeyOf = (doc: ReturnType<typeof serialize>, { name: _n, description: _d, owner: _o, ...workload }: Workload) => JSON.stringify([doc, workload]);

// The design with its names, for the offer to undo.
const designKey = (nodes: Node<CanvasNodeData>[], edges: Edge<CanvasEdgeData>[], workload: WorkloadFormValue) =>
  JSON.stringify([serialize(nodes, edges), buildWorkload(onDrawing(workload, namesOf(drawnServices(nodes))))]);

// A failure that could not be tried on the design with this key.
const notTried = (err: unknown, inputKey: string) => ({ message: describeSimError(err), refused: err instanceof APIError && err.status === 422,
  unbuildable: err instanceof APIError && breaksRules(err.message), inputKey });

// Where everything lies, for an offer that is about the drawing only.
const layOf = (nodes: Node<CanvasNodeData>[]) => JSON.stringify(nodes.map((n) => [n.id, n.position]));

// Where the keys for undo are not for the drawing: text has an undo of its own, and a dialog lies over the drawing.
const notForDrawing = (target: EventTarget | null) => typing(target) || target instanceof Element && !!target.closest("dialog");

// For as long as the page is open, also after a reload. A browser that keeps nothing starts from the beginning.
const quickly = (ms: number) => window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : ms;
const LIVE_FOLDED = "preflight.live-bar-folded";
const browserSession = {
  get: (key: string) => { try { return sessionStorage.getItem(key); } catch { return null; } },
  set: (key: string, value: string) => { try { sessionStorage.setItem(key, value); } catch { /* it opens again after a reload */ } },
};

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
// An arrow or its words beside the last service are part of the drawing too, and get their room. The rulers take most of
// theirs from the margin.
const BESIDE_RULERS = { left: -14, right: 0, top: -14, bottom: 0 };
const roomAround = (more = { left: 0, right: 0, top: 0, bottom: 0 }, rulers = false) => {
  const at = (side: keyof typeof VIEW_PADDING) => `${VIEW_PADDING[side] + more[side] + (rulers ? BESIDE_RULERS[side] : 0)}px` as const;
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

  const normalizedQuery = query.trim().toLowerCase();
  const found = searchOrder(services, normalizedQuery);
  // A search shows the group of the best match first. Without one, the groups keep their order.
  const groupOrder = normalizedQuery ? [...new Set(found.map((s) => s.node_type as NodeType))] : NODE_TYPES;
  const componentGroups = groupOrder.map((nt) => ({ nodeType: nt, services: found.filter((svc) => svc.node_type === nt) }));
  const best = normalizedQuery ? found[0] : undefined;
  const known = <LibraryCoverage coverage={coverage} status={status} onRetry={retry} />;

  return (
    <aside className="workspace-panel service-library" hidden={hidden} aria-label="AWS service library" onDragEnd={() => onDrag(null)}>
      <div className="library-title"><h2>Service library</h2></div>
      {status === "failed" && known}
      <input
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" || !best) return;
          e.preventDefault();
          e.currentTarget.select(); // the next word replaces this one
          onPlace(best.node_type as NodeType, best.resource_type);
        }}
        placeholder="Search AWS services…"
        aria-label="Search AWS services"
        data-testid="library-search"
        style={{ width: "100%", boxSizing: "border-box", padding: "8px 10px", border: "1px solid var(--line)", borderRadius: 8, background: "var(--surface-soft)" }}
      />
      <p className="library-drag-hint" role="status">{!normalizedQuery ? "Click a service to add it, or drag it to where you want it." : best ? `Press Enter to add ${labelForService(best.resource_type)}, or click the one you want.` : "No service matches."}</p>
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
      {children}
      {status !== "failed" && known}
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
      // Many people press twice what they want to open. That is one service, not two. A drag is never a click.
      onClick={(e) => { if (e.detail < 2) onPlace(svc.node_type as NodeType, svc.resource_type); }}
      title={`${labelForService(svc.resource_type)} · Click to add, or drag${svc.capability_level === "UNMODELED" ? " · Service-specific checks not available yet" : ""}`}
    >
      <ServiceMark serviceID={svc.resource_type} size={22} />
      <span>{labelForService(svc.resource_type)}</span>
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
  "node.a11yDescription.keyboardDisabled": "Press Enter to open its settings, and once more to go to them. Escape comes back. Shift and Enter picks several. The arrow keys move what is picked, and Delete removes it.",
  "edge.a11yDescription.default": "Press Enter to open this connection.",
};

function CanvasInner({ opened, openFile }: { opened: OpenedProject; openFile: (text: string) => Promise<void> }) {
  const [nodes, setNodes] = useNodesState<Node<CanvasNodeData>>(opened.design.nodes);
  const [edges, setEdges, onEdgesChange] = useEdgesState<Edge<CanvasEdgeData>>(opened.design.edges);
  const [connectionPicker, setConnectionPicker] = useState<{
    connection: Connection; edgeID?: string; newID?: string; anchor: CardAnchor;
  } | null>(null);
  const [connected, setConnected] = useState(""); // the last arrow that was drawn, for a screen reader
  const [showJSON, setShowJSON] = useState(false);
  const [layoutVersion, setLayoutVersion] = useState(0);
  // Whether the VPCs and subnets are on the drawing. It is a view: the design is the same with and without.
  const [network, setNetwork] = useState(opened.design.network);
  const wrapperRef = useRef<HTMLDivElement>(null);
  const { screenToFlowPosition, flowToScreenPosition, fitView, getZoom, getViewport, setViewport } = useReactFlow();

  // The session of a project has the project's id, so its versions, reports, scenarios and accepted warnings are still
  // there when it is opened again.
  const sessionIDRef = useRef(opened.id);
  const [showLibrary, setShowLibrary] = useState(() => window.innerWidth > 640);
  // mode (PC-104): one workspace, five modes (Design / Simulate / Failure Lab / Analyze /
  // Report). Authoring is Design's alone (modes.ts encodes who may do what); the others
  // only read what the server computed. Every mode shares THIS component's state — the
  // canvas, the workload form, the session id and latestVersion below — so switching
  // modes can never lose the design or which session/version is being looked at.
  const [mode, setMode] = useState<Mode>("design");
  const [failing, setFailing] = useState<string | null>(null); // the service that was clicked in this step, for See what breaks
  const [showSettings, setShowSettings] = useState(false);
  const [showExport, setShowExport] = useState(false);
  const [endpointAsk, setEndpointAsk] = useState<EndpointAsk | null>(null); // the question which service a VPC endpoint is for
  const [showOpen, setShowOpen] = useState(false);
  const [details, setDetails] = useState<{ field?: ProjectField } | null>(null);
  // On a drawing without a service, finding one comes first.
  useEffect(() => { if (document.activeElement === document.body && !opened.design.nodes.some((n) => !containerRank(n.data.serviceID) && !isConfigurationNode(n))) librarySearch()?.focus({ preventScroll: true }); }, [opened]);
  const theme = useTheme();
  const [liveFolded, foldLive] = useState(() => browserSession.get(LIVE_FOLDED) === "yes");
  const caps = capabilities(mode);
  const { workloadForm, setWorkloadForm, replaceWorkload, showWorkloadForm, setShowWorkloadForm, openWorkload: openWorkloadAt, services, pickingPath, pickStep, pickedSteps, formProps: workloadFormProps } =
    useWorkloadPanel(nodes, caps.canEditDesign, opened.design.form);
  // latestVersion is the newest version this session has stored (set whenever a mode
  // assesses the current design); null until something has been assessed.
  const [latestVersion, setLatestVersion] = useState<number | null>(opened.latestVersion || null);
  // The design the latest version was made from. A warning is accepted for it, and one path is checked in it.
  const testedRef = useRef<{ key: string; version: number } | null>(null);
  const [selectedNodeID, setSelectedNodeID] = useState<string | null>(null);
  const [focusedID, setFocusedID] = useState<string | null>(null);
  const inspectorOpen = selectedNodeID !== null && caps.showsAuthoringPanels;
  // A small window has no room for the library next to an open panel.
  const smallWindow = useSmallWindow();
  const [simBusy, setSimBusy] = useState(false);
  // The design the last failure was tried on, when it could not be tried. refused: the design is the reason.
  const [simError, setSimError] = useState<ReturnType<typeof notTried> | null>(null);
  const [simSummary, setSimSummary] = useState<SimulateResponse | null>(null);
  const [simFaults, setSimFaults] = useState<Fault[]>([]);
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
  const [flowCheck, setFlowCheck] = useState<{ inputKey: string; journey: DeclaredJourney; flow: JourneyFlowResult } | null>(null);
  // Counts replaced designs. The trace panel is keyed on it, so a new design starts with an empty panel. A test
  // reads the ref when it starts: an answer that arrives after its design was replaced is dropped.
  const [designCount, setDesignCount] = useState(0);
  const designRef = useRef(0);
  // selectedJourneyID (PC-127): which declared journey the JourneyPanel/canvas
  // highlight currently reflects — independent of selectedNodeID (killing a node and
  // inspecting a journey's flow are separate concerns).
  const [selectedJourneyID, setSelectedJourneyID] = useState<string | null>(null);
  const drawnNow = serialize(nodes, edges), workloadNow = buildWorkload(workloadForm), simulationInputKey = inputKeyOf(drawnNow, workloadNow);
  // The last thing that removed or moved work, and the design before it. It is offered back until the design changes
  // again. Without a design before, there is only something to say. inView: what was undone is on the screen already.
  // repair: it was put right from the results of a test, so it can be undone there, and is tested again.
  const [removed, setRemoved] = useState<{ what: string; key: string; before: { nodes: typeof nodes; edges: typeof edges; workload: WorkloadFormValue; template: TemplateMeta | null; network: boolean } | null; inView?: boolean; repair?: boolean; offer?: More["offer"]; lay?: string } | null>(null);
  // What the last Undo took back, until something else is done. key is the design it went back to.
  const [undone, setUndone] = useState<{ offer: NonNullable<typeof removed>; after: NonNullable<NonNullable<typeof removed>["before"]>; key: string } | null>(null);
  const undoOffer = removed && (caps.canEditDesign || removed.repair && mode === "simulate") && removed.key === JSON.stringify([drawnNow, workloadNow]) && (!removed.lay || removed.lay === layOf(nodes)) ? removed : null;
  // A result belongs to the design it was made on. For any other design it is out of date and is not shown.
  const currentTest = test?.inputKey === simulationInputKey ? test : null;
  const currentSimulation = simInputKey === simulationInputKey ? simSummary : null;
  const simulationStale = simSummary !== null && currentSimulation === null;
  const testStale = test !== null && currentTest === null || testFailed !== null && testFailed.inputKey !== simulationInputKey;
  // In Draw, the answers there were are for an earlier version of the design.
  const resultsOld = mode === "design" && (simulationStale || testStale && !currentSimulation) && !simBusy;
  // Traffic as the mode on screen shows it: after a fault in the Failure Lab, else as the design was tested.
  const inFailureLab = caps.canInjectFaults;
  const simulationShown = (inFailureLab ? currentSimulation : null) ?? currentTest?.simulation ?? null;
  const flowsShown = inFailureLab ? simulationShown?.flow_detail : currentTest?.result.journeys;
  const checkedFlow = selectedJourneyID === FLOW_CHECK_JOURNEY_ID && flowCheck?.inputKey === simulationInputKey ? flowCheck : null;
  const pickedFlow = checkedFlow?.flow ?? flowsShown?.find((f) => f.JourneyID === selectedJourneyID) ?? null;
  const selectedFlow = useMemo(() => pickedFlow && alongArrows(pickedFlow, currentTest?.result.connections ?? []), [pickedFlow, currentTest]);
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
  // The bar of the live traffic can be higher than the room there is below the drawing.
  const roomNow = useCallback(() => {
    const stage = wrapperRef.current?.getBoundingClientRect(), bar = wrapperRef.current?.querySelector(".live-bar")?.getBoundingClientRect();
    return stage && bar ? { ...roomRef.current, bottom: `${Math.max(parseFloat(roomRef.current.bottom), stage.bottom - bar.top + 16)}px` as const } : roomRef.current;
  }, []);
  // The canvas shows the whole design until somebody zooms or moves the view. From then on the view is theirs.
  const ownView = useRef(false);
  const fitCanvas = useCallback(async () => {
    ownView.current = false;
    await fitView({ nodes: playedServices ? (JSON.parse(playedServices) as string[]).map((id) => ({ id: id === "internet" ? "traffic-display:internet" : id })) : undefined,
      padding: roomNow(), maxZoom: 1, duration: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 250 });
    setConnectionPicker((open) => open && { ...open, anchor: besideArrow(open.connection) });
  }, [fitView, playedServices, besideArrow, roomNow]);

  // Brings the service the settings are about in sight, by the shortest way, when a part of it is not. Somebody's own
  // view keeps its zoom. The view of the whole design goes on showing all of it.
  const showSelected = useCallback(async (below = 44) => {
    const stage = wrapperRef.current?.getBoundingClientRect(), at = wrapperRef.current?.querySelector(".react-flow__node.selected")?.getBoundingClientRect();
    if (!stage || !at) return;
    const over = (room: typeof VIEW_PADDING) => ({ x: Math.max(stage.left + room.left - at.left, Math.min(0, stage.right - room.right - at.right)), y: Math.max(stage.top + room.top - at.top, Math.min(0, stage.bottom - room.bottom - at.bottom)) });
    const cut = over({ left: 0, right: 0, top: 44, bottom: below });
    if (!cut.x && !cut.y) return;
    if (!ownView.current) return fitCanvas();
    const by = over({ ...VIEW_PADDING, bottom: Math.max(VIEW_PADDING.bottom, below) }), { x, y, zoom } = getViewport();
    await setViewport({ x: x + by.x, y: y + by.y, zoom }, { duration: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? 0 : 250 });
  }, [fitCanvas, getViewport, setViewport]);

  // A panel that opens or a window that changes size moves the drawing only when that shows more of it. A service
  // that was just dropped stays where it was put.
  const severalRef = useRef(false);
  const fitIfCut = useCallback(async () => {
    if (severalRef.current) return; // the view stays still while services are being picked
    if (ownView.current) return inspectorOpen ? showSelected() : undefined;
    const stage = wrapperRef.current?.getBoundingClientRect();
    const boxes = [...wrapperRef.current?.querySelectorAll(".react-flow__node, .react-flow__edge-path, .arrow-words > *") ?? []].map((n) => n.getBoundingClientRect());
    const whole = !!stage && getZoom() >= 1 && boxes.every((b) => b.left >= stage.left && b.right <= stage.right && b.top >= stage.top && b.bottom <= stage.bottom - 40);
    if (!whole) await fitCanvas();
  }, [fitCanvas, getZoom, inspectorOpen, showSelected]);

  // What was put on the drawing can have gone to another place than the one it was let go on, or lie under the line that
  // says what was done. The view of the whole design goes on showing all of it, also when the boxes made room.
  const showParts = useCallback((parts: typeof nodes, drawing?: { nodes: typeof nodes }) => {
    const stage = wrapperRef.current?.getBoundingClientRect();
    const hidden = (n: (typeof nodes)[number]) => {
      const { x, y, w, h } = rectOf(n), from = flowToScreenPosition({ x, y }), to = flowToScreenPosition({ x: x + w, y: y + h });
      return !!stage && (from.x < stage.left || to.x > stage.right || from.y < stage.top || to.y > stage.bottom - coveredBelow(stage));
    };
    if (visibleServiceNodes(!ownView.current && drawing ? drawing.nodes : parts, network).some(hidden)) requestAnimationFrame(() => requestAnimationFrame(() => void (ownView.current ? showSelected(coveredBelow(stage!)) : fitCanvas())));
  }, [fitCanvas, flowToScreenPosition, network, showSelected]);

  // Fit after measuring a changed layout, and once when a project with a drawing opens. Selecting a different service or editing a field does not disturb the
  // current viewport.
  const fitted = useRef({ layoutVersion: nodes.length > 0 ? -1 : layoutVersion, mode, fitCanvas });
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
    (event, node) => {
      if (node.data.trafficExternal) return;
      if (pickStep(node.id)) return;
      // With one of these keys a click adds to what is picked, and opens nothing.
      if (caps.canEditDesign && (event.shiftKey || event.metaKey || event.ctrlKey)) {
        if (node.selected) setSelectedNodeID(null);
        (event.currentTarget as HTMLElement).focus({ preventScroll: true }); // React Flow keeps it away while Shift is held
        return;
      }
      setSelectedNodeID(node.id);
      setFailing(node.id);
      if (caps.showsAuthoringPanels) setShowWorkloadForm(false);
    },
    [pickStep, setShowWorkloadForm, caps.showsAuthoringPanels, caps.canEditDesign],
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
  const dropTestTraffic = useRef(() => {});
  const dropResults = useCallback(() => {
    clearSimulation();
    dropTest();
    setResultEdgeID(null);
    setConnectionPicker(null);
    setFlowCheck(null);
    testedRef.current = null;
    setScenarioResults(null);
    dropTestTraffic.current();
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
      testedRef.current = { key: inputKeyOf(doc, workload), version: assessed.version_number };
    }
    return assessed;
  }, []);

  // Another design takes the place of the one on screen, which can be brought back.
  const typedWorkload = workloadFormProps.value;
  // What a drop did to the place of something, in one line that can be undone.
  const sayPlaced = (what: string, after: Design, before?: Design, { offer, lay }: More = {}) =>
    setRemoved({ what, key: designKey(after.nodes, after.edges, typedWorkload), inView: true, offer, lay: lay ? layOf(after.nodes) : undefined,
      before: before ? { ...before, ...before.hidden, workload: typedWorkload, template: loadedTemplate, network: network && !before.hidden } : null });
  const takeOffer = () => {
    const { offer, before } = undoOffer!, after = { nodes, edges: [...edges, ...offer!.edges] };
    setEdges(after.edges);
    sayPlaced(offer!.done, after, before ? { ...before, hidden: before.network ? undefined : before } : undefined);
    requestAnimationFrame(() => wrapperRef.current?.focus());
  };
  const drawnNodes = visibleServiceNodes(nodes, network, edges), drawing = caps.canEditDesign && pickingPath === null;
  const rulers = useRulers(network, designCount), rulersShown = rulers.shown && caps.canEditDesign;
  // The drawing before somebody moved something by hand, for the line that can be undone.
  const movedSince = useRef<{ offer: typeof removed; nodes: typeof nodes } | null>(null);
  const onHand = (before: typeof nodes) => {
    if (removed && movedSince.current?.offer !== removed) movedSince.current = { offer: removed, nodes: before };
    setUndone(null);
  };
  const parts = useParts({ nodes, edges, drawn: drawnNodes, network, enabled: drawing, outside, setNodes, setEdges, selectedNodeID, newID: freshID, designCount, say: sayPlaced, saying: undoOffer?.what, stage: wrapperRef,
    openSettings: (id) => { setSelectedNodeID(id); if (id) setShowWorkloadForm(false); },
    place: (next, ids, shown, neat) => { setNetwork(shown); return placing.set(next, { ids, neat, shown }); },
    fillCopies: (...copies) => fillCopies(...copies), move: (changes) => placing.onNodesChange(changes), onDelete: (ids) => deleteServices(ids), showAll: () => void fitCanvas() });
  const placing = usePlacing({ nodes, edges, setNodes, setEdges, network, outside, onPlaced: sayPlaced, onHand, copy: parts.copy, onCopied: parts.copied, near: () => {
    const { x, y, zoom } = getViewport(), view = wrapperRef.current!.querySelector(".react-flow")!;
    return { within: SNAP / zoom, area: { x: -x / zoom, y: -y / zoom, w: view.clientWidth / zoom, h: view.clientHeight / zoom }, lines: rulersShown ? rulers.lines : [] };
  } });
  useEffect(() => { severalRef.current = parts.chosen.length > 1; });
  // What is new on the drawing gets its range, its zone, its subnets and its security group from the server.
  const { fillIn, fillCopies, addZone } = useFilledIn({ drawing: { nodes, edges }, workload: workloadNow, put: (next, neat) => placing.set(next, { neat }), say: sayPlaced, show: showParts });

  // A VPC endpoint the server worked out goes into the design in one step, and one line says what came with it. In the
  // results the design is tested again. opens: its settings open, as those of anything else that was just added do.
  const addEndpoint = (plan: EndpointPlan, { at, opens }: { at?: { x: number; y: number }; opens?: boolean } = {}) => {
    const from = network ? nodes : switchView(nodes, edges, true, outside);
    const next = applyChange({ nodes: from, edges }, plan.change, at ?? besideDrawing(from)), after = placing.set(next, { shown: true });
    if (!network) setNetwork(true);
    if (mode === "simulate") repairDesign(plan.says, after);
    else setRemoved({ what: plan.says, key: designKey(after.nodes, after.edges, typedWorkload), inView: network,
      before: { nodes, edges, workload: typedWorkload, template: loadedTemplate, network } });
    setLayoutVersion((v) => v + 1);
    setEndpointAsk(null);
    setConnectionPicker(null);
    const added = plan.change.add_nodes.find((n) => n.service_id === "aws_vpc_endpoint");
    if (opens && added) { selectPart(added.id); setSelectedNodeID(added.id); setShowWorkloadForm(false); }
    // What was pressed can go with the settings it stood in. Then the settings that are open now have the focus.
    requestAnimationFrame(() => { if (document.activeElement === document.body) document.getElementById("service-settings-title")?.focus({ preventScroll: true }); });
  };
  // To the right of everything that is drawn.
  const besideDrawing = (now: typeof nodes) => {
    const last = visibleServiceNodes(now, true).map(rectOf).reduce<ReturnType<typeof rectOf> | undefined>((most, r) => !most || r.x + r.w > most.x + most.w ? r : most, undefined);
    return last ? { x: last.x + last.w + 100, y: last.y } : { x: 0, y: 0 };
  };
  const { cancel: cancelDrag } = placing;

  const rememberDesign = useCallback((what: string, key: string) => {
    if (nodes.length + edges.length > 0) setRemoved({ what, key, before: { nodes, edges, workload: typedWorkload, template: loadedTemplate, network } });
  }, [nodes, edges, typedWorkload, loadedTemplate, network]);
  const replaceDesign = useCallback((next: OpenDesign, meta: TemplateMeta | null, what: string) => {
    rememberDesign(what, designKey(next.nodes, next.edges, next.form));
    cancelDrag();
    dropResults();
    setSelectedNodeID(null);
    setSelectedJourneyID(null);
    setNodes(next.nodes);
    setEdges(next.edges);
    setNetwork(next.network);
    setLoadedTemplate(meta);
    setLayoutVersion((v) => v + 1);
    replaceWorkload(next.form);
  }, [rememberDesign, cancelDrag, dropResults, setNodes, setEdges, replaceWorkload]);

  // What stays the project's own when another design comes into it.
  const own = projectFormOf(typedWorkload);
  const inThisProject = useCallback((workload: WorkloadFormValue): WorkloadFormValue =>
    ({ ...workload, ...detailsOf(projectFormOf(typedWorkload), typedWorkload.networkRanges), criticality: typedWorkload.criticality || workload.criticality }), [typedWorkload]);

  // A file with a drawing is a project of its own. One with traffic and limits only is for this drawing.
  const openSavedDesign = async (text: string) => {
    const saved = readSavedDesign(text);
    if (saved.canvas) return openFile(text);
    const workload = inThisProject(workloadToFormValue(saved.workload!));
    rememberDesign("Traffic and limits opened.", designKey(nodes, edges, workload));
    replaceWorkload(workload);
    setDesignCount((designRef.current += 1));
  };

  // ---- The project saves by itself --------------------------------------------------------------------------------
  const [kept, setKept] = useState(opened.design.kept);
  const [found, setFound] = useState(opened.found);
  const design: OpenDesign = { nodes, edges, form: typedWorkload, network, kept };
  const { state: saveState, saver } = useProjectSaving(opened, design);
  useEffect(() => { document.title = `${typedWorkload.name || "Project"} — Preflight`; }, [typedWorkload.name]);

  const showContent = (content: ProjectContent, what: string) => {
    const next = openContent(content, outside);
    replaceDesign(next, null, what);
    setKept(next.kept);
    return next;
  };
  // Another window saved a newer version. It comes in place of this one, which can be brought back.
  const loadNewer = async () => {
    const project = saver.current?.newer ?? await getProject(opened.id);
    const next = showContent(project.content, "The version of the other window is open.");
    saver.current?.take(project.revision, storedOf(next), next.stored && contentOf(next));
    setLatestVersion(project.latest_version || null);
  };
  // The copy they come from stays until they are kept as the work of now, a moment later.
  const openFound = () => {
    if (!found) return;
    showContent(found.content, "The changes that were never saved are open.");
    setTimeout(() => dropCopy(browserStorage(), found), 2000);
    setFound(undefined);
  };
  const asNewProject = async (name: string) => {
    const content = contentOf(design);
    return createProject({ ...content, workload: { ...content.workload, name: name.slice(0, 120) } });
  };
  const keepMine = async () => {
    const project = await asNewProject(saveState.is === "gone" ? typedWorkload.name : `${typedWorkload.name.slice(0, 108)} (my version)`);
    saver.current?.abandon();
    go({ page: "project", id: project.id });
  };
  const [projectError, setProjectError] = useState<string | null>(null);
  const duplicateProject = () => {
    setProjectError(null);
    asNewProject(`${typedWorkload.name.slice(0, 115)} copy`).then((p) => go({ page: "project", id: p.id }), (e) => setProjectError(`The project was not copied. ${whyNot(e)}`));
  };
  const saveDetails = (next: ReturnType<typeof detailsOf>, moved: ReturnType<typeof serialize>["nodes"]) => {
    const form = { ...typedWorkload, ...next }, region = projectFormOf(form).regions[0].region;
    if (region !== own.regions[0].region) {
      const drawn = withParts(nodes, moved);
      rememberDesign(`The region is ${region} now.${moved.length === 0 ? "" : moved.length === 1 ? " 1 part moved to it." : ` ${moved.length} parts moved to it.`}`, designKey(drawn, edges, form));
      setNodes(drawn);
    }
    replaceWorkload(form);
  };

  // Undo and Redo put another design on the screen. inView: only the drawing is another one.
  const putBack = (to: NonNullable<NonNullable<typeof removed>["before"]>, inView?: boolean) => {
    cancelDrag();
    setNodes(to.nodes);
    setEdges(to.edges);
    setNetwork(to.network);
    setSelectedNodeID((id) => to.nodes.some((n) => n.id === id) ? id : null);
    if (!inView) {
      setLoadedTemplate(to.template);
      replaceWorkload(to.workload);
      setDesignCount((designRef.current += 1));
      setLayoutVersion((v) => v + 1);
    }
    requestAnimationFrame(() => wrapperRef.current?.focus());
  };
  const undoRemoval = () => {
    if (!undoOffer?.before) return;
    const { before: from, inView, repair } = undoOffer, since = movedSince.current;
    // Only what the line says goes back. What was moved by hand after it stays where it was put.
    const before = inView && since?.offer === undoOffer && from.network === network ? { ...from, ...keepingMoves(from, { nodes, edges }, since.nodes, { network, outside }) } : from;
    setRemoved(null);
    setUndone(repair ? null : { offer: undoOffer, after: { nodes, edges, workload: typedWorkload, template: loadedTemplate, network }, key: designKey(before.nodes, before.edges, inView ? typedWorkload : before.workload) });
    putBack(before, inView);
    if (repair) {
      setWorkloadForm(before.workload);
      if (mode === "simulate") void testNow(before.workload, before);
    }
  };
  const canRedo = !!undone && caps.canEditDesign && undone.key === JSON.stringify([drawnNow, workloadNow]);
  const redo = () => {
    if (!canRedo) return;
    putBack(undone.after, undone.offer.inView);
    setRemoved(undone.offer);
  };
  // Something else was done since: what Undo took back is not offered on top of it. Moving and resizing are in onHand.
  useEffect(() => { if (removed) setUndone(null); }, [removed]);

  // The usual keys for undo and redo.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const key = e.key.toLowerCase(), again = key === "z" && e.shiftKey || key === "y" && !e.shiftKey && !e.metaKey;
      if (key !== "z" && !again || !(e.metaKey || e.ctrlKey) || e.altKey || notForDrawing(e.target) || !(again ? canRedo : undoOffer?.before)) return;
      e.preventDefault();
      if (again) redo(); else undoRemoval();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  const loadTemplate = useCallback(
    async (id: string) => {
      if (!id) return;
      setTemplateLoading(true);
      setTemplateError(null);
      try {
        const t = await getTemplate(id), workload = buildWorkload(inThisProject(workloadToFormValue(t.workload)));
        const canvas = await movedTo(t.canvas, t.workload.regions[0], workload.regions[0]);
        replaceDesign(openContent({ ...t, canvas, workload }, outside, true), t.meta, `${t.meta.name} opened.`);
        setTemplateError(null);
      } catch (err) {
        setTemplateError(err instanceof Error ? err.message : String(err));
      } finally {
        setTemplateLoading(false);
      }
    },
    [replaceDesign, inThisProject, outside],
  );

  const requestTemplate = (id: string) => {
    if (!id || templateLoading) return;
    const template = templateList.find((item) => item.id === id);
    if (!template) return;
    if (nodes.length || edges.length || loadedTemplate) setPendingTemplate(template);
    else void loadTemplate(id);
  };

  const clearArchitecture = () => {
    const workload = inThisProject(emptyWorkloadFormValue());
    rememberDesign("Design cleared.", designKey([], [], workload));
    dropResults();
    setNodes([]);
    setEdges([]);
    setSelectedNodeID(null);
    setSelectedJourneyID(null);
    setLoadedTemplate(null);
    setTemplateError(null);
    setNetwork(savedNetworkChoice() ?? true);
    replaceWorkload(workload);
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
    (sim: SimulateResponse, faults: Fault[], inputKey: string) => {
      const killed = new Set(killedTargets(faults));
      stopAnimation();
      const severed = new Set(sim.severed_paths ?? []);
      const order = sim.cascade ?? [];
      setSimSummary(sim);
      setSimFaults(faults);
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

  // The keys for the button Test design. From a card or a field it is a long way there with Tab.
  const canTest = (caps.canEditDesign || mode === "simulate") && !simBusy;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== "Enter" || !(e.metaKey || e.ctrlKey) || e.repeat || !canTest || document.querySelector("dialog[open], [role=dialog]")) return;
      e.preventDefault();
      e.stopPropagation();
      const button = document.querySelector<HTMLButtonElement>(".toolbar-test-action");
      button?.focus(); // the settings, where the keys may be, go away
      button?.click();
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [canTest]);

  // Test design: one click checks every connection and path of the drawing on screen, and then the load of the traffic
  // it describes. The server answers all of it, for one version. typed and drawn: the design when it has only just changed.
  const testNow = async (typed = workloadForm, drawn: { nodes: typeof nodes; edges: typeof edges } = { nodes, edges }) => {
    goTo("simulate");
    setResultPicked(false);
    if (drawn.nodes.length === 0) return; // the panel says what to draw first
    const canvas = serialize(drawn.nodes, drawn.edges), workload = buildWorkload(typed), key = inputKeyOf(canvas, workload);
    const done = await runTest(canvas, workload, key, { inWords: (message) => inFormWords(message, typed, namesOf(services)), names: nameOrArrow });
    if (!done) return;
    const { version_number: version, connections } = done.result;
    if (version > 0) { setLatestVersion(version); testedRef.current = { key, version }; }
    setResultEdgeID((id) => connections.some((c) => c.edge_id === id) ? id : null);
  };

  // Something the results offered: it goes into the design, can be undone, and the design is tested again.
  const repairDesign = (what: string, drawn: { nodes: typeof nodes; edges: typeof edges }, typed = workloadForm) => {
    setRemoved({ what, key: designKey(drawn.nodes, drawn.edges, typed), before: { nodes, edges, workload: workloadForm, template: loadedTemplate, network }, inView: true, repair: true });
    void testNow(typed, drawn);
  };
  // The drawing with a repair in it. The view follows when a part that moved is out of sight.
  const repaired = (fix: DesignFix) => {
    const after = placing.set(applyChange({ nodes, edges }, fix.change), { neat: { nodes, edges } }), was = new Map(nodes.map((n) => [n.id, JSON.stringify(rectOf(n))]));
    showParts(after.nodes.filter((n) => was.get(n.id) !== JSON.stringify(rectOf(n))));
    return after;
  };
  const applyFix = (fix: DesignFix) => {
    const all = currentTest?.result.fix_all === fix;
    repairDesign(all ? `${currentTest.result.problems?.filter((p) => p.level === "must_fix").length} things are put right.` : fix.says, repaired(fix));
  };

  // A port the design does not say: it becomes a traffic path of one step in the workload.
  const statePort = (connections: CheckedConnection[], port: number) => {
    // The paths are made once, with their ids: the form and the test have to get the same ones.
    const made = connections.map((c) => withStatedPort(workloadForm, endsOf(c), port)), state = (v: WorkloadFormValue) => made.reduce((now, add) => add(now), v);
    setWorkloadForm(state);
    repairDesign(`Port ${port} is stated.`, { nodes, edges }, onDrawing(state(workloadForm), namesOf(services)));
  };

  // A setting the design does not say. It goes where the catalogue keeps it.
  const stateSetting = (nodeID: string, setting: MissingSetting, value: string) => {
    const drawn = nodes.map((n) => {
      if (n.id !== nodeID) return n;
      const option = catalogEntries.find((e) => e.resource_type === n.data.serviceID)?.settings?.find((o) => o.key === setting.key) ?? setting;
      return { ...n, data: { ...n.data, ...stateValue(n.data, option, value) } };
    });
    setNodes(drawn);
    repairDesign(`${labelForNode(nodeID)}: ${setting.label} is ${setting.values.find((v) => v.value === value)?.label ?? value}.`, { nodes: drawn, edges });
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
      const doc = serialize(nodes, edges), workload = buildWorkload(workloadForm), key = inputKeyOf(doc, workload);
      setSimBusy(true);
      setSimError(null);
      try {
        const assessed = await assessDesign(doc, workload);
        const sim = await simulateFaults(sessionIDRef.current, assessed.version_number, faults);
        if (designRef.current !== design) return;
        applySimResult(sim, faults, key);
      } catch (err) {
        if (designRef.current === design) setSimError(notTried(err, key));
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
    const doc = serialize(nodes, edges), workload = buildWorkload(workloadForm), key = inputKeyOf(doc, workload);
    setSimBusy(true);
    setSimError(null);
    try {
      const assessed = await assessDesign(doc, workload);
      const results = await evaluateScenarios(sessionIDRef.current, assessed.version_number);
      if (designRef.current !== design) return;
      setScenarioResults({ inputKey: key, version: assessed.version_number, results });
    } catch (err) {
      if (designRef.current === design) setSimError(notTried(err, key));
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

  const attachResources = (nodeID: string, spec: ConfigurationSpec, resourceIDs: string[]) => {
    const before = { nodes, edges }, after = placing.set({ nodes, edges: replaceAttachment(nodeID, spec, resourceIDs, nodes, edges) });
    const what = chosenWords(nodes.find((n) => n.id === nodeID)!, before, after, (id) => nodes.find((n) => n.id === id)?.data.label || "this service");
    if (!what) return;
    // The card went to its new place, as after a drop.
    sayPlaced(what, after, before);
    showParts(after.nodes.filter((n) => n.id === nodeID), after);
  };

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
    const next = { nodes: nextNodes, edges: replaceAttachment(nodeID, spec, spec.multiple ? [...assigned, id] : [id], nextNodes, edges) };
    fillIn(placing.set(next), { nodes, edges }, { ids: [id] });
    return id;
  };

  const addSubnet = (vpcID: string) => {
    const vpc = nodes.find((n) => n.id === vpcID)!, id = freshID("subnet", nodes);
    const part = newService("network_boundary", SPECS.subnets.serviceID, { x: vpc.position.x + 20, y: vpc.position.y + 60 });
    const withPart = [...nodes, { ...part, id }];
    const next = { nodes: withPart, edges: replaceAttachment(id, SPECS.vpc, [vpcID], withPart, edges) };
    fillIn(placing.set(next), { nodes, edges }, { ids: [id] });
  };

  const arrangeCanvas = () => {
    cancelDrag();
    onHand(nodes);
    setNodes((nds) => arrange(nds, edges, network, outside));
    setLayoutVersion((v) => v + 1);
  };

  const showNetwork = (shown: boolean) => {
    cancelDrag();
    saveNetworkChoice(shown);
    setNetwork(shown);
    setUndone(null);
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
            label: serviceID && unnamed(n.data.label, n.data.serviceID ? labelForService(n.data.serviceID) : NODE_TYPE_LABELS[n.data.nodeType])
              ? nextName(labelForService(serviceID), nodes.filter((other) => other.id !== nodeID).map((other) => other.data.label)) : n.data.label,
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

  // Code that comes with Preflight for parts of this design. One Undo takes back what one press linked.
  const sampleCode = useSampleCode(nodes);
  const linkSample = (ids = [...sampleCode.keys()]) => {
    const before = { nodes, edges }, after = placing.set({ nodes: withSampleCode(nodes, new Map([...sampleCode].filter(([id]) => ids.includes(id)))), edges });
    sayPlaced(sampleLinked(ids.map((id) => nodes.find((n) => n.id === id)!.data.label)), after, before);
  };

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
    // The server is still being asked about the arrow before this one. That one is drawn, so that it is not lost.
    const waiting = connectionPicker && !connectionPicker.edgeID ? connectionPicker.newID : undefined;
    if (waiting) chooseConnection({ edge_type: "routes_to" });
    setConnectionPicker({ connection: { ...connection, sourceHandle: null, targetHandle: null }, edgeID: existing?.id, newID: freshID("connection", waiting ? [...edges, { id: waiting }] : edges), anchor: besideArrow(connection) });
  };

  // What an arrow means is its type and its purpose together: choosing one meaning replaces both.
  const chooseConnection = ({ edge_type: edgeType, purpose }: ArrowMeaning) => {
    if (!connectionPicker || !caps.canEditDesign) return;
    const { connection, edgeID, newID } = connectionPicker;
    if (edgeID) {
      setEdges((current) => current.map((edge) => edge.id === edgeID ? { ...edge, label: arrowLabel(edgeType, purpose), data: { ...edge.data!, edgeType, purpose } } : edge));
      return;
    }
    // Either end can be deleted while the server is asked.
    if ([connection.source, connection.target].every((id) => nodes.some((n) => n.id === id))) {
      setEdges((current) => addEdge({ ...connection, id: newID!, label: arrowLabel(edgeType, purpose), data: { edgeType, purpose } }, current));
      setConnected(`${labelForNode(connection.source)} is connected to ${labelForNode(connection.target)}.`);
    }
    // The next arrow may be asked about already: somebody drew it as this answer came. Its question stays open.
    setConnectionPicker((current) => current === connectionPicker ? null : current);
  };

  const selectPart = (nodeID: string) => setNodes((current) => current.map((item) => ({ ...item, selected: item.id === nodeID })));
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
  const deleteServices = (ids: string[]) => {
    const gone = nodes.filter((n) => ids.includes(n.id));
    rememberRemoval(gone, []);
    placing.onNodesChange(ids.map((id) => ({ type: "remove", id })));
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
    placing.over(newService(dragged.current.nodeType, dragged.current.serviceID, letGoAt(dragged.current.serviceID, point)), point);
  };
  // A card lies with the middle of its first line under the mouse, and a box with its corner.
  const letGoAt = (serviceID: string, { x, y }: { x: number; y: number }) => containerRank(serviceID) > 0 ? { x, y } : { x: x - CARD_WIDTH / 2, y: y - NAME_LINE / 2 };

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
      data: { nodeType, label: nextName(labelForService(serviceID), nodes.map((n) => n.data.label)), capability: {}, placedOnCanvas: true, serviceID },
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
    return { what, dropped, place: () => { const laid = placing.set(after); sayPlaced(what!, laid, { nodes, edges }); return laid; } };
  };

  // at is where the mouse let it go. Without a mouse and a box, a service goes to the right of what is drawn already, and
  // the drawing moves to show it. What was added is selected, because the settings are about it.
  const placeService = (nodeType: NodeType, serviceID: string, at?: { x: number; y: number }) => {
    if (serviceID === "aws_vpc_endpoint") { // it is for one service, so that is asked first
      // Without a mouse it goes where the part is that is selected.
      const under = at && network ? boxesAt(at, visibleServiceNodes(nodes, true)) : undefined;
      const chosen = at ? undefined : nodes.find((n) => n.id === selectedNodeID), home = chosen && (containerRank(chosen.data.serviceID) > 0 ? chosen.id : placeOf(chosen.id, { nodes, edges }).vpc);
      placing.clearHints();
      setEndpointAsk({ in: under?.subnets[0] ?? under?.vpc ?? home ?? undefined, at });
      return;
    }
    const id = freshID(nodeType, nodes);
    // A box from the library is there to be seen. When the network was hidden, the mouse pointed at another drawing.
    const opens = containerRank(serviceID) > 0 && !network, now = opens ? switchView(nodes, edges, true, outside) : nodes;
    const drawn = visibleServiceNodes(now, network || opens), pointed = opens && drawn.some((n) => containerRank(n.data.serviceID) > 0) ? undefined : at;
    if (opens) { setNetwork(true); setNodes(now); }
    setNodes((current) => current.some((n) => n.selected) ? current.map((n) => n.selected ? { ...n, selected: false } : n) : current);
    const last = drawn.map(rectOf).reduce<ReturnType<typeof rectOf> | undefined>((most, r) => !most || r.x + r.w > most.x + most.w ? r : most, undefined);
    const part = { ...newService(nodeType, serviceID, pointed ? letGoAt(serviceID, pointed) : (last ? { x: last.x + last.w + 100, y: last.y } : { x: 0, y: 0 })), id, selected: true };
    const box = at || opens ? undefined : boxFor(part, drawn), corner = box && { x: box.position.x + PAD, y: box.position.y + TITLE };
    const before = { nodes: now, edges, hidden: opens ? { nodes, edges } : undefined };
    const drop = box ? undefined : placing.add(part, before, pointed);
    const added = drop ?? putInto(part, box!, [...nodes.map((n) => n.selected ? { ...n, selected: false } : n), { ...part, position: corner! }]).place();
    // Where nobody pointed and no box is selected, the server chooses the place as well.
    const where = pointed || box ? { vpc_id: (drop ? drop.at.vpc : placeOf(id, added).vpc) ?? undefined } : { anywhere: true };
    fillIn(added, before, { ids: [id], ...where }, containerRank(serviceID) > 0);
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
      setFailing(null);
      if (next === "design") outline(selectedNodeID);
      workloadFormProps.onPick(null);
      setTrafficEnabled(false);
      setSelectedJourneyID((id) => id === FLOW_CHECK_JOURNEY_ID ? journeys[0]?.id ?? null : id);
    }
    setMode(next);
  };
  // The step Test tests: nobody has to press a second button for an answer.
  const goToStep = (next: Mode) => { if (next === "simulate" && !currentTest && !testBusy) void testNow(); else goTo(next); };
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
  // A line for the rulers without a mouse: in the middle of what is in view, where the arrow keys then move it. It has the
  // keys at once, or a Delete that comes quickly would delete the services that are selected.
  const addLine = (axis: "x" | "y") => {
    const r = wrapperRef.current!.getBoundingClientRect(), at = Math.round(screenToFlowPosition({ x: r.x + r.width / 2, y: r.y + r.height / 2 })[axis]);
    const id = flushSync(() => rulers.add(axis, at));
    wrapperRef.current!.querySelector<HTMLElement>(`[data-line="${id}"]`)!.focus({ preventScroll: true });
  };
  const openWorkload = (field: WorkloadField) => {
    if (field === "name" || field === "region") { setDetails({ field }); return; }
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
  // The arrows have the colours of the answers, so one path only stands out while it is being played.
  const highlightedFlow = trafficVisible ? selectedFlow : null;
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
  const local = useLocalRun({ sessionID: sessionIDRef.current, docKey, design: () => serialize(nodes, edges), empty: nodes.length === 0, covered: mode !== "design" || selectedNodeID !== null || showWorkloadForm });
  // ---- the traffic of the local environment, on the drawing and in the panel
  const localTimeline = local.view?.timeline, localBuilding = !!localTimeline && isBusy(localTimeline.status);
  const live = useLiveTraffic(sessionIDRef.current, !!localTimeline?.hasEnvironment), liveShown = !!localTimeline?.hasEnvironment && mode === "design";
  const testTraffic = useTestTraffic({ sessionID: sessionIDRef.current, live, environment: localTimeline?.hasEnvironment && !localBuilding && nodes.length > 0 ? `${localTimeline.generation} ${localTimeline.startedAt ?? ""}` : null,
    paths: JSON.stringify(journeys), designKey: simulationInputKey, version: assessForFlow, inWords: refusalInWords });
  useEffect(() => { dropTestTraffic.current = testTraffic.drop; });
  const connections = useConnectionAnswers(doc, sessionIDRef.current, { regions: workloadNow.regions, network_ranges: workloadNow.network_ranges });
  // A test of the drawing as it is now has the same list, and has it first: no mark contradicts the results beside it.
  const problems = currentTest?.result.problems ?? connections.problems;
  const problemMarks = useMemo(() => marks(problems), [problems]);
  const putRight = (fix: DesignFix) => sayPlaced(fix.says, repaired(fix), { nodes, edges });
  const fixPart = useFreshFix(problems, currentTest ? "ready" : connections.state, putRight);
  const rulesHinted = useMemo(() => hintFixes(connections.ruleHints), [connections.ruleHints]);
  const fixRule = useFreshFix(rulesHinted, connections.state, putRight);
  const factByNode = useMemo(() => new Map(connections.subnets.map((f) => [f.node_id, f])), [connections.subnets]);

  // displayNodes overlays journey highlight + utilization presentation at render
  // time only, same "never written back into node state" discipline displayEdges
  // below already applies to severed.
  const authoredVisibleNodes = [...drawnNodes, ...placing.ghosts ? visibleServiceNodes(placing.ghosts.nodes, network) : []];
  const internetHop = trafficVisible ? selectedFlow?.Hops?.find((h) => h.From === "internet") : undefined;
  const internetTarget = authoredVisibleNodes.find((n) => n.id === internetHop?.To);
  const dnsTarget = authoredVisibleNodes.find((n) => n.id === architectureDns?.To);
  // The client represents the workload's internet sentinel. Saved DNS intent also
  // makes it visible in Design; it is never submitted as a cloud resource.
  const internetDisplayID = INTERNET_DISPLAY_ID;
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
  // The rulers show how far what is picked reaches, and the copies while they are dragged.
  const pickedNodes = placing.ghosts ? authoredVisibleNodes.filter((n) => placing.ghosts!.of.has(n.id)) : drawnNodes.filter((n) => parts.chosen.includes(n.id));
  const pickedArea = pickedNodes.length ? boundsOf(pickedNodes.map(rectOf)) : null;
  const displayID = (id: string) => id === "internet" ? internetDisplayID : id;
  const activeEndpoints = traffic.active?.dns ? [traffic.active.dns.From, traffic.active.dns.To] : traffic.active?.hops.flatMap((h) => [h.From, h.To]) ?? [];
  const activeNodeIDs = new Set(activeEndpoints.map(displayID));
  // While something is dragged, the cards say what they said before.
  const lies = placing.dragFrom ? visibleServiceNodes(placing.dragFrom, network, edges) : authoredVisibleNodes, layAt = new Map(lies.map((n) => [n.id, n]));
  const displayNodes = sameCards([
    ...visibleNodes.map((n) => {
      // While drawing, a box says what is drawn. The load belongs to the results.
      const load = caps.canEditDesign ? undefined : loadByNodeID.get(n.id);
      const own = placing.ghosts?.of.get(n.id) ?? n.id; // a copy on its way says what the original says
      return {
        ...n,
        // After Draw, the service with the outline is the one the buttons are about.
        selected: caps.canEditDesign ? n.selected : n.id === selectedNodeID,
        data: {
          ...n.data,
          // The marks a fault left on the picture belong to the design it was run on.
          simState: inFailureLab && currentSimulation ? n.data.simState : undefined,
          canResizeContainer: caps.canEditDesign && containerRank(n.data.serviceID) > 0,
          localRun: local.active || local.view?.timeline.status !== "idle" ? local.view?.timeline.nodes[n.id] : undefined,
          journeyOnPath: journeyNodeIDs.has(n.data.trafficExternal ? "internet" : n.id),
          trafficStep: trafficVisible && activeNodeIDs.has(n.id) ? traffic.index + 1 : pickedSteps.get(n.id),
          trafficDimmed: trafficVisible && !!selectedFlow && !journeyNodeIDs.has(n.data.trafficExternal ? "internet" : n.id),
          utilization: load ? load.Utilization : undefined,
          loadNote: loadNote(load),
          subnetFact: factByNode.get(own),
          problem: inFailureLab ? undefined : problemMarks.get(n.id),
          endpoint: connections.endpoints.find((e) => e.node_id === n.id),
          summary: summaryOf(layAt.get(own) ?? n, { nodes, edges }, lies, network, outside),
          boxParts: boxParts(layAt.get(own) ?? n, { nodes, edges }, authoredVisibleNodes),
          boxAround: containerRank(n.data.serviceID) === 2 ? nodes.find((v) => v.id === placeOf(own, { nodes, edges }).vpc)?.data.label : undefined,
          nameBelow: nameBelow(layAt.get(own) ?? n, { nodes, edges }, lies) || undefined,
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
  const partsDrawn = authoredVisibleNodes.map((n) => ({ name: labelForNode(n.id), box: n.data.serviceID === "aws_vpc" ? "vpc" : n.data.serviceID === "aws_subnet" ? "subnet" : null, setting: isConfigurationNode(n), visibility: factByNode.get(n.id)?.visibility }));
  const next = nextStep({ vpcs: partsDrawn.filter((n) => n.box === "vpc").map((n) => n.name), subnets: partsDrawn.filter((n) => n.box === "subnet"),
    services: partsDrawn.filter((n) => !n.box && !n.setting).map((n) => n.name), arrows: visibleEdges.length, tested: !!currentTest });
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
  const notTriedHere = simError?.inputKey === simulationInputKey ? { ...simError, message: refusalInWords(simError.message),
    field: refusalInWords(simError.message) !== simError.message ? refusedField(simError.message) : undefined } : null;
  const privateWay = (edgeID?: string) => {
    const way = connections.privateWays.find((w) => w.edge_id === edgeID);
    return way && <PrivateWayOffer key={way.edge_id} way={way} doc={doc} onAdd={(plan) => addEndpoint(plan)} onChoose={() => { setConnectionPicker(null); setEndpointAsk({ service: way.service, arrow: way.edge_id }); }} />;
  };
  // A warning can be accepted after the test. The answers about the drawing say what is accepted now.
  const testShown = currentTest && connections.state === "ready" ? { ...currentTest, result: withAccepted(currentTest.result, connections.byEdge) } : currentTest;
  // In Test every arrow shows the server's answer for it, unless traffic is being played over the arrows.
  const answersShown = mode === "simulate" && !trafficVisible ? testShown : null;
  const answeredEdges = answersShown ? withAnswers(displayEdges, answersShown.result, resultEdgeID, labelForNode, (id) => edges.some((e) => e.id === id)) : displayEdges;
  // The arrow that is being added shows where it will run.
  const shownEdges = withRoutes(connectionPicker && !connectionPicker.edgeID ? [...answeredEdges, {
    ...connectionPicker.connection, id: "connection-preview", type: "traffic", data: { edgeType: "routes_to" },
    selectable: false, deletable: false, style: { stroke: "var(--accent)", strokeWidth: 2, strokeDasharray: "5 4" },
  }] : answeredEdges, displayNodes, placing.walking || undefined);
  const drawnEdges = sameArrows([...relations, ...shownEdges]);
  const room = roomAround(sticksOut(shownEdges, displayNodes), rulersShown);
  useEffect(() => { roomRef.current = room; });

  // ---- PC-173: the local environment has the place beside the drawing, unless the settings of a service have it.
  const libraryShown = showLibrary && !(smallWindow && (inspectorOpen || showWorkloadForm || local.shown));
  const localNameOf = namesWithKind(nodes.map((n) => ({ id: n.id, name: n.data.label, kind: n.data.serviceID ? labelForService(n.data.serviceID) : "" })));
  const linkedApps = nodes.filter((n) => n.data.appLink).map((n) => ({ id: n.id, label: n.data.label }));
  const showLocal = () => { goTo("design"); local.show(); setSelectedNodeID(null); setShowWorkloadForm(false); };
  const showLocalPart = (id: string) => {
    const part = nodes.find((n) => n.id === id);
    if (!part) return;
    if (!network && containerRank(part.data.serviceID)) showNetwork(true); // or it is not on the drawing
    openSettings(id);
  };
  // The bar comes over the drawing when the environment runs.
  useEffect(() => {
    if (!liveShown || ownView.current) return;
    const frame = requestAnimationFrame(() => void fitIfCut());
    return () => cancelAnimationFrame(frame);
  }, [liveShown, fitIfCut]);
  // The part that is the cause: its settings open, and it stands in the middle of what is left of the drawing.
  const showOnDrawing = (id: string) => {
    showLocalPart(id);
    ownView.current = true;
    requestAnimationFrame(() => requestAnimationFrame(() => void fitView({ nodes: [{ id }], minZoom: Math.max(getZoom(), 0.9), maxZoom: Math.max(getZoom(), 0.9), duration: quickly(400) })));
  };
  // A test is watched, so its path is brought into view when a part of it is not. Otherwise nothing moves.
  const showPath = (ids: string[]) => {
    const stage = wrapperRef.current?.getBoundingClientRect(), bar = wrapperRef.current?.querySelector(".live-bar")?.getBoundingClientRect();
    const boxes = ids.flatMap((id) => { const box = wrapperRef.current?.querySelector(`.react-flow__node[data-id="${CSS.escape(displayID(id))}"]`)?.getBoundingClientRect(); return box ? [box] : []; });
    if (!stage || boxes.every((b) => b.left >= stage.left && b.right <= stage.right && b.top >= stage.top && b.bottom <= (bar?.top ?? stage.bottom))) return;
    if (!ownView.current) return void fitCanvas();
    void fitView({ nodes: ids.map((id) => ({ id: displayID(id) })), padding: roomNow(), maxZoom: Math.max(getZoom(), 0.6), duration: quickly(500) });
  };
  const localFailure = selectedNode && local.view?.timeline.nodes[selectedNode.id]?.failure;

  return (
    <LiveTrafficContext value={liveShown ? live : NO_TRAFFIC}>
    <div className="app-shell">
      <a href="#main-content" className="skip-link button-link" onClick={(e) => { e.preventDefault(); document.getElementById("main-content")?.focus(); }}>Skip to workspace</a>
      <main className="workspace-main" id="main-content" tabIndex={-1}>
        <header className="workspace-header">
          <a className="button-link icon-action quiet-action" href="#/" aria-label="Preflight, all projects" title="All projects"><PreflightMark /></a>
          <ProjectBar name={typedWorkload.name || "Project"} state={saveState} actions={[
            { testID: "project-details", label: "Project details", onSelect: () => setDetails({}) },
            { testID: "all-projects", label: "All projects", onSelect: () => go({ page: "projects" }) },
            { testID: "duplicate-project", label: "Duplicate project", onSelect: duplicateProject },
            { testID: "save-design", label: "Save as file", apart: true, onSelect: () => saveDesign(typedWorkload.name, savedDesignText(contentOf(design))) },
            { testID: "open-design", label: "Open a file", onSelect: () => setShowOpen(true) },
            { testID: "open-export", label: "Export as code", disabled: nodes.length === 0, onSelect: () => setShowExport(true) },
            { testID: "open-settings", label: "Settings", apart: true, onSelect: () => setShowSettings(true) },
            { testID: "theme", label: theme.dark ? "Switch to light mode" : "Switch to dark mode", onSelect: theme.toggle },
          ]} />
          <WorkspaceSteps mode={mode} onGo={goToStep} />
          <span className="session-pill" data-testid="session-label" title="A test or a fault keeps the design as a version. The steps after it show them.">{latestVersion !== null && `Version ${latestVersion}`}</span>
        </header>
      {showSettings && <SettingsPanel onClose={() => setShowSettings(false)} />}
      <ProjectNotices state={saveState} unsaved={() => saver.current?.unsaved ?? false} found={found} onLoad={loadNewer} onKeep={keepMine}
        onOpenFound={openFound}
        onDropFound={() => { if (found) dropCopy(browserStorage(), found); setFound(undefined); }} />
      {projectError && <div className="project-notice" role="alert"><p>{projectError}</p><button className="icon-action quiet-action" aria-label="Dismiss" onClick={() => setProjectError(null)}>×</button></div>}
      {details && <ProjectDetails id={opened.id} value={typedWorkload} drawing={() => serialize(nodes, edges)} field={details.field} onSave={saveDetails} onClose={() => setDetails(null)}
        onDeleted={() => { saver.current?.abandon(); go({ page: "projects" }); }} />}
      {showOpen && <OpenDesignDialog onOpen={openSavedDesign} onClose={() => setShowOpen(false)} />}
      {showExport && <ExportRepoDialog sessionID={sessionIDRef.current} canvas={serialize(nodes, edges)} name={workloadForm.name || "Preflight design"} version={latestVersion} onClose={() => setShowExport(false)} />}
      {local.finished && <div className="local-toast" role="status" data-testid="local-toast"><span>{FINISHED[local.finished]}</span><button onClick={showLocal}>Show</button><button className="icon-action quiet-action" onClick={local.dismiss} aria-label="Dismiss">×</button></div>}
      {mode === "report" ? (
        <ReportView sessionID={sessionIDRef.current} saved={saveState.is === "saved"} onReprice={repriceCurrentDesign} nameOf={nameInAnyVersion} journeyName={(id) => journeys.find((j) => j.id === id)?.name || namesSeen[`"${id}"`] || id} />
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
          {caps.canEditDesign && <>
            <button className="library-toggle" onClick={() => {
              if (showLibrary && !libraryShown) { setSelectedNodeID(null); setShowWorkloadForm(false); local.close(); } else setShowLibrary(!showLibrary);
            }} aria-pressed={libraryShown} title="Show or hide the service library">Library</button>
          </>}
          <button onClick={() => showNetwork(!network)} aria-pressed={network} data-testid="show-network" title="Show or hide the VPCs and subnets. The design stays the same.">Show network</button>
          {caps.canEditDesign && <button onClick={rulers.toggle} aria-pressed={rulers.shown} data-testid="show-rulers" title="Show or hide the rulers and the lines you placed. Drag a line out of a ruler to line services up with it.">Rulers</button>}
          {caps.canEditDesign && <MoreMenu actions={[
              { testID: "open-workload", label: "Traffic and limits", on: showWorkloadForm, onSelect: () => { if (!showWorkloadForm) setSelectedNodeID(null); setShowWorkloadForm((v) => !v); } },
              { testID: "canvas-json-toggle", label: "View JSON", on: showJSON, onSelect: () => setShowJSON((v) => !v) },
              { testID: "open-local-run", label: "Local environment", onSelect: showLocal },
              ...rulers.shown ? [{ testID: "line-across", label: "Add a line across", onSelect: () => addLine("y") }, { testID: "line-down", label: "Add a line down", onSelect: () => addLine("x") }] : [],
              { testID: "arrange-canvas", label: "Arrange", disabled: nodes.length === 0, onSelect: arrangeCanvas },
              { testID: "clear-architecture", label: "Clear design", disabled: templateLoading || simBusy || nodes.length === 0, onSelect: clearArchitecture },
            ]} />}
          <span className="visually-hidden" role="status" data-testid="connected">{connected}</span>
          {selectedNodeID && <span className="visually-hidden" role="status">Selected: <strong>{selectedNodeLabel ?? selectedNodeID}</strong></span>}
          {(caps.canEditDesign || mode === "simulate") && <>
            <button className={`toolbar-test-action${caps.canEditDesign || !currentTest ? " primary-action" : ""}`} disabled={testBusy || simBusy} title={`${KEY.command}Enter does the same`} aria-keyshortcuts="Meta+Enter Control+Enter"
              data-testid={mode === "simulate" ? "run-baseline" : "test-design"} onClick={() => { setFlowOpen(false); void testNow(); }}>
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
        <div className="canvas-stage" data-editable={caps.canEditDesign} data-rulers={rulersShown} data-next={next === DRAW_AN_ARROW ? "arrow" : undefined} data-copying={!!placing.ghosts}
          onKeyDownCapture={(event) => {
            parts.onKeyDown(event);
            if (event.key !== "Enter" || !(caps.canEditDesign || answersShown) || !(event.target instanceof Element)) return;
            const service = caps.canEditDesign ? event.target.closest(".react-flow__node")?.getAttribute("data-id") : null;
            if (service && pickStep(service)) { event.preventDefault(); event.stopPropagation(); return; }
            const focused = caps.canEditDesign && event.target.classList.contains("react-flow__node") ? event.target.getAttribute("data-id") : null;
            if (focused && event.shiftKey) return; // React Flow picks it together with the others
            const itsSettings = focused && focused === selectedNodeID ? document.querySelector<HTMLElement>(".inspector-panel input") : null;
            if (itsSettings) { event.preventDefault(); event.stopPropagation(); itsSettings.focus(); return; }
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
            onNodesChange={(changes) => { parts.onPicked(changes); placing.onNodesChange(changes); }}
            onNodeDragStart={placing.onNodeDragStart}
            onNodeContextMenu={drawing ? (event, node) => { event.preventDefault(); if (!node.data.trafficExternal) parts.openMenu(node.id, { x: event.clientX, y: event.clientY }); } : undefined}
            onSelectionContextMenu={drawing ? (event) => { event.preventDefault(); parts.openMenu(null, { x: event.clientX, y: event.clientY }); } : undefined}
            multiSelectionKeyCode={SEVERAL_KEYS}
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
            onDelete={({ nodes: gone, edges: lines }) => { rememberRemoval(gone, lines); requestAnimationFrame(() => wrapperRef.current?.focus({ preventScroll: true })); }}
            onPaneClick={() => { setSelectedNodeID(null); setFailing(null); }}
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
            {rulersShown && <RulerLines rulers={rulers} onGone={() => wrapperRef.current?.focus()} />}
            {liveShown && <LiveHeads />}
            {placing.marks && <SnapLines marks={placing.marks} />}
          </ReactFlow>
          {rulersShown && <Rulers rulers={rulers} extent={pickedArea} />}
          {nodes.length === 0 && caps.canEditDesign && <div className="canvas-empty">
            <div className="empty-diagram" aria-hidden><span /><i /><span /><i /><span /></div>
            <h1>Draw your design</h1>
            <p>Start with what lets people in, such as a load balancer. Drag it here from the library.</p>
            <button onClick={() => { flushSync(() => setShowLibrary(true)); librarySearch()?.focus(); }}>Find a service</button>
            <small>Or start from a template, at the end of the library.</small>
          </div>}
          {parts.chosen.length > 1 ? <PartsBar count={parts.chosen.length} onLine={parts.line} onDuplicate={() => parts.duplicate()} onDelete={parts.remove} /> : nodes.length > 0 && caps.canEditDesign && (
            <div className="canvas-view-hint" data-testid="next-step" data-next={(pickingPath === null && !currentTest) || undefined}>{pickingPath !== null ? "Click services in the order traffic reaches them."
              : resultsOld ? <span role="status" data-testid="results-stale">{DESIGN_CHANGED}</span> : next}</div>
          )}
        {liveShown && nodes.length > 0 && <LiveBar live={live} traffic={testTraffic} building={local.stopping ? STOPPING : localBuilding ? statusLine(localTimeline!) : undefined} folded={liveFolded}
          onFold={(folded) => { foldLive(folded); browserSession.set(LIVE_FOLDED, folded ? "yes" : "no"); }}
          nameOf={labelForNode} onShow={showOnDrawing} onStart={showPath} onDescribe={() => openWorkload("paths")} />}
        {/* Always in the page, so that a screen reader hears the offer. */}
        <div className="undo-offer" role="status" data-testid="undo-offer" data-shown={!!undoOffer}>
          {undoOffer && <><span>{undoOffer.what}</span>{undoOffer.offer && <button onClick={takeOffer}>{undoOffer.offer.label}</button>}{undoOffer.before && <button onClick={undoRemoval} title={`Undo with ${KEY.undo}, and redo with ${KEY.redo}`}>Undo</button>}<button className="icon-action quiet-action" aria-label="Dismiss" onClick={() => setRemoved(null)}>×</button></>}
        </div>
        <div className="toolbar-context-row">
          {caps.canEditDesign ? (
            <span id="connection-guide">
              <span className="connection-guide-arrow" aria-hidden>↗</span>
              {next === DRAW_AN_ARROW && !resultsOld && nodes.length > 0 ? "" : `${DRAW_AN_ARROW} `}Arrows show where data flows.
            </span>
          ) : (
            <span data-testid="canvas-hint">{canvasHint(mode)}</span>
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
        <aside className="workspace-panel workload-drawer" aria-label="Traffic and limits">
          <div className="drawer-heading"><h2>Traffic and limits</h2><button className="icon-action quiet-action" onClick={() => { setShowWorkloadForm(false); document.querySelector<HTMLElement>('[data-testid="more-tools"]')?.focus(); }} aria-label="Close traffic and limits">×</button></div>
          <WorkloadForm key={designCount} {...workloadFormProps} onProjectDetails={() => setDetails({})} />
        </aside>
      )}
      {local.open && <LocalRunPanel run={local} hidden={!local.shown} nameOf={localNameOf} inNames={(id) => localNameOf(id) ?? labelForNode(id)} sample={caps.canEditDesign ? { parts: sampleCode.size, onUse: () => linkSample() } : undefined} onShow={showLocalPart} onOpenSettings={() => setShowSettings(true)} onClose={local.close}>
        {local.view?.timeline.hasEnvironment && <>
          <LiveJourneysSection
            journeys={(buildWorkload(workloadForm).journeys ?? []).map((j) => ({ id: j.id, name: j.name ?? j.id }))}
            ready={!isBusy(local.view.timeline.status)} nameOf={(id) => localNameOf(id) ?? labelForNode(id)}
            traffic={testTraffic} stale={!!testTraffic.report && testTraffic.report.designKey !== simulationInputKey}
            onJumpToNode={showLocalPart} />
          <details data-testid="local-faults">
            <summary>Faults on your machine</summary>
            {linkedApps.length === 0 ? <p>Link an app to a service first.</p> : <FaultTester sessionID={sessionIDRef.current} apps={linkedApps} />}
          </details>
          <details data-testid="local-loads">
            <summary>Load test on your machine</summary>
            {linkedApps.length === 0 ? <p>Link an app to a service first.</p> : <LoadTester sessionID={sessionIDRef.current} apps={linkedApps} />}
          </details>
        </>}
      </LocalRunPanel>}
      {selectedNode && caps.showsAuthoringPanels && !showWorkloadForm && (
        <NetworkHelpContext value={{ problems, hints: connections.ruleHints, ranges: connections.ranges, regions: workloadNow.regions ?? [], onFix: fixPart, onHint: fixRule, onAddSubnet: addSubnet, onAddZone: addZone }}><Inspector
          key={selectedNode.id}
          node={selectedNode}
          onClose={() => setSelectedNodeID(null)}
          lead={<>{liveShown && <LivePartNote id={selectedNode.id} nameOf={labelForNode} />}{localFailure && <LocalProblem failure={localFailure} changed={local.changed} text={(s) => serverText(s, labelForNode)} onBuild={() => { showLocal(); local.build(); }} onBack={showLocal} />}</>}
          onDelete={() => deleteServices([selectedNode.id])}
          onDuplicate={() => parts.duplicate([selectedNode.id])}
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
          onUseSample={sampleCode.has(selectedNode.id) ? () => linkSample([selectedNode.id]) : undefined}
          canEdit={caps.canEditDesign}
          onPlacementChange={updateNodePlacement}
          routeTargets={routeTargets}
          onRoutesChange={updateNodeRoutes}
          onNACLRulesChange={updateNodeNACLRules}
          workloadRegions={buildWorkload(workloadForm).regions ?? []}
          endpoints={{ doc, answers: connections.endpoints, onPlan: (plan) => addEndpoint(plan), onAdd: (inside) => setEndpointAsk({ in: inside }), onOpen: (id) => { selectPart(id); openSettings(id); } }}
          capacity={<InspectorCapacity service={services.find((s) => s.id === selectedNode.id)} value={workloadFormProps.value} onChange={workloadFormProps.onChange} />}
        /></NetworkHelpContext>
      )}
      {flowOpen && <aside className="test-results" aria-label="Check one path" hidden={mode !== "simulate"}><FlowTracePanel key={designCount} options={flowNodeOptions(doc.nodes)} names={labelForNode} busy={simBusy} designKey={simulationInputKey} onFindPaths={findPathsForFlow} onCheck={checkChosenFlow} inWords={refusalInWords} onClose={() => { setFlowOpen(false); requestAnimationFrame(() => document.querySelector<HTMLElement>('[data-testid="open-flow-trace"]')?.focus()); }} /></aside>}
      {mode === "simulate" && <TestResults hidden={flowOpen} test={testShown ?? test} failed={testFailed} stale={testStale} busy={testBusy} empty={nodes.length === 0} journeys={journeys}
        names={labelForNode} typeName={(id) => { const drawn = edges.find((e) => e.id === id)?.data; return drawn && arrowLabel(drawn.edgeType, drawn.purpose); }}
        shownEdges={new Set(visibleEdges.map((e) => e.id))} selectedEdge={resultEdgeID} picked={resultPicked} onSelectEdge={openAnswer} onTest={() => void testNow()} onOpenConnection={openConnection}
        privateWay={(id) => connections.privateWays.some((w) => w.edge_id === id && w.state === "instead_of_gateway") ? privateWay(id) : undefined} drawnAnswer={(id) => connections.byEdge.get(id)} onAccept={acceptWarning} onWithdraw={withdrawAcceptance} onFix={applyFix} onStatePort={statePort} onStateSetting={stateSetting} onOpenWorkload={openWorkload} onOpenTraffic={() => openWorkload("paths")} onCheckPath={() => setFlowOpen(true)} onDraw={() => goTo("design")} onOpenSettings={openSettings} onBreak={() => goTo("failure_lab")} onFollow={followResult} />}
      {inFailureLab && <FailureLab sessionID={sessionIDRef.current} nodes={nodes} edges={edges} regions={buildWorkload(workloadForm).regions ?? []} busy={simBusy} picked={failing}
        tried={currentSimulation && !notTriedHere ? { faults: simFaults, result: currentSimulation } : null} stale={simulationStale} failed={notTriedHere} onRun={(faults) => void runFaults(faults)} onClear={clearSimulation} onDraw={() => goTo("design")} onTest={() => goToStep("simulate")} onOpenWorkload={openWorkload} onOpenSettings={openSettings} onRerunAll={() => void rerunAllScenarios()}
        results={scenarioResults?.results ?? null} resultsVersion={scenarioResults?.version ?? null} resultsStale={!!scenarioResults && scenarioResults.inputKey !== simulationInputKey}
        labelForNode={labelForNode} journeyLabel={journeyLabel}
        traffic={currentSimulation && <>
          <JourneyPanel journeys={journeys} flowDetail={currentSimulation.flow_detail ?? []} latency={currentSimulation.latency} load={currentSimulation.load ?? null}
            labelForNode={labelForNode} selectedJourneyID={selectedJourneyID} onSelectJourney={selectTrafficJourney} onFollow={follow} />
          <CapacityNote capacity={currentSimulation.capacity} noFault={false} labelForNode={labelForNode} onSetCapacity={() => openWorkload("capacity")} />
        </>}
        more={currentSimulation && <SimulationStatus result={currentSimulation} labelForNode={labelForNode} animationStep={animStep} journeyLabel={journeyLabel} />} />}
    </div>
    </>
      )}
      </main>
      {pendingTemplate && <TemplateConfirmation name={pendingTemplate.name}
        onCancel={() => setPendingTemplate(null)}
        onProceed={() => { const id = pendingTemplate.id; setPendingTemplate(null); void loadTemplate(id); }} />}
      {connectionPicker && caps.canEditDesign && (!connectionPicker.edgeID || pickedEdge) && <ConnectionPicker key={connectionPicker.edgeID ?? connectionPicker.newID}
        doc={doc} sessionID={sessionIDRef.current} nodes={nodes} labelForNode={labelForNode} anchor={connectionPicker.anchor}
        edge={{ id: connectionPicker.edgeID ?? connectionPicker.newID!, from: connectionPicker.connection.source, to: connectionPicker.connection.target,
          meaning: pickedEdge && { edge_type: pickedEdge.data!.edgeType, purpose: pickedEdge.data!.purpose } }}
        onChoose={chooseConnection} onSettings={updateNodeSettings} onAccept={acceptWarning}
        onWithdraw={withdrawAcceptance} onOpenWorkload={openWorkload}
        privateWay={privateWay(connectionPicker.edgeID)} onDelete={deletePickedConnection} onClose={() => setConnectionPicker(null)} />}
      {endpointAsk && <VPCEndpointDialog ask={endpointAsk} doc={doc} nodes={nodes} ways={connections.privateWays}
        onAdd={(plan) => addEndpoint(plan, { at: endpointAsk.at, opens: !endpointAsk.arrow })} onClose={() => setEndpointAsk(null)} />}
      {parts.menu && parts.chosen.length > 0 && <PartsMenu at={parts.menu} count={parts.chosen.length} name={parts.chosen.length > 1 ? `${parts.chosen.length} parts` : nodes.find((n) => n.id === parts.chosen[0])?.data.label ?? ""}
        onDuplicate={() => parts.duplicate()} onSettings={() => openSettings(parts.chosen[0])} onDelete={parts.remove} onLine={parts.line} onClose={parts.closeMenu} />}
    </div>
    </LiveTrafficContext>
  );
}

export default function App() {
  return <ProjectRouter workspace={(opened, openFile) => <ReactFlowProvider><CanvasInner opened={opened} openFile={openFile} /></ReactFlowProvider>} />;
}
