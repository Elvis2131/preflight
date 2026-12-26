// The drawing and the design say the same, also when a drag does not end as planned: a second finger, Undo, typing or
// Delete in the middle of one. And after a box, a group or the kind of a part changed, a row of key presses, two boxes
// that are dragged together, and in a design with 200 services.
import { open, openAsProject, check, done, drop, select, tool } from "./lib.mjs";

const n = (id, type, service_id, label, more = {}) => ({ id, type, label, capability: {}, service_id, ...more });
const inside = (from, to) => ({ id: `in:${from}:${to}`, type: "contained_in", from, to }), arrow = (from, to) => ({ id: `to:${from}:${to}`, type: "routes_to", from, to });
const SHOP = {
  nodes: [n("vpc", "network_boundary", "aws_vpc", "Shop network"), n("a", "network_boundary", "aws_subnet", "App zone A", { availability_zone: "eu-west-1a" }),
    n("b", "network_boundary", "aws_subnet", "App zone B", { availability_zone: "eu-west-1b" }), n("app", "compute", "aws_instance", "Shop app"), n("lb", "load_balancer", "aws_lb", "Shop entry")],
  edges: [inside("a", "vpc"), inside("b", "vpc"), inside("app", "a"), inside("lb", "a"), inside("lb", "b"), arrow("lb", "app")],
};

// ---- what the design says, what the drawing shows, and whether they agree --------------------------------------------------
const on = (page) => {
  const card = (id) => page.locator(`.react-flow__node[data-id="${id}"]`), box = (id) => card(id).boundingBox(), offer = page.getByTestId("undo-offer");
  const settle = () => page.waitForTimeout(750);
  const read = async () => {
    await tool(page, "canvas-json-toggle");
    const doc = JSON.parse(await page.locator("pre").evaluateAll((all) => all.map((p) => p.textContent).find((t) => t.includes('"nodes"'))));
    await tool(page, "canvas-json-toggle");
    return doc;
  };
  const start = async (doc) => {
    await openAsProject(page, doc);
    if (await page.getByTestId("show-network").getAttribute("aria-pressed") === "false") { await page.getByTestId("show-network").click(); await page.waitForTimeout(500); }
  };
  const drawn = () => page.locator(".react-flow__node").evaluateAll((all) => all.map((el) => {
    const { e, f } = new DOMMatrix(getComputedStyle(el).transform);
    return { id: el.dataset.id, x: e, y: f, w: el.offsetWidth, h: el.offsetHeight, box: el.querySelector("[data-container]")?.dataset.container, says: el.querySelector(".node-configuration-summary")?.title ?? "" };
  }));
  const said = async () => (await offer.getAttribute("data-shown")) === "true" ? (await offer.innerText()).split("\n")[0].trim() : "";
  const undo = async () => { await offer.getByRole("button", { name: "Undo" }).click(); await settle(); };
  const hold = async (id) => { const at = await box(id); await page.mouse.move(at.x + 14, at.y + 10); await page.mouse.down(); return { x: at.x + 14, y: at.y + 10 }; };
  return { page, card, box, settle, read, start, drawn, said, undo, hold, settings: page.locator(".inspector-panel") };
};
function placeOf(doc, id) {
  const service = new Map(doc.nodes.map((x) => [x.id, x.service_id])), found = new Set();
  const visit = (at) => doc.edges.forEach((e) => { if (e.type === "contained_in" && e.from === at && !found.has(e.to)) { found.add(e.to); visit(e.to); } });
  visit(id);
  const of = (kind) => [...found].filter((x) => service.get(x) === kind).sort();
  return { subnets: of("aws_subnet"), vpc: of("aws_vpc")[0] };
}
// A part lies in a box when a third of it does, or when it bridges the space between two of them in one VPC and each has
// three eighths of what can lie on both, and 12 px. What cannot be seen from where it lies stands on the card.
async function agrees(what, { read, drawn }) {
  const doc = await read(), shown = await drawn(), label = new Map(doc.nodes.map((x) => [x.id, x.label])), wrong = [];
  const share = (p, b) => { const w = Math.min(p.x + p.w, b.x + b.w) - Math.max(p.x, b.x), h = Math.min(p.y + p.h, b.y + b.h) - Math.max(p.y, b.y); return w > 0 && h > 0 ? w * h / (p.w * p.h) : 0; };
  const both = (p, a, b) => [["x", "w"], ["y", "h"]].some(([at, long]) => {
    const gap = Math.max(a[at], b[at]) - Math.min(a[at] + a[long], b[at] + b[long]), enough = Math.min(1 / 3, 3 / 8 * (1 - gap / p[long])) - 1e-6;
    const [first, last] = a[at] <= b[at] ? [a, b] : [b, a], seen = Math.min(first[at] + first[long] - p[at], p[at] + p[long] - last[at]) >= 12;
    return gap >= 0 && seen && Math.min(share(p, a), share(p, b)) >= enough;
  });
  const netOf = (b) => shown.filter((v) => v.box === "aws_vpc").sort((v, w) => share(b, w) - share(b, v))[0]?.id;
  const under = (p, kind) => { const boxes = shown.filter((b) => b.box === kind && b.id !== p.id); return boxes.filter((b) => share(p, b) >= 1 / 3 - 1e-6 || (kind === "aws_subnet" && boxes.some((o) => o !== b && netOf(o) === netOf(b) && both(p, o, b)))).map((b) => b.id).sort(); };
  for (const p of shown) {
    if (!label.has(p.id)) { wrong.push(`${p.id} is not in the design`); continue; }
    const place = placeOf(doc, p.id), kind = doc.nodes.find((x) => x.id === p.id).service_id;
    if (kind === "aws_vpc" || kind === "aws_security_group" || kind === "aws_db_subnet_group") continue;
    if (kind === "aws_subnet") { if (under(p, "aws_vpc")[0] !== place.vpc) wrong.push(`${label.get(p.id)} lies in ${under(p, "aws_vpc")}, the design says ${place.vpc}`); continue; }
    const lies = under(p, "aws_subnet");
    if (lies.join() !== place.subnets.join() && (lies.some((s) => !place.subnets.includes(s)) || !place.subnets.every((s) => p.says.includes(label.get(s))))) wrong.push(`${label.get(p.id)} lies in ${lies}, the design says ${place.subnets}`);
  }
  check(`${what}: the drawing and the design agree`, wrong.length === 0, wrong.join("; "));
  return doc;
}
const same = (a, b) => JSON.stringify([a.nodes, [...a.edges].sort((x, y) => x.id < y.id ? -1 : 1)]) === JSON.stringify([b.nodes, [...b.edges].sort((x, y) => x.id < y.id ? -1 : 1)]);

const { page, browser, close } = await open();
const k = on(page), { box, card, settle, read, start, said, undo, hold, settings } = k;

// ---- a drag that something else comes into ------------------------------------------------------------------------------------
await start(SHOP);
const stage = await page.locator(".canvas-stage").boundingBox();
let b = await box("b");
const extra = await drop(page, "compute", "aws_instance", b.x - stage.x + 20, b.y - stage.y + 130);
await settle();
let p = await hold("app");
await page.mouse.move(p.x + 10, p.y + 330, { steps: 6 });
await page.keyboard.press("ControlOrMeta+z");
await page.mouse.move(p.x + 14, p.y + 340, { steps: 3 });
await page.mouse.up();
await settle();
let doc = await agrees("Undo in the middle of a drag", k);
check("Undo in the middle of a drag takes the last service away for good", !doc.nodes.some((x) => x.id === extra) && placeOf(doc, "app").subnets.join() === "a");

await start(SHOP);
await select(page, "app");
p = await hold("app");
b = await box("b");
await page.mouse.move(b.x + 40, b.y + 120, { steps: 6 });
await settings.getByLabel("Name", { exact: true }).first().fill("Renamed");
await page.mouse.move(b.x + 44, b.y + 124, { steps: 2 });
await page.mouse.up();
await settle();
doc = await agrees("a name typed in the middle of a drag", k);
check("the drop counts, with one line and Undo", placeOf(doc, "app").subnets.join() === "b" && await said() === "Renamed is now in App zone B.", await said());
await undo();
doc = await read();
check("which brings back the place and keeps the name", placeOf(doc, "app").subnets.join() === "a" && doc.nodes.find((x) => x.id === "app").label === "Renamed", JSON.stringify([placeOf(doc, "app"), doc.nodes.find((x) => x.id === "app").label]));

await start(SHOP);
p = await hold("app");
b = await box("b");
await page.mouse.move(b.x + 40, b.y + 120, { steps: 6 });
await page.keyboard.press("Delete");
await page.mouse.move(b.x + 60, b.y + 130, { steps: 3 });
await page.mouse.up();
await settle();
doc = await agrees("Delete in the middle of a drag", k);
check("Delete in the middle of a drag deletes it", !doc.nodes.some((x) => x.id === "app"));
await card("lb").focus();
await page.keyboard.press("Enter");
for (let i = 0; i < 12; i++) await page.keyboard.press("Shift+ArrowDown");
await settle();
await agrees("the arrow keys after that", k);

// ---- a row of key presses is one move ----------------------------------------------------------------------------------------
await start(SHOP);
const before = await read(), stood = (await k.drawn()).find((x) => x.id === "app");
await card("app").focus();
await page.keyboard.press("Enter");
for (let i = 0; i < 26; i++) await page.keyboard.press("Shift+ArrowRight");
await settle();
doc = await agrees("a service moved with the keys", k);
check("the keys took it out of its subnet", placeOf(doc, "app").subnets.join() !== "a", placeOf(doc, "app").subnets.join());
await undo();
const back = (await k.drawn()).find((x) => x.id === "app");
check("one Undo brings back the whole way", same(await read(), before) && back.x === stood.x && back.y === stood.y, `${back.x},${back.y} instead of ${stood.x},${stood.y}`);

// ---- a box, a group or a kind that changes ------------------------------------------------------------------------------------
await start({ nodes: [...SHOP.nodes, n("db", "managed_database", "aws_db_instance", "Orders")], edges: SHOP.edges });
const group = await drop(page, "network_boundary", "aws_db_subnet_group", 900 + 110, 560 + 26); // beside the VPC: a card is held by the middle of its first line
await select(page, group);
for (const id of ["a", "b"]) await settings.getByRole("combobox", { name: "Assign Subnets", exact: true }).selectOption(id);
await select(page, "db");
await settings.getByRole("combobox", { name: "Assign DB subnet group", exact: true }).selectOption(group);
await settle();
const grouped = await agrees("a database in a subnet group", k), wide = (await k.drawn()).find((x) => x.id === "vpc").w;
await card(group).focus();
await page.keyboard.press("Enter");
await page.keyboard.press("Delete");
await settle();
doc = await agrees("the subnet group is deleted", k);
check("the database is in no subnet then, and the boxes keep their size", placeOf(doc, "db").subnets.length === 0 && (await k.drawn()).find((x) => x.id === "vpc").w <= wide);
await undo();
check("Undo brings the group and the place back", same(await agrees("the group is back", k), grouped));

await start(SHOP);
const service = settings.locator("label.setting-label", { hasText: /^Service/ }).locator("select");
for (const [kind, name] of [["aws_security_group", "a security group"], ["aws_vpc", "a VPC"]]) {
  await start(SHOP);
  await select(page, "a");
  await service.selectOption(kind);
  await settle();
  await agrees(`a subnet with services becomes ${name}`, k);
}

// ---- two boxes that share a service go together --------------------------------------------------------------------------------
await start(SHOP);
const shop = await read(), was = await k.drawn();
for (const [i, id] of ["a", "b"].entries()) {
  const at = await box(id);
  if (i) await page.keyboard.down("ControlOrMeta");
  await page.mouse.click(at.x + at.width - 14, at.y + at.height - 6);
  if (i) await page.keyboard.up("ControlOrMeta");
}
const corner = await box("a");
await page.mouse.move(corner.x + corner.width - 14, corner.y + corner.height - 6);
await page.mouse.down();
await page.mouse.move(corner.x + corner.width - 14, corner.y + corner.height + 34, { steps: 8 });
const now = await k.drawn(), by = (id) => now.find((x) => x.id === id).y - was.find((x) => x.id === id).y;
await page.mouse.up();
await settle();
check("what lies across both goes along", by("a") > 20 && by("lb") === by("a") && by("b") === by("a"), `${by("a")} ${by("b")} ${by("lb")}`);
check("and that changes no place", same(await agrees("two subnets dragged together", k), shop));

// ---- an arrow from a security group to a box ------------------------------------------------------------------------------------
await start(SHOP);
const rules = await drop(page, "network_boundary", "aws_security_group", 900, 560);
await settle();
for (const [target, line] of [["a", /security group/i], ["vpc", /is now in Shop network\.$/]]) {
  await card(rules).hover();
  const dot = await card(rules).locator(".react-flow__handle.source").first().boundingBox(), at = await box(target);
  await page.mouse.move(dot.x + dot.width / 2, dot.y + dot.height / 2);
  await page.mouse.down();
  await page.mouse.move(at.x + at.width - 30, at.y + 8, { steps: 10 });
  await page.mouse.up();
  await settle();
  check(`an arrow from a security group to ${target === "a" ? "a subnet" : "the VPC"} says what it did`, line.test(await said()) && !/no longer/.test(await said()), await said());
}
doc = await read();
check("a security group belongs to a VPC and never to a subnet", doc.edges.filter((e) => e.type === "contained_in" && e.from === rules).map((e) => e.to).join() === "vpc");

// ---- 200 services -------------------------------------------------------------------------------------------------------------
const many = { nodes: [], edges: [] };
for (let v = 0; v < 4; v++) many.nodes.push(n(`vpc-${v}`, "network_boundary", "aws_vpc", `Network ${v}`));
for (let s = 0; s < 24; s++) { many.nodes.push(n(`net-${s}`, "network_boundary", "aws_subnet", `Zone ${s}`)); many.edges.push(inside(`net-${s}`, `vpc-${s % 4}`)); }
for (let i = 0; i < 200; i++) { many.nodes.push(n(`s-${i}`, "compute", "aws_instance", `Service ${i}`)); many.edges.push(inside(`s-${i}`, `net-${i % 24}`), arrow(`s-${i}`, `s-${(i * 7 + 3) % 200}`)); }
await start(many);
await page.waitForTimeout(1500);
// One that can be seen, wherever the drawing begins.
const hit = await page.evaluate(() => { for (const el of document.querySelectorAll('.react-flow__node[data-id^="s-"]')) { const r = el.getBoundingClientRect(), x = r.x + r.width / 4, y = r.y + r.height / 5; if (document.elementFromPoint(x, y)?.closest(".react-flow__node") === el) return { x, y, id: el.dataset.id }; } });
await page.mouse.move(hit.x, hit.y);
await page.mouse.down();
const began = Date.now();
for (let i = 1; i <= 30; i++) await page.mouse.move(hit.x + 3 * i, hit.y + 2 * i);
const took = Date.now() - began;
await page.mouse.up();
await settle();
// It was minutes when every arrow was worked out at every step. This is no measure of speed, only a limit that a busy computer keeps as well.
check("a service in a design with 200 of them follows the mouse", took < 15_000, `${took} ms for 30 steps`);
await agrees("200 services", k);
await close();

// ---- a second finger on the screen ------------------------------------------------------------------------------------------------
{
  const phone = await open().then(async ({ browser: other }) => ({ other, context: await other.newContext({ viewport: { width: 1600, height: 1000 }, hasTouch: true }) }));
  const touched = await phone.context.newPage(), t = on(touched);
  touched.on("pageerror", (e) => check("no uncaught page error", false, e.message));
  await t.start(SHOP);
  const session = await phone.context.newCDPSession(touched), touch = (type, points) => session.send("Input.dispatchTouchEvent", { type, touchPoints: points.map((q, id) => ({ ...q, id })) });
  const from = await t.box("app"), to = await t.box("b"), first = { x: from.x + 14, y: from.y + 10 }, last = { x: to.x + 40, y: to.y + to.height - 30 };
  await touch("touchStart", [first]);
  for (let i = 1; i <= 8; i++) { await touch("touchMove", [{ x: first.x + (last.x - first.x) * i / 8, y: first.y + (last.y - first.y) * i / 8 }]); await touched.waitForTimeout(30); }
  await touch("touchStart", [last, { x: 900, y: 800 }]);
  await touch("touchMove", [{ x: last.x + 4, y: last.y }, { x: 905, y: 800 }]);
  await touched.waitForTimeout(60);
  await touch("touchEnd", []);
  await t.settle();
  await agrees("a second finger in the middle of a drag", t);
  await phone.other.close();
}
if (browser.isConnected()) await browser.close();
done("45-drawing-is-the-design");
