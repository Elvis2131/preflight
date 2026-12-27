// The arrows of a drawing: where they start and end, what they go around, when their words show, and how one is
// drawn. Everything is measured on the page, for a design made by hand and for every template in each step.
import { open, check, done, drop, connect, fit, loadTemplate, mode, onArrow, select, testDesign, tool, trafficAndLoad } from "./lib.mjs";

const { page, close } = await open();
const saved = async () => {
  await tool(page, "canvas-json-toggle");
  const doc = JSON.parse(await page.locator("pre").first().innerText());
  await tool(page, "canvas-json-toggle");
  return doc;
};
const node = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const box = async (id) => { const b = await node(id).boundingBox(); return { ...b, right: b.x + b.width, bottom: b.y + b.height, midX: b.x + b.width / 2, midY: b.y + b.height / 2 }; };
const dialog = page.getByRole("dialog");
const away = () => page.mouse.move(700, 1000);
const label = (id) => page.locator(`.arrow-label[data-edge="${id}"]`);
// What the drawing shows: every line as points on the page, and every card, box title and piece of text on it.
const picture = () => page.evaluate(() => {
  const rect = (e) => { const { left, top, right, bottom } = e.getBoundingClientRect(); return { left, top, right, bottom }; };
  const lines = [...document.querySelectorAll(".react-flow__edge")].map((edge) => {
    const path = edge.querySelector(".react-flow__edge-path"), length = path.getTotalLength(), m = path.getScreenCTM(), points = [];
    for (let at = 0; at <= length; at += 3) { const p = path.getPointAtLength(at).matrixTransform(m); points.push([p.x, p.y]); }
    return { id: edge.dataset.id, name: edge.getAttribute("aria-label"), points };
  });
  const cards = [...document.querySelectorAll(".react-flow__node")].filter((n) => n.querySelector(".service-node") || n.dataset.id.startsWith("traffic-display:")).map((n) => ({ id: n.dataset.id, ...rect(n) }));
  const words = (e) => { const range = document.createRange(); range.selectNodeContents(e); return rect(range); };
  const titles = [...document.querySelectorAll(".react-flow__node")].filter((n) => !n.querySelector(".service-node") && n.querySelector(".arrow-target.box-title"))
    .flatMap((n) => [...n.querySelectorAll(".network-box-name, .network-box-line, [data-testid='subnet-badge']")].map((e) => {
      const seen = rect(e), text = words(e);
      return { id: n.dataset.id, text: e.textContent, ...seen, right: Math.min(seen.right, text.right), cut: e.scrollWidth > e.clientWidth + 1 };
    }));
  const boxes = [...document.querySelectorAll(".react-flow__node:has(.network-box)")].map((n) => ({ id: n.dataset.id, ...rect(n) }));
  const zoom = new DOMMatrix(getComputedStyle(document.querySelector(".react-flow__viewport")).transform).a;
  const texts = [...document.querySelectorAll(".arrow-words > *, .tested-chip")].filter((e) => e.textContent).map((e) => ({ id: e.dataset.edge, text: e.textContent, ...rect(e) }));
  return { lines, cards, titles, texts, boxes, zoom, stage: rect(document.querySelector('.canvas-stage')) };
});
const inside = ([x, y], b, by = 0) => x > b.left + by && x < b.right - by && y > b.top + by && y < b.bottom - by;
const meet = (a, b, by = 1) => a.left < b.right - by && b.left < a.right - by && a.top < b.bottom - by && b.top < a.bottom - by;
// Two lines share a stretch when they stay on each other for 24 pixels. Lines that cross only meet for a moment.
const share = (a, b) => {
  let together = 0;
  return a.points.some(([x, y]) => (together = b.points.some(([p, q]) => Math.abs(x - p) < 2.5 && Math.abs(y - q) < 2.5) ? together + 1 : 0) >= 8);
};
// Whether an arrow runs beside a border of a box for 24 pixels, closer than 10 of the drawing. Two arrows that go
// through the gap between two subnets that were placed by hand have 6.
const along = ({ points }, b, zoom) => ["left", "right", "top", "bottom"].some((side) => {
  const upright = side === "left" || side === "right", [from, to] = upright ? [b.top, b.bottom] : [b.left, b.right];
  let together = 0, before;
  return points.some(([x, y]) => {
    const [across, on] = upright ? [x, y] : [y, x], straight = Math.abs(across - before) < 0.5; // not where it turns
    before = across;
    return (together = straight && Math.abs(across - b[side]) < 10 * zoom && on > from && on < to ? together + 1 : 0) >= 8;
  });
});
// Each problem of a picture in words, so that a failed check says where to look.
const untidy = ({ lines, cards, titles, texts, boxes, zoom, stage }, whole = true) => [
  ...lines.flatMap((l) => boxes.filter((b) => along(l, b, zoom)).map((b) => `"${l.name}" runs along the border of ${b.id}`)),
  ...titles.flatMap((t, i) => titles.slice(i + 1).filter((o) => meet(t, o)).map((o) => `"${t.text}" lies on "${o.text}"`)),
  ...titles.filter((t) => t.cut).map((t) => `"${t.text}" is cut`),
  ...texts.flatMap((t) => titles.filter((o) => meet(t, o)).map((o) => `"${t.text}" lies on "${o.text}"`)),
  // While a path is followed, only its services are in view.
  ...[...lines.map((l) => ({ text: l.name, left: Math.min(...l.points.map((p) => p[0])), right: Math.max(...l.points.map((p) => p[0])) })), ...texts, ...cards].filter((e) => whole && (e.left < stage.left + 4 || e.right > stage.right - 4)).map((e) => `${e.text ?? e.id} touches the edge of the drawing`),
  ...lines.flatMap((l) => cards.filter((c) => l.points.some((p) => inside(p, c, 2))).map((c) => `"${l.name}" runs over ${c.id}`)),
  ...lines.flatMap((l) => titles.filter((t) => l.points.some((p) => inside(p, t))).map((t) => `"${l.name}" runs through the title of ${t.id}`)),
  ...lines.flatMap((l, i) => lines.slice(i + 1).filter((o) => share(l, o)).map((o) => `"${l.name}" lies on "${o.name}"`)),
  ...texts.flatMap((t) => cards.filter((c) => meet(t, c)).map((c) => `"${t.text}" lies on ${c.id}`)),
  ...texts.flatMap((t, i) => texts.slice(i + 1).filter((o) => o.id !== t.id && meet(t, o)).map((o) => `"${t.text}" lies on "${o.text}"`)),
];

// ---- the dots ----------------------------------------------------------------------------------------------------
const lb = await drop(page, "load_balancer", "aws_lb", 330, 160);
const app = await drop(page, "container_workload", "aws_eks_cluster", 330, 420);
const queue = await drop(page, "queue/stream", "aws_sqs_queue", 760, 420);
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 40 } });
await page.waitForTimeout(500);
const dots = (id) => node(id).locator(".arrow-dot");
const seen = (id) => dots(id).evaluateAll((all) => all.map((d) => Number(getComputedStyle(d).opacity)));
await away();
await page.waitForTimeout(250);
check("before the first arrow a service at rest shows one dot, the one the line on the drawing speaks of", (await seen(app)).filter((o) => o === 1).length === 1 && (await seen(app)).filter((o) => o === 0).length === 3, String(await seen(app)));
await node(app).hover();
await page.waitForTimeout(250);
check("under the mouse it shows a dot on each side", (await seen(app)).length === 4 && (await seen(app)).every((o) => o === 1), String(await seen(app)));
await away();
await page.locator(".more-tools, [data-testid='more-tools']").first().focus();
for (let i = 0; i < 60 && await page.evaluate(() => document.activeElement?.getAttribute("data-id")) !== app; i++) await page.keyboard.press("Tab");
await page.waitForTimeout(250);
check("and when the keyboard reaches it", await page.evaluate(() => document.activeElement?.getAttribute("data-id")) === app && (await seen(app)).every((o) => o === 1), String(await seen(app)));
await away();
const size = async () => Math.min(...(await dots(app).evaluateAll((all) => all.flatMap((d) => { const b = d.getBoundingClientRect(); return [b.width, b.height]; }))));
check("a dot is at least 24 pixels to hit", await size() >= 24, String(await size()));
for (let i = 0; i < 3; i++) await page.locator(".react-flow__controls-zoomout").click();
await page.waitForTimeout(500);
const zoom = await page.locator(".react-flow__viewport").evaluate((v) => new DOMMatrix(getComputedStyle(v).transform).a);
check("also on a drawing that was made small", zoom < 0.75 && await size() >= 23.5, `${zoom} ${await size()}`);
for (let i = 0; i < 3; i++) await page.locator(".react-flow__controls-zoomin").click();
await page.waitForTimeout(500);

// ---- drawing one -------------------------------------------------------------------------------------------------
let drawnIn = false; // the colour of the dots
const drag = async (from, side, to) => {
  const dot = await node(from).locator(`.arrow-dot.react-flow__handle-${side}`).boundingBox();
  await page.mouse.move(dot.x + dot.width / 2, dot.y + dot.height / 2);
  await page.mouse.down();
  await page.mouse.move(to.x, to.y, { steps: 12 });
  drawnIn = await page.locator(".react-flow__connection-path").evaluate((line) => getComputedStyle(line).stroke === getComputedStyle(line.closest(".react-flow").querySelector(".arrow-dot"), "::after").backgroundColor);
  await page.mouse.up();
  await page.waitForTimeout(250);
};
const target = await box(queue);
const where = { "its middle": { x: target.midX, y: target.midY }, "a corner": { x: target.x + 12, y: target.bottom - 8 }, "just beside it": { x: target.midX + 40, y: target.y - 8 }, "its edge": { x: target.midX, y: target.y } };
for (const [i, side] of ["top", "right", "bottom", "left"].entries()) {
  const [words, to] = Object.entries(where)[i];
  await drag(app, side, to);
  // It works, so it is drawn without a question. It goes again before the next one.
  const [arrow, ...more] = (await saved()).edges;
  check(`an arrow starts at the ${side} dot and can be let go at ${words}`, arrow?.from === app && arrow.to === queue && more.length === 0);
  await page.locator(`.react-flow__edge[data-id="${arrow.id}"]`).focus();
  await page.keyboard.press("Enter");
  await dialog.getByRole("button", { name: "Delete connection" }).click();
}
check("the line can be seen while it is drawn", drawnIn);
const self = await box(app), place = ({ x, y }) => `${x} ${y}`;
await drag(app, "right", { x: self.midX, y: self.midY });
check("and drawing one moves nothing", place(await box(app)) === place(self), `${place(self)}, then ${place(await box(app))}`);
check("letting go on the same service makes nothing", await dialog.count() === 0 && (await saved()).edges.length === 0);

// ---- the sides, and the words ------------------------------------------------------------------------------------
await connect(page, lb, app);
await connect(page, app, queue);
await away();
await page.waitForTimeout(250);
check("with an arrow on the drawing, a service at rest shows no dots", (await seen(app)).every((o) => o === 0), String(await seen(app)));
let doc = await saved();
const [first, second] = [doc.edges.find((e) => e.from === lb).id, doc.edges.find((e) => e.from === app).id];
const ends = async (id) => { const { points } = (await picture()).lines.find((l) => l.id === id); return { from: { x: points[0][0], y: points[0][1] }, to: { x: points.at(-1)[0], y: points.at(-1)[1] } }; };
const near = (a, b) => Math.abs(a - b) < 6;
let a = await box(lb), b = await box(app), c = await box(queue), e = await ends(first);
check("an arrow to a service below leaves at the bottom and arrives at the top", near(e.from.y, a.bottom) && near(e.to.y, b.y), JSON.stringify(e));
e = await ends(second);
check("an arrow to a service at the right leaves at the right and arrives at the left", near(e.from.x, b.right) && near(e.to.x, c.x), JSON.stringify(e));
await away();
await page.waitForTimeout(300);
check("an arrow that only carries traffic has no words", await label(first).count() === 0);
check("its name still says them all", (await page.locator(`.react-flow__edge[data-id="${first}"]`).getAttribute("aria-label")).startsWith("Elastic Load Balancing to Amazon EKS. Routes traffic to"), await page.locator(`.react-flow__edge[data-id="${first}"]`).getAttribute("aria-label"));
let line = await onArrow(page, first);
await page.mouse.move(line.x, line.y);
await label(first).waitFor({ timeout: 2000 }).catch(() => undefined);
check("the mouse on it shows them", await label(first).count() === 1 && await label(first).innerText() === "Routes traffic to");
await away();
await page.waitForTimeout(200);
check("and they go with the mouse", await label(first).count() === 0);
await page.locator(`.react-flow__edge[data-id="${first}"]`).focus();
await page.keyboard.press("Shift+Tab");
await page.keyboard.press("Tab");
await page.waitForTimeout(200);
check("the keyboard on it shows them too", await page.evaluate(() => document.activeElement?.getAttribute("data-id")) === first && await label(first).count() === 1);
await page.keyboard.press("Enter");
await dialog.waitFor();
await away();
await page.getByTestId("connection-meaning").selectOption("routes_to:event");
await page.keyboard.press("Escape");
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 40 } });
await away();
await page.waitForTimeout(300);
check("words that say more than that always show", await label(first).count() === 1 && await label(first).innerText() === "Events or messages", await label(first).allInnerTexts().then(String));
await drag(app, "top", { x: c.midX, y: c.midY });
check("drawing an arrow again from another dot opens the one there is", await page.getByTestId("connection-meaning").count() === 1);
await page.keyboard.press("Escape");
check("and makes no second one", (await saved()).edges.length === 2);

// Moving a service moves the sides, and is not a change of the design.
doc = await saved();
const grab = await box(queue);
await page.mouse.move(grab.x + 30, grab.y + 14);
await page.mouse.down();
await page.mouse.move(b.midX - 80, b.bottom + 190, { steps: 15 });
await page.mouse.up();
await page.waitForTimeout(300);
b = await box(app); c = await box(queue); e = await ends(second);
check("an arrow follows a service that is moved to another side", c.y > b.bottom && near(e.from.y, b.bottom) && near(e.to.y, c.y), JSON.stringify(e));
check("the design is the same as before", JSON.stringify(await saved()) === JSON.stringify(doc));
check("the drawing by hand is tidy", untidy(await picture()).length === 0, untidy(await picture()).join("; "));

// ---- into a box, past its name -----------------------------------------------------------------------------------
await tool(page, "clear-architecture");
if (await dialog.count()) await dialog.getByRole("button", { name: /clear/i }).first().click();
await page.waitForTimeout(500);
const put = async (type, service, x, y, name) => {
  const id = await drop(page, type, service, x, y);
  await page.locator(".inspector-panel").getByLabel("Name", { exact: true }).first().fill(name);
  await page.locator(".react-flow__pane").click({ position: { x: 12, y: 700 } });
  await page.waitForTimeout(400);
  return id;
};
await put("network_boundary", "aws_vpc", 300, 260, "Shop network in Ireland, live");
const entry = await put("load_balancer", "aws_lb", 330, 60, "Entry");
await put("network_boundary", "aws_subnet", 330, 340, "Application zone in Ireland A");
const shop = await put("compute", "aws_instance", 345, 420, "Shop");
await connect(page, entry, shop);
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 700 } });
await away();
await page.waitForTimeout(400);
const nested = await picture();
const straight = ((await box(entry)).midX + (await box(shop)).midX) / 2;
check("the names of both boxes are in the way of the shortest line", new Set(nested.titles.filter((t) => t.left < straight && straight < t.right).map((t) => t.id)).size === 2, `${straight} ${JSON.stringify(nested.titles)}`);
check("the arrow goes past the names of the boxes", nested.lines.length === 1 && untidy(nested).length === 0, untidy(nested).join("; "));

// ---- two at once -------------------------------------------------------------------------------------------------
// The next arrow is chosen while the answer about the one before it is on its way into the page. How far on its way
// decides what could go wrong, so it is tried a few steps apart.
await tool(page, "clear-architecture");
if (await dialog.count()) await dialog.getByRole("button", { name: /clear/i }).first().click();
await page.waitForTimeout(500);
const door = await drop(page, "load_balancer", "aws_lb", 80, 300), behind = [];
for (let i = 0; i < 10; i++) behind.push(await drop(page, "compute", "aws_instance", 420 + 260 * (i % 2), 40 + 130 * Math.floor(i / 2)));
await select(page, door);
await page.locator(".inspector-panel").getByLabel("Connect to").waitFor();
const missing = [];
for (let steps = 0; steps < 5; steps++) {
  await page.evaluate(({ now, next, steps }) => {
    const pick = (value) => {
      const list = [...document.querySelectorAll(".inspector-panel label")].find((l) => l.textContent.startsWith("Connect to")).querySelector("select");
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value").set.call(list, value);
      list.dispatchEvent(new Event("change", { bubbles: true }));
    };
    const real = window.fetch;
    window.fetch = async (...args) => {
      const reply = await real(...args);
      if (!String(args[0]).endsWith("/canvas/derive") || !String(args[1]?.body).includes('"candidate"')) return reply;
      window.fetch = real;
      const text = await reply.text(), { port1, port2 } = new MessageChannel();
      let left = steps;
      port1.onmessage = () => { if (left-- > 0) port2.postMessage(0); else pick(next); };
      port2.postMessage(0);
      return new Response(text, { status: reply.status, headers: reply.headers });
    };
    pick(now);
  }, { now: behind[2 * steps], next: behind[2 * steps + 1], steps });
  await page.waitForFunction((from) => !document.querySelector('.react-flow__edge[data-id="connection-preview"]') && !document.querySelector("dialog[open]") && document.querySelectorAll(".react-flow__edge").length > from, 2 * steps - missing.length);
  await page.waitForTimeout(500);
  const drawn = (await saved()).edges.length;
  if (drawn !== 2 * (steps + 1) - missing.length) missing.push(steps);
}
check("an arrow that is chosen just as the one before it is drawn is drawn too", missing.length === 0, `lost after ${missing.join(", ")} steps`);

// ---- every template, in each step ---------------------------------------------------------------------------------
const templates = await page.getByTestId("template-picker").locator("option").evaluateAll((all) => all.map((o) => o.value).filter(Boolean));
check("there are templates to look at", templates.length >= 5, String(templates));
const network = page.getByTestId("show-network");
for (const id of templates) for (const shown of [true, false]) {
  await mode(page, "design");
  await loadTemplate(page, id);
  if (await network.getAttribute("aria-pressed") !== String(shown)) await network.click();
  await fit(page);
  await away();
  await page.waitForTimeout(600);
  const tidy = async (step, whole) => { const found = untidy(await picture(), whole); check(`${id} ${shown ? "with" : "without"} its network is tidy ${step}`, found.length === 0, found.join("; ")); };
  const before = JSON.stringify(await saved());
  await away();
  await tidy("while drawing");
  check(`${id} writes no words that say nothing new`, !(await page.locator(".arrow-label").allInnerTexts()).some((t) => ["Routes traffic to", "Reads / writes data"].includes(t)));
  await testDesign(page);
  await away();
  await tidy("after a test");
  const subnet = page.locator('.react-flow__node:has([data-testid="subnet-badge"])').first();
  if (await subnet.count()) {
    await subnet.click({ position: { x: 24, y: 12 } });
    await away();
    await page.waitForTimeout(250);
    const drawFrom = await subnet.locator(".react-flow__handle").evaluateAll((all) => all.filter((d) => getComputedStyle(d).opacity !== "0" && !d.classList.contains("arrow-target")).length);
    check(`${id}: a chosen subnet shows no dots in a step that draws no arrows`, drawFrom === 0, String(drawFrom));
  }
  await trafficAndLoad(page);
  const follow = page.getByTestId("follow-traffic").first();
  if (await follow.count()) {
    await follow.click();
    await page.getByTestId("traffic-player").waitFor();
    await page.waitForTimeout(500);
    await tidy("while traffic plays", false);
  }
  await mode(page, "failure_lab");
  await select(page, await page.locator(".react-flow__node:has(.service-node)").nth(1).getAttribute("data-id"));
  const answered = page.waitForResponse((r) => r.url().endsWith("/simulate"));
  await page.getByTestId("failures").locator("button").first().click();
  await answered;
  await page.waitForTimeout(3000);
  await tidy("after a fault");
  await mode(page, "design");
  check(`${id} is the same design afterwards`, JSON.stringify(await saved()) === before);
}
await close();
done("41-arrows");
