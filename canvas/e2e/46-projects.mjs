// The beginning, as somebody who opens the app for the first time has it, and everything after that which must never lose
// their work: a reload, a crash between two saves, a server that is away, two windows, a very large design, and a design
// with something in it that this version does not know. Only the empty list is not the server's: other specs have made
// projects by then.
import { readFile } from "node:fs/promises";
import { chromium } from "playwright-core";
import { API, UI, check, done, drop, mode, project, select, tool, openWorkload, testDesign } from "./lib.mjs";

const browser = await chromium.launch();
const context = await browser.newContext({ viewport: { width: 1440, height: 900 }, colorScheme: process.env.E2E_THEME === "dark" ? "dark" : "light" });
context.on("weberror", (e) => check("no uncaught page error", false, e.error().message));
const shot = async (page, name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/46-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const stored = async (id) => (await fetch(`${API}/projects/${id}`)).json();
const put = async (id, revision, content) => (await fetch(`${API}/projects/${id}`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ revision, content }) })).status;
const idOf = (page) => decodeURIComponent(page.url().split("#/project/")[1] ?? "");
const state = (page) => page.getByTestId("save-state").getAttribute("data-state");
const until = (page, is) => page.locator(`[data-testid="save-state"][data-state="${is}"]`).waitFor();
const services = (page) => page.locator('.react-flow__node:not([data-id^="traffic-display:"]):not(:has(.network-box))');
const name = (page) => page.getByTestId("project-menu").innerText().then((t) => t.replace("▾", "").trim());
const visit = async (id) => {
  const page = await context.newPage();
  await page.goto(`${UI}/#/project/${id}`);
  await page.getByTestId("project-menu").waitFor();
  await page.waitForTimeout(500);
  return page;
};
const noSaving = (page, id) => page.route(`**/projects/${id}`, (route) => route.request().method() === "PUT" ? route.abort() : route.continue());

// ---- the first time -------------------------------------------------------------------------------------------------------
let page = await context.newPage();
const none = (route) => route.fulfill({ contentType: "application/json", body: "[]" });
await page.route("**/projects", (route) => route.request().method() === "GET" ? none(route) : route.continue());
await page.goto(UI);
await page.getByRole("heading", { name: "New project" }).waitFor();
await page.waitForTimeout(400);
await shot(page, "first");
check("with no project yet the app opens on the page to make one, ready to type the name", await page.evaluate(() => document.activeElement.id) === "project-name");
const field = (label) => page.getByLabel(label, { exact: true });
check("a range and the ready-made network are there already", await field("Address range").inputValue() === "10.0.0.0/12" && await page.getByLabel("Ready-made network").isChecked());
check("nothing is wrong before something was done", await page.locator(".workload-problem").count() === 0);
// Whether all of a thing can be seen and pressed where it is, with nothing over it.
const inSight = (target) => target.evaluate((el) => {
  const b = el.getBoundingClientRect(), top = (y) => el.contains(document.elementFromPoint(b.x + b.width / 2, y));
  return b.top >= 0 && b.bottom <= innerHeight && top(b.top + 3) && top(b.bottom - 3);
});
await page.setViewportSize({ width: 1280, height: 800 });
const create = page.getByRole("button", { name: "Create project" });
check("on a small laptop the button that makes the project is in sight without scrolling", await inSight(create));
const hidden = [];
for (let i = 0; i < 9; i++) {
  await page.keyboard.press("Tab");
  if (!await inSight(page.locator(":focus"))) hidden.push(await page.evaluate(() => document.activeElement.id || document.activeElement.innerText));
}
check("and it never lies over what the Tab key goes to", hidden.length === 0, hidden.join(", "));
await page.setViewportSize({ width: 1440, height: 900 });
await field("Name").focus();
await page.keyboard.press("Enter");
await page.getByText("Choose a region.", { exact: true }).waitFor();
const problem = async (label) => (await page.locator(".workload-field", { has: field(label) }).locator(".workload-problem").allInnerTexts()).join(" ");
check("Enter without a name and a region says so at both fields and goes to the first", !!await problem("Name") && !!await problem("Region") && await page.evaluate(() => document.activeElement.id) === "project-name", await problem("Name"));
await page.keyboard.type("Corner shop");
await field("Region").selectOption("eu-west-1");
const room = page.locator(".workload-field", { has: field("Address range") });
await room.getByText("Room for 16 VPCs of 65,536 addresses each.").waitFor();
await field("Address range").fill("10.0.0.0/14");
await room.getByText("Room for 4 VPCs of 65,536 addresses each.").waitFor();
check("the line under the range follows what is typed", true);
await field("Address range").fill("10.0.0.0/99");
await page.keyboard.press("Tab");
await room.locator(".workload-problem").waitFor();
check("a range that is none is said at the range, in words", /\S/.test(await problem("Address range")) && !/server:|422|cidr/i.test(await problem("Address range")), await problem("Address range"));
await field("Address range").fill("10.0.0.0/12");
await page.getByLabel("A template").check();
await create.click();
await page.getByText("Choose a template first.").waitFor();
await page.waitForTimeout(100);
check("a template that was not chosen is asked for, and the list of them has the focus", await page.evaluate(() => document.activeElement.getAttribute("aria-label")) === "Template");
await page.getByLabel("Template", { exact: true }).selectOption("three-tier-vpc");
check("and the line goes when one is chosen", await page.getByText("Choose a template first.").count() === 0);
await page.getByLabel("Ready-made network").check();
await page.getByText("More details", { exact: true }).click();
await field("How important it is").selectOption("tier1");
await field("Team or owner").fill("Green team");
await field("Description").fill("Sells tea");
await field("Name").focus();
await page.keyboard.press("Enter");
await page.getByTestId("project-menu").waitFor();
await page.locator('.network-box[data-container="aws_subnet"]').nth(3).waitFor();
await until(page, "saved");
await shot(page, "opened");
const shop = idOf(page);
const zones = async (id) => (await stored(id)).content.canvas.nodes.filter((n) => n.service_id === "aws_subnet").map((n) => n.availability_zone).sort().join(" ");
check("Enter makes it: the name is in the bar, and the network stands in two zones of the region", await name(page) === "Corner shop" && await zones(shop) === "eu-west-1a eu-west-1a eu-west-1b eu-west-1b", `${await name(page)}: ${await zones(shop)}`);
const said = (await stored(shop)).content.workload;
check("what was filled in is what is kept", said.name === "Corner shop" && said.criticality === "tier1" && said.owner === "Green team" && said.description === "Sells tea" && said.network_ranges[0].cidr === "10.0.0.0/12", JSON.stringify(said));
check("the whole drawing is in view", await page.locator(".network-box").evaluateAll((all) => { const s = document.querySelector(".canvas-stage").getBoundingClientRect(); return all.every((e) => { const b = e.getBoundingClientRect(); return b.left >= s.left && b.right <= s.right && b.top >= s.top && b.bottom <= s.bottom; }); }));
const targets = await openWorkload(page, "targets");
check("nothing is asked a second time", await targets.getByLabel(/^(Name|Region|Business importance)$/).count() === 0);
await targets.getByRole("button", { name: /^Close / }).click();

// ---- a reload ----------------------------------------------------------------------------------------------------------------
await drop(page, "compute", "aws_instance", 60, 560);
const stood = await services(page).first().boundingBox();
await until(page, "saved");
await page.reload();
await page.getByTestId("project-menu").waitFor();
await services(page).first().waitFor();
check("a reload stays in the project, with what was drawn", idOf(page) === shop && await services(page).count() === 1 && await page.locator(".network-box").count() === 5);
const layout = (await stored(shop)).content.layout;
check("and where it was drawn", Object.values(layout).every((p) => Number.isFinite(p.x) && Number.isFinite(p.y)) && Object.keys(layout).length === (await stored(shop)).content.canvas.nodes.length && !!stood, JSON.stringify(layout));

// ---- a crash between two saves ---------------------------------------------------------------------------------------------------
await noSaving(page, shop);
await drop(page, "managed_database", "aws_db_instance", 330, 560);
await until(page, "waiting");
check("a save that does not arrive says so and goes on trying", await page.getByTestId("save-state").innerText() === "Not saved, trying again");
await Promise.all([page.waitForEvent("crash"), page.goto("chrome://crash").catch(() => {})]); // the page gets no word of it
check("the server never saw the last change", (await stored(shop)).content.canvas.nodes.filter((n) => n.type === "managed_database").length === 0);
await page.close();
page = await visit(shop);
check("after a crash the last change is still there", await services(page).count() === 2);
await until(page, "saved");
check("and it is saved now", (await stored(shop)).content.canvas.nodes.some((n) => n.type === "managed_database"));

// ---- the server is away and comes back ----------------------------------------------------------------------------------------------
await noSaving(page, shop);
await drop(page, "cache", "aws_elasticache_replication_group", 600, 560);
await until(page, "waiting");
await page.unroute(`**/projects/${shop}`);
await page.locator('[data-testid="save-state"][data-state="saved"]').waitFor({ timeout: 40000 });
check("what was drawn while the server was away is saved by itself when it is back", (await stored(shop)).content.canvas.nodes.some((n) => n.type === "cache"));

// ---- two windows ------------------------------------------------------------------------------------------------------------------------
let other = await visit(shop);
await drop(other, "managed_database", "aws_dynamodb_table", 60, 40);
await until(other, "saved");
await page.getByTestId("notice-elsewhere").waitFor();
await shot(page, "elsewhere");
check("the other window is told that the project changed", await state(page) === "elsewhere" && (await page.getByTestId("notice-elsewhere").innerText()).includes("This project was changed in another window."));
await page.getByRole("button", { name: "Load that version" }).click();
await page.getByTestId("notice-elsewhere").waitFor({ state: "detached" });
check("one press loads it", await services(page).count() === 4 && await state(page) === "saved");
await noSaving(page, shop);
await drop(page, "object_store", "aws_s3_bucket", 330, 40);
const kinds = async (id) => (await stored(id)).content.canvas.nodes.map((n) => n.type);
await drop(other, "dns", "aws_route53_record", 600, 40);
while (!(await kinds(shop)).includes("dns")) await other.waitForTimeout(200);
await page.unroute(`**/projects/${shop}`);
await page.getByTestId("notice-elsewhere").waitFor();
await page.waitForTimeout(2000);
check("a change made here meanwhile never overwrites the other one", (await kinds(shop)).includes("dns") && !(await kinds(shop)).includes("object_store"), String(await kinds(shop)));
await page.getByRole("button", { name: "Keep mine as a new project" }).click();
await page.waitForFunction((id) => !location.hash.endsWith(id), shop);
await until(page, "saved");
const mine = idOf(page);
check("and can be kept as a project of its own", (await kinds(mine)).includes("object_store") && !(await kinds(mine)).includes("dns") && await name(page) !== "Corner shop", await name(page));
await other.close();
await fetch(`${API}/projects/${mine}`, { method: "DELETE" });
await page.close();

// ---- something this version does not know, and a very large design ----------------------------------------------------------------------
const tail = { id: "last", type: "compute", label: "Last", service_id: "aws_instance", capability: {}, from_later: { keep: [1, 2] } };
const large = await project({
  name: "Very large", canvas: { nodes: [...Array.from({ length: 299 }, (_, i) => ({ id: `n${i}`, type: "compute", label: `Server ${i}, with a name of some length`, service_id: "aws_instance", capability: {} })), tail], edges: [], from_later: "canvas" },
  layout: Object.fromEntries([...Array(299).keys(), "last"].map((i, k) => [i === "last" ? i : `n${i}`, { x: (k % 20) * 260, y: Math.floor(k / 20) * 130 }])), from_later: { a: 1 },
});
page = await visit(large);
await services(page).nth(299).waitFor();
await select(page, "last");
await page.locator(".inspector-panel").getByLabel("Name", { exact: true }).first().fill("Renamed at the very end");
await page.goto("about:blank"); // at once, before the next save is due
page = await (await page.close(), visit(large));
await until(page, "saved");
const big = (await stored(large)).content, last = big.canvas.nodes.find((n) => n.id === "last");
check("the last change to a design of 300 services is there after leaving at once", last.label === "Renamed at the very end" && big.canvas.nodes.length === 300, last.label);
check("what this version does not know is kept", JSON.stringify(last.from_later) === '{"keep":[1,2]}' && big.canvas.from_later === "canvas" && JSON.stringify(big.from_later) === '{"a":1}', JSON.stringify([last, big.canvas.from_later, big.from_later]));
await page.close();
await fetch(`${API}/projects/${large}`, { method: "DELETE" });

// ---- another region --------------------------------------------------------------------------------------------------------------------------
page = await visit(shop);
const dialog = page.getByRole("dialog");
await page.getByTestId("project-menu").focus();
await page.keyboard.press("Enter");
const focused = () => page.evaluate(() => document.activeElement.textContent.trim());
check("the name is a menu that opens on Project details", await focused() === "Project details");
await page.keyboard.press("Enter");
await dialog.getByLabel("Region", { exact: true }).selectOption("eu-north-1");
await dialog.getByTestId("region-move").waitFor();
await shot(page, "region");
check("another region says what is drawn in the old one", (await dialog.getByTestId("region-move").locator("legend").innerText()) === "4 subnets are in zones of eu-west-1.", await dialog.getByTestId("region-move").innerText());
await dialog.getByRole("button", { name: "Save", exact: true }).click();
await dialog.waitFor({ state: "detached" });
await page.waitForTimeout(300);
await until(page, "saved");
check("one press moves them to the same letters there", await zones(shop) === "eu-north-1a eu-north-1a eu-north-1b eu-north-1b" && (await stored(shop)).content.workload.regions[0] === "eu-north-1", await zones(shop));
await page.getByRole("button", { name: "Undo", exact: true }).click();
await page.waitForTimeout(300);
await until(page, "saved");
check("Undo brings back both, the region and the zones", await zones(shop) === "eu-west-1a eu-west-1a eu-west-1b eu-west-1b" && (await stored(shop)).content.workload.regions[0] === "eu-west-1", `${await zones(shop)} ${(await stored(shop)).content.workload.regions}`);

// ---- a file ------------------------------------------------------------------------------------------------------------------------------------------
const download = page.waitForEvent("download");
await tool(page, "save-design");
const text = await readFile(await (await download).path(), "utf8");
await tool(page, "open-design");
await dialog.getByLabel("Text").fill(text);
await dialog.getByRole("button", { name: "Open", exact: true }).click();
await page.waitForFunction((id) => location.hash.startsWith("#/project/") && !location.hash.endsWith(id), shop);
await until(page, "saved");
const copy = idOf(page), sameParts = async (id) => JSON.stringify((await stored(id)).content.canvas) + JSON.stringify((await stored(id)).content.layout);
check("a file that is opened is a project of its own, with the same name, parts and places", await name(page) === "Corner shop" && await sameParts(copy) === await sameParts(shop));
await page.goBack();
await page.waitForFunction((id) => location.hash.endsWith(id), shop);
await page.getByTestId("project-menu").waitFor();
check("and Back goes to the one before", idOf(page) === shop);

// ---- all projects --------------------------------------------------------------------------------------------------------------------------------------
await fetch(`${API}/sessions/e2e-46-old/canvas`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ canvas: { nodes: [{ id: "a", type: "compute", label: "A", capability: {} }], edges: [] }, workload: { name: "From before", regions: ["eu-west-1"] } }) });
await tool(page, "all-projects");
await page.getByRole("heading", { name: "Your projects" }).waitFor();
await page.locator(`.project-card[href$="${copy}"]`).waitFor();
await shot(page, "list");
const card = (id) => page.locator(".project-list > li").filter({ has: page.locator(`a[href$="${id}"]`) });
check("the list says name, region, services and when", /Corner shop\s+Europe \(Ireland\)\s+5 services · Changed /.test(await card(shop).innerText()), await card(shop).innerText());
check("a session from before is not listed", !(await page.locator(".project-list").innerText()).includes("From before"));
await card(copy).getByRole("button", { name: "Delete Corner shop" }).click();
check("deleting asks once, with the name", (await dialog.getByRole("heading").innerText()) === "Delete “Corner shop”?" && await page.evaluate(() => document.activeElement.textContent) === "Keep it");
await dialog.getByRole("button", { name: "Delete project" }).click();
await card(copy).waitFor({ state: "detached" });
check("only that one is gone", await card(shop).count() === 1 && (await fetch(`${API}/projects/${copy}`)).status === 404);
await card(shop).getByRole("link").click();
await page.getByTestId("project-menu").waitFor();

// ---- duplicate, and a test of what was made ---------------------------------------------------------------------------------------------------------------
await tool(page, "duplicate-project");
await page.waitForFunction((id) => location.hash.startsWith("#/project/") && !location.hash.endsWith(id), shop);
await until(page, "saved");
const twin = idOf(page);
check("a duplicate has a name of its own and the same parts", await name(page) !== "Corner shop" && await sameParts(twin) === await sameParts(shop), await name(page));
await mode(page, "report");
check("a project that was never tested says so in the report", (await page.getByTestId("no-report").innerText()) === "There is no report yet. Test the design first, then come back.");
await mode(page, "design");
await testDesign(page);
check("a project can be tested without filling in anything more", /\S/.test(await page.getByTestId("test-headline").innerText()) && !/needs a (name|region)/.test(await page.getByTestId("test-results").innerText()), await page.getByTestId("test-results").innerText());
await mode(page, "report");
await page.getByTestId("report-findings").waitFor();
const report = await page.locator(".report-view").innerText();
check("the report says what the project is for and whose it is", report.includes("Sells tea") && report.includes("Owner: Green team"), report.slice(0, 300));
await mode(page, "design");
const { revision, content } = await stored(twin);
check("a save made from another revision is refused, whoever sends it", await put(twin, revision - 1, { ...content, canvas: { nodes: [], edges: [] } }) === 409 && await sameParts(twin) === await sameParts(shop));

for (const id of [twin, shop]) await fetch(`${API}/projects/${id}`, { method: "DELETE" });
await page.evaluate(() => window.dispatchEvent(new Event("focus")));
await page.getByTestId("notice-gone").waitFor();
check("a project that was deleted elsewhere is still on the screen and can be saved again", await page.getByRole("button", { name: "Save it as a new project" }).count() === 1);
await drop(page, "queue/stream", "aws_sqs_queue", 60, 60);
await page.waitForTimeout(600);
const drawnNow = await services(page).count();
await page.reload();
const remains = page.getByTestId("deleted-with-changes");
await remains.waitFor();
await shot(page, "deleted-with-changes");
await remains.getByRole("button", { name: "Save it as a new project" }).click();
await page.getByTestId("project-menu").waitFor();
await until(page, "saved");
check("so is what was done to it since, after a reload", idOf(page) !== twin && await services(page).count() === drawnNow && await page.evaluate((id) => !Object.keys(localStorage).some((k) => k.includes(id)), twin), `${drawnNow} parts, now ${await services(page).count()}`);
await browser.close();
done("46-projects");
