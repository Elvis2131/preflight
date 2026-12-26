// "Test design" as somebody who sees it for the first time uses it: one click from the drawing gives an answer for
// every connection, the drawing shows the same answers, and nothing that was not checked looks fine.
import { open, check, done, loadTemplate, mode, select, tool, testDesign, drop, connect, placeIn, fit, sessionLabel, openWorkload } from "./lib.mjs";

const { page, close } = await open();
const results = page.getByTestId("test-results");
const headline = page.getByTestId("test-headline");
const text = async (locator) => (await locator.innerText()).trim();
const button = page.locator(".toolbar-test-action");

// ---- nothing drawn --------------------------------------------------------------------------------
check("an empty canvas cannot be tested, and the page says why", await button.isDisabled() && (await text(page.locator("#test-why"))) === "Draw something to test" && (await button.getAttribute("aria-describedby")) === "test-why");
check("the three steps are named the same in the toolbar and the navigation", (await page.locator(".workspace-steps button").allInnerTexts()).map((t) => t.replace(/^\d\s*/, "")).join("|")
  === (await page.locator("[data-mode]").evaluateAll((all) => all.slice(0, 3).map((b) => b.getAttribute("aria-label")))).join("|"));

// ---- the owner's case: a database that sends to a table ---------------------------------------------
await drop(page, "dns", "aws_route53_record", 700, 120);
const rds = await drop(page, "managed_database", "aws_db_instance", 300, 150);
const table = await drop(page, "managed_database", "aws_dynamodb_table", 300, 500);
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await tool(page, "arrange-canvas");
await page.waitForTimeout(600);
await connect(page, rds, table);
const drawer = await openWorkload(page, "targets");
await drawer.getByLabel("Name", { exact: true }).fill("Orders");
await drawer.getByLabel("Region", { exact: true }).selectOption("eu-west-1");
await page.getByLabel("Close workload").click();
await testDesign(page);
check("one click gives a headline in words", (await text(headline)) === "1 connection has no documented way.", await text(headline));
check("and it is a warning, not a pass and not a refusal", (await headline.getAttribute("data-tone")) === "warn");
const row = page.locator('.test-row[data-status="no_documented_way"]');
check("the worst answer is open, with what to do and AWS's own words", (await row.getAttribute("data-open")) === "true" && (await text(row)).includes("What to do") && (await row.locator(".test-sources a[href^='https://docs.aws.amazon.com']").count()) > 0, await text(row));
check("both questions are answered apart from each other", /Does it make sense\?\s+No documented way/.test(await text(row)) && /Is the network open\?\s+Not checked/.test(await text(row)), await text(row));
check("the arrow on the canvas has the same words, with a mark", (await page.locator(".tested-chip").allInnerTexts()).join("|") === "No documented way" && (await page.locator(".tested-chip svg").count()) === 1);
check("no id and no word of the data in what is read", !/aws_|no_documented|not_assessable|hop|journey/.test((await results.innerText()).replace(/docs\.aws\S*|\S*amazon\.com\S*/g, "")), await results.innerText());

// ---- a design where most things work --------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
// Nobody documents a port for this one: it depends on what runs on the machine.
const machine = await drop(page, "compute", "aws_instance", 200, 200);
await connect(page, "aws_eks_cluster.app", machine);
await mode(page, "simulate");
check("the results of the other design are gone", (await text(results)).startsWith("Not tested yet."), await text(results));
const calls = [];
page.on("request", (r) => { if (r.method() === "POST" && /\/(test|simulate)$/.test(r.url())) calls.push(r.url().split("/").at(-1)); });
await testDesign(page);
check("a test asks for the connections, then for the load of the same version", calls.join() === "test,simulate", calls.join());
const connections = page.getByTestId("test-connections").locator("> li");
const total = await connections.count();
const arrows = await page.locator(".tested-chip").count();
check("every arrow on the canvas has an answer", arrows === await page.locator(".react-flow__edge").count() && arrows > 2, String(arrows));
check("the headline is in view when a test ends", await headline.evaluate((e) => { const p = e.closest(".test-results").getBoundingClientRect(), r = e.getBoundingClientRect(); return r.top >= p.top && r.bottom <= p.bottom; }));

const works = page.locator('.test-counts button[data-status="works"]');
await works.click();
const shown = await connections.evaluateAll((all) => all.map((e) => [e.dataset.status, e.dataset.open]));
check("a count is a filter; the open answer stays", shown.every(([s, on]) => s === "works" || on === "true") && shown.some(([s]) => s === "works") && await works.getAttribute("aria-pressed") === "true", JSON.stringify(shown));
await works.click();
check("and pressing it again shows all", (await connections.count()) === total);

// Row and arrow are one selection, by mouse and by keyboard.
const db = page.locator('.react-flow__edge[aria-label*="Database (Multi-AZ)"]');
await db.focus();
await page.keyboard.press("Enter");
const picked = connections.filter({ hasText: "→ Database (Multi-AZ)" });
check("Enter on an arrow opens its answer", (await picked.getAttribute("data-open")) === "true");
check("and scrolls to it", await picked.locator(".test-row-head").evaluate((e) => { const p = e.closest(".test-results").getBoundingClientRect(), r = e.getBoundingClientRect(); return r.top >= p.top - 1 && r.top < p.bottom; }));
await picked.locator(".test-row-head").click();
check("closing the row leaves no arrow picked", (await page.locator('.tested-chip[data-selected="true"]').count()) === 0);
await picked.locator(".test-row-head").click();
check("opening a row marks its arrow", (await page.locator('.tested-chip[data-selected="true"]').count()) === 1);
check("a port says where it comes from", /Port\s+5432, from the traffic path App to database/.test(await text(picked)), await text(picked));

// ---- two clicks, one version ---------------------------------------------------------------------------
const version = await sessionLabel(page);
await testDesign(page);
check("testing the same design again makes no new version", (await sessionLabel(page)) === version, await sessionLabel(page));

// ---- a port the design does not say -----------------------------------------------------------------------
const ask = page.getByTestId("ask-port");
const unknown = connections.filter({ hasText: "→ Amazon EC2" });
const placed = (await text(unknown.locator(".test-row-head")));
check("while the machine is in no subnet, that is what is said, and no port is asked: it would settle nothing", /Amazon EC2 is not placed in a subnet/.test(placed) && (await ask.count()) === 0, placed);
await mode(page, "design");
await placeIn(page, machine, "aws_subnet.private_a", "aws_security_group.app");
await testDesign(page);
if ((await unknown.getAttribute("data-open")) !== "true") await unknown.locator(".test-row-head").click();
await ask.fill("70000");
await page.getByTestId("ask-port-check").click();
check("a port that cannot be is refused beside the box", (await text(page.locator(".ask-port"))).includes("Enter a whole number from 1 to 65535.") && (await ask.getAttribute("aria-invalid")) === "true");
const again = page.waitForResponse((r) => r.url().endsWith("/test"));
await ask.fill("8080");
await ask.press("Enter");
const sent = (await again).request().postDataJSON();
check("a stated port becomes a traffic path of one step in the workload, and the design is tested again", sent.workload.journeys.some((j) => j.port === 8080 && j.path.length === 2 && j.name === "App cluster to Amazon EC2"), JSON.stringify(sent.workload.journeys));
await button.filter({ hasText: "Test again" }).waitFor();
await page.waitForTimeout(400);
check("the row says where the port comes from now", /Port\s+8080, from the traffic path App cluster to Amazon EC2/.test(await text(unknown)), await text(unknown));

// ---- paths and described traffic --------------------------------------------------------------------------
const follow = page.getByTestId("test-paths").getByRole("button", { name: /^Follow / }).first();
await follow.click();
check("Follow plays a path on the canvas, and the arrows show traffic instead of answers", (await page.getByTestId("traffic-player").count()) === 1 && (await page.locator(".tested-chip").count()) === 0);
await page.getByLabel("Close traffic playback").click();
check("closing it brings the answers back", (await page.locator(".tested-chip").count()) === arrows);

await page.getByTestId("open-flow-trace").click();
check("Check one path opens beside the drawing, ready to type", await page.getByTestId("flow-start").evaluate((e) => document.activeElement === e) && (await page.locator(".tested-chip").count()) === arrows);
await page.getByLabel("Close check one path").click();
check("closing it goes back to the results and to the button", (await headline.count()) === 1 && await page.getByTestId("open-flow-trace").evaluate((e) => document.activeElement === e));

// ---- after an edit ------------------------------------------------------------------------------------------
await mode(page, "design");
await select(page, "aws_db_instance.db");
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
await mode(page, "simulate");
check("after an edit the results say so, and none of them is shown", (await text(results)) === "Design changed. Test again.", await text(results));
check("no arrow keeps the colour of an old answer", (await page.locator(".tested-chip").count()) === 0);

// ---- the server does not answer --------------------------------------------------------------------------------
await page.route("**/test", (route) => route.abort());
await button.click();
const failure = page.getByTestId("test-failure");
await failure.waitFor();
check("no answer reads as not checked, with a way to try again", (await text(failure)).startsWith("Couldn't check just now") && (await failure.getAttribute("role")) === "alert" && (await headline.count()) === 0 && (await page.locator(".tested-chip").count()) === 0, await text(failure));
await page.unroute("**/test");
await failure.getByRole("button", { name: "Retry" }).click();
await headline.waitFor();
check("Retry tests the design", (await failure.count()) === 0);

await button.filter({ hasText: "Test again" }).waitFor();
await page.route("**/simulate", (route) => route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error_code: "internal", message: "server: broken pipe" }) }));
await testDesign(page);
const described = await text(page.getByTestId("test-described"));
check("when only the load is missing, the connections stay and the load says it", (await headline.count()) === 1 && described.includes("Load and response time: couldn't check just now") && !described.includes("broken pipe"), described);
await page.unroute("**/simulate");

// ---- a drawing whose arrows cross ---------------------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "enterprise-aws-network");
await testDesign(page);
await fit(page);
const wrong = [], silent = [], names = [];
for (const chip of await page.locator(".tested-chip").all()) {
  const id = await chip.getAttribute("data-edge"), box = await chip.boundingBox();
  await page.mouse.click(box.x + box.width / 2, box.y + box.height / 2);
  await page.waitForTimeout(150);
  if ((await text(chip)) === "Not checked as traffic") { // its words stand in a list of their own, and nothing opens
    const said = page.getByTestId(`not-traffic-${id}`);
    const inView = await said.evaluate((e) => { const p = e.closest(".test-results").getBoundingClientRect(), r = e.getBoundingClientRect(); return r.top >= p.top - 1 && r.bottom <= p.bottom + 1; });
    names.push([await text(said), inView]);
    continue;
  }
  const opened = await page.locator('.test-row[data-open="true"]').getAttribute("data-testid");
  if ((await text(chip)) === "Not part of the test") silent.push([id, opened]);
  else if (opened !== `connection-${id}`) wrong.push(`${id} opened ${opened}`);
}
check("a click on an arrow's words opens that arrow's answer, whatever runs across them", wrong.length === 0, wrong.join("; "));
check("a DNS name only leads to its load balancer, and a click on that arrow shows so", names.length === 1 && names.every(([said, inView]) => inView && said.includes("The name leads to ") && !/works|deliver/i.test(said)), JSON.stringify(names));
check("an arrow the server gave no answer for says so, and opens no answer of its own", silent.length > 0 && silent.every(([id, opened]) => id.startsWith("depends_on:") && opened !== `connection-${id}`), JSON.stringify(silent));

// ---- the More menu, by keyboard ----------------------------------------------------------------------------------
await mode(page, "design");
await page.getByTestId("more-tools").focus();
await page.keyboard.press("Enter");
const focused = () => page.evaluate(() => document.activeElement.textContent.trim());
const first = await focused();
await page.keyboard.press("ArrowDown");
const second = await focused();
await page.keyboard.press("Escape");
check("the menu opens on its first tool, arrow keys move, and Escape goes back to the button", first === "Save design" && second === "Open a saved design" && (await page.getByRole("menu").count()) === 0 && (await focused()).startsWith("More"), `${first} ${second}`);
for (const width of [900, 1280]) {
  await page.setViewportSize({ width, height: 800 });
  await page.getByTestId("more-tools").click();
  check(`the menu is inside the window at ${width}`, await page.getByRole("menu").evaluate((e) => { const r = e.getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth; }));
  await page.keyboard.press("Escape");
}
await close();
done("36-test-design");
