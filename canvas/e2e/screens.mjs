// A walk past everything the app can show: each screen, panel, dialog, menu, empty state and error. It calls
// look(name) at every stop. What needs Docker, a language model or a failing server is answered here instead: a
// walk is about what stands on the page, not about what the server decides.
import { openAsProject, API, UI, breakIt, breakTogether, checkOnePath, connect, drop, loadTemplate, mode, moreAboutIt, openWorkload, placeIn, project, select, testDesign, tool, trafficAndLoad, workloadDrawer } from "./lib.mjs";

const json = (body, status = 200) => (route) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
const fails = (route) => route.abort();
const workspaceOf = async (page, id) => {
  await page.goto("about:blank"); // an address that only differs after the # is not loaded again
  await page.goto(`${UI}/#/project/${id}`);
};
const during = async (page, answers, act) => {
  for (const [url, answer] of Object.entries(answers)) await page.route(url, answer);
  await act();
  for (const url of Object.keys(answers)) await page.unroute(url);
};
// Opens every fold, also the ones inside another.
const openAll = async (scope) => {
  const closed = scope.locator("details:not([open]) > summary:visible").first();
  for (let i = 0; i < 80 && await closed.count(); i++) await closed.click();
};

const step = (id, label, status, more = {}) => ({ id, label, status, detail: [], ...more });
const localRun = (status, steps, more = {}) => ({ runnerAvailable: true, active: status !== "idle", timeline: { generation: 1, status, pendingChanges: false, steps, nodes: {}, notices: [], hasEnvironment: status === "ready", ...more } });
const FAILED_RUN = localRun("failed", [step("plan", "Plan the design", "done", { durationMs: 2100, detail: [{ at: "", text: "8 parts", kind: "ok" }] }), step("apply", "Build the services", "failed", {
  detail: [{ at: "", text: "Created", kind: "ok" }],
  failures: [{ nodeId: "aws_eks_cluster.app", code: "x", explanation: "The version does not exist.", fix: "Choose another version.", next: "design", raw: "InvalidParameterException", logTail: ["exit 1"] },
    { code: "disk_full", explanation: "This computer has no disk space left.", fix: "Free some space, then press Build locally.", next: "retry", raw: "no space left on device" }],
})], { nodes: { "aws_eks_cluster.app": { state: "failed", failure: { nodeId: "aws_eks_cluster.app", code: "x", explanation: "The version does not exist.", fix: "Choose another version.", next: "design", raw: "InvalidParameterException" } } } });
const READY_RUN = localRun("ready", [step("plan", "Plan the design", "done", { durationMs: 2100 })], { notBuilt: ["aws_lb.web"], notBuiltWhy: { "aws_lb.web": "not available in the local AWS (Floci)" } });
const NEEDS = { needs: [
  { code: "docker_missing", what: "Docker is not installed on this computer.", todo: "Install Docker and start it, then press Build locally.", next: "retry", link: { label: "Get Docker", url: "https://docs.docker.com/get-docker/" } },
  { code: "server_silent", what: "Nothing answers at the address of your Floci server.", todo: "Start that server, or correct the address in Settings. Then press Build locally.", next: "settings", details: "10.0.0.5:4566: connection refused" }] };
const stream = (view) => (route) => route.fulfill({ status: 200, contentType: "text/event-stream", body: `retry: 200\nevent: view\ndata: ${JSON.stringify(view())}\n\n` });
const LIVE = { journeys: [{ journeyId: "web", name: "Open the shop", mismatches: 1, requestSent: true, timingLabel: "on this machine", evidenceTier: "local", startedAt: "2026-01-01T00:00:00Z",
  hops: [{ from: "aws_lb.web", to: "aws_eks_cluster.app", static: { evaluated: true, allowed: true }, live: { from: "", to: "", status: "failed", reason: "Connection refused" }, verdict: "mismatch", explanation: "The design allows it." }] }] };

const LIVE_SEND = { method: "GET", path: "/", port: 0 };
const OFFERS = { offers: [
  { id: "web", name: "Open the shop", path: ["aws_lb.web", "aws_eks_cluster.app", "aws_db_instance.db"], kind: "request", node_id: "aws_eks_cluster.app", node_name: "App", send: LIVE_SEND, from: "default" },
  { id: "orders", name: "Orders are stored", path: ["aws_eks_cluster.app", "aws_db_instance.db"], kind: "message", node_id: "aws_eks_cluster.app", node_name: "App", topic_label: "Topic", send: { ...LIVE_SEND, topic: "orders", messages: ['{"item": 1}', "{item"] }, from: "sample" },
] };
const PROBLEM = { nodeId: "aws_eks_cluster.app", kind: "stopped", says: "App stopped: KeyError: 'id'", detail: "KeyError: 'id'", log: ["reading the order", "KeyError: 'id'"], at: "2026-01-01T00:01:00Z" };
const FRAME = { seq: 1, at: PROBLEM.at, reset: true, ready: true, parts: [{ nodeId: PROBLEM.nodeId, problem: PROBLEM }],
  test: { id: "t1", journeyId: "web", startedAt: "2026-01-01T00:00:30Z", outcome: "stopped", says: PROBLEM.says, culprit: PROBLEM, steps: [{ from: "aws_lb.web", to: "aws_eks_cluster.app", state: "failed", reason: PROBLEM.says }, { from: "aws_eks_cluster.app", to: "aws_db_instance.db", state: "not_reached" }] } };

const EXPORT = { id: "e1", included: [{ node_id: "aws_vpc.main", service_id: "aws_vpc" }], openValues: [{ name: "region", what: "The AWS region to deploy to, such as us-east-1." }], unverified: [], checks: ["Every subnet has a route table"], files: ["main.tf", "ci.yml"],
  omitted: [{ node_id: "aws_eks_cluster.app", service_id: "aws_eks_cluster", reason: "Preflight cannot write Terraform for this service yet" }, { node_id: "aws_lb.web", service_id: "aws_lb", reason: "a subnet. The drawing puts it in none", incomplete: true },
    { node_id: "aws_db_instance.db", service_id: "aws_db_instance", reason: "Its number of instances, 3, is not in the code. The code has one for each one that is drawn", incomplete: true, not_in_code: true }],
  steps: [{ id: "tofu-fmt", label: "OpenTofu: layout of the files", status: "passed" }, { id: "tflint", label: "Common mistakes (tflint)", status: "not_verified", detail: "tflint is not installed on this computer. The repository has a GitHub workflow that runs this check." }] };
const HYPOTHESIS = { id: "h1", nodeId: "aws_eks_cluster.app", pattern: "no_timeout", title: "A call without a time limit", explanation: "It can wait for ever.", citations: [{ path: "app/db.go", startLine: 3, endLine: 5 }], checkKind: "fault:latency", checkDetail: "Slow the database down.", status: "not_yet_confirmed", label: "", runId: "r1" };
const FAULTS = { faults: [{ kind: "latency", name: "Slow answers", description: "Every answer comes late.", params: ["latencyMs"] }], unsupported: [], scope: "Only this machine." };
const LOAD = { runId: "l1", nodeId: "aws_eks_cluster.app", status: "done", plan: { shape: "ramp", concurrency: 10, seconds: 30, request: { method: "GET", path: "/", port: 8080 } }, samples: [],
  totals: { requests: 10, errors: 0, errorRate: 0, medianMs: 3, p95Ms: 5, peakVus: 10, droppedIterations: 0, peakConnections: 1, peakAppCpuPercent: 3, peakAppMemMiB: 20 },
  generatorCheck: { claimTiming: true, reasons: [], generatorAvgCpuPercent: 3, medianMs: 3, droppedIterations: 0 }, costs: { available: true, cpuMsPerRequest: 1, peakMemMiB: 20, connectionsPerUser: 1, tag: "local", why: "" }, label: "on this machine" };
const HOP = { from: "aws_lb.web", to: "aws_db_instance.db", needs_port: true, suggested_port: 5432, suggested_source: "assumed", default_ports: [{ protocol: "tcp", number: 5432, evidence: [{ url: "https://docs.aws.amazon.com/", quote: "The default is 5432." }] }] };
const PATHS = { paths: [{ nodes: [HOP.from, HOP.to], hops: [HOP] }, { nodes: [HOP.from, "aws_eks_cluster.app", HOP.to], hops: [{ ...HOP, from: "aws_eks_cluster.app" }] }] };

export async function everyScreen(page, look) {
  const dialog = page.getByRole("dialog"), settings = page.locator(".inspector-panel"), library = page.locator(".service-library");
  const results = page.getByTestId("test-results"), drawer = workloadDrawer(page);

  await projects(page, look);

  // ---- Draw, with nothing on it, and a server that does not answer
  await during(page, { "**/templates": json({}, 500), "**/catalog/coverage": fails, "**/catalog/services": fails }, async () => {
    await workspaceOf(page, await project());
    await page.getByRole("button", { name: "Retry templates" }).waitFor();
    await drop(page, "compute", "aws_instance", 200, 160);
    await settings.getByRole("button", { name: "Retry" }).waitFor();
    await look("a service's settings, when the server does not answer");
    await page.getByLabel("Close service settings").click();
    await look("the library, when the server does not answer");
  });
  await workspaceOf(page, await project());
  await page.getByTestId("library-coverage").waitFor();
  await look("the empty drawing");
  await page.locator(".skip-link").focus();
  await page.waitForTimeout(200);
  await look("the link that skips the navigation");
  await openAll(library);
  await look("the whole library");
  await page.getByLabel("Search AWS services").fill("App Mesh");
  await page.waitForTimeout(300);
  await look("a service that has ended, in the library");
  await page.getByLabel("Search AWS services").fill("");
  await mode(page, "simulate");
  await look("Test, with nothing to test");
  await mode(page, "failure_lab");
  await look("See what breaks, with nothing drawn");
  await mode(page, "analyze");
  await look("Analyze, with nothing tested");
  await mode(page, "report");
  await look("the report, with nothing tested");
  await mode(page, "design");

  // ---- an ended service, a warning, and what undoes
  const mesh = await drop(page, "network_boundary", "aws_appmesh_mesh", 200, 160);
  await select(page, mesh);
  await openAll(settings);
  await look("the settings of a service that has ended");
  await page.keyboard.press("Escape");
  await settings.getByRole("button", { name: "Delete this service" }).click();
  await page.getByRole("button", { name: "Undo", exact: true }).waitFor();
  await look("the offer to undo");
  const store = await drop(page, "managed_database", "aws_db_instance", 260, 100), table = await drop(page, "managed_database", "aws_dynamodb_table", 260, 400);
  await page.getByLabel("Close service settings").click();
  await tool(page, "arrange-canvas");
  await page.waitForTimeout(600);
  await connectAndLook(page, store, table, look);
  await page.locator(".react-flow__edge").focus();
  await page.keyboard.press("Enter");
  await dialog.locator(".connection-explained[data-verdict]").waitFor();
  await openAll(dialog);
  await look("the card of a warning");
  await dialog.getByRole("button", { name: "Accept this warning…" }).click();
  await dialog.getByLabel("Your name").fill("Ada");
  await dialog.getByLabel("Why is it fine?").fill("Our own job copies the rows.");
  await dialog.getByRole("button", { name: "Accept warning" }).click();
  await dialog.locator(".connection-accept-problem").waitFor();
  await look("accepting a warning before the test");
  await dialog.getByRole("button", { name: "Test the design and accept" }).click();
  await dialog.getByText("once the design is more complete").waitFor();
  await look("accepting a warning in a design that is too small");
  await page.keyboard.press("Escape");
  await page.getByTestId("canvas-count").getByRole("button", { name: "1 warning" }).click();
  await look("the count that goes to an arrow");
  await during(page, { "**/canvas/derive": fails }, async () => {
    await page.locator(".react-flow__edge").focus();
    await page.keyboard.press("Enter");
    await dialog.getByRole("button", { name: "Retry" }).waitFor({ timeout: 15000 });
    await look("a connection that could not be checked");
    await dialog.getByTestId("connection-meaning").selectOption("depends_on");
    await page.keyboard.press("Escape");
    await page.getByTestId("canvas-count").getByRole("button", { name: "Retry" }).waitFor({ timeout: 15000 });
    await look("a drawing that could not be checked");
  });
  await page.locator(".react-flow__edge").focus();
  await page.keyboard.press("Enter");
  await dialog.getByTestId("connection-meaning").selectOption("routes_to");
  await page.keyboard.press("Escape");

  // ---- Test, without an answer, and one that needs more. Going to the step tests by itself.
  await during(page, { "**/test": fails }, async () => {
    await mode(page, "simulate");
    await page.getByTestId("test-failure").waitFor();
    await look("a test the server did not answer");
  });
  await during(page, { "**/test": json({ error_code: "invalid_workload", message: "The budget must be a number." }, 422) }, async () => {
    await page.locator(".toolbar-test-action").click();
    await results.getByRole("button", { name: "Open Traffic and limits" }).waitFor();
    await look("a workload the server refuses");
  });
  await testDesign(page);
  await look("a test that needs more of the design");
  await mode(page, "design");
  await openWorkload(page, "targets");
  await look("the targets");
  await page.getByLabel("Close traffic and limits").click();
  // A warning is accepted in a design that can be checked, so traffic needs a way in.
  await mode(page, "design");
  await drop(page, "dns", "aws_route53_record", 700, 120);
  await testDesign(page);
  await results.locator(".test-row-head").filter({ hasText: "Undocumented" }).click();
  await results.getByTestId("more-about").locator("> summary").click();
  await results.getByRole("button", { name: "Accept this warning…" }).click();
  await results.getByLabel("Your name").fill("Ada");
  await results.getByLabel("Why is it fine?").fill("Our own job copies the rows.");
  await results.getByRole("button", { name: "Accept warning" }).click();
  await results.getByText("Ada accepted this warning").waitFor();
  await results.getByRole("button", { name: "Change this arrow" }).click();
  await dialog.getByRole("button", { name: "Withdraw" }).waitFor();
  await look("a warning that was accepted");
  await page.keyboard.press("Escape");

  // ---- a template: the settings of its parts, Traffic and limits, and the menus
  await mode(page, "design");
  await page.getByTestId("template-picker").selectOption("three-tier-vpc");
  await dialog.waitFor();
  await look("replacing a design");
  await page.keyboard.press("Escape");
  await loadTemplate(page, "three-tier-vpc");
  if (await library.isHidden()) await page.getByRole("button", { name: "Library", exact: true }).click();
  await library.evaluate((e) => { e.scrollTop = 0; });
  await page.getByTestId("loaded-template").locator("summary").click();
  await look("a template");
  await select(page, "aws_lb.web");
  await openAll(settings);
  for (const [part, button] of [["security_groups", ".resource-name"], ["subnets", ".resource-name"], ["iam_role", "button >> nth=-1"]]) {
    const section = settings.getByTestId(`configuration-${part}`);
    if (await section.count()) await section.locator(button).first().click();
  }
  const add = settings.getByRole("button", { name: /^\+ New/ }).first();
  if (await add.count()) await add.click();
  await look("the settings of a load balancer");
  await select(page, "aws_eks_cluster.app");
  await look("the settings of an app");
  await settings.getByRole("button", { name: "Link GitHub repo" }).click();
  await look("linking an app");
  await settings.getByLabel("Repository").fill("owner/name");
  await settings.getByRole("button", { name: "Link app", exact: true }).click();
  await look("an app that is linked");
  if (await page.getByTestId("show-network").getAttribute("aria-pressed") === "false") await page.getByTestId("show-network").click();
  await select(page, "aws_vpc.main");
  await look("the settings of a VPC");
  await select(page, "aws_subnet.public_a");
  const range = settings.getByLabel("Address range"), zone = settings.getByLabel("Availability Zone"), was = [await range.inputValue(), await zone.inputValue()];
  await range.fill("10.99.0.0/8");
  await zone.selectOption({ label: "Another zone…" });
  await settings.getByLabel("Zone code").fill("mars-1a");
  await settings.getByTestId("part-problem").nth(1).waitFor();
  await look("the settings of a subnet with a range and a zone that can't be");
  await range.fill(was[0]);
  await zone.selectOption(was[1]);
  const parts = [];
  for (const [id, name] of [["aws_network_acl", "a network ACL"], ["aws_route_table", "a route table"], ["aws_security_group", "a security group"]]) {
    parts.push(await drop(page, "network_boundary", id, 40, 40));
    await select(page, parts.at(-1));
    await settings.getByRole("button", { name: /^Add a (rule|route)$/ }).first().click();
    await look(`the settings of ${name}`);
  }
  // A rule and a route without addresses are something to fix.
  await testDesign(page);
  await openAll(results);
  await look("things to fix, one of them in the settings");
  await during(page, { "**/test": json({ error_code: "invalid_placement", message: "invalid placement (1 violation(s)): [PLACE-SUBNET-ONE-VPC] aws_subnet.private_a: a subnet belongs to one VPC, and this one is in none" }, 422) }, async () => {
    await page.locator(".toolbar-test-action").click();
    await page.getByTestId("test-failure").waitFor();
    await openAll(results);
    await look("a design the server refuses");
  });
  await mode(page, "design");
  for (const part of parts) { await select(page, part); await settings.getByRole("button", { name: "Delete this service" }).click(); }
  await openWorkload(page, "traffic");
  await drawer.getByRole("button", { name: "+ Add a traffic path" }).click();
  await openAll(drawer);
  await look("the traffic paths");
  await drawer.getByRole("button", { name: "Pick on canvas" }).last().click();
  await look("picking a traffic path on the drawing");
  await drawer.getByRole("button", { name: "Start at the internet" }).click();
  await look("a traffic path with its first step");
  await drawer.getByRole("button", { name: "Done", exact: true }).click();
  await drawer.getByRole("button", { name: /^Remove traffic path/ }).last().click();
  await page.getByLabel("Close traffic and limits").click();
  await page.getByTestId("more-tools").click();
  await look("the More menu");
  await page.keyboard.press("Escape");
  // The tools for one service and for several, with the keys.
  const onDrawing = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
  await onDrawing("aws_lb.web").focus();
  await page.keyboard.press("Shift+F10");
  await look("the menu of a service");
  await page.keyboard.press("Escape");
  await onDrawing("aws_eks_cluster.app").focus();
  await page.keyboard.press("Shift+Enter");
  await look("several services selected");
  await page.keyboard.press("Shift+F10");
  await look("the menu of several services");
  await page.keyboard.press("Escape");
  await page.getByTestId("parts-bar").getByRole("button", { name: "Duplicate" }).click();
  await look("two copies, and the offer of their connections");
  await page.getByTestId("undo-offer").getByRole("button", { name: "Undo" }).click();
  await tool(page, "line-across");
  await look("a line for the services to snap to");
  await page.keyboard.press("Delete");
  await projectOnTheDrawing(page, look);
  await tool(page, "canvas-json-toggle");
  await look("the design as JSON");
  await page.getByRole("button", { name: "Close JSON" }).click();
  await tool(page, "open-design");
  await dialog.getByLabel("Text").fill("not a design");
  await dialog.getByRole("button", { name: "Open", exact: true }).click();
  await dialog.getByRole("alert").waitFor();
  await look("opening a saved design");
  await page.keyboard.press("Escape");
  await exports(page, look);
  await preferences(page, look);
  await localEnvironment(page, look);

  // ---- Test and what follows from it
  await mode(page, "design");
  const server = await drop(page, "compute", "aws_instance", 200, 200);
  await tool(page, "arrange-canvas");
  await page.waitForTimeout(600);
  await connect(page, "aws_eks_cluster.app", server);
  await placeIn(page, server, "aws_subnet.private_a", "aws_security_group.app");
  await testDesign(page);
  await openAll(results);
  await look("the test results");
  for (const answer of ["works", "could_not_check", "blocked"]) {
    const row = results.locator(`.test-row[data-status="${answer}"]:not([data-open="true"]) .test-row-head`).first();
    if (!await row.count()) continue;
    await row.click();
    await openAll(results);
    await look(`a connection that reads ${answer}`);
  }
  const other = results.getByTestId("more-about").filter({ hasText: "Other uses of this arrow" });
  for (const head of await results.locator('.test-row-head[aria-expanded="false"]').all()) { if (await other.count()) break; await head.click(); }
  await openAll(results);
  await other.getByRole("button", { name: "Change this arrow" }).click();
  await dialog.locator(".connection-explained[data-verdict]").waitFor();
  await openAll(dialog);
  await look("the card of a connection that works");
  await page.keyboard.press("Escape");
  await mode(page, "simulate");
  await (await trafficAndLoad(page)).getByRole("button", { name: /^Follow / }).first().click();
  await page.getByTestId("traffic-player").waitFor();
  await look("following traffic");
  await page.getByLabel("Close traffic playback").click();
  await checkOnePath(page);
  await page.getByTestId("flow-start").selectOption("internet");
  await page.getByTestId("flow-end").selectOption(server);
  await page.getByTestId("flow-find").click();
  await page.getByTestId("flow-check").waitFor();
  await look("one path, before it is checked");
  for (const port of await page.locator('[data-testid^="flow-port-"]').all()) if (!await port.inputValue()) await port.fill("8080");
  await page.getByTestId("flow-check").click();
  await page.getByTestId("flow-verdict").waitFor();
  await openAll(page.getByTestId("flow-trace-panel"));
  await look("one path");
  await during(page, { "**/flow/paths": json(PATHS) }, async () => {
    await page.getByTestId("flow-start").selectOption("aws_lb.web");
    await page.getByTestId("flow-end").selectOption("aws_db_instance.db");
    await page.getByTestId("flow-find").click();
    await page.getByTestId("flow-path-1").check();
    await look("one path of two, with a documented port");
  });
  await page.getByLabel("Close check one path").click();
  await during(page, { "**/simulate": json({ error_code: "internal", message: "broken pipe" }, 500) }, async () => {
    await testDesign(page);
    await look("a test without its load");
  });
  await testDesign(page);
  await mode(page, "failure_lab");
  await look("See what breaks, before anything is tried");
  await during(page, { "**/simulate": json({ error_code: "internal", message: "broken pipe" }, 500) }, async () => {
    await page.getByTestId("failures").getByRole("button").first().click();
    await page.getByText("Press the failure again.").waitFor();
    await look("a failure that could not be tried");
  });
  const several = await breakTogether(page, ["Application Load Balancer stops"]);
  await several.getByTestId("scenario-name").fill("Lose one");
  await several.getByTestId("save-scenario").click();
  await several.getByRole("button", { name: "Change Lose one" }).waitFor();
  await several.getByTestId("rerun-all").click();
  await page.getByTestId("scenario-results").waitFor({ timeout: 20000 });
  const lab = await breakIt(page, "Application Load Balancer stops");
  await moreAboutIt(page);
  await openAll(lab);
  await look("what breaks");
  await during(page, { "**/simulate": json({ error_code: "invalid_placement", message: "invalid placement (1 violation(s)): [PLACE-SUBNET-ONE-VPC] aws_subnet.private_a: a subnet belongs to one VPC, and this one is in none" }, 422) }, async () => {
    await page.getByTestId("failures").getByRole("button").first().click();
    await page.getByRole("button", { name: "Show what to fix" }).waitFor();
    await look("a failure in a drawing that can't be built");
  });

  // ---- Analyze and Report
  await during(page, {
    "**/code-privacy/runs": json([{ runId: "r1", startedAt: "2026-01-01T00:00:00Z", snippetCount: 1 }]), "**/code-privacy/runs/*": json({}, 500),
    "**/code-analysis": json({ hypotheses: [HYPOTHESIS, { ...HYPOTHESIS, id: "h2", checkKind: "load_test:ramp" }], rejected: [{ reason: "It cites no line." }], apps: [] }),
    "**/catalog/local-faults": json(FAULTS),
  }, async () => {
    await mode(page, "analyze");
    await page.getByTestId("timeline").waitFor();
    await openAll(page.locator(".analyze-page"));
    await page.getByTestId("sent-run-error").waitFor();
    await look("Analyze");
  });
  await during(page, { "**/code-privacy": json({ available: true, consent: { granted: true }, covered: true, consentStale: [] }) }, async () => {
    await mode(page, "report");
    await mode(page, "analyze");
    await page.getByTestId("code-privacy-withdraw").waitFor();
    await look("Analyze, with code analysis on");
  });
  await during(page, { "**/code-privacy": json({}, 500) }, async () => {
    await mode(page, "report");
    await mode(page, "analyze");
    await page.getByTestId("code-privacy-panel").getByRole("button", { name: "Retry" }).waitFor();
    await look("Analyze, when the privacy settings did not load");
  });
  await mode(page, "report");
  await page.getByTestId("report-findings").waitFor();
  await openAll(page.locator(".report-view"));
  await look("the report");
  await during(page, { "**/report": json({ error_code: "internal", message: "broken pipe" }, 500) }, async () => {
    await mode(page, "design");
    await mode(page, "report");
    await page.getByRole("button", { name: "Retry" }).waitFor();
    await look("a report that did not load");
  });

  // ---- a large design, and a workload that states more than the form has fields for
  await mode(page, "design");
  await loadTemplate(page, "enterprise-aws-network");
  await select(page, "aws_ec2_transit_gateway.hub");
  await openAll(settings);
  await look("the notes of a template");
  // The answer with its paths a few times over: more than are shown at once.
  await during(page, { "**/test": async (route) => {
    const response = await route.fetch(), answer = await response.json();
    answer.paths = [1, 2, 3, 4, 5, 6, 7].map((n) => ({ ...answer.paths[0], nodes: [...answer.paths[0].nodes, `part-${n}`] }));
    await route.fulfill({ response, json: answer });
  } }, async () => {
    await testDesign(page);
    await (await trafficAndLoad(page)).getByRole("button", { name: /^Show all / }).waitFor();
    await look("the test of a large design");
  });
  await mode(page, "design");
  await tool(page, "open-design");
  await dialog.getByLabel("Text").fill(JSON.stringify({ schema_version: "1.0.0", name: "Orders", criticality: "tier2", regions: ["eu-west-1"], requirements: [{ id: "cost_optimisation", value: "minimize", priority: "preference", rank: 1 }] }));
  await dialog.getByRole("button", { name: "Open", exact: true }).click();
  await dialog.waitFor({ state: "detached" });
  await openWorkload(page, "targets");
  await drawer.getByTestId("other-requirements").waitFor();
  await look("a workload with other requirements");
  await page.getByLabel("Close traffic and limits").click();
  await vpcEndpoints(page, look);
}

// A VPC endpoint: the question, its settings with everything in them, and the offers beside an arrow.
async function vpcEndpoints(page, look) {
  const question = page.getByTestId("endpoint-dialog"), settings = page.locator(".inspector-panel"), endpoint = page.getByTestId("endpoint-settings"), dialog = page.getByRole("dialog");
  await loadTemplate(page, "three-tier-vpc");
  if (await page.getByTestId("show-network").getAttribute("aria-pressed") === "false") await page.getByTestId("show-network").click();
  await select(page, "aws_vpc.main");
  await openAll(settings);
  await look("the settings of a VPC");
  await during(page, { "**/canvas/endpoint-plan": fails }, async () => {
    await page.getByTestId("box-endpoints").getByRole("button", { name: "+ VPC endpoint" }).click();
    await question.getByRole("radio", { name: "S3", exact: true }).check();
    await question.getByRole("button", { name: "Retry" }).waitFor();
    await look("a VPC endpoint that could not be worked out");
  });
  await question.getByRole("button", { name: "Retry" }).click();
  await question.locator(".primary-action:enabled").waitFor();
  await look("which service should be reached privately");
  await question.getByLabel("Search services").fill("zookeeper");
  await question.getByText("Preflight knows no VPC endpoint for this.").waitFor();
  await look("a service without a VPC endpoint");
  await question.getByLabel("Search services").fill("s3");
  await question.locator(".primary-action:enabled").waitFor();
  await question.locator(".primary-action").click();
  await endpoint.waitFor();
  await endpoint.getByLabel("What it lets through").selectOption("own");
  await endpoint.getByLabel("Policy, in JSON").fill("only reads");
  await endpoint.getByText("This is not a policy in JSON").waitFor();
  await openAll(settings);
  await look("the settings of a gateway endpoint");
  await settings.getByRole("button", { name: /^Unassign/ }).last().click();
  await endpoint.getByRole("button", { name: "Fill in the rest" }).waitFor();
  await look("a VPC endpoint that is not finished");
  const files = await drop(page, "object_store", "aws_s3_bucket", 700, 40), app = await drop(page, "compute", "aws_instance", 200, 200);
  if (await settings.getByTestId("configuration-subnets").locator(".resource-name").count() === 0) await settings.getByLabel("Assign Subnets").selectOption("aws_subnet.private_a"); // else it fell into one
  await settings.getByLabel("Assign Security groups").selectOption("aws_security_group.app");
  await page.getByLabel("Close service settings").click();
  await tool(page, "arrange-canvas");
  await page.waitForTimeout(600);
  await connect(page, app, files);
  await page.locator(`.react-flow__edge[data-id="${await page.locator(".react-flow__edge").last().getAttribute("data-id")}"]`).focus();
  await page.keyboard.press("Enter");
  await page.getByTestId("private-way").waitFor();
  await openAll(dialog);
  await look("an arrow whose call could be private");
  await page.keyboard.press("Escape");
  await openAsProject(page, REFUSED);
  const network = page.getByTestId("show-network");
  if (await network.getAttribute("aria-pressed") === "false") await network.click();
  await select(page, "door");
  await endpoint.getByRole("button", { name: "Put it right" }).waitFor();
  await openAll(settings);
  await look("a VPC endpoint that AWS refuses");
}

// The pages before a drawing: the list, the page that makes a project, and what stands there when that does not work.
async function projects(page, look) {
  const dialog = page.getByRole("dialog"), create = page.getByRole("button", { name: "Create project" });
  await during(page, { "**/projects": json([]) }, async () => {
    await page.goto(UI);
    await create.waitFor();
    await look("the first page, before any project");
    await create.click();
    await page.getByText("Choose a region.", { exact: true }).waitFor();
    await openAll(page.locator(".new-project"));
    await page.getByRole("button", { name: "Add another region" }).click();
    await page.getByLabel("Region 2").selectOption("eu-west-2");
    await page.getByLabel("Address range").last().fill("10.0.0.0/99");
    await create.click();
    await page.getByLabel("A template").check();
    await page.getByLabel("Template", { exact: true }).selectOption("three-tier-vpc");
    await look("a new project with everything to fill in, and what is wrong with it");
    await page.getByRole("button", { name: "Open a file instead" }).click();
    await look("opening a file as a new project");
    await dialog.getByLabel("Text").fill(JSON.stringify({ canvas: { nodes: [], edges: [] } }));
    await dialog.getByRole("button", { name: "Open", exact: true }).click();
    await page.getByText("Your file does not say all of this.", { exact: false }).waitFor();
    await look("a file that does not say its name");
  });
  await during(page, { "**/projects": fails }, async () => {
    await page.goto(`${UI}/#/`);
    await page.getByRole("button", { name: "Try again" }).waitFor();
    await look("the projects, when the server does not answer");
  });
  const id = await project({ name: "A project with a rather long name, so that it takes more than a single line in the list", description: "For the walk" });
  await page.getByRole("button", { name: "Try again" }).click();
  await page.locator(`.project-card[href$="${id}"]`).waitFor();
  await look("your projects");
  await page.locator(".project-list > li").filter({ has: page.locator(`a[href$="${id}"]`) }).getByRole("button", { name: /^Delete / }).click();
  await look("deleting a project");
  await dialog.getByRole("button", { name: "Keep it" }).click();
  await during(page, { "**/projects/*": fails }, async () => {
    await workspaceOf(page, id);
    await page.getByRole("button", { name: "Try again" }).waitFor();
    await look("a project, when the server does not answer");
  });
  await workspaceOf(page, "not-there");
  await page.getByRole("heading", { name: "This project is not there" }).waitFor();
  await look("a project that is not there");
  await savingGoesWrong(page, id, look);
}

// Every line about saving that a person has to answer.
async function savingGoesWrong(page, id, look) {
  const at = `${API}/projects/${id}`, notice = page.locator(".project-notice");
  // Somebody else saves the project, or takes it away.
  const elsewhere = async () => {
    const { revision, content } = await (await fetch(at)).json();
    await fetch(at, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ revision, content: { ...content, workload: { ...content.workload, description: `Changed at revision ${revision}` } } }) });
  };
  const back = () => page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await workspaceOf(page, id);
  await page.getByTestId("project-menu").waitFor();
  await page.route(`**/projects/${id}`, (route) => route.request().method() === "PUT" ? route.abort() : route.continue());
  await drop(page, "compute", "aws_instance", 200, 160);
  await page.locator('[data-testid="save-state"][data-state="waiting"]').waitFor();
  await look("a project that is not saved yet");
  await elsewhere();
  await workspaceOf(page, id);
  await page.getByTestId("notice-found").waitFor();
  await look("changes that were never saved");
  await notice.getByRole("button", { name: "Throw them away" }).click();
  await drop(page, "compute", "aws_instance", 200, 160);
  await elsewhere();
  await page.unroute(`**/projects/${id}`); // only an answer to a save tells that the newer one is not its own
  await back();
  await page.getByTestId("notice-elsewhere").waitFor();
  await look("a project that was changed in another window");
  await notice.getByRole("button", { name: "Load that version" }).click();
  await notice.waitFor({ state: "detached" });
  await fetch(at, { method: "DELETE" });
  await back();
  await page.getByTestId("notice-gone").waitFor();
  await look("a project that was deleted in another window");
}

// The menu under the name, and the details with another region.
async function projectOnTheDrawing(page, look) {
  const dialog = page.getByRole("dialog", { name: "Project details" });
  await page.getByTestId("project-menu").click();
  await look("the menu of the project");
  await page.keyboard.press("Escape");
  await tool(page, "project-details");
  await look("the details of a project");
  await dialog.getByLabel("Region", { exact: true }).selectOption("eu-west-3");
  await dialog.getByTestId("region-move").waitFor();
  await openAll(dialog);
  await dialog.getByRole("button", { name: "Add another region" }).click();
  await look("another region for a project");
  await page.keyboard.press("Escape");
}

// The route table is in another VPC than the endpoint that names it.
const box = (id, service_id, label, more) => ({ id, type: "network_boundary", service_id, label, capability: {}, ...more });
const REFUSED = { nodes: [box("shop", "aws_vpc", "Shop network", { cidr_block: "10.0.0.0/16" }), box("other", "aws_vpc", "Other network", { cidr_block: "10.9.0.0/16" }), box("inside", "aws_subnet", "Private A", { cidr_block: "10.0.1.0/24" }),
  box("routes", "aws_route_table", "Private routes"), box("door", "aws_vpc_endpoint", "S3, private", { service_settings: { service_name: "s3", vpc_endpoint_type: "Gateway" } })],
edges: [["inside", "shop"], ["door", "other"], ["inside", "routes"], ["door", "routes"]].map(([from, to]) => ({ id: `${from}-${to}`, type: to === "routes" ? "depends_on" : "contained_in", from, to })) };

// A new arrow, with the card still open.
async function connectAndLook(page, from, to, look) {
  const [a, b] = await Promise.all([[from, "source"], [to, "target"]].map(([id, side]) => page.locator(`.react-flow__node[data-id="${id}"] .react-flow__handle.${side}`).first().boundingBox()));
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 15 });
  await page.mouse.up();
  const dialog = page.getByRole("dialog");
  await dialog.locator(".connection-explained[data-verdict]").waitFor();
  await openAll(dialog);
  await look("the card of a new arrow");
  await dialog.locator('[data-connection-type="routes_to"]:not([data-purpose])').click();
  await dialog.waitFor({ state: "detached" });
}

async function exports(page, look) {
  const dialog = page.getByRole("dialog");
  await tool(page, "open-export");
  await dialog.locator('[data-status="planned"]').waitFor();
  await openAll(dialog);
  await look("what the export will hold");
  const failed = { id: "tofu-test", label: "OpenTofu: the tests of the code", status: "failed", detail: "The code for Web did not pass its own tests in OpenTofu.", todo: "Open the settings of Web and look at what is filled in.", output: "Error: Invalid value" };
  const answers = [
    ["a check of the export failed", { status: "failed", files: [], steps: [...EXPORT.steps, failed] }, "export-start"],
    ["a check could not run", { status: "needs_unverified_acknowledgement", unverified: ["Common mistakes (tflint)"] }, "export-again"],
    ["the export is ready", { status: "ready" }, "export-unlock"],
  ];
  for (const [name, view, button] of answers) {
    await during(page, { "**/export/repo": json({ ...EXPORT, ...view }), "**/export/repo/e1": json({ ...EXPORT, ...view }), "**/acknowledge": json({}) }, async () => {
      await dialog.getByTestId(button).click();
      await dialog.locator(`[data-testid="export-state"][data-status="${view.status}"]`).waitFor();
      await openAll(dialog);
      await look(name);
    });
  }
  await dialog.getByTestId("export-close").click();
}

async function preferences(page, look) {
  await during(page, {
    "**/settings/floci/check": json({ ok: false, layer: "reachability", message: "Nothing answered." }),
    "**/settings/k6": json({ image: "mine/k6:1", defaultImage: "grafana/k6:2", isDefault: false, notes: [] }),
    "**/settings/llm": json({ settings: { baseUrl: "http://localhost:1/v1" }, kind: "local", destination: "This machine", defaultBaseUrl: "https://x/v1", keyEnvPrefix: "P_" }),
  }, async () => {
    await tool(page, "open-settings");
    await page.getByTestId("floci-mode-external").check();
    await page.getByTestId("floci-endpoint").fill("http://10.0.0.5:4566");
    await page.getByTestId("floci-test").click();
    await page.getByTestId("floci-check").waitFor();
    await look("the settings of Preflight");
    await page.getByTestId("settings-close").click();
  });
}

async function localEnvironment(page, look) {
  const panel = page.getByTestId("local-run-panel");
  await during(page, { "**/local/check": json(NEEDS), "**/local/stream": stream(() => FAILED_RUN), "**/local": json(FAILED_RUN) }, async () => {
    await tool(page, "open-local-run");
    await panel.getByTestId("local-run-need").first().waitFor();
    await openAll(panel);
    await look("a computer that lacks what a local environment needs");
    await panel.getByTestId("local-run-close").click();
  });
  await during(page, { "**/local/check": json({ needs: [] }), "**/local/stream": stream(() => FAILED_RUN), "**/local": json(FAILED_RUN) }, async () => {
    await tool(page, "open-local-run");
    await panel.getByTestId("local-failure").first().waitFor();
    await openAll(panel);
    await look("a local environment that failed");
    await panel.getByTestId("local-failure-jump").click();
    await page.getByTestId("local-problem").waitFor();
    await look("a service that was not built locally");
    await page.getByTestId("local-problem").getByRole("button", { name: "Local environment" }).click();
    await panel.getByTestId("local-run-close").click();
  });
  let now = localRun("running", [step("plan", "Plan the design", "running")]), traffic = { seq: 0, at: PROBLEM.at, reset: true, ready: true };
  await during(page, {
    "**/local/check": json({ needs: [] }), "**/local/stream": stream(() => now), "**/local": (route) => json(now)(route), "**/journeys/live": json(LIVE), "**/journeys/live?*": json(OFFERS), "**/catalog/local-faults": json(FAULTS),
    "**/local/traffic": (route) => route.fulfill({ status: 200, contentType: "text/event-stream", body: `retry: 200\nevent: frame\ndata: ${JSON.stringify(traffic)}\n\n` }),
    "**/loadtests/local": json({ runId: "l1" }), "**/loadtests/local/l1": json({ ...LOAD, status: "running" }),
  }, async () => {
    await tool(page, "open-local-run");
    await panel.locator('[data-status="running"]').first().waitFor();
    await look("a local environment that is being built");
    await select(page, "aws_eks_cluster.app"); // its settings have the place of the panel now
    now = READY_RUN;
    await page.getByTestId("local-toast").waitFor();
    await look("a local environment that is done, seen from the settings of a service");
    const bar = page.getByTestId("live-bar");
    await bar.getByTestId("live-edit").click();
    await look("the message of a test that is only a guess");
    if (await bar.getByTestId("live-path").count()) {
      await bar.getByTestId("live-path").selectOption("orders");
      await look("messages of a test, one of them no JSON");
    }
    await page.keyboard.press("Escape");
    traffic = FRAME;
    await bar.getByTestId("live-log").click();
    await look("a test that stopped, with the log of the service");
    await page.keyboard.press("Escape");
    await page.getByTestId("local-toast").getByRole("button", { name: "Show" }).click();
    await openAll(panel);
    await panel.getByTestId("live-journey-all").check();
    await panel.getByTestId("live-journeys-run").click();
    await panel.getByTestId("live-journey-result").waitFor();
    await look("a local environment that runs");
    await panel.getByTestId("load-run").click();
    await panel.getByTestId("load-cancel").waitFor();
    await look("a load test that runs");
    await page.unroute("**/loadtests/local/l1");
    await page.route("**/loadtests/local/l1", json(LOAD));
    await panel.getByTestId("load-costs-accept").waitFor();
    await look("a load test on this machine");
    await panel.getByTestId("local-run-close").click();
  });
}
