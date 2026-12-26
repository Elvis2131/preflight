// What a day with the workspace brings: a design saved and opened again, also one from an earlier version, work taken
// away and brought back, a drawing the server refuses, a server that goes away, and names that look like code.
import { readFile } from "node:fs/promises";
import { open, check, done, mode, drop, select, tool, testDesign, loadTemplate, openWorkload, API } from "./lib.mjs";

const { page, close } = await open();
const dialog = page.getByRole("dialog");
const results = page.getByTestId("test-results");
const settings = page.locator(".inspector-panel");
// The services on the drawing, without the boxes of the network they are in.
const services = page.locator('.react-flow__node:not([data-id^="traffic-display:"]):not(:has(.network-box))');
const paste = async (design) => {
  await mode(page, "design");
  await tool(page, "open-design");
  await dialog.getByLabel("Text").fill(typeof design === "string" ? design : JSON.stringify(design));
  await dialog.getByRole("button", { name: "Open design" }).click();
};
const openDesign = async (design) => {
  await paste(design);
  await dialog.waitFor({ state: "detached" });
  await page.waitForTimeout(700);
};

// ---- the first service stays where it is put ----------------------------------------------------------------------
await drop(page, "compute", "aws_instance", 420, 300);
const stage = await page.locator(".canvas-stage").boundingBox(), first = await services.first().boundingBox();
check("the first service stays where it is dropped, at its own size", Math.abs(first.width - 220) < 4 && Math.abs(first.x - stage.x - 420) < 4 && Math.abs(first.y - stage.y - 300) < 4, JSON.stringify([stage, first]));

// ---- a table lives outside the network --------------------------------------------------------------------------------
const table = await drop(page, "managed_database", "aws_dynamodb_table", 420, 520);
await select(page, table);
check("a table is not asked for a subnet, a security group or a machine size", !/Subnets|Security groups|Instance type|Instance class/.test(await settings.innerText()), await settings.innerText());

// ---- taken away and brought back ---------------------------------------------------------------------------------------
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await tool(page, "clear-architecture");
check("clearing empties the drawing", await services.count() === 0);
await page.getByRole("button", { name: "Undo", exact: true }).click();
check("Undo brings it back", await services.count() === 2);
await tool(page, "clear-architecture");
await page.keyboard.press("ControlOrMeta+z");
check("and so do the usual keys", await services.count() === 2);

// ---- a design of an earlier version, whose VPC has its DNS settings among its capabilities -------------------------------
const old = {
  canvas: {
    nodes: [
      { id: "vpc", type: "network_boundary", label: "Shop VPC", service_id: "aws_vpc", cidr_block: "10.0.0.0/16", capability: { enable_dns_support: "true", enable_dns_hostnames: "false", design_note: "kept" } },
      { id: "subnet", type: "network_boundary", label: "Private A", service_id: "aws_subnet", cidr_block: "10.0.1.0/24", availability_zone: "eu-west-1a", capability: {} },
      { id: "app", type: "compute", label: "App", service_id: "aws_instance", capability: {} },
      { id: "db", type: "managed_database", label: "Orders database", service_id: "aws_db_instance", capability: {} },
    ],
    edges: [
      { id: "in-vpc", from: "subnet", to: "vpc", type: "contained_in" },
      { id: "in-subnet", from: "app", to: "subnet", type: "contained_in" },
      { id: "writes", from: "app", to: "db", type: "reads/writes" },
    ],
  },
  workload: { name: "Shop", regions: ["eu-west-1"], requirements: [{ id: "rto_seconds", type: "rto_seconds", value: 120, priority: "hard" }] },
};
const vpcSettings = async () => {
  await select(page, "app");
  await settings.getByRole("button", { name: /Private A/ }).first().click();
  await settings.getByRole("button", { name: /Shop VPC/ }).first().click();
};
await openDesign(old);
await vpcSettings();
check("an earlier version's DNS settings show as stated", await settings.getByLabel("DNS hostnames").inputValue() === "false" && await settings.getByLabel("DNS resolution").inputValue() === "true");
const download = page.waitForEvent("download");
await tool(page, "save-design");
const saved = JSON.parse(await readFile(await (await download).path(), "utf8"));
const byID = (list) => Object.fromEntries(list.map((x) => [x.id, x]));
check("a saved design keeps every value it was opened with", JSON.stringify(byID(saved.canvas.nodes).vpc.capability) === JSON.stringify(old.canvas.nodes[0].capability)
  && saved.canvas.nodes.length === 4 && saved.canvas.edges.length === 3 && saved.workload.requirements?.some((r) => r.value === 120), JSON.stringify(saved));
await openDesign(saved);
check("and opens again, with its services in their network", await services.count() === 2 && await page.locator(".network-box").count() === 2);

old.canvas.nodes[0].service_settings = { enable_dns_hostnames: "true" };
await openDesign(old);
await vpcSettings();
check("a setting stated twice says so, and picks neither", /This design says both On and Off\. Choose one\./.test(await settings.innerText())
  && !["true", "false", ""].includes(await settings.getByLabel("DNS hostnames").inputValue()), await settings.innerText());
await settings.getByLabel("DNS hostnames").selectOption("false");
check("one choice settles it", await settings.getByLabel("DNS hostnames").inputValue() === "false" && !(await settings.innerText()).includes("says both"));

await paste("not a design");
await dialog.getByRole("alert").waitFor();
check("a text that is no design is refused in the dialog, and the drawing stays", await services.count() === 2 && !/JSON\.parse|Unexpected token|SyntaxError/.test(await dialog.innerText()), await dialog.innerText());
await page.keyboard.press("Escape");

// ---- a drawing the server refuses ----------------------------------------------------------------------------------------
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await testDesign(page);
check("a word of the sentence is not taken for a service with that id", (await results.innerText()).includes("Orders database is not placed in a subnet"), await results.innerText());
await mode(page, "design");
const balancer = await drop(page, "load_balancer", "aws_lb", 700, 120);
await select(page, balancer);
await settings.getByRole("combobox", { name: "Assign Subnets", exact: true }).selectOption("subnet");
await settings.getByLabel("Load balancer type").selectOption("application");
await page.locator(".toolbar-test-action").click();
const refused = page.getByTestId("test-failure");
await refused.waitFor();
const why = await refused.innerText();
check("a refused drawing says what to change, by the names on it", why.includes("This design could not be tested") && /Elastic Load Balancing: [^\n]*(two|2)/.test(why) && !/PLACE-|load_balancer|violation|server:|422/.test(why), why);
await refused.getByRole("button", { name: "Settings of Elastic Load Balancing" }).click();
check("and leads to the settings of that service", await settings.getByLabel("Name", { exact: true }).first().inputValue() === "Elastic Load Balancing");
await openDesign(old);

// ---- the server goes away and comes back ----------------------------------------------------------------------------------
await page.route(`${API}/**`, (route) => route.abort());
await page.locator(".toolbar-test-action").click();
await refused.waitFor();
const away = await refused.innerText();
check("a server that is away is said in words", away.includes("The server did not answer. See that it is running, then try again.") && !/Failed to fetch|TypeError/.test(away.split("Details")[0]), away);
check("and no connection looks tested", await page.locator(".tested-chip").count() === 0);
await page.unroute(`${API}/**`);
await refused.getByRole("button", { name: "Retry" }).click();
await page.getByTestId("test-headline").waitFor();
check("Retry tests the design when it is back", (await results.innerText()).includes("App → Orders database"), await results.innerText());

// ---- one answer in the panel, the report without another click --------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
await testDesign(page);
await mode(page, "failure_lab");
await page.locator('.react-flow__node[data-id="aws_lb.web"]').click();
const before = await page.locator(".canvas-stage").boundingBox();
await page.getByRole("button", { name: "Kill selected service" }).click();
await page.locator(".node-sim-state", { hasText: "Killed" }).waitFor({ timeout: 20000 });
await page.waitForTimeout(500);
const after = await page.locator(".canvas-stage").boundingBox(), lab = page.locator(".failure-lab-column");
check("the answer of a fault stands beside the drawing, which keeps its size", (await lab.innerText()).includes("broken by the fault") && Math.abs(before.height - after.height) < 2 && Math.abs(before.width - after.width) < 2, JSON.stringify([before, after]));
await mode(page, "report");
await page.getByTestId("report-findings").waitFor();
check("the report opens by itself", (await page.getByRole("heading", { name: /^Version \d+$/ }).count()) === 1);
await close();

// ---- names that look like code, on every screen ------------------------------------------------------------------------------
const evil = "<img src=x onerror=alert(1)>";
let alerts = 0;
const { page: hostile, close: closeHostile } = await open({ initScript: "window.alert = () => { window.alerted = true; };" });
hostile.on("dialog", () => { alerts++; });
await tool(hostile, "open-design");
await hostile.getByRole("dialog").getByLabel("Text").fill(JSON.stringify({
  canvas: {
    nodes: [
      { id: "dns", type: "dns", label: `${evil} DNS`, service_id: "aws_route53_record", capability: {} },
      { id: "lb", type: "load_balancer", label: `${evil} LB`, service_id: "aws_lb", capability: {} },
      { id: "app", type: "compute", label: `${evil} App`, service_id: "aws_instance", capability: {} },
      { id: "db", type: "managed_database", label: `${evil} DB`, service_id: "aws_db_instance", capability: {} },
    ],
    edges: [{ id: "a", from: "dns", to: "lb", type: "routes_to" }, { id: "b", from: "lb", to: "app", type: "routes_to" }, { id: "c", from: "app", to: "db", type: "reads/writes" }],
  },
  workload: { name: evil, regions: ["eu-west-1"], journeys: [{ id: "look", name: `${evil} look`, path: ["internet", "dns"], protocol: "udp", port: 53 }, { id: "buy", name: `${evil} buy`, path: ["lb", "app", "db"], protocol: "tcp", port: 5432 }] },
}));
await hostile.getByRole("dialog").getByRole("button", { name: "Open design" }).click();
await hostile.getByRole("dialog").waitFor({ state: "detached" });
const asText = async (screen, least = 1) => {
  await hostile.locator("details").evaluateAll((all) => all.forEach((d) => { d.open = true; }));
  await hostile.waitForTimeout(400);
  const at = await hostile.evaluate((name) => ({ shown: document.body.innerText.split(name).length - 1, images: document.querySelectorAll('img[src="x"], [onerror]').length, alerted: !!window.alerted }), evil);
  check(`${screen}: a name that looks like code is shown as text`, at.shown >= least && at.images === 0 && !at.alerted && alerts === 0, JSON.stringify(at));
};
await asText("Draw", 4);
await openWorkload(hostile, "traffic");
await asText("Workload", 4);
await testDesign(hostile);
await asText("Test", 4);
// A path that ends where a name is only looked up was not checked as traffic, wherever its answer stands.
const lookup = async (screen, text) => check(`${screen}: a name lookup never reads as working traffic`, /look[^\n]*[\s\S]{0,40}Couldn't check|look: [^\n]*(?:could not|couldn't) be checked/i.test(text) && !/look\s*\n\s*Works|look: (?:still )?gets through/.test(text), text.slice(0, 1500));
await lookup("Test", await hostile.getByTestId("journey-look").innerText());
await mode(hostile, "failure_lab");
await hostile.locator('.react-flow__node[data-id="app"]').click();
await hostile.getByRole("button", { name: "Kill selected service" }).click();
await hostile.locator(".node-sim-state", { hasText: "Killed" }).waitFor({ timeout: 20000 });
await hostile.waitForTimeout(500);
await asText("See what breaks", 4);
await lookup("See what breaks", await hostile.locator(".failure-lab-column").innerText());
await mode(hostile, "analyze");
await hostile.getByTestId("timeline").waitFor();
await asText("Analyze");
await mode(hostile, "report");
await hostile.getByTestId("report-findings").waitFor();
await asText("Report");
await lookup("Report", await hostile.locator("main").innerText());
const printed = await (await fetch(await hostile.getByRole("link", { name: "Export HTML" }).getAttribute("href"))).text();
check("the printed report has it as text too", printed.includes("&lt;img src=x onerror=alert(1)&gt;") && !printed.includes("<img src=x"));
await closeHostile();

done("40-a-days-work");
