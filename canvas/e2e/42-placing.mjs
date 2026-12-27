// Where a service lies on the drawing is where it runs. Real drags with the mouse: into a subnet, across two, out again,
// with a word before the drop and one line with Undo after it. Being inside something is never a line, on any step.
import { UI, API, open, openAsProject, breakIt, project, check, done, mode, drop, select, connect, tool, fit, loadTemplate, testDesign } from "./lib.mjs";

const { page, close } = await open();
const card = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const box = (id) => card(id).boundingBox();
const settings = page.locator(".inspector-panel");
const closeSettings = async () => { await settings.getByRole("button", { name: "Close service settings" }).click(); await page.waitForTimeout(400); };
const read = async () => {
  await tool(page, "canvas-json-toggle");
  const doc = JSON.parse(await page.locator("pre").innerText());
  await tool(page, "canvas-json-toggle");
  return doc;
};
const placesOf = (doc, id) => doc.edges.filter((e) => e.type === "contained_in" && e.from === id).map((e) => e.to).sort();
const offer = page.getByTestId("undo-offer");
const said = async () => (await offer.getAttribute("data-shown")) === "true" ? (await offer.innerText()).split("\n")[0].trim() : "";
const dismiss = async () => { if (await said()) await offer.getByRole("button", { name: "Dismiss" }).click().catch(() => {}); };
const lines = () => page.locator(".react-flow__edge").count();
const near = (a, b, by = 3) => Math.abs(a - b) <= by;

// A drag by the top of a card, and what the boxes say on the way.
const drag = async (id, to, before = async () => {}) => {
  const at = await box(id);
  await page.mouse.move(at.x + 14, at.y + 12);
  await page.mouse.down();
  await page.mouse.move(at.x + 24, at.y + 20, { steps: 3 });
  await page.mouse.move(to.x + 14, to.y + 12, { steps: 12 });
  const hints = await page.locator(".drop-hint").allInnerTexts();
  await before();
  await page.mouse.up();
  await page.waitForTimeout(300);
  return hints;
};
let fresh = ""; // the line right after the last drop from the library
const add = async (type, service, x, y, name) => {
  const id = await drop(page, type, service, x, y);
  fresh = await said();
  await select(page, id);
  await settings.getByLabel("Name", { exact: true }).first().fill(name);
  await closeSettings();
  return id;
};

const vpc = await add("network_boundary", "aws_vpc", 80, 60, "Shop network");
const zoneA = await add("network_boundary", "aws_subnet", 110, 130, "App zone A");
// The server fills in what a drop needs, so the line says what it got (47-network-help has more of that).
check("a subnet dropped on a VPC belongs to it, and one line says what it got", fresh === "Subnet gets 10.0.0.0/24 in eu-west-1a." && placesOf(await read(), zoneA)[0] === vpc, fresh);
const zoneB = await add("network_boundary", "aws_subnet", 400, 130, "App zone B");
const app = await add("compute", "aws_instance", 900, 200, "Shop app");
check("a service beside the boxes is in none", placesOf(await read(), app).length === 0);
await fit(page);

// ---- into one, and nothing that is said twice --------------------------------------------------------------------------
let a = await box(zoneA), size = await box(app);
let hints = await drag(app, { x: a.x + 14, y: a.y + a.height * 0.4 });
check("the box that will take it says so before the drop", hints.join("|") === "Into App zone A", hints.join("|"));
check("the line after the drop has the name of the box", await said() === "Shop app is now in App zone A.", await said());
let doc = await read();
check("the design says the same", placesOf(doc, app).join() === zoneA);
check("no line and no words for being inside", await lines() === 0 && !/placed inside|is inside|contained/i.test(await page.locator(".react-flow").innerText()));
await dismiss();
let at = await box(app);
hints = await drag(app, { x: at.x + 6, y: at.y + 8 });
check("moving it inside the same box says nothing and changes nothing", hints.length === 0 && await said() === "" && JSON.stringify(await read()) === JSON.stringify(doc), `${hints} ${await said()}`);

// ---- across two, and back with the usual keys -----------------------------------------------------------------------------
a = await box(zoneA);
let b = await box(zoneB);
size = await box(app);
hints = await drag(app, { x: (a.x + a.width + b.x - size.width) / 2, y: a.y + a.height * 0.4 });
check("across two boxes, both say so", hints.sort().join("|") === "Into App zone A|and App zone B", hints.join("|"));
check("and it is in both", await said() === "Shop app is now in App zone A and App zone B." && placesOf(await read(), app).join() === [zoneA, zoneB].sort().join(), await said());
at = await box(app);
const cut = Math.min(a.x + a.width - at.x, at.x + at.width - b.x) / at.width;
check("it lies across the line between them", cut > 0.33, cut);
await page.locator(".react-flow__pane").click({ position: { x: 8, y: 8 } });
await page.keyboard.press("ControlOrMeta+z");
await page.waitForTimeout(300);
check("Cmd or Ctrl and Z puts it back", placesOf(await read(), app).join() === zoneA && near((await box(app)).x, at.x, 400));

// ---- out again --------------------------------------------------------------------------------------------------------------
const net = await box(vpc);
hints = await drag(app, { x: net.x + net.width + 60, y: net.y + 60 });
check("on the way out the box says so", hints.join("|") === "Out of App zone A", hints.join("|"));
check("and then it is in none", await said() === "Shop app is no longer in App zone A." && placesOf(await read(), app).length === 0, await said());
await offer.getByRole("button", { name: "Undo" }).click();
await page.waitForTimeout(300);
check("Undo in the line puts it back", placesOf(await read(), app).join() === zoneA);

await select(page, app);
await closeSettings();
await card(app).focus();
// Ten to a press with Shift, so twice as many presses as when it was twenty.
for (let i = 0; i < 80 && await said() !== "Shop app is no longer in App zone A."; i++) { await page.keyboard.press("Shift+ArrowDown"); await page.waitForTimeout(30); }
check("the arrow keys take it out as well", placesOf(await read(), app).length === 0, await said());
await card(app).focus();
for (let i = 0; i < 80 && await said() !== "Shop app is now in App zone A."; i++) { await page.keyboard.press("Shift+ArrowUp"); await page.waitForTimeout(30); }
check("and back in", placesOf(await read(), app).join() === zoneA, await said());
await page.waitForTimeout(700);
[a, at] = [await box(zoneA), await box(app)];
check("and when the keys are still, the box has made room for all of it", at.y > a.y && at.y + at.height < a.y + a.height, JSON.stringify([a, at]));

// ---- a box takes along what is in it -------------------------------------------------------------------------------------
await fit(page);
doc = await read();
const [appBefore, zoneBefore, vpcBefore] = [await box(app), await box(zoneA), await box(vpc)];
await drag(vpc, { x: vpcBefore.x + 60, y: vpcBefore.y + 40 });
const [appAfter, zoneAfter] = [await box(app), await box(zoneA)];
check("a VPC takes along its subnets and the services in them", near(appAfter.x - appBefore.x, 60, 14) && near(appAfter.x - appBefore.x, zoneAfter.x - zoneBefore.x) && near(appAfter.y - appBefore.y, zoneAfter.y - zoneBefore.y), JSON.stringify([appBefore, appAfter]));
check("and the design stays as it is", JSON.stringify(await read()) === JSON.stringify(doc));

// ---- resizing stops at the contents ----------------------------------------------------------------------------------------
await select(page, zoneA);
await closeSettings();
await fit(page);
const corner = await card(zoneA).locator(".container-resize-handle.bottom.right").boundingBox().catch(() => null);
if (corner) {
  await page.mouse.move(corner.x + corner.width / 2, corner.y + corner.height / 2);
  await page.mouse.down();
  await page.mouse.move(corner.x - 400, corner.y - 400, { steps: 10 });
  await page.mouse.up();
  await page.waitForTimeout(300);
}
a = await box(zoneA); at = await box(app);
check("a box does not become smaller than what is in it", !!corner && a.x + a.width >= at.x + at.width && a.y + a.height >= at.y + at.height, JSON.stringify([a, at]));

// ---- what AWS runs outside the network -------------------------------------------------------------------------------------
await fit(page);
b = await box(zoneB);
const stage = await page.locator(".canvas-stage").boundingBox();
const files = await drop(page, "object_store", "aws_s3_bucket", b.x - stage.x + 40, b.y - stage.y + 60);
check("a bucket that is dropped on a subnet stays outside, with the reason", /stays outside App zone B: AWS runs this service outside your network\.$/.test(await said()) && placesOf(await read(), files).length === 0, await said());
await page.waitForTimeout(300);
const [bucket, network] = [await box(files), await box(vpc)];
check("and lies beside the VPC", bucket.x >= network.x + network.width || bucket.x + bucket.width <= network.x || bucket.y >= network.y + network.height || bucket.y + bucket.height <= network.y, JSON.stringify([bucket, network]));

// ---- from the library -------------------------------------------------------------------------------------------------------
await fit(page);
await page.getByPlaceholder("Search AWS services").fill("ElastiCache");
const item = page.locator('.library-panel [draggable="true"], .palette [draggable="true"], [draggable="true"]').filter({ hasText: /ElastiCache/ }).first();
await item.waitFor();
const pick = await item.boundingBox();
b = await box(zoneB);
await page.mouse.move(pick.x + 20, pick.y + pick.height / 2);
await page.mouse.down();
await page.mouse.move(pick.x + 60, pick.y + pick.height / 2 + 10, { steps: 4 });
await page.mouse.move(b.x + b.width / 2, b.y + b.height * 0.6, { steps: 10 });
await page.waitForTimeout(150);
hints = await page.locator(".drop-hint").allInnerTexts();
await page.mouse.up();
await page.waitForTimeout(400);
// A cache runs in a subnet of every zone: it stays where it was dropped, and the server adds the other one.
check("a service from the library is announced and placed the same way", hints.join() === "Into App zone B" && await said() === "Amazon ElastiCache is in App zone A and App zone B.", `${hints} / ${await said()}`);
await page.getByPlaceholder("Search AWS services").fill("");
await offer.getByRole("button", { name: "Undo" }).click();
await page.waitForTimeout(300);

// ---- an arrow to a box means in the box -------------------------------------------------------------------------------------
const entry = await add("load_balancer", "aws_lb", 30, 500, "Shop entry");
await fit(page);
await card(entry).hover();
const from = await card(entry).locator(".react-flow__handle.source").first().boundingBox();
b = await box(zoneB);
await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
await page.mouse.down();
await page.mouse.move(b.x + b.width / 2, b.y + b.height - 12, { steps: 15 });
await page.mouse.up();
await page.waitForTimeout(400);
check("an arrow from a service to a subnet puts it in the subnet, without a question", await said() === "Shop entry is now in App zone B." && await page.getByRole("dialog").count() === 0 && await lines() === 0, await said());
check("the design has it there", placesOf(await read(), entry).join() === zoneB);
await connect(page, entry, app);
check("traffic is drawn as before", await lines() === 1);
await page.locator(".react-flow__edge").first().locator("path").first().dispatchEvent("click");
const meaning = page.getByRole("dialog");
await meaning.waitFor();
check("being inside is not a meaning of an arrow", !/is inside|placed inside/i.test(await meaning.innerText()) && await meaning.locator('[data-connection-type="contained_in"], option[value="contained_in"]').count() === 0);
await page.keyboard.press("Escape");
await page.keyboard.press("Escape");

// ---- the settings and the drawing agree --------------------------------------------------------------------------------------
await select(page, app);
await settings.getByRole("combobox", { name: "Assign Subnets", exact: true }).selectOption(zoneB);
await page.waitForTimeout(400);
check("a subnet chosen in the settings moves the card across both", placesOf(await read(), app).join() === [zoneA, zoneB].sort().join());
await closeSettings();
await fit(page);
[a, b, at] = [await box(zoneA), await box(zoneB), await box(app)];
check("and there it lies", at.x < a.x + a.width && at.x + at.width > b.x && at.y > a.y, JSON.stringify([a, b, at]));

// ---- a security group is named, and its line shows while one of the two is looked at ------------------------------------------
const rules = await add("network_boundary", "aws_security_group", 60, 620, "App rules");
await select(page, app);
await settings.getByRole("combobox", { name: "Assign Security groups", exact: true }).selectOption(rules);
await closeSettings();
await page.locator(".react-flow__pane").click({ position: { x: 8, y: 8 } });
await page.waitForTimeout(300);
check("the card names its security group", (await card(app).innerText()).includes("App rules"));
check("without a line", await page.locator(".relation-line").count() === 0 && await lines() === 1, `${await lines()} lines`);
await card(app).focus();
await page.waitForTimeout(200);
check("a thin line without words shows while the service has the focus", await page.locator(".react-flow__edge-relation").count() === 1 && await page.locator('[data-edge^="relation:"]').count() === 0);
await page.locator(".react-flow__pane").click({ position: { x: 8, y: 8 } });

// ---- the network can be hidden ------------------------------------------------------------------------------------------------
doc = await read();
const show = page.getByTestId("show-network");
check("the network is on the drawing", await show.getAttribute("aria-pressed") === "true");
await show.click();
await page.waitForTimeout(400);
check("without it only the services are drawn, and they say where they are", await card(vpc).count() === 0 && await card(zoneA).count() === 0 && /App zone A|2 subnets/.test(await card(app).innerText()), await card(app).innerText());
check("a view changes nothing in the design", JSON.stringify(await read()) === JSON.stringify(doc));
at = await box(app);
await drag(app, { x: at.x + 40, y: at.y + 30 });
check("a box that is not shown takes nothing in and lets nothing go", JSON.stringify(await read()) === JSON.stringify(doc) && await said() === "", await said());
await show.click();
await page.waitForTimeout(400);
[a, b, at] = [await box(zoneA), await box(zoneB), await box(app)];
check("back in the network everything lies where it lay", at.x < a.x + a.width && at.x + at.width > b.x && JSON.stringify(await read()) === JSON.stringify(doc));

// ---- a box is deleted, its contents are not --------------------------------------------------------------------------------------
await select(page, zoneB);
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
check("deleting a subnet asks nothing and leaves what was in it", await page.getByRole("dialog").count() === 0 && await card(zoneB).count() === 0 && await card(app).count() === 1 && await card(entry).count() === 1, await said());
await offer.getByRole("button", { name: "Undo" }).click();
await page.waitForTimeout(400);
check("Undo brings back the subnet with everything in it", JSON.stringify(sorted(await read())) === JSON.stringify(sorted(doc)));
function sorted(d) { const by = (x, y) => x.id < y.id ? -1 : 1; return { nodes: [...d.nodes].sort(by), edges: [...d.edges].sort(by) }; }

// ---- every step, and a template --------------------------------------------------------------------------------------------------
const inside = () => page.locator(".canvas-stage").innerText().then((t) => /placed inside|is inside|contained/i.test(t));
await loadTemplate(page, "simple-aws-network");
check("a template that can be read with its network opens with it", await show.getAttribute("aria-pressed") === "true" && await page.locator(".network-box").count() > 3);
check("Draw has no line for being inside", !await inside() && await page.locator(".react-flow__edge").count() < 8, `${await lines()} lines`);
await testDesign(page);
check("nor has Test", !await inside() && !/placed inside|contained_in/i.test(await page.locator("body").innerText()));
await mode(page, "failure_lab");
check("nor has See what breaks", !await inside());
const subnets = () => page.locator('.network-box[data-container="aws_subnet"]').evaluateAll((all) => all.map((b) => [b.offsetWidth, b.offsetHeight]).join("|"));
const sizes = await subnets();
await breakIt(page, "Lose zone eu-west-1b");
await page.locator(".network-box .node-sim-state").nth(2).waitFor({ timeout: 5000 }).catch(() => {});
check("a subnet of a lost zone says so and stays the box it was", await page.locator(".network-box .node-sim-state").count() === 3 && await subnets() === sizes, `${await page.locator(".network-box .node-sim-state").count()} of them, ${sizes} -> ${await subnets()}`);
await mode(page, "design");
await show.click();
await loadTemplate(page, "event-driven");
check("the choice holds for the next design", await show.getAttribute("aria-pressed") === "false");
await page.reload();
await page.waitForTimeout(900);
check("and after a reload", await show.getAttribute("aria-pressed") === "false");
// The design is still there after a reload, and the next part begins with an empty one.
await page.goto(`${UI}/#/project/${await project()}`);
await page.getByTestId("canvas-count").getByText("0 services").waitFor();
await page.waitForTimeout(600);
check("and in the next project", await show.getAttribute("aria-pressed") === "false");

// ---- a box that comes while the network is hidden -----------------------------------------------------------------------------------
const first = await drop(page, "network_boundary", "aws_vpc", 300, 260);
await closeSettings();
const spot = await box(first), drawing = await page.locator(".canvas-stage").boundingBox();
check("the first box stands where it is dropped", near(spot.x - drawing.x, 300, 12) && near(spot.y - drawing.y, 260, 12), JSON.stringify([spot, drawing]));
await loadTemplate(page, "three-tier-vpc");
check("a design opens without its network when that was the choice", await show.getAttribute("aria-pressed") === "false" && await page.locator(".network-box").count() === 0);
doc = await read();
const second = await drop(page, "network_boundary", "aws_vpc", 20, 100);
await closeSettings();
await page.waitForTimeout(400);
const drawnNow = await read(), lastBox = await box(second), lies = [];
for (const n of drawnNow.nodes.filter((n) => n.type !== "network_boundary" && n.type !== "identity")) {
  const here = await box(n.id), inside = [];
  if (!here) continue;
  for (const s of drawnNow.nodes.filter((s) => s.service_id === "aws_subnet")) { const z = await box(s.id); if (z && Math.min(here.x + here.width, z.x + z.width) - Math.max(here.x, z.x) > here.width / 3 && here.y >= z.y && here.y + here.height <= z.y + z.height) inside.push(s.id); }
  lies.push([n.id, inside.sort().join(), placesOf(drawnNow, n.id).filter((to) => drawnNow.nodes.find((s) => s.id === to).service_id === "aws_subnet").join()]);
}
check("a VPC that is added shows the network with every service in its subnets", await show.getAttribute("aria-pressed") === "true" && lies.filter(([, , says]) => says).length >= 2 && lies.every(([, is, says]) => !says || is === says), JSON.stringify(lies));
check("and stands beside it, with nothing else changed in the design", JSON.stringify(drawnNow.nodes.filter((n) => n.id !== second)) === JSON.stringify(doc.nodes) && JSON.stringify(drawnNow.edges) === JSON.stringify(doc.edges)
  && (await Promise.all((await page.locator(".react-flow__node:not([data-id^='traffic-display'])").evaluateAll((all) => all.map((e) => e.dataset.id))).filter((id) => id !== second).map(box))).every((o) => { return o.x + o.width <= lastBox.x || o.x >= lastBox.x + lastBox.width || o.y + o.height <= lastBox.y || o.y >= lastBox.y + lastBox.height; }));

// ---- a click in the library adds a service, as Enter does --------------------------------------------------------------------------
{
const node = (id, type, service_id, label, more = {}) => ({ id, type, service_id, label, capability: {}, ...more });
await openAsProject(page, { nodes: [node("net", "network_boundary", "aws_vpc", "Click network", { cidr_block: "10.0.0.0/16" }),
  node("one", "network_boundary", "aws_subnet", "Click A", { cidr_block: "10.0.0.0/24", availability_zone: "eu-west-1a" }),
  node("two", "network_boundary", "aws_subnet", "Click B", { cidr_block: "10.0.1.0/24", availability_zone: "eu-west-1b" })],
edges: [{ id: "one-net", from: "one", to: "net", type: "contained_in" }, { id: "two-net", from: "two", to: "net", type: "contained_in" }] });
if (await show.getAttribute("aria-pressed") === "false") { await show.click(); await page.waitForTimeout(500); }
const search = page.getByTestId("library-search"), inLibrary = page.locator('[data-service="aws_instance"]');
const servers = () => page.locator('.react-flow__node-golden:has([data-service-id="aws_instance"])').evaluateAll((all) => all.map((e) => e.dataset.id));
await search.fill("ec2");
check("the line under the search says that a click adds it too", (await page.locator(".library-drag-hint").innerText()) === "Press Enter to add Amazon EC2, or click the one you want.", await page.locator(".library-drag-hint").innerText());
await select(page, "two");
await inLibrary.click();
await page.waitForTimeout(500);
let placed = await servers();
check("a click adds the service to the subnet that is selected", placed.length === 1 && placesOf(await read(), placed[0]).join() === "two", JSON.stringify([placed, await said()]));
check("with the line that says so, and its settings", /^Amazon EC2 is .*Click B/.test(await said()) && await settings.isVisible(), await said());
await offer.getByRole("button", { name: "Undo" }).click();
await page.waitForTimeout(400);
check("which takes it back", (await servers()).length === 0);
await page.locator(".react-flow__pane").click({ position: { x: 40, y: 40 } });
await inLibrary.dblclick();
await page.waitForTimeout(600);
placed = await servers();
const seen = placed.length === 1 && await box(placed[0]), sight = await page.locator(".react-flow").boundingBox();
check("a double click adds one, in a subnet the server chooses and in sight", placed.length === 1 && ["one", "two"].includes(placesOf(await read(), placed[0]).join())
  && seen.x >= sight.x && seen.y >= sight.y && seen.x + seen.width <= sight.x + sight.width && seen.y + seen.height <= sight.y + sight.height, JSON.stringify([placed, seen, sight]));
await inLibrary.click();
await page.waitForTimeout(600);
check("the next click adds another", (await servers()).length === 2, (await servers()).join());
const from = await inLibrary.boundingBox();
await page.mouse.move(from.x + 60, from.y + 15);
await page.mouse.down();
await page.mouse.move(from.x + 75, from.y + 17, { steps: 4 });
await page.mouse.up();
await page.waitForTimeout(400);
check("a drag that is let go over the library adds nothing", (await servers()).length === 2, (await servers()).join());
await search.fill("");
check("without a search the line says both ways", (await page.locator(".library-drag-hint").innerText()) === "Click a service to add it, or drag it to where you want it.", await page.locator(".library-drag-hint").innerText());
}

// ---- two subnets that stand apart ---------------------------------------------------------------------------------------------------
// Drawn by hand, with 88 px between the zones: too far for a third of a card on each. The entry and the store are in both
// zones and were stored outside them. Opening puts these two right, and nothing else.
{
const node = (id, type, service_id, label, more = {}) => ({ id, type, service_id, label, capability: {}, ...more }), at = (x, y, width, height) => ({ x, y, ...(width ? { width, height } : {}), placed: true });
const inBoxes = { "zone-a": ["net"], "zone-b": ["net"], "data-a": ["net"], "data-b": ["net"], entry: ["zone-a", "zone-b"], "web-a": ["data-a"], "web-b": ["data-b"], store: ["data-a", "data-b"] };
const apart = {
  canvas: {
    nodes: [node("net", "network_boundary", "aws_vpc", "Apart network", { cidr_block: "10.0.0.0/16" }),
      ...[["zone-a", "Front A", "a", 0], ["zone-b", "Front B", "b", 1], ["data-a", "Back A", "a", 2], ["data-b", "Back B", "b", 3]].map(([id, label, zone, i]) => node(id, "network_boundary", "aws_subnet", label, { cidr_block: `10.0.${i}.0/24`, availability_zone: `eu-west-1${zone}` })),
      node("entry", "load_balancer", "aws_lb", "Apart entry"), node("web-a", "compute", "aws_instance", "Web one"), node("web-b", "compute", "aws_instance", "Web two"), node("store", "managed_database", "aws_rds_cluster", "Apart store")],
    edges: [...Object.entries(inBoxes).flatMap(([from, boxes]) => boxes.map((to) => ({ id: `${from}-${to}`, from, to, type: "contained_in" }))),
      ...[["entry", "web-a"], ["entry", "web-b"], ["web-a", "store"], ["web-b", "store"]].map(([from, to]) => ({ id: `${from}-${to}`, from, to, type: "routes_to" }))],
  },
  layout: { net: at(-210, -239, 1092, 865), "zone-a": at(-129, -25, 414, 237), "zone-b": at(373, -25, 414, 237), "data-a": at(-129, 240, 417, 210), "data-b": at(373, 240, 416, 212),
    entry: at(211, -193), "web-a": at(-32, 311), "web-b": at(470, 309), store: at(211, 489) },
  view: { network: true },
};
const drawn = async (p = page) => Object.fromEntries(await p.locator(".react-flow__node").evaluateAll((all) => all.map((el) => {
  const { e, f } = new DOMMatrix(getComputedStyle(el).transform);
  return [el.dataset.id, { x: e, y: f, w: el.offsetWidth, h: el.offsetHeight, text: el.innerText }];
})));
// The same design, whatever order its parts and their fields are in.
const plain = (v) => Array.isArray(v) ? v.map(plain).sort((x, y) => x?.id < y?.id ? -1 : x?.id > y?.id ? 1 : 0) : v && typeof v === "object" ? Object.fromEntries(Object.keys(v).sort().map((k) => [k, plain(v[k])])) : v;
const stored = async (id) => (await fetch(`${API}/projects/${id}`)).json();
// Over both boxes, below their titles, on no other part, and without words about the place.
const liesOver = (d, id, a, b) => {
  const c = d[id], on = (o) => Math.min(c.x + c.w, d[o].x + d[o].w) - Math.max(c.x, d[o].x);
  return on(a) >= 40 && on(b) >= 40 && [a, b].every((o) => c.y >= d[o].y + 46 && c.y + c.h <= d[o].y + d[o].h) && !/subnets/.test(c.text)
    && Object.keys(d).every((o) => [id, a, b, "net"].includes(o) || c.x >= d[o].x + d[o].w || d[o].x >= c.x + c.w || c.y >= d[o].y + d[o].h || d[o].y >= c.y + c.h);
};
const stands = (d, but = []) => JSON.stringify(Object.keys(apart.layout).filter((id) => !but.includes(id)).map((id) => [id, d[id].x, d[id].y, ...(apart.layout[id].width ? [d[id].w, d[id].h] : [])]));
const asStored = (but) => JSON.stringify(Object.keys(apart.layout).filter((id) => !but.includes(id)).map((id) => { const l = apart.layout[id]; return [id, l.x, l.y, ...(l.width ? [l.width, l.height] : [])]; }));
const go = async (id, p = page) => { await p.goto(`${UI}/#/project/${id}`); await p.getByTestId("project-menu").waitFor(); await p.waitForTimeout(1200); };
const savedAs = async (id, revision) => { for (let i = 0; i < 40 && (await stored(id)).revision < revision; i++) await page.waitForTimeout(250); return stored(id); };

const id = await project(apart), before = await stored(id);
await go(id);
let d = await drawn();
check("a saved design opens with a card over both of its subnets, also when they stand apart", liesOver(d, "entry", "zone-a", "zone-b") && liesOver(d, "store", "data-a", "data-b"), JSON.stringify([d.entry, d.store]));
check("and with every box and every other card where it stood", stands(d, ["entry", "store"]) === asStored(["entry", "store"]), stands(d, ["entry", "store"]));
const after = await savedAs(id, before.revision + 1);
await page.waitForTimeout(1500);
check("that is saved once, by itself, and the design stays as it was", (await stored(id)).revision === before.revision + 1 && JSON.stringify(plain(after.content.canvas)) === JSON.stringify(plain(before.content.canvas))
  && after.content.layout.entry.x === d.entry.x && after.content.layout.entry.y === d.entry.y, JSON.stringify([before.revision, (await stored(id)).revision, after.content]));
check("without a question or a line", await said() === "" && await page.getByRole("dialog").count() === 0 && await page.getByText(/another window|not saved/i).count() === 0, await said());
await page.reload();
await page.waitForTimeout(3000);
check("the next time there is nothing to put right", JSON.stringify(await drawn()) === JSON.stringify(d) && (await stored(id)).revision === before.revision + 1, (await stored(id)).revision);

// Two windows that open it at once both put it right the same way, and neither is asked anything.
const twice = await project(apart), first = (await stored(twice)).revision;
const together = await page.context().browser().newContext({ viewport: { width: 1800, height: 1050 }, colorScheme: process.env.E2E_THEME === "dark" ? "dark" : "light" });
const windows = [await together.newPage(), await together.newPage()];
await Promise.all(windows.map((w) => go(twice, w)));
await savedAs(twice, first + 1);
await page.waitForTimeout(2500);
const [here, there] = await Promise.all(windows.map(drawn));
check("two windows at once show the same, and it is saved once", stands(here) === stands(there) && liesOver(here, "entry", "zone-a", "zone-b") && (await stored(twice)).revision === first + 1, JSON.stringify([(await stored(twice)).revision, first]));
check("and neither says that the other one changed it", (await Promise.all(windows.map((p) => p.getByText(/another window|not saved/i).count()))).join() === "0,0");
await together.close();

// The settings: the card goes where it is said to be, at once, and each choice is one step.
await go(id);
await select(page, "entry");
await settings.getByRole("button", { name: "Unassign Front B", exact: true }).click();
await page.waitForTimeout(500);
let one = await drawn();
check("a subnet that is taken away leaves the card inside the other one", one.entry.x >= one["zone-a"].x && one.entry.x + one.entry.w <= one["zone-a"].x + one["zone-a"].w && one.entry.y >= one["zone-a"].y + 46 && await said() === "Apart entry is now in Front A.", JSON.stringify([one.entry, await said()]));
await settings.getByRole("combobox", { name: "Assign Subnets", exact: true }).selectOption("zone-b");
await page.waitForTimeout(500);
let two = await drawn();
check("a second subnet that is chosen lays it over both at once, and moves nothing else", liesOver(two, "entry", "zone-a", "zone-b") && stands(two, ["entry"]) === stands(one, ["entry"]) && await said() === "Apart entry is now in Front A and Front B.", JSON.stringify([two.entry, await said()]));
await closeSettings();
await page.locator(".react-flow__pane").click({ position: { x: 8, y: 300 } });
await page.keyboard.press("ControlOrMeta+z");
await page.waitForTimeout(500);
check("one Undo takes back the place and the subnet", stands(await drawn()) === stands(one) && placesOf(await read(), "entry").join() === "zone-a", JSON.stringify((await drawn()).entry));
await page.keyboard.press("ControlOrMeta+Shift+z");
await page.waitForTimeout(500);
check("and the usual keys bring both again", stands(await drawn()) === stands(two) && placesOf(await read(), "entry").join() === "zone-a,zone-b" && await said() === "Apart entry is now in Front A and Front B.", JSON.stringify([(await drawn()).entry, await said()]));

// A card over both stays in both while it still lies over both. Dragged into one, it is in that one.
await dismiss();
await fit(page);
let c = await box("entry");
hints = await drag("entry", { x: c.x + 12, y: c.y + 30 });
check("moved a little, it is still in both, and nothing is said", hints.length === 0 && await said() === "" && placesOf(await read(), "entry").join() === "zone-a,zone-b", `${hints} ${await said()}`);
const [left, right] = [await box("zone-a"), await box("zone-b")];
c = await box("entry");
hints = await drag("entry", { x: right.x + (right.width - c.width) / 2, y: c.y });
check("dragged into one of them, it is in that one", hints.join() === "Into Front B" && await said() === "Apart entry is now in Front B." && placesOf(await read(), "entry").join() === "zone-b", `${hints} ${await said()}`);
hints = await drag("entry", { x: (left.x + left.width + right.x - c.width) / 2, y: c.y });
check("and let go over the space between them, it is in both", hints.sort().join("|") === "Into Front A|and Front B" && placesOf(await read(), "entry").join() === "zone-a,zone-b", `${hints} ${await said()}`);

// Where there is no room the subnets grow, and what stands below them goes down. Here a server stands in the way in each.
const full = { ...apart, layout: { ...apart.layout, "zone-a": at(-129, -25, 414, 140), "zone-b": at(373, -25, 414, 140), "data-a": at(-129, 140, 417, 210), "data-b": at(373, 140, 416, 212), "web-a": at(60, 21), "web-b": at(380, 21), store: at(211, 210) },
  canvas: { ...apart.canvas, edges: apart.canvas.edges.filter((e) => e.id !== "entry-zone-b").map((e) => /^web-.-data-.$/.test(e.id) ? { ...e, to: e.to.replace("data", "zone") } : e) } };
await go(await project(full));
one = await drawn();
await select(page, "entry");
await settings.getByRole("combobox", { name: "Assign Subnets", exact: true }).selectOption("zone-b");
await page.waitForTimeout(500);
two = await drawn();
const lower = ["data-a", "data-b", "store"], down = lower.map((o) => two[o].y - one[o].y);
check("without room for the card the subnets grow, and all that is below goes down with its boxes", liesOver(two, "entry", "zone-a", "zone-b") && down[0] > 0 && new Set(down).size === 1 && lower.every((o) => two[o].x === one[o].x) && ["web-a", "web-b"].every((o) => two[o].x === one[o].x && two[o].y === one[o].y) && two["data-a"].y >= two["zone-a"].y + two["zone-a"].h, JSON.stringify([two.entry, two["zone-a"], down, two["web-a"]]));
await closeSettings();

// A subnet that is dragged: the card that it shares lies over both again, also after it was too far away for that.
await go(await project(apart));
await fit(page);
const scale = await page.locator(".react-flow__viewport").evaluate((e) => new DOMMatrix(getComputedStyle(e).transform).a), by = async (id, x, y) => { const c = await box(id); await drag(id, { x: c.x + x * scale, y: c.y + y * scale }); await dismiss(); };
await by("zone-b", 40, 0);
two = await drawn();
check("a subnet that is dragged does not leave the card behind that it shares", liesOver(two, "entry", "zone-a", "zone-b") && placesOf(await read(), "entry").join() === "zone-a,zone-b" && two["zone-b"].x > d["zone-b"].x + 20, JSON.stringify([two.entry, two["zone-b"]]));
await by("zone-b", 110, 0);
one = await drawn();
check("too far away, the card stands beside them and says where it is", /In Front A and Front B|In 2 subnets/.test(one.entry.text) && placesOf(await read(), "entry").join() === "zone-a,zone-b", JSON.stringify([one.entry, one["zone-b"]]));
await by("zone-b", -120, 0);
two = await drawn();
check("and back again, it lies over both", liesOver(two, "entry", "zone-a", "zone-b"), JSON.stringify([two.entry, two["zone-b"]]));

// One above the other and 28 px apart: the card lies over the border, and the name of the lower subnet stands below it.
await go(await project({ ...apart, canvas: { ...apart.canvas, edges: apart.canvas.edges.filter((e) => e.id !== "entry-zone-b") }, layout: { ...apart.layout, entry: at(-60, 60) } }));
await select(page, "entry");
await settings.getByRole("combobox", { name: "Assign Subnets", exact: true }).selectOption("data-a");
await page.waitForTimeout(500);
await closeSettings();
two = await drawn();
const top = await box("entry"), title = await card("data-a").locator(".network-box-name").boundingBox(), mark = await card("data-a").locator(".network-box-title").last().boundingBox(), server = await box("web-a");
check("in two subnets one above the other, it lies over the border between them", two.entry.y < two["zone-a"].y + two["zone-a"].h - 12 && two.entry.y + two.entry.h > two["data-a"].y + 12 && !/subnets|In Front/.test(two.entry.text), JSON.stringify([two.entry, two["zone-a"], two["data-a"]]));
check("and hides no name: the one of the lower subnet stands below it, and what is in there below that", title.y >= top.y + top.height && server.y >= mark.y + mark.height, JSON.stringify([top, title, server]));

// Undo takes back what the line says. What somebody moved after it stays where it was put.
await go(await project(apart));
await fit(page);
const start = await drawn();
await select(page, "entry");
await settings.getByRole("button", { name: "Unassign Front B", exact: true }).click();
await closeSettings();
await fit(page);
const web = await box("web-a");
await drag("web-a", { x: web.x + 40, y: web.y + 8 });
one = await drawn();
await page.keyboard.press("ControlOrMeta+z");
await page.waitForTimeout(500);
two = await drawn();
check("Undo keeps what was moved by hand after the choice", one["web-a"].x > start["web-a"].x + 20 && stands(two, ["web-a", "entry"]) === stands(start, ["web-a", "entry"]) && two["web-a"].x === one["web-a"].x && two["web-a"].y === one["web-a"].y && liesOver(two, "entry", "zone-a", "zone-b"), JSON.stringify([start["web-a"], one["web-a"], two["web-a"], two.entry]));
await page.keyboard.press("ControlOrMeta+Shift+z");
await page.waitForTimeout(500);
check("and so does Redo", stands(await drawn()) === stands(one) && placesOf(await read(), "entry").join() === "zone-a", JSON.stringify((await drawn())["web-a"]));

// After another change there is nothing to do again.
await page.keyboard.press("ControlOrMeta+z");
await page.waitForTimeout(500);
await select(page, "zone-a");
await closeSettings();
const handle = await card("zone-a").locator(".container-resize-handle.top.left").boundingBox();
await page.mouse.move(handle.x + handle.width / 2, handle.y + handle.height / 2);
await page.mouse.down();
await page.mouse.move(handle.x - 20, handle.y - 16, { steps: 6 });
await page.mouse.up();
await page.waitForTimeout(400);
one = await drawn();
await page.keyboard.press("ControlOrMeta+Shift+z");
await page.waitForTimeout(400);
check("a subnet that got another size keeps it: Redo has ended", one["zone-a"].w > start["zone-a"].w + 10 && stands(await drawn()) === stands(one), JSON.stringify([start["zone-a"], one["zone-a"], (await drawn())["zone-a"]]));

// The keys work right after a choice, while the list still has the focus.
await go(await project({ ...apart, canvas: { ...apart.canvas, edges: apart.canvas.edges.filter((e) => e.id !== "entry-zone-b") }, layout: { ...apart.layout, entry: at(-60, 60) } }));
await select(page, "entry");
const list = settings.getByRole("combobox", { name: "Assign Subnets", exact: true });
await list.focus();
await list.selectOption("zone-b");
await page.waitForTimeout(500);
await list.focus();
await page.keyboard.press("ControlOrMeta+z");
await page.waitForTimeout(500);
check("Undo works from the list where the subnet was chosen", placesOf(await read(), "entry").join() === "zone-a", placesOf(await read(), "entry").join());
await closeSettings();

// Between two VPCs a card is in neither or in one of them, never in both.
const nets = { canvas: { nodes: ["one", "two"].flatMap((v) => [node(`net-${v}`, "network_boundary", "aws_vpc", `Network ${v}`), node(`sub-${v}`, "network_boundary", "aws_subnet", `Zone ${v}`)]), edges: ["one", "two"].map((v) => ({ id: v, from: `sub-${v}`, to: `net-${v}`, type: "contained_in" })) },
  layout: { "net-one": at(0, 0, 340, 330), "sub-one": at(20, 60, 300, 200), "net-two": at(400, 0, 340, 330), "sub-two": at(420, 60, 300, 200) }, view: { network: true } };
await go(await project(nets));
await fit(page);
const [west, east, ground] = [await box("sub-one"), await box("sub-two"), await page.locator(".canvas-stage").boundingBox()];
const between = await drop(page, "compute", "aws_instance", (west.x + west.width + east.x) / 2 - ground.x, west.y + west.height / 2 - ground.y);
await page.waitForTimeout(400);
check("a service let go between two VPCs is not in a subnet of each", placesOf(await read(), between).filter((to) => /^sub-/.test(to)).length < 2, placesOf(await read(), between).join());
}

// ---- a subnet that is drawn before the server has answered about its VPC ------------------------------------------------------------
await openAsProject(page);
let asked = 0, underway = 0, most = 0, answer;
const held = new Promise((go) => { answer = go; });
await page.route("**/canvas/place", async (route) => {
  asked++;
  most = Math.max(most, ++underway);
  await held;
  await route.continue();
  underway--;
});
const slowVPC = await drop(page, "network_boundary", "aws_vpc", 60, 60);
const around = await box(slowVPC), floor = await page.locator(".canvas-stage").boundingBox();
const slowSubnet = await drop(page, "network_boundary", "aws_subnet", around.x - floor.x + 40, around.y - floor.y + 60);
check("the server is asked about the VPC, and not yet about the subnet", asked === 1, String(asked));
answer();
const ranges = async () => { const doc = await read(); return [slowVPC, slowSubnet].map((id) => doc.nodes.find((n) => n.id === id)?.cidr_block ?? ""); };
for (let i = 0; i < 20 && (await ranges()).includes(""); i++) await page.waitForTimeout(500);
check("the VPC gets a range, and the subnet one inside it", /^10\.0\.0\.0\/16 10\.0\.\d+\.0\/24$/.test((await ranges()).join(" ")), (await ranges()).join(" "));
check("one question waited for the other", most === 1, String(most));
await page.unroute("**/canvas/place");

await close();
done("42-placing");
