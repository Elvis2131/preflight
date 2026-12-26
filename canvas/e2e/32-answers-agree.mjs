import { open, check, done, loadTemplate, mode, API } from "./lib.mjs";

// The page and the server have to mean the same thing by each answer. Every case here once read as a pass, or as
// nothing at all: a store nobody connected, a fault that stops all traffic, a zone that is lost, a capacity of 0,
// a target typed into the form.
const SESSION = `e2e-answers-agree-${Date.now()}`;
const { page, close } = await open({ initScript: `crypto.randomUUID = () => "${SESSION}"` });
const workload = page.getByRole("toolbar", { name: "Architecture tools" }).getByRole("button", { name: "Workload", exact: true });
const lab = page.getByTestId("failure-lab");
const status = page.getByTestId("simulation-status");
const text = async (id) => (await page.getByTestId(id).innerText()).trim();
const wire = async (path, method = "GET", body) => {
  const res = await fetch(`${API}${path}`, { method, headers: { "Content-Type": "application/json" }, body: body && JSON.stringify(body) });
  return { status: res.status, body: await res.text() };
};
// Runs the scenario in the lab and waits for the page to show the server's answer to exactly that request.
const answered = async (act) => {
  const response = page.waitForResponse((r) => r.url().endsWith("/simulate") && r.request().method() === "POST");
  await act();
  const sim = await (await response).json();
  await status.waitFor();
  await page.waitForTimeout(300);
  return sim;
};
const latestFindings = async () => {
  const versions = JSON.parse((await wire(`/sessions/${SESSION}/versions`)).body);
  const latest = Math.max(...versions.map((v) => v.version_number ?? v));
  return JSON.parse((await wire(`/sessions/${SESSION}/versions/${latest}`)).body).findings;
};

// ---- a DynamoDB table nobody connected -----------------------------------------------------------
await loadTemplate(page, "three-tier-vpc");
await page.locator(".canvas-stage").evaluate((stage) => {
  const rect = stage.getBoundingClientRect();
  const dataTransfer = new DataTransfer();
  dataTransfer.setData("application/preflight-node-type", "managed_database");
  dataTransfer.setData("application/preflight-service-id", "aws_dynamodb_table");
  stage.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer, clientX: rect.right - 160, clientY: rect.bottom - 120 }));
});
await page.waitForTimeout(400);
const table = await page.locator('.react-flow__node:has([data-service-id="aws_dynamodb_table"])').first().getAttribute("data-id");
await mode(page, "failure_lab");
await lab.getByTestId("fault-kind").selectOption("node_loss");
await lab.getByTestId("fault-target").selectOption("aws_elasticache_replication_group.cache");
await lab.getByTestId("add-fault").click();
let sim = await answered(() => lab.getByTestId("run-scenario").click());
const pairs = sim.journeys.filter((j) => j.target === table);
check("the server says the unconnected table was never connected, not that it survives", pairs.length > 0 && pairs.every((j) => j.status === "never_connected" && !j.survives), JSON.stringify(pairs));
const stores = await status.innerText();
check("the page lists it as never connected", /Never connected in this design: .*DynamoDB/.test(stores), stores);
check("and not among the stores still connected", !/Still connected: .*DynamoDB/.test(stores), stores);

// ---- a network ACL that denies everything ---------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
const rule = (direction) => ({ type: "nacl_rule_change", target: "aws_network_acl.default", nacl_rule_add: { Number: 1, Direction: direction, Protocol: "-1", CIDR: "0.0.0.0/0", Allow: false } });
const saved = await wire(`/sessions/${SESSION}/scenarios/deny-all`, "PUT", { faults: [rule("ingress"), rule("egress")] });
check("the deny-all scenario is saved", saved.status < 300, saved.body);
await mode(page, "failure_lab");
sim = await answered(() => lab.getByTestId("saved-scenarios").getByRole("button", { name: "run", exact: true }).click());
check("the drawn connections are all still there", sim.verdict.value === "unaffected", JSON.stringify(sim.verdict));
check("but the headline is that traffic is broken", (await text("traffic-result")) === "The fault breaks every journey." && (await page.getByTestId("traffic-result").getAttribute("data-tone")) === "bad", await text("traffic-result"));
for (const id of ["web", "api", "data"]) check(`journey ${id} is broken by the fault`, (await page.getByTestId(`baseline-journey-${id}`).getAttribute("data-status")) === "broken_by_fault");
check("the connections answer is under its own name", (await text("connection-result")).startsWith("Connections only:"));
await lab.getByTestId("rerun-all").click();
await page.getByTestId("scenario-results").waitFor();
check("the saved scenario's result leads with the same answer", (await text("scenario-traffic")).startsWith("The fault breaks every journey."), await text("scenario-traffic"));

// ---- one availability zone ------------------------------------------------------------------------
await lab.getByTestId("fault-kind").selectOption("zone_loss");
check("the zones offered are the ones the subnets are in", JSON.stringify(await lab.getByTestId("fault-target").locator("option").allInnerTexts()) === JSON.stringify(["eu-west-1a", "eu-west-1b"]));
await lab.getByTestId("fault-target").selectOption("eu-west-1a");
await lab.getByTestId("add-fault").click();
check("the scenario says which zone is lost", (await text("scenario-faults")).startsWith("lose availability zone eu-west-1a"));
sim = await answered(() => lab.getByTestId("run-scenario").click());
check("the zone takes its subnets and NAT gateway with it", ["aws_subnet.private_a", "aws_nat_gateway.nat_a"].every((id) => sim.cascade.includes(id)) && !sim.cascade.includes("aws_subnet.private_b"), JSON.stringify(sim.cascade));
check("traffic goes through the other zone", (await text("traffic-result")) === "Traffic still flows on every journey.", await status.innerText());
check("how much capacity is left is not claimed", sim.capacity.state === "not_assessable" && !/capacity: \d/.test(await status.innerText()), JSON.stringify(sim.capacity));
await lab.getByTestId("fault-target").selectOption("eu-west-1b");
await lab.getByTestId("add-fault").click();
await answered(() => lab.getByTestId("run-scenario").click());
check("losing both zones breaks every journey", (await text("traffic-result")) === "The fault breaks every journey.", await status.innerText());

// ---- a target typed into the form -------------------------------------------------------------------
await mode(page, "design");
await workload.click();
const target = async (name, value) => {
  await page.getByRole("button", { name: "+ constraint", exact: true }).click();
  await page.getByPlaceholder("short name").last().fill(name);
  await page.getByPlaceholder("must be true", { exact: false }).last().fill(value);
};
await target("rpo_seconds", "0");
await mode(page, "simulate");
await answered(() => page.getByTestId("run-baseline").click());
const RPO = "finding.compliance.rds-rpo-feasibility.aws_db_instance.db";
let rpo = (await latestFindings()).find((f) => f.id === RPO);
check("the data-loss target typed in the form is evaluated", rpo?.outcome.state === "assessed" && rpo.outcome.value === "satisfied", JSON.stringify(rpo?.outcome));
await mode(page, "analyze");
await page.getByTestId("timeline").waitFor();
check("and Analyze shows the result", (await page.getByTestId("timeline").locator("tr", { hasText: RPO }).innerText()).includes("satisfied"));
await mode(page, "design");
await page.getByPlaceholder("must be true", { exact: false }).last().fill("60s");
await mode(page, "simulate");
await answered(() => page.getByTestId("run-baseline").click());
rpo = (await latestFindings()).find((f) => f.id === RPO);
check("text in place of a number is called that, not 'not declared'", rpo?.outcome.state === "not_assessable" && /not a number/.test(rpo.outcome.reason), JSON.stringify(rpo?.outcome));

// ---- a capacity of 0 ----------------------------------------------------------------------------------
await mode(page, "design");
await page.getByRole("button", { name: "+ capacity field", exact: true }).click();
await page.getByPlaceholder("app_node_rps").last().fill("managed_database_rps");
await page.getByPlaceholder("e.g. 800").last().fill("0");
check("the form says what is wrong beside the field", await page.getByText("Enter a number greater than 0", { exact: false }).isVisible());
await mode(page, "simulate");
const refused = page.waitForResponse((r) => r.url().endsWith("/canvas"));
await page.getByTestId("run-baseline").click();
check("the server refuses it", (await refused).status() === 422);
const error = page.getByRole("alert").filter({ hasText: "Simulation could not run" });
await error.waitFor();
check("and the page says which field and why", /managed_database_rps/.test(await error.innerText()) && /greater than 0/.test(await error.innerText()), await error.innerText());

// ---- overload, from the form to the finding -------------------------------------------------------------
await mode(page, "design");
await page.getByPlaceholder("e.g. 800").last().fill("100");
const rates = page.getByPlaceholder("peak_rps");
for (let i = 0; i < await rates.count(); i++) await rates.nth(i).fill("800");
await mode(page, "simulate");
sim = await answered(() => page.getByTestId("run-baseline").click());
const db = (load) => load.find((l) => l.NodeID === "aws_db_instance.db");
check("800 requests per second against 100 is 800%", db(sim.load).Utilization === 8, JSON.stringify(db(sim.load)));
if ((await page.getByTestId("component-load").count()) === 0) await page.getByRole("button", { name: "Journey panel", exact: true }).click();
check("the panel shows the server's figure", (await text("load-aws_db_instance.db")).includes("800%"), await text("load-aws_db_instance.db"));
check("a component with no declared capacity is listed with what arrives", /req\/s arriving, capacity unknown/.test(await text("load-aws_eks_cluster.app")), await text("load-aws_eks_cluster.app"));
const overload = (await latestFindings()).find((f) => f.id === "finding.load.bottleneck.aws_db_instance.db");
check("and the assessment has a failing finding for it", overload?.outcome.value === "unsatisfied", JSON.stringify(overload?.outcome));

// ---- a Terraform design that declares no traffic connections ---------------------------------------------
const tf = `${SESSION}-terraform`;
const assessed = await wire("/assess", "POST", { session_id: tf, bundle_dir: "golden/aws", workload_path: "golden/workload.yaml" });
check("the golden Terraform design is assessed", assessed.status === 200, assessed.body.slice(0, 200));
const lost = JSON.parse((await wire("/simulate", "POST", { session_id: tf, version_number: 1, faults: [{ type: "node_loss", target: "aws_eks_cluster.payments" }] })).body);
check("losing its application cluster is never 'unaffected'", lost.verdict.state === "not_assessable" && lost.traffic.value !== "all_journeys_flow", JSON.stringify([lost.verdict, lost.traffic]));
check("and no declared journey is said to survive it", lost.baseline.journeys.length === 3 && lost.baseline.journeys.every((j) => j.status !== "flows_before_and_after"), JSON.stringify(lost.baseline.journeys));

await close();
done("32-answers-agree");
