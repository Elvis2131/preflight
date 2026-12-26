// Drawing a design by hand, as somebody does it for the first time: the view stays where they put it, what they drop is
// in sight and is what the settings are about, cards and subnets come to lie in line, and looking at a card changes nothing.
import { open, check, done, breakIt, drop, connect, fit, mode, openWorkload, testDesign } from "./lib.mjs";

const { page, close } = await open();
await page.setViewportSize({ width: 1440, height: 900 });
await page.waitForTimeout(300);
const card = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const box = (id) => card(id).boundingBox();
const settings = page.locator(".inspector-panel");
const closeSettings = async () => { await settings.getByRole("button", { name: "Close service settings" }).click(); await page.waitForTimeout(500); };
const view = () => page.locator(".react-flow__viewport").evaluate((v) => { const { a, e, f } = new DOMMatrix(getComputedStyle(v).transform); return [a, e, f].map((n) => Math.round(n * 100) / 100); });
const near = (a, b, by = 1.5) => Math.abs(a - b) <= by;
const marked = () => page.locator(".react-flow__node.selected").evaluateAll((all) => all.map((n) => n.getAttribute("data-id")).join());
const stage = await page.locator(".canvas-stage").boundingBox();
// What can be seen of the drawing: under the hint and above the count line.
const inSight = async (id) => {
  const pane = await page.locator(".canvas-stage").boundingBox(), line = await page.locator(".toolbar-context-row").boundingBox(), at = await box(id);
  return at.x >= pane.x && at.x + at.width <= pane.x + pane.width && at.y >= pane.y + 40 && at.y + at.height <= line.y;
};
const nameIt = async (name) => { await settings.getByLabel("Name", { exact: true }).first().fill(name); };

// ---- cards that are let go almost level --------------------------------------------------------------------------------------
// The mouse holds a new card at the middle of its first line: this far from its corner.
const HELD = [110, 26];
const one = await drop(page, "queue/stream", "aws_sqs_queue", 60 + HELD[0], 120 + HELD[1]), two = await drop(page, "queue/stream", "aws_sqs_queue", 340 + HELD[0], 128 + HELD[1]), three = await drop(page, "queue/stream", "aws_sqs_queue", 67 + HELD[0], 300 + HELD[1]);
const [p1, p2, p3] = [await box(one), await box(two), await box(three)];
check("a card that is let go eight pixels off its neighbour lies level with it", near(p2.y, p1.y) && p2.x > p1.x + p1.width, JSON.stringify([p1, p2]));
check("and one under it right under it", near(p3.x, p1.x) && p3.y > p1.y + p1.height, JSON.stringify([p1, p3]));
for (const id of [one, two, three]) { await card(id).dispatchEvent("click"); await settings.getByRole("button", { name: "Delete this service" }).click(); }
await page.waitForTimeout(500);

// ---- subnets that are let go almost in line --------------------------------------------------------------------------------
const vpc = await drop(page, "network_boundary", "aws_vpc", 50, 84);
const title = async () => (await card(vpc).locator(".network-box-title").allInnerTexts()).join(" ").trim();
check("the kind of a box is said once, with its range", await title() === "VPC 10.0.0.0/16", await title());
const a = await drop(page, "network_boundary", "aws_subnet", 70, 144);
await nameIt("Public A");
const first = await box(a);
const b = await drop(page, "network_boundary", "aws_subnet", 340, 139); // ten pixels from the first one, and five higher
await nameIt("Public B");
const c = await drop(page, "network_boundary", "aws_subnet", 78, 346);
await nameIt("App A");
await page.waitForTimeout(400);
const [pa, pb, pc] = [await box(a), await box(b), await box(c)];
check("a subnet that is let go beside another one leaves it where it is", near(pa.x, first.x) && near(pa.y, first.y), JSON.stringify([first, pa]));
check("and comes to lie in line with it", near(pb.y, pa.y) && near(pb.x - pa.x - pa.width, 24), JSON.stringify([pa, pb]));
check("one under it as well", near(pc.x, pa.x) && near(pc.y - pa.y - pa.height, 24), JSON.stringify([pa, pc]));

// ---- what was dropped is what the settings are about -------------------------------------------------------------------------
const at = await box(c);
const app = await drop(page, "compute", "aws_instance", at.x - stage.x + 50 + HELD[0], at.y - stage.y + 50 + HELD[1]); // its right edge sticks out a little
check("what was dropped last has the outline", await marked() === app, `${await marked()} and not ${app}`);
const [inC, lies] = [await box(c), await box(app)];
check("a card that sticks out a little comes in, and the subnet keeps its size", near(inC.width, at.width) && lies.x + lies.width < inC.x + inC.width, JSON.stringify([at, inC, lies]));

// ---- looking at a card moves nothing ---------------------------------------------------------------------------------------
await nameIt("Shop app");
await closeSettings();
await page.locator(".react-flow__pane").click({ position: { x: 6, y: 300 } });
await page.waitForTimeout(300);
const quiet = await box(app), words = await card(app).locator("text=Shop app").boundingBox();
await page.mouse.click(quiet.x + 20, quiet.y + 14);
await page.waitForTimeout(600);
const zoomed = async () => (await view())[0];
const [loud, wordsNow] = [await box(app), await card(app).locator("text=Shop app").boundingBox()];
check("a card is as large with the outline as without it", near(loud.height, quiet.height, 0.4) && near(loud.width, quiet.width, 0.4), JSON.stringify([quiet, loud]));
check("and its words do not move in it", near(wordsNow.y - loud.y, words.y - quiet.y, 0.4) && near(wordsNow.x - loud.x, words.x - quiet.x, 0.4), JSON.stringify([words, wordsNow]));

// ---- a card on its way says what it said before ------------------------------------------------------------------------------
await closeSettings();
const from = await box(app), said = await card(app).innerText();
await page.mouse.move(from.x + 14, from.y + 12);
await page.mouse.down();
await page.mouse.move(from.x + 60, from.y - 40, { steps: 5 });
const target = await box(b);
await page.mouse.move(target.x + 40, target.y + 70, { steps: 10 });
const onTheWay = await box(app);
check("a card on its way says nothing about a place it is leaving", await card(app).innerText() === said && near(onTheWay.height, from.height, 0.4), JSON.stringify([said, await card(app).innerText()]));
await page.mouse.up();
await page.waitForTimeout(400);

// ---- the view belongs to the person who zooms ----------------------------------------------------------------------------------
const spot = await box(app);
await page.mouse.move(spot.x + 60, spot.y + 20);
for (let i = 0; i < 5; i++) { await page.mouse.wheel(0, -80); await page.waitForTimeout(60); }
await page.waitForTimeout(400);
const mine = await view();
check("the wheel zooms in", mine[0] > 1.05, mine.join());
const close1 = await box(app);
await page.mouse.click(close1.x + 30, close1.y + 14);
await page.waitForTimeout(700);
check("opening the settings of a service keeps the zoom", await zoomed() === mine[0], `${mine} -> ${await view()}`);
check("and the service is still in sight", await inSight(app), JSON.stringify(await box(app)));
const held = await view();
await closeSettings();
check("closing them moves nothing", (await view()).join() === held.join(), `${held} -> ${await view()}`);
await fit(page);
check("Show the whole design takes it back", await zoomed() <= 1 && await inSight(vpc), `${await view()}`);

// ---- what has to go aside is still in sight --------------------------------------------------------------------------------------
// The settings are open already, so no panel opens that would move the view.
await card(app).dispatchEvent("click");
await page.waitForTimeout(500);
await fit(page);
const pane = await page.locator(".canvas-stage").boundingBox();
const dropAt = async (type, service, x, y) => { const id = await drop(page, type, service, x - pane.x, y - pane.y); await page.waitForTimeout(700); return id; };
const sub = await box(a);
const files = await dropAt("object_store", "aws_s3_bucket", sub.x + 20, sub.y + 20);
check("a bucket that is dropped on a subnet goes beside the VPC, where it can be seen", await inSight(files), JSON.stringify(await box(files)));
const edge = await box(vpc);
const dns = await dropAt("dns", "aws_route53_record", Math.max(pane.x + 4, edge.x - 120), edge.y + edge.height / 2);
check("and so can a service that makes room for the VPC", await inSight(dns), JSON.stringify([edge, await box(dns)]));
await page.mouse.move(edge.x + 60, edge.y + 60);
for (let i = 0; i < 4; i++) { await page.mouse.wheel(0, -80); await page.waitForTimeout(60); }
await page.waitForTimeout(400);
const close2 = (await view())[0];
const low = await dropAt("queue/stream", "aws_sqs_queue", pane.x + pane.width - 30, pane.y + 300);
check("in somebody's own view as well, and the zoom stays", await inSight(low) && (await view())[0] === close2, JSON.stringify([close2, await view(), await box(low)]));

// ---- without a mouse -------------------------------------------------------------------------------------------------------------
const take = async (search, service) => {
  await page.getByTestId("library-search").fill(search);
  await page.locator(`[data-service="${service}"]`).focus();
  await page.keyboard.press("Enter");
  await page.waitForTimeout(700);
  return marked();
};
const put = async () => (await page.getByTestId("undo-offer").innerText()).split("\n")[0].trim();
const isIn = async (part, whole) => { const [p, w] = [await box(part), await box(whole)]; return p.x > w.x && p.y > w.y && p.x + p.width < w.x + w.width && p.y + p.height < w.y + w.height; };
await card(vpc).focus();
await page.keyboard.press("Enter");
await page.waitForTimeout(400);
const appB = await take("subnet", "aws_subnet");
check("with a VPC selected, Enter puts a subnet in it", await put() === "Subnet gets 10.0.3.0/24 in eu-west-1b." && await isIn(appB, vpc), await put());
await nameIt("App B");
const second = await take("ec2", "aws_instance");
check("with a subnet selected, Enter puts a service in it", await put() === "Amazon EC2 is now in App B." && await inSight(second), await put());
const data = await take("subnet", "aws_subnet");
check("a subnet after a service goes into the same VPC", await put() === "Subnet gets 10.0.4.0/24 in eu-west-1a." && data !== appB && await isIn(data, vpc), await put());
const [fresh, subnets] = [await box(data), await Promise.all([a, b, c, appB].map(box))];
check("and stands in line with the subnets there", subnets.some((o) => near(o.y, fresh.y)) || subnets.some((o) => near(o.x, fresh.x)), JSON.stringify([fresh, subnets]));

// ---- the edges of buttons and messages ---------------------------------------------------------------------------------------------
const remove = settings.getByRole("button", { name: "Delete this service" });
const gap = await remove.evaluate((el) => {
  const row = el.parentElement, at = el.getBoundingClientRect(), copy = row.querySelector("button").getBoundingClientRect();
  return { above: at.top - row.previousElementSibling.getBoundingClientRect().bottom, beside: at.left - copy.right, level: at.top - copy.top };
});
check("the button that deletes stands clear of what is above it, and in line with Duplicate", gap.above >= 8 && gap.beside >= 8 && Math.abs(gap.level) < 1, JSON.stringify(gap));
await closeSettings();
await fit(page); // the view was somebody's own since the wheel
await connect(page, app, second);
const drawer = await openWorkload(page, "traffic"), capacity = drawer.getByTestId(`capacity-${app}`).getByRole("textbox");
await capacity.fill("0");
await mode(page, "failure_lab");
const lab = page.getByTestId("failure-lab"), before = await box(app);
await lab.getByRole("button", { name: "Shop app stops", exact: true }).click();
const way = lab.getByRole("button", { name: "Open Traffic and limits", exact: true });
await way.waitFor();
const [panel, below] = [await lab.boundingBox(), await page.locator(".canvas-stage").boundingBox()];
check("what the server refuses is said beside the drawing, which it does not cover", panel.x - below.x - below.width >= 8 && /Shop app/.test(await lab.innerText()) && /greater than 0/.test(await lab.innerText()), `${JSON.stringify([panel, below])} ${await lab.innerText()}`);
await way.click();
await capacity.waitFor();
check("and the button leads to the field that was refused", await capacity.inputValue() === "0");
await capacity.fill("");
await page.getByLabel("Close traffic and limits").click();
await mode(page, "failure_lab");
await card(app).dispatchEvent("click");
const alive = await box(app), scale = await zoomed();
await breakIt(page, "Shop app stops");
await card(app).locator(".node-sim-state").waitFor();
await page.waitForTimeout(500);
const stopped = await box(app), scaleNow = await zoomed();
check("a service that failed is as large as before", near(stopped.height / scaleNow, alive.height / scale, 0.5), JSON.stringify([before, alive, stopped]));

// ---- back in Draw, one part has the outline, and Delete takes only that one ------------------------------------------------------
await mode(page, "design");
check("after a fault, only the service that failed has the outline", await marked() === app && await settings.count() === 1, await marked());
await testDesign(page);
const row = page.locator(".test-row").first();
const more = async (button) => {
  if (await row.getAttribute("data-open") !== "true") await row.locator(".test-row-head").click();
  if (await row.getByTestId("more-about").getAttribute("open") === null) await row.getByText("More about this", { exact: true }).click();
  await row.getByRole("button", { name: button, exact: true }).click();
};
await more("Settings of Amazon EC2");
await page.waitForTimeout(400);
check("the settings that a result opens are those of the service with the outline", await marked() === second && await settings.getByLabel("Name", { exact: true }).first().inputValue() === "Amazon EC2", await marked());
await mode(page, "simulate");
await more("Change this arrow");
await page.waitForTimeout(400);
check("with the connection that a result opens, no service has the outline", await marked() === "" && await page.locator(".react-flow__edge.selected").count() === 1, await marked());
await page.keyboard.press("Escape");

await mode(page, "analyze");
const folds = page.locator(".analyze-page .simulation-diagnostics > summary");
await folds.first().waitFor();
const room = await folds.evaluateAll((all) => all.map((el) => {
  const fold = el.parentElement, at = el.getBoundingClientRect();
  const others = [...document.querySelectorAll(".analyze-page *")].filter((o) => !o.contains(fold) && !fold.contains(o)).map((o) => o.getBoundingClientRect()).filter((o) => o.height > 0);
  return [Math.min(...others.filter((o) => o.bottom <= at.top + 1).map((o) => at.top - o.bottom)), Math.min(...others.filter((o) => o.top >= at.bottom - 1).map((o) => o.top - at.bottom))].map(Math.round);
}));
check("the folds in Analyze stand clear of what is above and below them", room.length > 1 && room.flat().every((d) => d >= 8), JSON.stringify(room));

await close();
done("44-drawing-by-hand");
