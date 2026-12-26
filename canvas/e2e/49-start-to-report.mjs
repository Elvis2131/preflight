// The acceptance of the whole, in two halves, with a real mouse and a real keyboard and nothing that only a test can do.
//
// First: somebody who has never seen Preflight goes from opening the app to "Everything works" for a load balancer, a
// server and a database in two zones. They follow the line above the drawing, search with everyday words and take what
// stands first. They type no address range, no zone, no port and no rule. Then they go on: they lose a zone, duplicate the
// server into the other one, reach a bucket privately, repair something they took away, and read the report.
//
// Second: the design that somebody really drew, with its faults. Test names them in plain words, and the buttons it offers,
// nothing else, end with an answer for every connection.
//
// It counts what a person would have to do. The seconds of the run are those of a machine; the seconds of a person are an
// estimate from the keystroke-level model (Card, Moran and Newell), and are printed as one.
import { chromium } from "playwright-core";
import { fileURLToPath } from "node:url";
import { API, UI, check, done } from "./lib.mjs";

const [width, height] = (process.env.E2E_SIZE ?? "1440x900").split("x").map(Number), theme = process.env.E2E_THEME === "dark" ? "dark" : "light";
const browser = await chromium.launch();
const context = await browser.newContext({ viewport: { width, height }, colorScheme: theme });
const page = await context.newPage();
page.on("pageerror", (e) => check("no uncaught page error", false, e.message));
let shots = 0;
const shot = async (name) => { if (process.env.E2E_SHOTS) { await page.waitForTimeout(450); await page.screenshot({ path: `${process.env.E2E_SHOTS}/${String(++shots).padStart(2, "0")}-${name}-${width}x${height}-${theme}.png` }); } };

// ---- a pair of hands that counts ----------------------------------------------------------------------------------------------
const THINK = 1.35, POINT = 1.1, BUTTON = 0.1, KEY = 0.28, MOVE = 0.4; // seconds
const count = { presses: 0, drags: 0, words: [], person: 0, from: Date.now() };
const mark = () => { const { presses, drags, words, person, from } = count; return { presses, drags, keys: words.join("").length, person: Math.round(person), machine: Math.round((Date.now() - from) / 1000) }; };
const says = (m) => `${m.presses} presses, ${m.drags} drags, ${m.keys} letters typed; ${m.machine} s for the machine, about ${m.person} s for a person (estimate)`;
const press = async (what) => { count.presses++; count.person += THINK + POINT + 2 * BUTTON; await what.click(); };
const type = async (words) => { count.words.push(words); count.person += THINK + 2 * MOVE + words.length * KEY; await page.keyboard.type(words); };
const keys = async (chord) => { count.presses++; count.person += THINK + 2 * MOVE + 2 * KEY; await page.keyboard.press(chord); };
const drag = async (from, to, during) => {
  count.drags++;
  count.person += THINK + 2 * POINT + 2 * BUTTON;
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + 1, from.y + 2); // a hand starts slowly: the way up to the first move is not part of a drag
  await page.mouse.move(from.x + (to.x - from.x) / 4, from.y + (to.y - from.y) / 4, { steps: 4 });
  await page.mouse.move(to.x, to.y, { steps: 10 });
  await page.waitForTimeout(150);
  await during?.();
  await page.mouse.up();
  await page.waitForTimeout(700);
};

// ---- what is on the screen ----------------------------------------------------------------------------------------------------
const text = async (what) => (await what.innerText()).replace(/\s+/g, " ").trim();
const hint = page.getByTestId("next-step"), offer = page.getByTestId("undo-offer"), panel = page.getByTestId("test-results"), headline = page.getByTestId("test-headline"), lab = page.getByTestId("failure-lab");
const rows = page.getByTestId("test-to-fix").locator("> li"), settings = page.locator(".inspector-panel"), dialog = page.getByRole("dialog");
const card = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const step = async (name) => { await press(page.getByRole("button", { name, exact: true })); await page.waitForTimeout(500); };
const middle = async (...ids) => {
  const all = await Promise.all(ids.map((id) => card(id).boundingBox()));
  const at = (from, size) => all.reduce((sum, b) => sum + b[from] + b[size] / 2, 0) / all.length;
  return { x: at("x", "width"), y: at("y", "height") };
};
const parts = () => page.locator('.react-flow__node:not([data-id^="traffic-display:"])').evaluateAll((all) => all.map((n) => n.dataset.id));
const search = page.getByLabel("Search AWS services");
// Searches with the words somebody would use, and drags what stands first to where it belongs.
const add = async (words, to, during) => {
  const before = await parts();
  if (!await search.evaluate((el) => el === document.activeElement)) await press(search); // a new project starts there
  if (await search.inputValue()) await page.keyboard.press("ControlOrMeta+a");
  await type(words);
  const first = await page.locator(".library-service").first().boundingBox();
  await drag({ x: first.x + 40, y: first.y + first.height / 2 }, await to(), async () => {
    if (await page.locator(".drop-hint").count()) check("the line about the last step lies over nothing while a part is dragged onto a box", await offer.evaluate((el) => getComputedStyle(el).visibility) === "hidden");
    await during?.();
  });
  return (await parts()).find((id) => !before.includes(id));
};
// From a dot of the one to anywhere on the other. An arrow that works is drawn without a question.
const arrow = async (from, to) => {
  const before = await page.locator(".react-flow__edge").count();
  await card(from).hover();
  const dot = await card(from).locator(".react-flow__handle.source").first().boundingBox();
  await drag({ x: dot.x + dot.width / 2, y: dot.y + dot.height / 2 }, await middle(to));
  await page.locator(".react-flow__edge:not([data-id=connection-preview])").nth(before).waitFor({ state: "attached" });
  check("an arrow that works is drawn without a question", await dialog.count() === 0);
};
const test = async (button) => {
  const answered = page.waitForResponse((r) => r.url().endsWith("/test"));
  await press(button);
  await answered;
  await page.locator(".toolbar-test-action", { hasText: "Test again" }).waitFor();
  await headline.waitFor();
};
const TEST = page.locator(".toolbar-test-action");
const works = async () => (await text(headline)) === "Everything works";
const saved = async () => {
  await page.waitForTimeout(200); // what was just done is not "Saving…" yet
  await page.locator('[data-testid="save-state"][data-state="saved"]').waitFor();
  const id = decodeURIComponent(page.url().split("#/project/")[1]);
  return (await (await fetch(`${API}/projects/${id}`)).json()).content;
};
// The zones a service is in, as the design says it.
const zones = ({ canvas: { nodes, edges } }, id) => {
  const found = new Set(), visit = (at) => edges.forEach((e) => { if (e.type === "contained_in" && e.from === at && !found.has(e.to)) { found.add(e.to); visit(e.to); } });
  visit(id);
  return [...new Set(nodes.flatMap((n) => found.has(n.id) && n.availability_zone ? [n.availability_zone] : []))].sort().join();
};
const inSight = () => page.locator(".network-box, .service-node, .part-card").evaluateAll((all) => { const s = document.querySelector(".canvas-stage").getBoundingClientRect(); return all.every((e) => { const b = e.getBoundingClientRect(); return b.left >= s.left - 1 && b.right <= s.right + 1 && b.top >= s.top - 1 && b.bottom <= s.bottom + 1; }); });

// ==== somebody who has never seen Preflight =====================================================================================
await page.route("**/projects", (route) => route.request().method() === "GET" ? route.fulfill({ contentType: "application/json", body: "[]" }) : route.continue());
await page.goto(UI);
count.from = Date.now();
await page.getByRole("heading", { name: "New project" }).waitFor();
await shot("open");
await type("Corner shop"); // the name has the keyboard already
await press(page.getByLabel("Region", { exact: true }));
await page.getByLabel("Region", { exact: true }).selectOption("eu-west-1");
await shot("new-project");
await press(page.getByRole("button", { name: "Create project" }));
await card("private-b").waitFor();
await page.waitForTimeout(700);
await shot("network");
check("the network is there: a VPC with a public and a private subnet in two zones, all of it in sight", (await parts()).length === 5 && await inSight(), (await parts()).join());
check("the first word can be typed at once", await search.evaluate((el) => el === document.activeElement));
check("and one line says what to do first", (await text(hint)) === "Drop a load balancer on the public subnets, Public A and Public B.", await text(hint));

const balancer = await add("load balancer", () => middle("public-a", "public-b"), () => shot("drop"));
await shot("load-balancer");
check("a load balancer that is let go between the two is in both, with its security group, and the line that says so has Undo", /^Elastic Load Balancing is in Public A and Public B and uses "Load balancer group"\. Undo/.test(await text(offer)), await text(offer));
check("the next line says what comes behind it", (await text(hint)) === "Drop the service that Elastic Load Balancing sends data to.", await text(hint));
const server = await add("server", () => middle("private-a"));
await shot("server");
const store = await add("database", () => middle("private-a", "private-b"));
await shot("database");
await page.waitForTimeout(400);
check("the boxes made room for all of it, and the whole drawing is still in sight", await inSight());
check("the line says how to join them", (await text(hint)) === "Drag from a dot on one service to another to draw an arrow.", await text(hint));
await press(settings.getByLabel("Close service settings"));
await page.waitForTimeout(500);
const dots = () => page.locator(".service-node .arrow-dot, .react-flow__node:has(.service-node) .arrow-dot").evaluateAll((all) => all.filter((d) => getComputedStyle(d).opacity === "1" && !d.closest(".react-flow__node").matches(":hover")).length);
check("and each service shows the dot it means, one on each", await dots() === 3, String(await dots()));
await arrow(balancer, server);
await page.waitForTimeout(300);
check("which goes when the first arrow is there", await dots() === 0, String(await dots()));
await arrow(server, store);
await shot("arrows");
check("and then that it can be tested", (await text(hint)) === "Press Test design to see whether it works.", await text(hint));
await test(TEST);
await shot("works");
const first = mark();
console.log(`  opening the app to "Everything works": ${says(first)}`);
check("the first test says that everything works", await works() && await rows.count() === 0, await text(panel));
check("within three minutes, for the machine and by the estimate for a person", first.machine < 180 && first.person < 180, says(first));
check("with a name and three everyday words, and nothing else typed", count.words.join("|") === "Corner shop|load balancer|server|database", count.words.join("|"));
let content = await saved();
check("the load balancer and the database are in both zones", zones(content, balancer) === "eu-west-1a,eu-west-1b" && zones(content, store) === "eu-west-1a,eu-west-1b", `${zones(content, balancer)} / ${zones(content, store)}`);

// ---- what happens when a zone is lost, and a second server against it ----------------------------------------------------------
await press(panel.getByTestId("see-what-breaks"));
await lab.waitFor();
await shot("what-breaks");
const lose = async () => {
  const main = lab.getByTestId("failures").getByRole("button", { name: "Lose zone eu-west-1a", exact: true });
  await press(main);
  await lab.locator('.failure-list button[aria-pressed="true"]', { hasText: "Lose zone eu-west-1a" }).waitFor();
  return text(lab.getByTestId("failure-answer"));
};
const alone = await lose();
await shot("zone-lost");
check("with one server, losing its zone stops everything, in one sentence", alone === "Lose zone eu-west-1a Everything stops No connection is left.", alone);
await step("1 Draw");
await press(card(server));
await keys("ControlOrMeta+d");
await offer.getByRole("button", { name: "Also copy its 2 connections" }).waitFor();
await shot("duplicate");
const second = (await parts()).find((id) => ![balancer, server, store].includes(id) && id.startsWith(server.replace(/\d+$/, "")));
check("the copy has the next name, lies clear of the first one and has the outline", (await text(card(second))).includes("Amazon EC2 2") && await page.locator(".react-flow__node.selected").evaluateAll((all) => all.map((n) => n.dataset.id).join()) === second, await text(card(second)));
await press(offer.getByRole("button", { name: "Also copy its 2 connections" }));
await press(settings.getByLabel("Close service settings"));
await press(page.locator(".react-flow__controls-fitview"));
await page.waitForTimeout(500);
{
  const at = await card(second).boundingBox(), zone = await card("private-b").boundingBox(), beside = await card(server).boundingBox();
  await drag({ x: at.x + 60, y: at.y + 14 }, { x: zone.x + (zone.width - at.width) / 2 + 60, y: beside.y + 18 }, async () => {
    check("on its way it is level with the first one, and the box says where it goes", (await page.locator(".drop-hint").allInnerTexts()).join() === "Into Private B" && await page.locator('[data-testid="snap-lines"]').count() === 1, (await page.locator(".drop-hint").allInnerTexts()).join());
    await shot("drag-with-lines");
  });
}
const [one, two] = [await card(server).boundingBox(), await card(second).boundingBox()];
check("and lies exactly level with it", Math.abs(one.y - two.y) < 0.6, `${one.y} ${two.y}`);
content = await saved();
check("the servers are in one zone each", zones(content, server) === "eu-west-1a" && zones(content, second) === "eu-west-1b", `${zones(content, server)} ${zones(content, second)}`);
await test(TEST);
check("it still works", await works(), await text(panel));
await press(panel.getByTestId("see-what-breaks"));
await lab.waitFor();
const together = await lose();
await shot("zone-lost-with-two");
check("now a part goes on without that zone", /^Lose zone eu-west-1a Part of the design stops .*Elastic Load Balancing → Amazon EC2 2.* still work/.test(together), together);
const twice = mark();
console.log(`  and to a server in each zone, tested: ${says(twice)}`);
check("all of it still within three minutes", twice.machine < 180 && twice.person < 180, says(twice));

// ---- a bucket, reached privately ------------------------------------------------------------------------------------------------
await step("1 Draw");
const bucket = await add("bucket", async () => { const v = await card("vpc").boundingBox(), stage = await page.locator(".canvas-stage").boundingBox(); return { x: Math.min(v.x + v.width + 90, stage.x + stage.width - 60), y: v.y + 60 }; });
await press(settings.getByLabel("Close service settings"));
await press(page.locator(".react-flow__controls-fitview"));
await page.waitForTimeout(500);
await arrow(second, bucket);
await press(search);
await page.keyboard.press("ControlOrMeta+a");
await type("endpoint");
await page.keyboard.press("Tab");
await press(page.locator('.library-service[data-service="aws_vpc_endpoint"]').first());
if (await dialog.count() === 0) await page.locator('.library-service[data-service="aws_vpc_endpoint"]').first().press("Enter");
await dialog.locator("input[type=radio]:checked").first().waitFor();
await shot("endpoint-question");
check("a VPC endpoint is one question, with the service of the design chosen", (await dialog.locator("input[type=radio]:checked").count()) >= 1 && await dialog.getByRole("textbox", { name: /address|port|rule/i }).count() === 0, await text(dialog));
await press(dialog.locator(".primary-action"));
await dialog.waitFor({ state: "detached" });
await page.waitForTimeout(700);
await shot("endpoint");
check("one line says what came with it", /^VPC endpoint for S3 added to VPC\./.test(await text(offer)), await text(offer));
await test(TEST);
await shot("endpoint-tested");
check("and the call to the bucket works", await works() && (await text(panel)).includes("Amazon EC2 2 → Amazon S3 Works"), await text(panel));

// ---- something taken away, and put right ------------------------------------------------------------------------------------------
await step("1 Draw");
await press(card(store));
await press(settings.getByTestId("configuration-security_groups").getByRole("button", { name: /^Unassign / }).first());
await test(TEST);
await shot("one-thing-to-fix");
check("a database without its security group is one thing to fix, in plain words", (await text(headline)) === "1 thing to fix" && await rows.count() === 1, await text(panel));
await test(rows.first().locator("> .button-row > button").first());
await shot("repaired");
check("one press puts it right and tests again, and Undo is there", await works() && await offer.getByRole("button", { name: "Undo" }).isVisible(), await text(panel));

// ---- a copy of a subnet gets what it needs from the server ----------------------------------------------------------------------------
await step("1 Draw");
{ const box = await card("private-a").boundingBox(); count.presses++; await page.mouse.click(box.x + 60, box.y + 12); }
await keys("ControlOrMeta+d");
await page.waitForFunction(() => /It gets 10\./.test(document.querySelector('[data-testid="undo-offer"]')?.textContent ?? ""));
await shot("subnet-copied");
content = await saved();
const ranges = content.canvas.nodes.flatMap((n) => n.service_id === "aws_subnet" ? [n.cidr_block] : []);
check("a copied subnet has a range of its own and a zone of the region, without anybody typing them", ranges.length === 5 && new Set(ranges).size === 5 && content.canvas.nodes.every((n) => n.service_id !== "aws_subnet" || /^eu-west-1[abc]$/.test(n.availability_zone)), JSON.stringify(content.canvas.nodes.filter((n) => n.service_id === "aws_subnet")));
await press(offer.getByRole("button", { name: "Undo" }));

// ---- nothing is offered twice --------------------------------------------------------------------------------------------------------
const labels = async (within) => (await within.locator("button:visible, a:visible, [role=menuitem]:visible, [role=menuitemcheckbox]:visible").allInnerTexts()).map((t) => t.replace(/\s+/g, " ").trim()).filter(Boolean);
if (await settings.count()) await press(settings.getByLabel("Close service settings"));
const bar = [...await labels(page.locator(".workspace-header")), ...await labels(page.locator(".canvas-toolbar"))];
await press(page.getByTestId("project-menu"));
await shot("project-menu");
const project = await labels(page.getByRole("menu"));
await page.keyboard.press("Escape");
await press(page.getByTestId("more-tools"));
await shot("more-menu");
const more = await labels(page.getByRole("menu"));
await page.keyboard.press("Escape");
const all = [...bar, ...project, ...more];
check("the bar, the menu of the project and More never offer the same thing twice", project.length > 4 && more.length > 2 && new Set(all).size === all.length, all.join(" | "));

// ---- the report ----------------------------------------------------------------------------------------------------------------------------
await press(page.getByTestId("project-menu"));
await press(page.getByTestId("project-details"));
await dialog.waitFor();
await press(dialog.getByLabel(/^Description/));
await type("Sells things from the corner shop.");
await press(dialog.getByRole("button", { name: "Save", exact: true }));
await dialog.waitFor({ state: "detached" });
await test(TEST);
await step("4 Cost and compliance");
await page.locator(".analyze-page h2, .analyze-page h3").first().waitFor();
await shot("cost");
await step("5 Report");
const report = page.locator(".report-view");
await report.getByText("Sells things from the corner shop.").waitFor();
await shot("report");
check("the report says what the design is for, below the name of the project", (await text(report)).includes("Sells things from the corner shop.") && (await text(page.getByTestId("project-menu"))).startsWith("Corner shop"), (await text(report)).slice(0, 300));

// ==== the design that somebody really drew ===============================================================================================
Object.assign(count, { presses: 0, drags: 0, words: [], person: 0, from: Date.now() });
await press(page.getByTestId("project-menu"));
await press(page.getByTestId("open-design"));
await dialog.waitFor();
const chosen = dialog.getByLabel("File");
await chosen.setInputFiles({ name: "notes.json", mimeType: "application/json", buffer: Buffer.from("{ not a design") });
await dialog.getByRole("alert").waitFor();
check("a file that is not a design says why, and its text is there to correct", await dialog.getByLabel("Text").inputValue() === "{ not a design" && await dialog.getByRole("button", { name: "Open", exact: true }).isEnabled(), await text(dialog));
await chosen.setInputFiles(fileURLToPath(new URL("../../server/testdata/first-design.json", import.meta.url)));
await dialog.waitFor({ state: "detached", timeout: 10_000 }); // choosing the file is enough
await card("network_boundary-3").waitFor();
await page.waitForTimeout(700);
await shot("second-opened");
await test(TEST);
await shot("second-faults");
const faults = (await rows.locator(".fix-title").allInnerTexts()).map((t) => t.trim());
for (const [what, words] of [["the ranges of the subnets", "4 subnets have address ranges AWS would refuse"], ["the NAT gateway that leads to itself", 'The NAT gateway "Internet Access" has no way to the internet'], ["the rules of the network ACLs", 'The network ACL "Private" has a rule AWS would not take']])
  check(`Test names ${what}`, faults.some((t) => t.includes(words)), faults.join(" | "));
check("in plain words, without an id or a word of the program", !/network_boundary-|config-\d|compute-\d|connection-\d|not_assessable|must_fix|ingress|egress/.test(await text(panel)), await text(panel));
let pressed = 0;
while (await rows.count() > 0 && pressed < 12) { await test(rows.first().locator("> .button-row > button").first()); pressed++; if (pressed === 1) await shot("second-one-fixed"); }
await shot("second-works");
const answers = (await page.locator(".tested-chip").allInnerTexts()).map((t) => t.trim()), arrows = await page.locator('.react-flow__edge').count();
check("the buttons that are offered, and nothing else, end with an answer for every connection", await works() && answers.length === 2 && answers.every((a) => a === "Works") && arrows >= 2, `${pressed} repairs, ${answers.join()}, ${await text(headline)}`);
const again = mark();
console.log(`  the drawing with faults, to "Everything works": ${says(again)}, ${pressed} of them repairs`);
check("without typing anything, within three minutes", again.keys === 0 && again.machine < 180 && again.person < 180, says(again));
await step("1 Draw");
await shot("second-drawing");
check("and the drawing is shown whole", await inSight());

await browser.close();
done("49-start-to-report");
