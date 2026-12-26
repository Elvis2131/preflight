// The three steps as one piece of work: what is accepted, typed or missing in the results shows in the drawing and in
// the Workload drawer, and the other way round. And nothing of an old design is left after an edit, a load or a clear.
import { open, check, done, mode, drop, connect, placeIn, tool, testDesign, loadTemplate, openWorkload, select } from "./lib.mjs";

const { page, close } = await open();
const text = async (locator) => (await locator.innerText()).trim();
const results = page.getByTestId("test-results");
const headline = page.getByTestId("test-headline");
const chips = page.locator(".tested-chip");
const chipWords = async () => (await chips.allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim()).join("|");
const dialog = page.getByRole("dialog");
const drawer = page.getByRole("complementary", { name: "Workload" });
const saved = async () => {
  const toggle = async () => { for (const id of ["more-tools", "canvas-json-toggle"]) await page.getByTestId(id).dispatchEvent("click"); };
  await toggle();
  const doc = JSON.parse(await page.locator("pre").first().innerText());
  await toggle();
  return doc;
};

// ---- a design without a name or a region ------------------------------------------------------------------------
await drop(page, "dns", "aws_route53_record", 700, 120);
const rds = await drop(page, "managed_database", "aws_db_instance", 300, 150);
const table = await drop(page, "managed_database", "aws_dynamodb_table", 300, 500);
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await tool(page, "arrange-canvas");
await page.waitForTimeout(600);
await connect(page, rds, table);
await page.locator(".toolbar-test-action").click();
const ask = results.getByRole("button", { name: "Open Workload" }).first();
await ask.waitFor();
await ask.click();
check("what is missing opens Workload at the field to fill in", await drawer.getByLabel("Name", { exact: true }).evaluate((e) => e === document.activeElement));
await drawer.getByLabel("Name", { exact: true }).fill("Orders");
await page.locator(".toolbar-test-action").click();
await ask.waitFor();
await ask.click();
check("and the next thing at its own field", await drawer.getByLabel("Region", { exact: true }).evaluate((e) => e === document.activeElement));
await drawer.getByLabel("Region", { exact: true }).selectOption("eu-west-1");
await page.getByLabel("Close workload").click();

// ---- the results open the card, and accept there -------------------------------------------------------------------
await testDesign(page);
const row = page.locator('.test-row[data-status="no_documented_way"]');
const arrow = page.locator(".react-flow__edge");
await row.getByRole("button", { name: "Open connection" }).click();
await page.getByTestId("connection-answer").filter({ hasText: "No documented way" }).waitFor();
await page.waitForTimeout(600);
const beside = await dialog.boundingBox(), services = await Promise.all([rds, table].map((id) => page.locator(`.react-flow__node[data-id="${id}"]`).boundingBox()));
check("Open connection shows the card beside the arrow, not over its services", services.every((s) => s.x + s.width <= beside.x || beside.x + beside.width <= s.x || s.y + s.height <= beside.y || beside.y + beside.height <= s.y)
  && Math.min(...services.map((s) => Math.min(Math.abs(beside.x - s.x - s.width), Math.abs(s.x - beside.x - beside.width)))) < 60, JSON.stringify([beside, ...services]));
await page.keyboard.press("Escape");
check("closing it gives the keyboard back to the arrow", (await dialog.count()) === 0 && await arrow.evaluate((e) => e === document.activeElement));

await mode(page, "simulate");
await row.getByRole("button", { name: "Accept this warning…" }).click();
await row.getByLabel("Your name").fill("Ada");
await row.getByLabel("Why is it fine?").fill("Our own job copies the rows.");
await row.getByRole("button", { name: "Accept warning" }).click();
await row.getByTestId("accepted-warning").waitFor({ state: "detached" }).catch(() => undefined);
await row.filter({ hasText: "No documented way (accepted by Ada)" }).waitFor();
check("a warning accepted in the results reads as accepted there", /Accepted warning\s+Ada on \d+ \w+ \d{4}: Our own job copies the rows\. It is still a warning\./.test(await text(row)), await text(row));
check("and in the headline", (await text(headline)) === "1 connection has no documented way (accepted)." && (await headline.getAttribute("data-tone")) === "warn", await text(headline));
check("and on the arrow", (await chipWords()) === "No documented way (accepted by Ada)", await chipWords());
check("never as a pass", (await results.locator('.test-headline[data-tone="ok"], .test-row-head .answer[data-tone="ok"]').count()) === 0 && (await page.locator('.tested-chip[data-tone="ok"]').count()) === 0);
await mode(page, "design");
check("the drawing says the same", (await page.locator('.arrow-mark[data-kind="accepted"]').innerText()).trim() === "Accepted");
await arrow.focus();
await page.keyboard.press("Enter");
await page.getByTestId("accepted-warning").getByRole("button", { name: "Withdraw" }).click();
await page.locator('.arrow-mark[data-kind="warning"]').waitFor();
await page.keyboard.press("Escape");
await mode(page, "simulate");
check("taking it back in the drawing takes it back in the results", (await text(headline)) === "1 connection has no documented way." && (await chipWords()) === "No documented way", await text(headline));

// ---- a port stated in the results --------------------------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
// Nobody documents a port for this one: it depends on what runs on the machine.
const server = await drop(page, "compute", "aws_instance", 200, 200);
await connect(page, "aws_eks_cluster.app", server);
await placeIn(page, server, "aws_subnet.private_a", "aws_security_group.app");
await testDesign(page);
const machine = page.getByTestId("test-connections").locator("> li").filter({ hasText: "→ Amazon EC2" });
if ((await machine.getAttribute("data-open")) !== "true") await machine.locator(".test-row-head").click();
await page.getByTestId("ask-port").fill("8080");
await page.getByTestId("ask-port").press("Enter");
await machine.filter({ hasText: "8080, from the traffic path App cluster to Amazon EC2" }).waitFor();
await mode(page, "design");
await openWorkload(page, "traffic");
const card = drawer.getByTestId("traffic-path").last();
check("the port is a traffic path in Workload", (await card.getByLabel("Port", { exact: true }).inputValue()) === "8080" && /App cluster.*Amazon EC2/s.test(await text(card)), await text(card));
await card.getByLabel(/peak/i).first().fill("20");
await page.getByLabel("Close workload").click();
await testDesign(page);
check("and is still used after the path was edited", /8080, from the traffic path App cluster to Amazon EC2/.test(await text(machine)) || await machine.locator(".test-row-head").click().then(async () => /8080, from the traffic path App cluster to Amazon EC2/.test(await text(machine))), await text(machine));

// ---- what decides a port, stated in the results ------------------------------------------------------------------------
await mode(page, "design");
const store = await drop(page, "managed_database", "aws_db_instance", 500, 200);
await connect(page, server, store);
await placeIn(page, store, "aws_db_subnet_group.db", "aws_security_group.db");
await testDesign(page);
const toStore = page.getByTestId("test-connections").locator("> li").filter({ hasText: "Amazon EC2 → Amazon RDS" });
if ((await toStore.getAttribute("data-open")) !== "true") await toStore.locator(".test-row-head").click();
check("the port of a database depends on its engine: both can be said where it is asked", /Which port\? AWS uses .*5432.*Say which database engine/s.test(await text(toStore)) && (await toStore.getByTestId("ask-port").count()) === 1, await text(toStore));
await toStore.getByLabel("Engine of Amazon RDS").selectOption("postgres");
await toStore.filter({ hasText: "5432, AWS default" }).waitFor();
check("a stated engine settles the port, and it reads as a default that is assumed", (await toStore.getAttribute("data-status")) === "works" && (await toStore.getByTestId("ask-port").count()) === 0, await text(toStore));
await mode(page, "design");
check("and it is in the design", (await saved()).nodes.find((n) => n.id === store).service_settings?.engine === "postgres");

// ---- a design that is too small keeps its answers ------------------------------------------------------------------------
await mode(page, "design");
for (const id of ["aws_route53_record.app", "aws_lb.web"]) { await select(page, id); await page.keyboard.press("Backspace"); }
await page.waitForTimeout(400);
await testDesign(page);
const missing = page.getByTestId("test-not-assessed");
check("a design that is too small says what it needs, and keeps every answer", (await text(missing)).includes("Add an entry point (a DNS record or a load balancer)") && (await page.getByTestId("test-connections").locator("> li").count()) > 2 && (await chips.count()) > 2, await text(missing));
check("and is not offered to be broken", (await page.getByTestId("see-what-breaks").count()) === 0);
await missing.getByRole("button", { name: "Go to the drawing" }).click();
check("the way back to the drawing is one click", (await page.locator('[data-mode="design"]').getAttribute("aria-current")) !== null || (await page.locator('[data-mode="design"]').getAttribute("aria-pressed")) === "true");

// ---- a change while the test is running ----------------------------------------------------------------------------------
let letGo;
const held = async () => {
  let arrived;
  const waiting = new Promise((resolve) => { arrived = resolve; }), gate = new Promise((resolve) => { letGo = resolve; });
  await page.route("**/test", async (route) => { arrived(); await gate; await route.continue().catch(() => undefined); }, { times: 1 });
  await page.locator(".toolbar-test-action").click();
  await waiting;
};
await held();
await mode(page, "design");
await select(page, "aws_db_instance.db");
await page.getByLabel("Name", { exact: true }).fill("Customers database");
letGo();
await page.waitForTimeout(900);
await mode(page, "simulate");
check("an answer for the design before the edit is not shown", (await text(results)) === "Design changed. Test again." && (await chips.count()) === 0, await text(results));

await testDesign(page);
await mode(page, "design");
await held();
await mode(page, "design");
await loadTemplate(page, "simple-aws-network");
letGo();
await page.waitForTimeout(900);
await mode(page, "simulate");
check("nor one for a design that was replaced", (await text(results)).startsWith("Not tested yet.") && (await chips.count()) === 0, await text(results));

// ---- a pick, a card and the workload go with the design they were for ---------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
await openWorkload(page, "traffic");
await drawer.getByRole("button", { name: "+ Add a traffic path" }).click();
await drawer.getByTestId("traffic-path").last().getByRole("button", { name: "Pick on canvas" }).click();
const paths = await drawer.getByTestId("traffic-path").count();
await page.locator(".toolbar-test-action").click();
await headline.waitFor();
await page.locator('.react-flow__node[data-id="aws_db_instance.db"]').dispatchEvent("click");
await mode(page, "design");
check("testing ends a pick: a click on the results' drawing adds no step", (await page.getByTestId("path-picking").count()) === 0 && (await openWorkload(page, "traffic").then((d) => d.getByTestId("traffic-path").count())) === paths && (await drawer.getByTestId("path-unused").count()) === 1, await text(drawer));
await page.getByLabel("Close workload").click();
await page.locator('.react-flow__edge[aria-label*="Orders database"], .react-flow__edge').first().focus();
await page.keyboard.press("Enter");
await dialog.waitFor();
await loadTemplate(page, "simple-aws-network");
check("a card for an arrow of the last design is closed", (await dialog.count()) === 0);
await testDesign(page);
await mode(page, "design");
await tool(page, "clear-architecture");
await page.waitForTimeout(400);
const empty = await openWorkload(page, "targets");
check("clearing takes the workload along", (await empty.getByLabel("Name", { exact: true }).inputValue()) === "" && (await openWorkload(page, "traffic").then((d) => d.getByTestId("traffic-path").count())) === 0);
await mode(page, "simulate");
check("and every answer", (await text(results)).startsWith("There is nothing to test yet.") && (await chips.count()) === 0, await text(results));

// ---- a path that ends at a name --------------------------------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
const name = (await saved()).nodes.find((n) => n.service_id === "aws_route53_record");
await mode(page, "simulate");
await page.getByTestId("open-flow-trace").click();
if (name) {
  await page.getByTestId("flow-start").selectOption("internet");
  await page.getByTestId("flow-end").selectOption(name.id);
  await page.getByTestId("flow-find").click();
  await page.getByTestId("flow-check").click();
  const verdict = page.getByTestId("flow-verdict");
  await verdict.waitFor();
  check("a path that ends where a name is looked up is not called working", /^Couldn't check/.test(await text(verdict)) && (await verdict.getAttribute("data-tone")) === "unknown" && (await page.getByTestId("traffic-player").count()) === 0, await text(verdict));
}
check("the sample has a name to look up", !!name);

// ---- settings of a network and of a private endpoint --------------------------------------------------------------------------
// The catalogue decides which settings there are.
await page.reload();
await page.waitForTimeout(900);
const options = page.getByTestId("service-settings");
const vpc = await drop(page, "network_boundary", "aws_vpc", 300, 150);
await options.waitFor();
check("a VPC has its two settings, and nothing is assumed", (await options.locator("select").evaluateAll((all) => all.map((s) => [s.labels[0].textContent, s.selectedOptions[0].textContent].join(": ")))).join("|") === "DNS hostnames: Not stated|DNS resolution: Not stated", await text(options));
await options.getByLabel("DNS hostnames").selectOption("true");
const endpoint = await drop(page, "network_boundary", "aws_vpc_endpoint", 900, 300);
await options.getByLabel("Private DNS").waitFor();
await options.getByLabel("Service the endpoint is for").selectOption("s3");
await options.getByLabel("Endpoint type").selectOption("Gateway");
let nodes = (await saved()).nodes;
check("what is stated goes into the design, and only that", JSON.stringify(nodes.find((n) => n.id === vpc).service_settings) === '{"enable_dns_hostnames":"true"}' && JSON.stringify(nodes.find((n) => n.id === endpoint).service_settings) === '{"service_name":"s3","vpc_endpoint_type":"Gateway"}', JSON.stringify(nodes));

// The same VPC, edited as the network of a subnet.
const subnet = await drop(page, "network_boundary", "aws_subnet", 900, 600);
const network = page.getByTestId("configuration-vpc");
await network.getByLabel("Assign VPC").selectOption(vpc);
await network.locator(".resource-name").click();
const inside = network.getByTestId("service-settings");
check("a network part has the same settings where it is edited inside another service", (await inside.getByLabel("DNS hostnames").inputValue()) === "true" && (await inside.getByLabel("DNS resolution").inputValue()) === "");
await inside.getByLabel("DNS resolution").selectOption("true");
await inside.getByLabel("DNS hostnames").selectOption("");
nodes = (await saved()).nodes;
check("and writes them to the network, not to the service", JSON.stringify(nodes.find((n) => n.id === vpc).service_settings) === '{"enable_dns_support":"true"}' && !nodes.find((n) => n.id === subnet).service_settings, JSON.stringify(nodes));

// ---- a small window ---------------------------------------------------------------------------------------------------------
await page.setViewportSize({ width: 900, height: 800 });
await page.waitForTimeout(400);
const library = page.getByRole("button", { name: "Library", exact: true });
const libraryPanel = page.locator(".service-library"), panel = page.locator(".inspector-panel"), stage = page.locator(".canvas-stage");
const box = (locator) => locator.boundingBox();
const panelBeside = async () => { const [a, b] = [await box(stage), await box(panel)]; return a.x + a.width <= b.x && b.x + b.width <= 900; };
check("the settings stand beside the drawing, and the library makes room and says so", await panelBeside() && !(await libraryPanel.isVisible()) && (await library.getAttribute("aria-pressed")) === "false");
const zoom = await box(page.locator(".react-flow__controls")), line = await box(page.locator(".toolbar-context-row"));
check("the zoom buttons stay above the line under the drawing", zoom.y + zoom.height <= line.y, JSON.stringify([zoom, line]));
await library.click();
check("the library button brings the library back and closes the settings", await libraryPanel.isVisible() && !(await panel.isVisible()) && (await library.getAttribute("aria-pressed")) === "true");
await library.click();
check("and hides it again", !(await libraryPanel.isVisible()) && (await library.getAttribute("aria-pressed")) === "false");
await library.click();
await page.setViewportSize({ width: 1800, height: 1050 });
await select(page, vpc);
await panel.waitFor();
check("a wide window has room for both", await libraryPanel.isVisible() && await panel.isVisible());

await close();
done("38-draw-test-break");
