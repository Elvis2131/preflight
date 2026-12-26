// The Workload drawer, walked the way an architect uses it: an RDS database with an arrow to a DynamoDB table, a
// workload with nothing in it but the name and region of the project; then a traffic path picked on the drawing, with one wrong click taken back; two
// databases with different capacities, one of them deleted. What the page really sends is compared each time, so a
// number nobody typed, or a value that got lost on the way, is seen. Last, a workload that uses every field the form
// has no control for is loaded, one thing is edited, and the rest must arrive unchanged.
import { open, check, done, mode, loadTemplate, select, openWorkload, projectDetails, API } from "./lib.mjs";

const { page, close } = await open();
const shot = async (name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/37-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const same = (a, b) => JSON.stringify(sorted(a)) === JSON.stringify(sorted(b));
const sorted = (v) => (Array.isArray(v) ? v.map(sorted) : v && typeof v === "object" ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, sorted(v[k])])) : v);
// What the page sends the server for its design and workload, whichever request carries it.
let sent = null;
page.on("request", (r) => {
  if (r.method() !== "POST") return;
  try { const body = r.postDataJSON(); if (body?.workload && body.canvas) sent = body; } catch { /* not JSON */ }
});
// The Failure Lab sends a design with or without traffic paths. What it finds is not looked at here.
const test = async () => {
  sent = null;
  await mode(page, "failure_lab");
  await select(page, await page.locator(".react-flow__node").first().getAttribute("data-id"));
  const answered = page.waitForResponse((r) => r.url().endsWith("/simulate"));
  await page.getByTestId("failures").locator("button").first().click();
  await answered;
  await page.waitForTimeout(2500); // the result is shown step by step
  await mode(page, "design");
  return sent.workload;
};
const assess = async (body) => { const r = await fetch(`${API}/sessions/e2e-37-${Math.random()}/canvas`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }); return { status: r.status, body: await r.json() }; };

// ---- two databases and an arrow ---------------------------------------------------------------------------------
const drop = async (nodeType, serviceID, x, y, name) => {
  await page.locator(".canvas-stage").evaluate((stage, item) => {
    const rect = stage.getBoundingClientRect();
    const dataTransfer = new DataTransfer();
    dataTransfer.setData("application/preflight-node-type", item.nodeType);
    dataTransfer.setData("application/preflight-service-id", item.serviceID);
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, cancelable: true, dataTransfer, clientX: rect.x + item.x, clientY: rect.y + item.y }));
  }, { nodeType, serviceID, x, y });
  await page.waitForTimeout(350);
  await page.locator(".inspector-panel").getByLabel("Name", { exact: true }).first().fill(name);
  return page.locator(`.react-flow__node:has([data-service-id="${serviceID}"])`).first().getAttribute("data-id");
};
const rds = await drop("managed_database", "aws_db_instance", 220, 330, "Orders database");
const table = await drop("managed_database", "aws_dynamodb_table", 220, 560, "Sessions table");
const entry = await drop("load_balancer", "aws_lb", 480, 120, "Entry");
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await page.waitForTimeout(600); // the drawing moves when the settings close
const handle = (id, side) => page.locator(`.react-flow__node[data-id="${id}"] .react-flow__handle.${side}`).first().boundingBox();
const [from, to] = [await handle(rds, "source"), await handle(table, "target")];
await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
await page.mouse.down();
await page.mouse.move(to.x + to.width / 2, to.y + to.height / 2, { steps: 15 });
await page.mouse.up();
await page.getByRole("dialog").getByText("More types", { exact: true }).click();
await page.getByRole("dialog").locator('[data-connection-type="reads/writes"]:not([data-purpose])').click();

const drawer = await openWorkload(page, "targets");
check("the drawer starts by saying what a blank field means", (await drawer.locator("p").first().innerText()) === "Leave blank what you don't know. Preflight then says so instead of guessing.");
check("it does not ask for what the project already says, and leads there", (await drawer.getByLabel(/^(Name|Region)$/).count()) === 0 && (await drawer.getByRole("button", { name: "Project details" }).count()) === 1);
await shot("name-and-region");
let workload = await test();
check("the name and region of the project are enough to test", sent.canvas.edges.some((e) => e.from === rds && e.to === table) && (await assess(sent)).status === 200, JSON.stringify(await assess(sent)).slice(0, 300));
check("and nothing else is made up", same(workload, { schema_version: workload.schema_version, name: "Spec design", regions: ["eu-west-1"] }), JSON.stringify(workload));

// ---- a traffic path, picked on the drawing -----------------------------------------------------------------------
await openWorkload(page, "traffic");
check("the traffic tab says it is not needed", (await drawer.innerText()).includes("The test works without this. Add traffic paths to check load, response time and ports."));
await drawer.getByRole("button", { name: "+ Add a traffic path" }).click();
const card = drawer.getByTestId("traffic-path").last();
const pathID = await card.getAttribute("data-path-id");
const unused = async () => ((await card.getByTestId("path-unused").count()) ? (await card.getByTestId("path-unused").innerText()).replace(/\s+/g, " ").replace(/^! /, "") : "");
check("a new path says what it needs", (await unused()) === "Not used yet: needs a start, an end and a port.", await unused());
await card.getByRole("button", { name: "Pick on canvas" }).click();
await select(page, rds);
await select(page, entry); // the wrong one
check("the drawing numbers the steps as they are clicked", (await page.locator(`.react-flow__node[data-id="${entry}"]`).innerText()).split("\n").includes("2"), await page.locator(`.react-flow__node[data-id="${entry}"]`).innerText());
await page.keyboard.press("Backspace");
check("Backspace while picking does not delete the service that was clicked", await page.locator(`.react-flow__node[data-id="${entry}"]`).count() === 1);
await card.getByRole("button", { name: "Undo last step" }).click();
await select(page, table);
await shot("picking");
check("the wrong step is taken back and the path reads with names", (await card.locator("header strong").innerText()) === "Orders database → Sessions table", await card.innerText());
await page.keyboard.press("Escape");
check("Escape ends the picking, and the drawer stays", await page.getByTestId("path-picking").count() === 0 && await card.isVisible());
check("the path still says what it needs, and so does the tab", (await unused()) === "Not used yet: needs a port." && (await page.getByTestId("workload-tab-traffic").innerText()).includes("1 to finish"), await unused());
workload = await test();
check("an unfinished path is not sent", workload.journeys === undefined, JSON.stringify(workload.journeys));
await openWorkload(page, "traffic");
check("and it is still there", (await card.locator("header strong").innerText()) === "Orders database → Sessions table");
await card.getByLabel("Port", { exact: true }).fill("443");
check("with a port it is finished", (await unused()) === "" && !(await page.getByTestId("workload-tab-traffic").innerText()).includes("to finish"));
workload = await test();
check("and sent, named after its two ends, with nothing nobody stated", same(workload.journeys, [{ id: pathID, name: "Orders database to Sessions table", path: [rds, table], protocol: "tcp", port: 443 }]), JSON.stringify(workload.journeys));

// ---- how much each of the two can handle --------------------------------------------------------------------------
check("back from another screen, with a service still selected, one panel is open and not two", await drawer.isVisible() && await page.locator(".inspector-panel").count() === 0);
await openWorkload(page, "traffic");
const capacity = (id) => page.getByTestId(`capacity-${id}`).getByRole("textbox");
await capacity(rds).fill("300");
await capacity(table).fill("4000");
await drawer.locator("#workload-capacity").scrollIntoViewIfNeeded();
await shot("capacity");
workload = await test();
check("two databases have two capacities", same(workload.node_capacity_rps, { [rds]: 300, [table]: 4000 }) && workload.capacity === undefined, JSON.stringify(workload));
await select(page, rds);
const inspector = page.locator(".inspector-panel");
check("the same value is in the service's settings", (await inspector.getByLabel("How much can it handle?", { exact: true }).inputValue()) === "300");
await inspector.getByLabel("How much can it handle?", { exact: true }).fill("350");
await inspector.getByLabel("How much can it handle?", { exact: true }).scrollIntoViewIfNeeded();
await shot("service-settings");
await page.locator(`.react-flow__node[data-id="${table}"]`).click(); // a real click, which takes the keyboard out of the field
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
await openWorkload(page, "traffic");
check("a value changed there is changed here", (await capacity(rds).inputValue()) === "350");
check("a deleted service takes its capacity along", await page.getByTestId(`capacity-${table}`).count() === 0);
check("a path through it stays and says so", (await card.locator("header strong").innerText()) === "Orders database → Missing service" && (await unused()) === "Not used yet: needs another service in place of the missing one.", await unused());
await shot("missing-service");
workload = await test();
check("neither is sent", same(workload.node_capacity_rps, { [rds]: 350 }) && workload.journeys === undefined, JSON.stringify(workload));
check("and the server takes the design", (await assess(sent)).status === 200);
await openWorkload(page, "traffic");
check("its steps are open, ready to be changed", await card.getByRole("combobox", { name: "Step 2" }).isVisible());
await card.getByRole("combobox", { name: "Step 2" }).selectOption(entry);
check("another service can take its place", (await unused()) === "" && (await card.locator("header strong").innerText()) === "Orders database → Entry");
// The same with the keyboard alone.
const press = async (what) => { await what.focus(); await page.keyboard.press("Enter"); await page.waitForTimeout(300); };
const focused = (what) => what.evaluate((e) => e === document.activeElement);
await press(card.getByRole("button", { name: "Pick on canvas" }));
check("the keyboard is where the picking is explained", await focused(page.getByTestId("path-picking")));
await press(page.locator(`.react-flow__node[data-id="${rds}"]`));
check("Enter on a service adds it to the path", (await card.locator("header strong").innerText()) === "Orders database → Entry → Orders database" && await drawer.isVisible(), await card.locator("header strong").innerText());
await press(card.getByRole("button", { name: "Undo last step" }));
await press(card.getByRole("button", { name: "Done" }));
check("Done gives the keyboard back to the button that started it", await focused(card.getByRole("button", { name: "Pick on canvas" })) && (await card.locator("header strong").innerText()) === "Orders database → Entry");
await drawer.getByRole("button", { name: /^Remove traffic path/ }).click();
check("and the path can be removed", await drawer.getByTestId("traffic-path").count() === 0);

// ---- a workload that states more than the form has fields for ------------------------------------------------------
let full;
await page.route("**/templates/three-tier-vpc", async (route) => {
  const answer = await route.fetch();
  const template = await answer.json();
  const [web, api, data] = template.workload.journeys;
  full = {
    ...template.workload,
    compliance_profiles: ["pci_dss_4", "house_rules"],
    requirements: [...template.workload.requirements, { id: "rpo_seconds", value: 300, priority: "preference", rank: 2 }, { id: "cost_optimisation", value: "minimize", priority: "preference", rank: 1 }],
    capacity: { app_node_rps: 500, managed_database_rps: 800 },
    node_capacity_rps: { "aws_db_instance.db": 900 },
    service_time_ms: { managed_database_rps: 4 },
    service_time_scv: { managed_database_rps: 1 },
    journeys: [
      { ...web, fallback: { description: "Orders wait in a queue", path: ["internet", "aws_lb.web"] } },
      { ...api, hop_ports: { "aws_eks_cluster.app": 8080 }, peak_rps: 120, steady_rps: 40, avg_request_bytes: 2048, avg_response_bytes: 8192 },
      { ...data, iam_check: { principal_id: "aws_eks_cluster.app", action: "rds-db:connect" } },
    ],
  };
  await route.fulfill({ response: answer, json: { ...template, workload: full } });
});
// Picking is left on while another design is loaded: its clicks must not reach the paths of that design.
await openWorkload(page, "traffic");
await drawer.getByRole("button", { name: "+ Add a traffic path" }).click();
await drawer.getByRole("button", { name: "Pick on canvas" }).click();
await loadTemplate(page, "three-tier-vpc");
check("another design ends the picking", await page.getByTestId("path-picking").count() === 0 && await page.getByText("Picking a traffic path").count() === 0);
await openWorkload(page, "targets");
const targets = await drawer.innerText();
check("a requirement with no field of its own is listed, with its value", /cost_optimisation\s*minimize · nice to have/.test(targets) && targets.includes("house_rules (as stated)"), targets);
check("stored seconds are shown as minutes", (await drawer.getByLabel("Data you can afford to lose (RPO)", { exact: true }).inputValue()) === "5" && (await drawer.getByLabel("If missed: Data you can afford to lose (RPO)").inputValue()) === "preference");
check("no ranks on the screen", !/\brank/i.test(targets));
await shot("loaded-targets");
await openWorkload(page, "traffic");
const row = page.getByTestId("capacity-aws_db_instance.db");
check("a value for every database is shown beside the one that wins", (await drawer.getByLabel("For every database", { exact: true }).inputValue()) === "800" && (await row.innerText()).includes("Used instead of the 800 set for every database."), await row.innerText());
await page.getByTestId("workload-also").scrollIntoViewIfNeeded();
check("service times are shown, read only", /Service time, in milliseconds, for every database\s*4/.test(await page.getByTestId("workload-also").innerText()), await page.getByTestId("workload-also").innerText());
await shot("loaded-capacity");
const first = drawer.getByTestId("traffic-path").first();
await first.getByTestId("path-more").locator("summary").click();
check("and so is a declared fallback, with names", (await first.getByTestId("path-loaded").innerText()).includes("Orders wait in a queue: Internet → Application Load Balancer"), await first.getByTestId("path-loaded").innerText());
await projectDetails(page, { name: "renamed" });
workload = await test();
check("everything that was loaded arrives, with the one edit", same(workload, { ...full, name: "renamed" }), JSON.stringify(workload));

// ---- what a missed target does ------------------------------------------------------------------------------------
await openWorkload(page, "targets");
await drawer.getByLabel("Monthly budget", { exact: true }).fill("1");
const budget = async (choice) => {
  await openWorkload(page, "targets");
  await drawer.getByLabel("If missed: Monthly budget").selectOption({ label: choice });
  await test();
  const { body } = await assess(sent);
  return { fails: body.findings.some((f) => f.id === "finding.cost.budget-compliance" && f.outcome.value === "unsatisfied"), cost: body.cost };
};
const must = await budget("Fail the design");
const tell = await budget("Just tell me");
check("a missed budget fails the design", must.fails && must.cost.budget_exceeded, JSON.stringify(must.cost).slice(0, 200));
check("or is only told, when that is what was chosen", !tell.fails && tell.cost.budget_exceeded, JSON.stringify(tell.cost).slice(0, 200));

await close();
done("37-workload-form");
