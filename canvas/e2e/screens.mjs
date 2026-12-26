// A walk past everything the app can show: each screen, panel, dialog, menu, empty state and error. It calls
// look(name) at every stop. What needs Docker, a language model or a failing server is answered here instead: a
// walk is about what stands on the page, not about what the server decides.
import { UI, connect, drop, loadTemplate, mode, openWorkload, placeIn, select, testDesign, tool } from "./lib.mjs";

const json = (body, status = 200) => (route) => route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
const fails = (route) => route.abort();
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
  failures: [{ nodeId: "aws_instance.app", code: "x", explanation: "The machine image does not exist.", fix: "Choose another image.", raw: "InvalidAMIID.NotFound", logTail: ["exit 1"] }],
})]);
const READY_RUN = localRun("ready", [step("plan", "Plan the design", "done", { durationMs: 2100 })]);
const stream = (view) => (route) => route.fulfill({ status: 200, contentType: "text/event-stream", body: `retry: 200\nevent: view\ndata: ${JSON.stringify(view())}\n\n` });
const LIVE = { journeys: [{ journeyId: "web", name: "Open the shop", mismatches: 1, requestSent: true, timingLabel: "on this machine", evidenceTier: "local", startedAt: "2026-01-01T00:00:00Z",
  hops: [{ from: "aws_lb.web", to: "aws_eks_cluster.app", static: { evaluated: true, allowed: true }, live: { from: "", to: "", status: "failed", reason: "Connection refused" }, verdict: "mismatch", explanation: "The design allows it." }] }] };

const EXPORT = { id: "e1", omitted: [], steps: [{ id: "fmt", label: "Format", status: "passed" }], unverified: [], checks: ["Every subnet has a route table"], files: ["main.tf", "ci.yml"] };
const HYPOTHESIS = { id: "h1", nodeId: "aws_eks_cluster.app", pattern: "no_timeout", title: "A call without a time limit", explanation: "It can wait for ever.", citations: [{ path: "app/db.go", startLine: 3, endLine: 5 }], checkKind: "fault:latency", checkDetail: "Slow the database down.", status: "not_yet_confirmed", label: "", runId: "r1" };
const FAULTS = { faults: [{ kind: "latency", name: "Slow answers", description: "Every answer comes late.", params: ["latencyMs"] }], unsupported: [], scope: "Only this machine." };
const LOAD = { runId: "l1", nodeId: "aws_eks_cluster.app", status: "done", plan: { shape: "ramp", concurrency: 10, seconds: 30, request: { method: "GET", path: "/", port: 8080 } }, samples: [],
  totals: { requests: 10, errors: 0, errorRate: 0, medianMs: 3, p95Ms: 5, peakVus: 10, droppedIterations: 0, peakConnections: 1, peakAppCpuPercent: 3, peakAppMemMiB: 20 },
  generatorCheck: { claimTiming: true, reasons: [], generatorAvgCpuPercent: 3, medianMs: 3, droppedIterations: 0 }, costs: { available: true, cpuMsPerRequest: 1, peakMemMiB: 20, connectionsPerUser: 1, tag: "local", why: "" }, label: "on this machine" };
const HOP = { from: "aws_lb.web", to: "aws_db_instance.db", needs_port: true, suggested_port: 5432, suggested_source: "assumed", default_ports: [{ protocol: "tcp", number: 5432, evidence: [{ url: "https://docs.aws.amazon.com/", quote: "The default is 5432." }] }] };
const PATHS = { paths: [{ nodes: [HOP.from, HOP.to], hops: [HOP] }, { nodes: [HOP.from, "aws_eks_cluster.app", HOP.to], hops: [{ ...HOP, from: "aws_eks_cluster.app" }] }] };

export async function everyScreen(page, look) {
  const dialog = page.getByRole("dialog"), settings = page.locator(".inspector-panel"), library = page.locator(".service-library");
  const results = page.getByTestId("test-results"), drawer = page.getByRole("complementary", { name: "Workload" });

  // ---- Draw, with nothing on it, and a server that does not answer
  await during(page, { "**/templates": json({}, 500), "**/catalog/coverage": fails, "**/catalog/services": fails }, async () => {
    await page.goto(UI);
    await page.getByRole("button", { name: "Retry templates" }).waitFor();
    await drop(page, "compute", "aws_instance", 200, 160);
    await settings.getByRole("button", { name: "Retry" }).waitFor();
    await look("a service's settings, when the server does not answer");
    await page.getByLabel("Close service settings").click();
    await look("the library, when the server does not answer");
  });
  await page.goto(UI);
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
  await dialog.getByRole("button", { name: "Open Workload" }).waitFor();
  await look("accepting a warning in a design without a name");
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

  // ---- Test, before and without an answer, and one that needs more
  await mode(page, "simulate");
  await look("Test, not tested yet");
  await during(page, { "**/test": fails }, async () => {
    await page.locator(".toolbar-test-action").click();
    await page.getByTestId("test-failure").waitFor();
    await look("a test the server did not answer");
  });
  await during(page, { "**/test": json({ error_code: "invalid_workload", message: "Give the workload a name." }, 422) }, async () => {
    await page.locator(".toolbar-test-action").click();
    await results.getByRole("button", { name: "Open Workload" }).waitFor();
    await look("a workload the server refuses");
  });
  await testDesign(page);
  await look("a test that needs more of the design");
  await results.getByRole("button", { name: "Open Workload" }).click();
  await drawer.getByLabel("Name", { exact: true }).fill("Orders");
  await drawer.getByLabel("Region", { exact: true }).selectOption("eu-west-1");
  await look("the targets");
  await page.getByLabel("Close workload").click();
  // A warning is accepted in a design that can be checked, so traffic needs a way in.
  await mode(page, "design");
  await drop(page, "dns", "aws_route53_record", 700, 120);
  await testDesign(page);
  await results.getByRole("button", { name: "Accept this warning…" }).first().click();
  await results.getByLabel("Your name").fill("Ada");
  await results.getByLabel("Why is it fine?").fill("Our own job copies the rows.");
  await results.getByRole("button", { name: "Accept warning" }).click();
  await results.getByText("accepted by Ada").first().waitFor();
  await results.getByRole("button", { name: "Open connection" }).click();
  await dialog.getByRole("button", { name: "Withdraw" }).waitFor();
  await look("a warning that was accepted");
  await page.keyboard.press("Escape");

  // ---- a template: the settings of its parts, Workload, and the menus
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
  const parts = [];
  for (const [id, name] of [["aws_network_acl", "a network ACL"], ["aws_route_table", "a route table"], ["aws_security_group", "a security group"]]) {
    parts.push(await drop(page, "network_boundary", id, 40, 40));
    await select(page, parts.at(-1));
    await settings.getByRole("button", { name: /^Add a (rule|route)$/ }).first().click();
    await look(`the settings of ${name}`);
  }
  // A rule and a route without addresses are refused.
  await page.locator(".toolbar-test-action").click();
  await page.getByTestId("test-failure").waitFor();
  await look("a design the server refuses");
  await mode(page, "design");
  for (const part of parts) { await select(page, part); await settings.getByRole("button", { name: "Delete this service" }).click(); }
  await openWorkload(page, "targets");
  await drawer.getByRole("button", { name: "+ Another region" }).click();
  await look("the targets with one more region");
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
  await page.getByLabel("Close workload").click();
  await page.getByTestId("more-tools").click();
  await look("the More menu");
  await page.keyboard.press("Escape");
  await tool(page, "canvas-json-toggle");
  await look("the design as JSON");
  await page.getByRole("button", { name: "Close JSON" }).click();
  await tool(page, "open-design");
  await dialog.getByLabel("Text").fill("not a design");
  await dialog.getByRole("button", { name: "Open design" }).click();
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
  for (const answer of ["works", "could_not_check", "not_traffic", "blocked"]) {
    const row = results.locator(`.test-row[data-status="${answer}"]:not([data-open="true"]) .test-row-head`).first();
    if (!await row.count()) continue;
    await row.click();
    await openAll(results);
    await look(`a connection that reads ${answer}`);
  }
  const other = results.locator(".test-row").filter({ has: page.locator(".other-uses") }).first();
  for (const head of await results.locator(".test-row-head").all()) { if (await other.count()) break; await head.click(); }
  await other.getByRole("button", { name: "Open connection" }).click();
  await dialog.locator(".connection-explained[data-verdict]").waitFor();
  await openAll(dialog);
  await look("the card of a connection that works");
  await page.keyboard.press("Escape");
  await mode(page, "simulate");
  await results.getByRole("button", { name: /^Follow / }).first().click();
  await page.getByTestId("traffic-player").waitFor();
  await look("following traffic");
  await page.getByLabel("Close traffic playback").click();
  await page.getByTestId("open-flow-trace").click();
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
  const lab = page.getByTestId("failure-lab");
  await lab.getByTestId("add-fault").click();
  await lab.getByTestId("scenario-name").fill("Lose one");
  await lab.getByTestId("save-scenario").click();
  await page.getByRole("button", { name: "Edit Lose one" }).waitFor();
  await page.locator('.react-flow__node[data-id="aws_lb.web"]').click();
  await page.getByRole("button", { name: "Kill selected service" }).click();
  await page.getByTestId("clear-result").waitFor({ timeout: 20000 });
  await lab.getByTestId("rerun-all").click();
  await page.getByTestId("scenario-results").waitFor({ timeout: 20000 });
  await openAll(page.locator(".failure-lab-column"));
  await look("what breaks");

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
    await results.getByRole("button", { name: /^Show all / }).waitFor();
    await look("the test of a large design");
  });
  await mode(page, "design");
  await tool(page, "open-design");
  await dialog.getByLabel("Text").fill(JSON.stringify({ schema_version: "1.0.0", name: "Orders", criticality: "tier2", regions: ["eu-west-1"], requirements: [{ id: "cost_optimisation", value: "minimize", priority: "preference", rank: 1 }] }));
  await dialog.getByRole("button", { name: "Open design" }).click();
  await dialog.waitFor({ state: "detached" });
  await openWorkload(page, "targets");
  await drawer.getByTestId("other-requirements").waitFor();
  await look("a workload with other requirements");
}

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
  await look("the export");
  const answers = [
    ["parts are missing from the export", { status: "needs_acknowledgement", id: undefined, steps: [], checks: [], omitted: [{ node_id: "aws_lb.web", service_id: "aws_lb", reason: "It has no subnet." }] }, "export-start"],
    ["a check could not run", { status: "needs_unverified_acknowledgement", unverified: ["tflint"] }, "export-continue"],
    ["the export is ready", { status: "ready" }, "export-unlock"],
  ];
  for (const [name, view, button] of answers) {
    await during(page, { "**/export/repo": json({ ...EXPORT, ...view }), "**/export/repo/e1": json({ ...EXPORT, ...view }), "**/acknowledge": json({}) }, async () => {
      if (button !== "export-start") await dialog.getByRole("checkbox").last().check();
      await dialog.getByTestId(button).click();
      await dialog.locator(`[data-status="${view.status}"]`).waitFor();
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
    await page.getByTestId("open-settings").click();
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
  await during(page, { "**/local/stream": stream(() => FAILED_RUN), "**/local": json(FAILED_RUN) }, async () => {
    await tool(page, "open-local-run");
    await panel.getByTestId("local-failure").waitFor();
    await openAll(panel);
    await look("a local environment that failed");
    await panel.getByTestId("local-run-close").click();
  });
  let now = localRun("running", [step("plan", "Plan the design", "running")]);
  await during(page, {
    "**/local/stream": stream(() => now), "**/local": (route) => json(now)(route), "**/journeys/live": json(LIVE), "**/catalog/local-faults": json(FAULTS),
    "**/loadtests/local": json({ runId: "l1" }), "**/loadtests/local/l1": json({ ...LOAD, status: "running" }),
  }, async () => {
    await tool(page, "open-local-run");
    await panel.locator('[data-status="running"]').first().waitFor();
    await look("a local environment that is being built");
    now = READY_RUN;
    await page.getByTestId("local-toast").waitFor();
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
