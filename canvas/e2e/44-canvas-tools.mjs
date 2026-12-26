// The tools of a drawing: copies, guides, rulers, and several parts at once. All of it with a real mouse and real keys.
import { open, openAsProject, check, done, drop, fit, loadTemplate, mode, placeIn, select, tool } from "./lib.mjs";

// Every "ResizeObserver loop" the browser reports, which it does as an error of the window.
const { page, close } = await open({ initScript: () => { window.loops = 0; addEventListener("error", (e) => { if (/ResizeObserver loop/.test(e.message)) window.loops++; }); } });
const card = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const box = (id) => card(id).boundingBox();

// ---- a drag is calm: no card changes its size on the way, so the browser has nothing to complain about -----------------
await page.setViewportSize({ width: 1440, height: 900 });
await loadTemplate(page, "three-tier-vpc");
const shown = page.getByTestId("show-network");
if (await shown.getAttribute("aria-pressed") === "false") { await shown.click(); await page.waitForTimeout(600); }
const heights = () => page.locator(".react-flow__node").evaluateAll((all) => all.map((e) => `${e.dataset.id} ${e.offsetHeight}`).join("\n"));
const sizes = new Set(), subnets = await page.locator('.network-box[data-container="aws_subnet"]').evaluateAll((all) => all.map((e) => e.closest(".react-flow__node").dataset.id));
// Near its edges the canvas scrolls on for as long as a drag takes, and that is another time on every computer. So the mouse
// stays inside, and every drag begins with the whole drawing in sight.
const pane = await page.locator(".react-flow").boundingBox(), inPane = (v, from, size) => Math.max(from + 60, Math.min(v, from + size - 60));
for (const id of subnets) {
  await fit(page);
  const at = await box(id);
  sizes.clear();
  sizes.add(await heights());
  await page.mouse.move(at.x + 14, at.y + 8);
  await page.mouse.down();
  for (const [dx, dy] of [[200, 100], [-100, -100], [60, 40]]) for (let i = 1; i <= 8; i++) {
    await page.mouse.move(inPane(at.x + dx * i / 8, pane.x, pane.width), inPane(at.y + dy * i / 8, pane.y, pane.height));
    if (i % 2) sizes.add(await heights());
  }
  check(`dragging ${id} changes the size of nothing`, sizes.size === 1, `${sizes.size} different pictures`);
  await page.mouse.up();
  await page.waitForTimeout(300);
}
await fit(page); // the view stays where it was, and some cards are pushed out of it by now
// A card that was larger while it is picked would be measured again in the middle of a drag, and its words would jump.
const cards = await page.locator(".react-flow__node:has(.service-node)").evaluateAll((all) => all.map((e) => e.dataset.id)), plain = await heights();
for (const id of cards.slice(0, 3)) {
  const at = await box(id);
  await page.mouse.click(at.x + 14, at.y + 12, { modifiers: ["Shift"] });
  const now = await heights();
  check(`picking ${id} changes the size of nothing`, await card(id).evaluate((e) => e.classList.contains("selected")) && now === plain, now === plain ? "it is not picked" : now.split("\n").filter((l) => !plain.includes(l)).join("; "));
}
await page.keyboard.press("Escape");
await page.locator(".react-flow__pane").click({ position: { x: 60, y: 700 } });
for (const id of cards.slice(0, 3)) for (const copy of [true, false]) {
  const at = await box(id);
  await page.mouse.move(at.x + 14, at.y + 12);
  await page.mouse.down();
  if (copy) await page.keyboard.down("Alt");
  await page.mouse.move(at.x + 60, at.y - 40, { steps: 6 });
  await page.waitForTimeout(80);
  await page.mouse.up();
  if (copy) await page.keyboard.up("Alt");
  await page.waitForTimeout(400);
}
check("and the browser reports no loop", await page.evaluate(() => window.loops) === 0, `${await page.evaluate(() => window.loops)} of them`);


// ---- helpers ---------------------------------------------------------------------------------------------------------------
const settings = page.locator(".inspector-panel"), offer = page.getByTestId("undo-offer"), menu = page.getByTestId("parts-menu"), bar = page.getByTestId("parts-bar");
const read = async () => {
  await tool(page, "canvas-json-toggle");
  const doc = JSON.parse(await page.locator("pre").first().innerText());
  await tool(page, "canvas-json-toggle");
  return doc;
};
const sorted = (d) => { const by = (x, y) => x.id < y.id ? -1 : 1; return JSON.stringify({ nodes: [...d.nodes].sort(by), edges: [...d.edges].sort(by) }); };
const said = async () => (await offer.getAttribute("data-shown")) === "true" ? (await offer.locator("span").first().innerText()).trim() : "";
const offered = () => offer.getByRole("button").evaluateAll((all) => all.map((b) => b.innerText.trim()).filter((t) => t && t !== "×"));
const undo = async () => { await offer.getByRole("button", { name: "Undo" }).click(); await page.waitForTimeout(300); };
const picked = () => page.locator(".react-flow__node.selected").evaluateAll((all) => all.map((e) => e.dataset.id));
const named = (doc, name) => doc.nodes.find((n) => n.label === name);
const linesOf = (doc, id) => doc.edges.filter((e) => e.from === id || e.to === id).map((e) => `${e.type} ${e.from === id ? `to ${e.to}` : `from ${e.from}`}`).sort();
const near = (a, b, by = 1) => Math.abs(a - b) <= by;
const apart = (a, b) => a.x + a.width <= b.x + 1 || b.x + b.width <= a.x + 1 || a.y + a.height <= b.y + 1 || b.y + b.height <= a.y + 1;
const holds = (a, b) => b.x >= a.x - 1 && b.y >= a.y - 1 && b.x + b.width <= a.x + a.width + 1 && b.y + b.height <= a.y + a.height + 1;
const nothingPicked = async () => { await page.locator(".react-flow__pane").click({ position: { x: 60, y: 780 } }); await page.waitForTimeout(350); };
const take = async (id, button = "left") => { const b = await box(id); await page.mouse.click(b.x + 14, b.y + 12, { button }); await page.waitForTimeout(350); };
// Takes a card by its corner, goes to where its corner is to be, and leaves the button down. React Flow begins a drag at
// the second pixel, so the mouse has the card by 16, 14.
const pull = async (id, to, on = async () => {}) => {
  const at = await box(id);
  await page.mouse.move(at.x + 14, at.y + 12);
  await page.mouse.down();
  await page.mouse.move(at.x + 16, at.y + 14);
  await on();
  await page.mouse.move(to.x + 16, to.y + 14, { steps: 12 });
  await page.waitForTimeout(60);
};
const letGo = async () => { await page.mouse.up(); await page.waitForTimeout(350); };

// ---- a small design: two zones, an entry, a server, a database, a bucket --------------------------------------------------------
const add = async (type, service, x, y, name) => {
  const id = await drop(page, type, service, x, y);
  await settings.getByLabel("Name", { exact: true }).first().fill(name);
  await settings.getByRole("button", { name: "Close service settings" }).click();
  await page.waitForTimeout(350);
  return id;
};
await page.setViewportSize({ width: 1800, height: 1050 });
await openAsProject(page);
const vpc = await add("network_boundary", "aws_vpc", 80, 100, "Shop network");
const zoneA = await add("network_boundary", "aws_subnet", 110, 170, "App zone A");
const zoneB = await add("network_boundary", "aws_subnet", 400, 170, "App zone B");
const server = await add("compute", "aws_instance", 1000, 160, "Shop server");
const orders = await add("managed_database", "aws_db_instance", 1000, 340, "Orders");
const files = await add("object_store", "aws_s3_bucket", 1000, 520, "Files");
const rules = await add("network_boundary", "aws_security_group", 100, 700, "Server rules");
await placeIn(page, server, zoneA, rules);
await settings.getByRole("button", { name: "Close service settings" }).click();
await fit(page);
// Draws an arrow that works, so that no card asks about it.
const arrow = async (from, to) => {
  const before = await page.locator(".react-flow__edge").count();
  const [a, b] = [await card(from).locator(".react-flow__handle.source").first().boundingBox(), await card(to).locator(".react-flow__handle.target").first().boundingBox()];
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 15 });
  await page.mouse.up();
  await page.locator(".react-flow__edge:not([data-id=connection-preview])").nth(before).waitFor({ state: "attached" });
  check("an arrow that works is drawn without a question", await page.getByRole("dialog").count() === 0);
};
await arrow(server, orders);
await arrow(server, files);
await fit(page);
let doc = await read();

// ---- one copy, with the keys ----------------------------------------------------------------------------------------------------
await take(server);
await page.keyboard.press("ControlOrMeta+d");
await page.waitForTimeout(600);
const keysAt = () => page.evaluate(() => document.activeElement.dataset.id ?? document.activeElement.className);
const withKeys = await keysAt();
let now = await read(), copy = named(now, "Shop server 2");
check("Cmd or Ctrl and D makes a copy with the next free name", !!copy && now.nodes.length === doc.nodes.length + 1, now.nodes.map((n) => n.label).join(", "));
check("in the same subnet, with the same security group, and without the arrows", linesOf(now, copy.id).join() === linesOf(doc, server).filter((l) => !/reads|routes/.test(l)).join(), linesOf(now, copy.id).join());
check("it lies clear of everything, in its box", apart(await box(copy.id), await box(server)) && holds(await box(zoneA), await box(copy.id)) && apart(await box(copy.id), await box(zoneB)));
check("it is selected, has the keys, and its settings are open", (await picked()).join() === copy.id && withKeys === copy.id && await settings.getByLabel("Name", { exact: true }).first().inputValue() === "Shop server 2", withKeys);
check("one line says so and offers the arrows", await said() === "Shop server 2 added." && (await offered()).join() === "Also copy its 2 connections,Undo", `${await said()} ${await offered()}`);
await offer.getByRole("button", { name: "Also copy its 2 connections" }).click();
await page.waitForTimeout(300);
now = await read();
check("one press copies them too", linesOf(now, copy.id).join() === linesOf(doc, server).join() && await said() === "The 2 connections are copied too.", await said());
await undo();
check("Undo takes all of it back", sorted(await read()) === sorted(doc));

// ---- the button in the settings, and copy and paste -------------------------------------------------------------------------------
await nothingPicked();
await take(orders);
await settings.getByRole("button", { name: "Duplicate", exact: true }).click();
await page.waitForTimeout(500);
check("the settings have a button for it", !!named(await read(), "Orders 2") && await settings.getByLabel("Name", { exact: true }).first().inputValue() === "Orders 2");
await undo();
await nothingPicked();
await take(files);
await page.keyboard.press("ControlOrMeta+c");
await page.keyboard.press("ControlOrMeta+v");
await page.waitForTimeout(400);
await page.keyboard.press("ControlOrMeta+v");
await page.waitForTimeout(400);
now = await read();
check("copy and paste work, and each paste is one more", !!named(now, "Files 2") && !!named(now, "Files 3") && now.nodes.length === doc.nodes.length + 2);
check("on places of their own", apart(await box(named(now, "Files 2").id), await box(named(now, "Files 3").id)) && apart(await box(files), await box(named(now, "Files 2").id)));
const field = settings.getByLabel("Name", { exact: true }).first();
await field.fill("Pictures");
await field.press("ControlOrMeta+a");
await field.press("ControlOrMeta+c");
await field.press("End");
await field.press("ControlOrMeta+v");
await field.press("ControlOrMeta+d");
await page.waitForTimeout(400);
now = await read();
check("in a field these keys belong to the text", await field.inputValue() === "PicturesPictures" && now.nodes.length === doc.nodes.length + 2, await field.inputValue());
// A list to choose from holds no text, so there the keys are for the service.
await settings.getByRole("combobox", { name: "Connect to" }).focus();
await page.keyboard.press("ControlOrMeta+d");
await page.waitForTimeout(500);
check("but in a list they are for the service", !!named(await read(), "PicturesPictures 2"));
await undo();
await take(named(now, "PicturesPictures").id);
for (const name of ["Files 2", "PicturesPictures"]) { await select(page, named(now, name).id); await page.keyboard.press("Backspace"); await page.waitForTimeout(250); }
await nothingPicked();
check("the design is as it was", sorted(await read()) === sorted(doc));

// ---- the menu ---------------------------------------------------------------------------------------------------------------------
const items = () => menu.locator("[role=menuitem]").evaluateAll((all) => all.map((e) => e.getAttribute("aria-label") ?? e.firstChild.textContent.trim()));
await take(server, "right");
check("the right mouse button opens a menu for a service", (await items()).join() === "Duplicate,Settings,Delete", (await items()).join());
await page.keyboard.press("ArrowDown");
check("the arrow keys go through it", await page.evaluate(() => document.activeElement.textContent) === "Settings");
await page.keyboard.press("Enter");
await page.waitForTimeout(400);
check("Settings opens the settings", await menu.count() === 0 && await settings.getByLabel("Name", { exact: true }).first().inputValue() === "Shop server");
await nothingPicked();
await card(files).focus();
await page.keyboard.press("Shift+F10");
await page.waitForTimeout(200);
check("Shift and F10 open it without a mouse, for the service with the keys", (await items()).join() === "Duplicate,Settings,Delete" && (await picked()).join() === files);
await page.keyboard.press("Escape");
check("Escape closes it and goes back", await menu.count() === 0 && await keysAt() === files);
await page.keyboard.press("ContextMenu");
await page.waitForTimeout(200);
check("so does the Menu key", await menu.count() === 1);
await page.keyboard.press("ControlOrMeta+d");
await page.waitForTimeout(400);
check("the keys that stand beside Duplicate work while the menu is open", await menu.count() === 0 && await said() === "Files 2 added.", await said());
await undo();
await card(files).focus();
await page.keyboard.press("ContextMenu");
await page.waitForTimeout(200);
await menu.getByRole("menuitem", { name: /^Delete/ }).click();
await page.waitForTimeout(300);
check("Delete in the menu deletes, and can be undone", await card(files).count() === 0 && await said() === "Files deleted.", await said());
await undo();
check("nothing else has changed", sorted(await read()) === sorted(doc));

// ---- Alt and a drag ------------------------------------------------------------------------------------------------------------------
await fit(page);
let at = await box(server), b = await box(zoneB);
const alt = async (key) => { await page.keyboard[key]("Alt"); await page.waitForTimeout(60); };
await pull(server, { x: b.x + 10, y: b.y + b.height * 0.35 }, () => alt("down"));
check("with Alt the service stays and a copy goes with the mouse", near((await box(server)).x, at.x) && near((await box(server)).y, at.y) && await page.locator(".service-node", { hasText: "Shop server 2" }).count() === 1);
check("the box under the copy says what will happen", (await page.locator(".drop-hint").allInnerTexts()).join() === "Into App zone B", (await page.locator(".drop-hint").allInnerTexts()).join());
await letGo();
await alt("up");
now = await read();
copy = named(now, "Shop server 2");
check("the drop puts it there, in its new box", !!copy && now.edges.some((e) => e.from === copy.id && e.to === zoneB) && !now.edges.some((e) => e.from === copy.id && e.to === zoneA) && linesOf(now, server).join() === linesOf(doc, server).join());
check("and says so in the same line", await said() === "Shop server 2 added to App zone B." && (await offered())[0] === "Also copy its 2 connections", await said());
await undo();
check("Undo takes it back", sorted(await read()) === sorted(doc));
at = await box(server); b = await box(zoneB);
await pull(server, { x: b.x + 10, y: b.y + b.height * 0.35 }, () => alt("down"));
await alt("up");
check("when Alt is let go on the way, the service itself is moved", await page.locator(".service-node", { hasText: "Shop server 2" }).count() === 0 && !near((await box(server)).x, at.x, 20));
await letGo();
check("and nothing is copied", (await read()).nodes.length === doc.nodes.length && await said() === "Shop server is now in App zone B.", await said());
await undo();

// ---- a box is copied with what is in it ------------------------------------------------------------------------------------------------
await nothingPicked();
await take(zoneA);
await settings.getByLabel(/address range|CIDR/i).first().fill("10.0.7.0/24");
await nothingPicked();
const withRange = await read();
await take(zoneA);
await page.keyboard.press("ControlOrMeta+d");
await page.waitForTimeout(700);
now = await read();
const zone2 = named(now, "App zone A 2"), server2 = named(now, "Shop server 2");
check("a subnet is copied with the server in it", !!zone2 && !!server2 && now.edges.some((e) => e.from === server2.id && e.to === zone2.id) && now.edges.some((e) => e.from === zone2.id && e.to === vpc), JSON.stringify([zone2, server2, now.edges]));
check("it does not take over the address range, it gets the first free one, and the line says which", zone2.cidr_block === "10.0.0.0/24" && named(now, "App zone A").cidr_block === "10.0.7.0/24" && await said() === "App zone A 2 added, with Shop server 2 in it. It gets 10.0.0.0/24 in eu-west-1a." && await settings.getByLabel(/address range|CIDR/i).first().inputValue() === "10.0.0.0/24", await said());
const inLine = [await box(zoneA), await box(zone2.id)];
check("the copied subnet is in line with the other one", near(inLine[0].x, inLine[1].x) || near(inLine[0].y, inLine[1].y), JSON.stringify(inLine));
check("the boxes do not lie on each other", apart(await box(zone2.id), await box(zoneA)) && apart(await box(zone2.id), await box(zoneB)) && holds(await box(vpc), await box(zone2.id)) && holds(await box(zone2.id), await box(server2.id)), JSON.stringify([await box(vpc), await box(zoneA), await box(zoneB), await box(zone2.id), await box(server2.id)]));
await undo();
check("Undo takes the box and its contents back", sorted(await read()) === sorted(withRange));
doc = withRange;

// ---- several parts ---------------------------------------------------------------------------------------------------------------------
await nothingPicked();
await fit(page);
const both = async (...ids) => { await nothingPicked(); for (const id of ids) { await page.keyboard.down("Shift"); await take(id); await page.keyboard.up("Shift"); } };
const view = () => page.locator(".react-flow__viewport").getAttribute("style");
const before = await view();
await both(orders, files);
check("Shift and a click select several, without opening settings or moving the view", (await picked()).sort().join() === [orders, files].sort().join() && await settings.count() === 0 && await view() === before);
const buttons = await bar.getByRole("button").evaluateAll((all) => all.map((e) => e.getAttribute("aria-label") ?? e.innerText));
check("a bar offers what can be done with them", (await bar.innerText()).startsWith("2 selected") && buttons.join() === "Align left,Align middle,Align right,Align top,Align centre,Align bottom,Same gaps across,Same gaps down,Duplicate,Delete", buttons.join());
check("the same gaps need three", await bar.getByRole("button", { name: "Same gaps down" }).getAttribute("aria-disabled") === "true");
await page.keyboard.press("Shift+ArrowRight");
await page.waitForTimeout(700);
await both(orders);
await page.keyboard.press("Shift+ArrowRight");
await page.waitForTimeout(700);
await both(orders, files);
check("they are not in line now", !near((await box(orders)).x, (await box(files)).x, 5));
await bar.getByRole("button", { name: "Align left" }).click();
await page.waitForTimeout(300);
check("Align left lines them up, in one line that can be undone", near((await box(orders)).x, (await box(files)).x) && await said() === "Lined up on the left." && (await offered()).join() === "Undo", await said());
check("and the design is the same", sorted(await read()) === sorted(doc));
await bar.getByRole("button", { name: "Align left" }).click();
await page.waitForTimeout(200);
check("a second press leaves the line and its Undo", await said() === "Lined up on the left." && (await offered()).join() === "Undo", await said());
await undo();
check("Undo puts them back", !near((await box(orders)).x, (await box(files)).x, 5));
await bar.getByRole("button", { name: "Align left" }).click();
await page.waitForTimeout(200);
await offer.getByRole("button", { name: /Close|Dismiss|×/ }).click();
await bar.getByRole("button", { name: "Align left" }).click();
await page.waitForTimeout(200);
check("a button that has nothing to do says so", await said() === "They are in line already.", await said());
await both(orders, server);
await page.keyboard.press("ControlOrMeta+d");
await page.waitForTimeout(600);
now = await read();
const [o2, s2] = [named(now, "Orders 2"), named(now, "Shop server 2")];
check("two copies have the arrow between them, and only the other one is offered", now.edges.some((e) => e.from === s2.id && e.to === o2.id) && !now.edges.some((e) => e.from === s2.id && e.to === files) && await said() === "Shop server 2 and Orders 2 added." | await said() === "Orders 2 and Shop server 2 added." && (await offered())[0] === "Also copy their connection", `${await said()} ${await offered()}`);
check("both copies are selected", (await picked()).sort().join() === [o2.id, s2.id].sort().join());
await undo();
await both(server, orders, files);
await nothingPicked();
await card(orders).focus();
await page.keyboard.press("Shift+Enter");
await card(files).focus();
await page.keyboard.press("Shift+Enter");
await page.waitForTimeout(200);
check("Shift and Enter pick several without a mouse, and a screen reader hears how many", (await picked()).sort().join() === [orders, files].sort().join() && await settings.count() === 0 && await bar.count() === 1 && await page.locator("[id^=react-flow__aria-live]").innerText() === "2 parts selected.", `${await picked()} ${await page.locator("[id^=react-flow__aria-live]").allInnerTexts()}`);
await page.keyboard.press("Shift+F10");
await page.waitForTimeout(200);
check("and the menu is for all of them", (await items()).includes("Align left"));
await page.keyboard.press("Escape");
await nothingPicked();
{ // A frame drawn with Shift around the database and the bucket.
  const [p, q] = [await box(orders), await box(files)];
  await page.keyboard.down("Shift");
  await page.mouse.move(p.x - 20, p.y - 20);
  await page.mouse.down();
  await page.mouse.move(q.x + q.width + 20, q.y + q.height + 20, { steps: 10 });
  await page.mouse.up();
  await page.keyboard.up("Shift");
  await page.waitForTimeout(200);
  check("a frame drawn with Shift selects what is in it", (await picked()).sort().join() === [orders, files].sort().join() && await bar.count() === 1, (await picked()).join());
  await page.mouse.click(p.x + 40, p.y + 30, { button: "right" });
  await page.waitForTimeout(200);
  check("and its menu is for all of them", (await items()).includes("Align left"));
  await page.keyboard.press("Escape");
}
// With Cmd or Ctrl held, React Flow would take along what is selected.
await nothingPicked();
await take(orders);
{
  const [p, q] = [await box(orders), await box(files)];
  await page.keyboard.down("ControlOrMeta");
  await pull(files, { x: q.x + 60, y: q.y + 20 });
  check("Cmd or Ctrl and a drag move only what is dragged", near((await box(files)).x, q.x + 60) && near((await box(orders)).x, p.x));
  await letGo();
  await page.keyboard.up("ControlOrMeta");
}
await both(server, orders, files);
const names3 = await (async () => { const b3 = await box(orders); await page.mouse.click(b3.x + 14, b3.y + 12, { button: "right" }); await page.waitForTimeout(200); return items(); })();
check("the menu of several has the ways to line them up", names3.join() === "Duplicate,Delete,Align left,Align middle,Align right,Align top,Align centre,Align bottom,Same gaps across,Same gaps down", names3.join());
await page.keyboard.press("Escape");
await bar.getByRole("button", { name: "Delete" }).click();
await page.waitForTimeout(300);
check("Delete takes all of them", await said() === "3 services deleted." && await card(orders).count() === 0, await said());
await undo();
check("and Undo brings them back", sorted(await read()) === sorted(doc));

// ---- the arrow keys --------------------------------------------------------------------------------------------------------------------
await nothingPicked();
await take(files);
await settings.getByRole("button", { name: "Close service settings" }).click();
await fit(page);
await take(files);
await card(files).focus();
const zoom = () => page.locator(".react-flow__viewport").evaluate((e) => new DOMMatrix(getComputedStyle(e).transform).a);
at = await box(files);
await page.keyboard.press("ArrowRight");
let to = await box(files);
check("an arrow key moves a service by 1", near(to.x - at.x, await zoom(), 0.2), `${to.x - at.x} at zoom ${await zoom()}`);
await page.keyboard.press("Shift+ArrowDown");
check("and with Shift by 10", near((await box(files)).y - to.y, 10 * await zoom(), 0.3), `${(await box(files)).y - to.y}`);
await page.waitForTimeout(700);

// ---- lines while something is dragged ---------------------------------------------------------------------------------------------------
const marks = page.getByTestId("snap-lines");
const upright = () => marks.locator('[data-level="x"]').count();
await nothingPicked();
await fit(page);
let o = await box(orders);
at = await box(files);
await pull(files, { x: o.x + 4, y: o.y + 210 });
check("4 px from being level, the service goes there, with a thin line and the distance", near((await box(files)).x, o.x, 0.6) && await upright() === 1 && /^\d+$/.test((await marks.locator("text").first().textContent()) ?? ""), `${(await box(files)).x} and ${o.x}`);
await page.mouse.move(o.x + 16 + 9, o.y + 210 + 14, { steps: 4 });
await page.waitForTimeout(60);
// The mouse of the browser goes by whole pixels, the drawing does not.
check("9 px away it does not", near((await box(files)).x, o.x + 9, 1) && await upright() === 0, `${(await box(files)).x - o.x}`);
await page.mouse.move(o.x + 16 + 4, o.y + 210 + 14, { steps: 4 });
await page.waitForTimeout(60);
await page.keyboard.down("ControlOrMeta");
await page.waitForTimeout(60);
check("with Cmd or Ctrl it goes where the mouse goes", near((await box(files)).x, o.x + 4, 1) && await marks.count() === 0, `${(await box(files)).x - o.x}, ${await marks.count()} lines`);
await page.keyboard.up("ControlOrMeta");
await page.waitForTimeout(60);
await letGo();
check("the drop leaves it level", near((await box(files)).x, (await box(orders)).x, 0.6) && await marks.count() === 0);

// Three in a row with the same gaps.
const jobs = await add("queue/stream", "aws_sqs_queue", 1000, 760, "Jobs");
await fit(page);
o = await box(orders);
let f = await box(files);
const gap = f.y - o.y - o.height;
await pull(jobs, { x: f.x + 60, y: f.y + f.height + gap + 3 });
check("the same gap twice is shown at both gaps", await marks.locator('[data-gap="y"]').count() === 2 && near((await box(jobs)).y - f.y - f.height, gap, 0.7), `${await marks.locator('[data-gap="y"]').count()} gaps, ${(await box(jobs)).y - f.y - f.height} and ${gap}`);
await letGo();

// ---- the rulers ----------------------------------------------------------------------------------------------------------------------------
const rulers = page.getByTestId("rulers"), line = page.locator(".ruler-line"), toggle = page.getByTestId("show-rulers");
await nothingPicked();
doc = await read();
check("the rulers are there", await toggle.getAttribute("aria-pressed") === "true" && await rulers.locator(".ruler").count() === 2);
const zeroOf = () => rulers.locator('.ruler[data-along="x"] text').evaluateAll((all) => { const r = all.find((t) => t.textContent === "0").getBoundingClientRect(); return r.x - 3; });
const origin = () => page.locator(".react-flow__viewport").evaluate((e) => e.getBoundingClientRect().x + 0);
check("their zero is the zero of the drawing", near(await zeroOf(), await origin(), 2), `${await zeroOf()} and ${await origin()}`);
await page.locator(".react-flow__controls-zoomout").click();
await page.waitForTimeout(400);
check("also after zooming", near(await zeroOf(), await origin(), 2), `${await zeroOf()} and ${await origin()}`);
await fit(page);
await take(files);
f = await box(files);
const extent = await rulers.locator('.ruler[data-along="x"] .ruler-extent').boundingBox();
check("they show how far the selected service reaches", near(extent.x, f.x) && near(extent.width, f.width), JSON.stringify([extent, f]));
await page.mouse.move(f.x + 40, f.y - 30);
const pointer = await rulers.locator('.ruler[data-along="x"] .ruler-pointer').boundingBox();
check("and where the mouse is", near(pointer.x, f.x + 40), `${pointer.x} and ${f.x + 40}`);
await nothingPicked();
await fit(page);
const stage = await page.locator(".canvas-stage").boundingBox();
f = await box(files);
await page.mouse.move(stage.x + 10, stage.y + 300);
await page.mouse.down();
await page.mouse.move(f.x - 80, stage.y + 320, { steps: 8 });
check("a line comes out of the ruler, which says where it is", await line.count() === 1 && /^-?\d+$/.test(await rulers.locator(".ruler-place").innerText()));
await page.mouse.up();
await page.waitForTimeout(200);
let l = await line.locator("span").boundingBox();
check("it stays where it is let go", near(l.x, f.x - 80, 1.5), `${l.x} and ${f.x - 80}`);
await pull(files, { x: l.x + 4, y: f.y + 6 });
check("a service snaps to it", near((await box(files)).x, l.x, 1), `${(await box(files)).x} and ${l.x}`);
await letGo();
// Being level never changes which box a service falls into. A third of it on a box is in the box, so a line is put 3 px
// past that point: from before it the service does not go there, from after it, it does.
await page.keyboard.press("ControlOrMeta+z");
const [zone, card3] = [await box(zoneA), await box(server)], third = zone.x + zone.width - card3.width / 3;
await page.mouse.move(l.x, stage.y + 60);
await page.mouse.down();
await page.mouse.move(third + 3, stage.y + 60, { steps: 6 });
await page.mouse.up();
await page.waitForTimeout(200);
const hints = async () => (await page.locator(".drop-hint").allInnerTexts()).sort().join();
await pull(server, { x: third - 2, y: zone.y + 71 });
const [inBoth, there] = [await hints(), (await box(server)).x];
await page.mouse.move(third + 6 + 16, zone.y + 71 + 14, { steps: 4 });
await page.waitForTimeout(60);
const [inOne, then] = [await hints(), (await box(server)).x];
await page.mouse.move(card3.x + 16, card3.y + 14, { steps: 6 });
await page.waitForTimeout(60);
await letGo();
check("a line never pulls a service into or out of a box", /A/.test(inBoth) && /B/.test(inBoth) && near(there, third - 2, 1), `${inBoth} at ${there - third}`);
check("but in the same boxes it does", inOne === "Into App zone B" && near(then, third + 3, 1), `${inOne} at ${then - third}`);
check("and the line is where it was put", sorted(await read()) === sorted(doc));
l = await line.locator("span").boundingBox();
await page.mouse.move(l.x, stage.y + 60);
await page.mouse.down();
await page.mouse.move(l.x - 50, stage.y + 70, { steps: 5 });
await page.mouse.up();
await page.waitForTimeout(200);
check("it is moved by dragging", near((await line.locator("span").boundingBox()).x, l.x - 50, 1.5));
check("lines are never in the design", sorted(await read()) === sorted(doc));
await line.focus();
l = await line.locator("span").boundingBox();
await page.keyboard.press("Shift+ArrowRight");
check("the arrow keys move it", near((await line.locator("span").boundingBox()).x - l.x, 10 * await zoom(), 1));
await select(page, files);
await line.focus();
await page.keyboard.press("Delete");
await page.waitForTimeout(200);
check("Delete removes the line and not the service that is selected", await line.count() === 0 && await card(files).count() === 1);
await nothingPicked();
await page.mouse.move(stage.x + 400, stage.y + 10);
await page.mouse.down();
await page.mouse.move(stage.x + 400, stage.y + 200, { steps: 5 });
await page.mouse.up();
check("a level line comes from the other ruler", await line.getAttribute("data-axis") === "y");
await page.waitForTimeout(150);
await page.mouse.move(stage.x + 60, stage.y + 200);
await page.mouse.down();
await page.mouse.move(stage.x + 60, stage.y + 8, { steps: 5 });
await page.mouse.up();
await page.waitForTimeout(150);
check("dragged back, it is gone", await line.count() === 0);
// Read at once: a Delete that comes quickly must not find the services that are selected.
await tool(page, "line-down");
check("without a mouse a line comes from the menu, and has the keys", await line.count() === 1 && await page.evaluate(() => document.activeElement.matches(".ruler-line")));
await toggle.click();
check("without the rulers there are no lines either", await rulers.count() === 0 && await line.count() === 0);
await page.reload();
await page.waitForTimeout(900);
check("the choice is remembered", await toggle.getAttribute("aria-pressed") === "false" && await rulers.count() === 0);
await toggle.click();
await page.reload();
await page.waitForTimeout(900);
check("both ways", await toggle.getAttribute("aria-pressed") === "true" && await rulers.count() === 1);

// ---- a copy when the original is not on the drawing ------------------------------------------------------------------------------------------
// Copied in one design and pasted into another, and a box that is copied while the network is hidden.
await loadTemplate(page, "simple-aws-network");
if (await shown.getAttribute("aria-pressed") === "false") { await shown.click(); await page.waitForTimeout(700); }
await fit(page);
await nothingPicked();
await take("aws_instance.simple");
await page.keyboard.press("ControlOrMeta+c");
await loadTemplate(page, "three-tier-vpc");
doc = await read();
const onStage = async () => { const s = await page.locator(".react-flow").boundingBox(); return (await page.locator(".react-flow__node").evaluateAll((all) => all.map((e) => { const r = e.getBoundingClientRect(); return { x: r.x, y: r.y, width: r.width, height: r.height }; }))).every((r) => r.width > 0 && holds(s, r)); };
await page.locator(".canvas-stage").focus();
await page.keyboard.press("ControlOrMeta+v");
await page.waitForTimeout(900);
now = await read();
const [guest] = now.nodes.filter((n) => !doc.nodes.some((o) => o.id === n.id));
check("a service is pasted into another design, without what it used in its own", now.nodes.length === doc.nodes.length + 1 && guest.service_id === "aws_instance" && guest.label === "Private application (EC2)" && linesOf(now, guest.id).length === 0, JSON.stringify(guest));
check("beside what is there, and all of it can be seen", await onStage() && (await page.locator(".react-flow__node").evaluateAll((all, id) => { const at = (e) => e.getBoundingClientRect(), own = at(all.find((e) => e.dataset.id === id)); return all.filter((e) => e.dataset.id !== id && at(e).right > own.left && at(e).left < own.right && at(e).bottom > own.top && at(e).top < own.bottom).length; }, guest.id)) === 0);
await undo();
await nothingPicked();
await take("aws_db_instance.db");
await page.keyboard.press("ControlOrMeta+c");
const was = await box("aws_db_instance.db");
await page.keyboard.press("Delete");
await page.waitForTimeout(400);
check("after Delete the keys are still on the drawing", await page.evaluate(() => !!document.activeElement.closest(".canvas-stage")), await page.evaluate(() => document.activeElement.tagName));
await page.keyboard.press("ControlOrMeta+v");
await page.waitForTimeout(700);
now = await read();
const back = now.nodes.find((n) => !doc.nodes.some((o) => o.id === n.id));
check("deleted and pasted, it is back in its place", near((await box(back.id)).x, was.x, 2) && near((await box(back.id)).y, was.y, 2), JSON.stringify([was, await box(back.id)]));
await loadTemplate(page, "three-tier-vpc");
doc = await read();
await nothingPicked();
const title = await box("aws_subnet.private_a");
await page.mouse.click(title.x + 30, title.y + 10);
await page.waitForTimeout(300);
await shown.click();
await page.waitForTimeout(700);
await settings.getByRole("button", { name: "Duplicate", exact: true }).click();
await page.waitForTimeout(900);
now = await read();
const newBox = now.nodes.find((n) => !doc.nodes.some((o) => o.id === n.id));
check("a box that is copied while the network is hidden brings the network back", now.nodes.length === doc.nodes.length + 1 && await shown.getAttribute("aria-pressed") === "true" && await card(newBox.id).count() === 1 && holds(await box("aws_vpc.main"), await box(newBox.id)) && await onStage());
await undo();
check("and Undo takes both back", sorted(await read()) === sorted(doc) && await shown.getAttribute("aria-pressed") === "false", `${await shown.getAttribute("aria-pressed")} ${sorted(await read()) === sorted(doc)}`);
await shown.click();
await page.waitForTimeout(600);

// ---- only in Draw ----------------------------------------------------------------------------------------------------------------------------
await loadTemplate(page, "three-tier-vpc");
doc = await read();
await mode(page, "simulate");
check("the other steps have no rulers and no tools", await rulers.count() === 0 && await toggle.count() === 0);
await take("aws_lb.web");
await page.keyboard.press("ControlOrMeta+d");
await page.waitForTimeout(300);
await mode(page, "design");
check("and the keys copy nothing there", sorted(await read()) === sorted(doc));

await close();
done("44-canvas-tools");
