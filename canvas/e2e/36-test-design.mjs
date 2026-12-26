// "Test design" as somebody who sees it for the first time uses it: one click from the drawing gives an answer for
// the whole design, then for every connection, the drawing shows the same answers, and nothing that was not checked looks fine.
import { open, check, done, loadTemplate, mode, select, tool, testDesign, trafficAndLoad, drop, connect, placeIn, fit, sessionLabel } from "./lib.mjs";

const { page, close } = await open();
const results = page.getByTestId("test-results");
const headline = page.getByTestId("test-headline");
const text = async (locator) => (await locator.innerText()).trim();
const button = page.locator(".toolbar-test-action");

// ---- nothing drawn --------------------------------------------------------------------------------
await button.click();
await results.waitFor();
check("Test design works on an empty canvas too: it says what to draw, and leads back to it", (await text(results.getByRole("status"))) === "There is nothing to test yet. Draw two services and an arrow between them." && await results.getByRole("button").count() === 1, await text(results));
await results.getByRole("button", { name: "Go to the drawing" }).click();
check("the steps at the top are the one way around, five of them, and the page says which one it is on", (await page.locator("[data-mode]").allInnerTexts()).map((t) => t.replace(/^\d\s*/, "")).join("|") === "Draw|Test|See what breaks|Cost and compliance|Report"
  && (await page.locator('[data-mode][aria-current="step"]').getAttribute("data-mode")) === "design" && await page.locator("nav").count() === 1, (await page.locator("[data-mode]").allInnerTexts()).join("|"));

// ---- the owner's case: a database that sends to a table ---------------------------------------------
await drop(page, "dns", "aws_route53_record", 700, 120);
const rds = await drop(page, "managed_database", "aws_db_instance", 300, 150);
const table = await drop(page, "managed_database", "aws_dynamodb_table", 300, 500);
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await tool(page, "arrange-canvas");
await page.waitForTimeout(600);
await connect(page, rds, table);
await testDesign(page);
check("one click gives one sentence", (await text(headline)) === "1 thing to fix", await text(headline));
check("and it is a warning, not a pass and not a refusal", (await headline.getAttribute("data-tone")) === "warn");
const fix = page.getByTestId("test-to-fix").locator("> li");
check("what to do stands under it, with one button and why", await fix.count() === 1 && (await text(fix)).startsWith("Amazon RDS → Amazon DynamoDB is undocumented") && await fix.locator(".primary-action").count() === 1 && await fix.locator("> p").count() === 1, await text(fix));
const row = page.locator('.test-row[data-status="no_documented_way"]');
check("the connection is one line, and nothing is open until it is pressed", (await row.getAttribute("data-open")) === "false" && /^Amazon RDS → Amazon DynamoDB\s+Undocumented$/.test(await text(row)), await text(row));
check("the arrow on the canvas has the same word, with a mark", (await page.locator(".tested-chip").allInnerTexts()).join("|") === "Undocumented" && (await page.locator(".tested-chip svg").count()) === 1);
await row.locator(".test-row-head").click();
check("a press says why in one sentence, with the rest under one fold", (await row.locator(".test-row-body > p").count()) === 1 && (await row.getByTestId("more-about").count()) === 1 && !/Does it make sense/.test(await text(row)), await text(row));
await row.getByTestId("more-about").locator("> summary").click();
check("there both questions are answered apart from each other", /Does it make sense\?\s+No documented way/.test(await text(row)) && /Is the network open\?\s+Not checked/.test(await text(row)), await text(row));
check("with AWS's own words and pages", (await row.locator(".test-sources a[href^='https://docs.aws.amazon.com']").count()) > 0, await text(row));
check("no id and no word of the data in what is read", !/aws_|no_documented|not_assessable|hop|journey/.test((await results.innerText()).replace(/docs\.aws\S*|\S*amazon\.com\S*/g, "")), await results.innerText());

// ---- a design where most things work --------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
// Nobody documents a port for this one: it depends on what runs on the machine.
const machine = await drop(page, "compute", "aws_instance", 200, 200);
await connect(page, "aws_eks_cluster.app", machine);
await mode(page, "simulate");
await headline.waitFor();
check("the step tests by itself, and the results of the other design are gone", !(await text(results)).includes("DynamoDB") && (await text(results)).includes("App cluster"), await text(results));
const calls = [];
page.on("request", (r) => { if (r.method() === "POST" && /\/(test|simulate)$/.test(r.url())) calls.push(r.url().split("/").at(-1)); });
await testDesign(page);
check("a test asks for the connections, then for the load of the same version", calls.join() === "test,simulate", calls.join());
const connections = page.getByTestId("test-connections").locator("> li");
const total = await connections.count();
const arrows = await page.locator(".tested-chip").count();
check("every arrow on the canvas has an answer", arrows === await page.locator(".react-flow__edge").count() && arrows > 2, String(arrows));
check("the headline is in view when a test ends", await headline.evaluate((e) => { const p = e.closest(".test-results").getBoundingClientRect(), r = e.getBoundingClientRect(); return r.top >= p.top && r.bottom <= p.bottom; }));

const words = await connections.locator(".test-row-head .answer").allInnerTexts();
check("every connection is one line with one short word, the ones to fix first", total >= 4 && words.every((w) => /^\w+$/.test(w.trim()) || w.trim() === "To fix") && words[0].trim() === "To fix" && words.at(-1).trim() === "Works", words.join("|"));
check("the panel asks for one thing at a time", await results.locator(".primary-action").count() === 1 && await results.locator("details[open]").count() === 0, await text(results));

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
await picked.getByTestId("more-about").locator("> summary").click();
check("a port says where it comes from", /Port\s+5432, from the traffic path App to database/.test(await text(picked)), await text(picked));

// ---- two clicks, one version ---------------------------------------------------------------------------
const version = await sessionLabel(page);
await testDesign(page);
check("testing the same design again makes no new version", (await sessionLabel(page)) === version, await sessionLabel(page));

// ---- a port the design does not say -----------------------------------------------------------------------
const ask = page.getByTestId("ask-port");
const unknown = connections.filter({ hasText: "→ Amazon EC2" });
const place = await text(results.getByTestId("test-to-fix"));
check("while the machine is in no subnet, that is what is said, and no port is asked: it would settle nothing", place.startsWith("Amazon EC2 stands in no subnet") && await results.getByRole("button", { name: "Put Amazon EC2 in VPC" }).count() === 1 && (await ask.count()) === 0, place);
await mode(page, "design");
await placeIn(page, machine, "aws_subnet.private_a", "aws_security_group.lb"); // it lets in one port, and nobody says that it is the one
await testDesign(page);
check("then the port is the one thing asked, in the list itself, with the one its rules let through filled in", (await text(results.getByTestId("test-to-fix"))).startsWith("Which port does Amazon EC2 use?") && (await ask.count()) === 1 && (await ask.inputValue()) === "443", await text(results));
await ask.fill("70000");
await page.getByTestId("ask-port-check").click();
check("a port that cannot be is refused beside the box", (await text(page.locator(".repair-form"))).includes("Enter a whole number from 1 to 65535.") && (await ask.getAttribute("aria-invalid")) === "true");
const again = page.waitForResponse((r) => r.url().endsWith("/test"));
await ask.fill("443");
await ask.press("Enter");
const sent = (await again).request().postDataJSON();
check("a stated port becomes a traffic path of one step in the workload, and the design is tested again", sent.workload.journeys.some((j) => j.port === 443 && j.path.length === 2 && j.name === "App cluster to Amazon EC2"), JSON.stringify(sent.workload.journeys));
await button.filter({ hasText: "Test again" }).waitFor();
await page.waitForTimeout(400);
check("and the question is gone", (await ask.count()) === 0, await text(results));
if ((await unknown.getAttribute("data-open")) !== "true") await unknown.locator(".test-row-head").click();
await unknown.getByTestId("more-about").locator("> summary").click();
check("the row says where the port comes from now", /Port\s+443, from the traffic path App cluster to Amazon EC2/.test(await text(unknown)), await text(unknown));

// ---- paths and described traffic --------------------------------------------------------------------------
const load = await trafficAndLoad(page);
check("one line says what the fold gives", (await text(load)).includes("Which ways a request takes, what each service has to carry, and how long an answer takes."));
const follow = page.getByTestId("test-paths").getByRole("button", { name: /^Follow / }).first();
await follow.click();
check("Follow plays a path on the canvas, and the arrows show traffic instead of answers", (await page.getByTestId("traffic-player").count()) === 1 && (await page.locator(".tested-chip").count()) === 0);
await page.getByLabel("Close traffic playback").click();
check("closing it brings the answers back", (await page.locator(".tested-chip").count()) === arrows);

await page.getByTestId("open-flow-trace").click();
check("Check one path opens beside the drawing, ready to type", await page.getByTestId("flow-start").evaluate((e) => document.activeElement === e) && (await page.locator(".tested-chip").count()) === arrows);
await page.getByLabel("Close check one path").click();
await page.waitForFunction(() => document.activeElement?.getAttribute("data-testid") === "open-flow-trace", null, { timeout: 2000 }).catch(() => {}); // the focus moves after the panel is gone
check("closing it goes back to the results and to the button", (await headline.count()) === 1 && await page.getByTestId("open-flow-trace").evaluate((e) => document.activeElement === e));

// ---- after an edit ------------------------------------------------------------------------------------------
await mode(page, "design");
await select(page, "aws_db_instance.db");
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
check("after an edit the drawing says that the answers are old", (await text(page.getByTestId("results-stale"))) === "Design changed. Test again.");
let go;
const gate = new Promise((resolve) => { go = resolve; });
await page.route("**/test", async (route) => { await gate; await route.continue(); }, { times: 1 });
await mode(page, "simulate");
check("the step tests the changed design by itself, and shows nothing of the old one meanwhile", (await text(results)) === "Testing…" && (await page.locator(".tested-chip").count()) === 0, await text(results));
go();
await headline.waitFor();
check("then the answers are for the changed design", !(await text(page.getByTestId("test-connections"))).includes("Database (Multi-AZ)") && (await page.locator(".tested-chip").count()) > 0, await text(results));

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
await trafficAndLoad(page);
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
  if ((await text(chip)) === "No traffic") { // its words stand in a list of their own, and nothing opens
    const said = page.getByTestId(`not-traffic-${id}`);
    const inView = await said.evaluate((e) => { const p = e.closest(".test-results").getBoundingClientRect(), r = e.getBoundingClientRect(); return r.top >= p.top - 1 && r.bottom <= p.bottom + 1; });
    names.push([await text(page.getByTestId("test-not-traffic")), inView && await said.getAttribute("data-picked") === "true"]); // the reason is said once, above the arrows it is about
    continue;
  }
  const opened = await page.locator('.test-row[data-open="true"]').evaluateAll((all) => all.map((e) => e.dataset.testid).join());
  if (id.startsWith("depends_on:")) silent.push([id, opened]);
  else if (opened !== `connection-${id}`) wrong.push(`${id} opened ${opened}`);
}
check("a click on an arrow's words opens that arrow's answer, whatever runs across them", wrong.length === 0, wrong.join("; "));
check("a DNS name only leads to its load balancer, and a click on that arrow shows so", names.length === 1 && names.every(([said, inView]) => inView && said.includes("The name leads to ") && !/works|deliver/i.test(said)), JSON.stringify(names));
check("an arrow the server gave no answer for says so, and opens no answer of its own", silent.length > 0 && (await page.locator('.tested-chip[data-edge^="depends_on:"]').allInnerTexts()).every((t) => t.trim() === "Not checked") && silent.every(([id, opened]) => opened !== `connection-${id}`), JSON.stringify(silent));

// ---- the More menu, by keyboard ----------------------------------------------------------------------------------
await mode(page, "design");
await page.getByTestId("more-tools").focus();
await page.keyboard.press("Enter");
const focused = () => page.evaluate(() => document.activeElement.textContent.trim());
const first = await focused();
await page.keyboard.press("ArrowDown");
const second = await focused();
await page.keyboard.press("Escape");
check("the menu opens on its first tool, arrow keys move, and Escape goes back to the button", first === "Traffic and limits" && second === "View JSON" && (await page.getByRole("menu").count()) === 0 && (await focused()).startsWith("More"), `${first} ${second}`);
for (const width of [900, 1280]) {
  await page.setViewportSize({ width, height: 800 });
  await page.getByTestId("more-tools").click();
  check(`the menu is inside the window at ${width}`, await page.getByRole("menu").evaluate((e) => { const r = e.getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth; }));
  await page.keyboard.press("Escape");
}
await close();
done("36-test-design");
