// The card of one arrow. An arrow that works is drawn without it, so the card is looked at on one that Preflight can't
// check: a database that sends data to EKS. The other way round works.
import { open, check, done, mode, tool, onArrow } from "./lib.mjs";

const { page, close } = await open();
async function drop(nodeType, serviceID, x, y) {
  await page.locator(".canvas-stage").evaluate((stage, item) => {
    const rect = stage.getBoundingClientRect();
    const data = new DataTransfer();
    data.setData("application/preflight-node-type", item.nodeType);
    data.setData("application/preflight-service-id", item.serviceID);
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer: data, clientX: rect.x + item.x, clientY: rect.y + item.y }));
  }, { nodeType, serviceID, x, y });
  await page.waitForTimeout(350);
}
await drop("container_workload", "aws_eks_cluster", 180, 180);
await drop("managed_database", "aws_db_instance", 380, 430);
await page.locator(".react-flow__pane").click({ position: { x: 12, y: 12 } });
await page.waitForTimeout(500);
await tool(page, "arrange-canvas");
await page.waitForTimeout(500);
await tool(page, "canvas-json-toggle");
const read = async () => JSON.parse(await page.locator("pre").innerText());
const initial = await read();
const source = initial.nodes.find((node) => node.service_id === "aws_db_instance").id;
const target = initial.nodes.find((node) => node.service_id === "aws_eks_cluster").id;
const card = () => page.getByRole("dialog").waitFor({ timeout: 3000 });
async function connect(from, to, then = card) {
  const a = await page.locator(`.react-flow__node[data-id="${from}"] .react-flow__handle.source`).first().boundingBox();
  const b = await page.locator(`.react-flow__node[data-id="${to}"] .react-flow__handle.target`).boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 15 });
  await page.mouse.up();
  try { await then(); }
  catch (error) { await page.screenshot({ path: "/tmp/preflight-connection-debug.png" }); console.log("Handle positions", a, b); throw error; }
}
const choose = (type) => page.getByRole("dialog").locator(`[data-connection-type="${type}"]:not([data-purpose])`).click();
// An existing arrow's card stays open after a change, so that the new answer can be read.
const meaning = page.getByTestId("connection-meaning");
const change = async (type) => { await meaning.selectOption(type); await page.keyboard.press("Escape"); };
await connect(source, target);
check("an arrow that can't be checked opens the connection picker", await page.getByRole("heading", { name: "What goes from Amazon RDS to Amazon EKS?" }).waitFor({ timeout: 3000 }).then(() => true, () => false));
check("the picker names both endpoints", /Amazon RDS\s*→\s*(to\s+)?Amazon EKS/.test(await page.getByRole("dialog").getByRole("heading", { level: 2 }).innerText()));
check("an unconfirmed connection never enters the saved document", (await read()).edges.length === 0);
// The dialog grows when the server's answers arrive, and moves up for them: read it once it has stopped moving.
let pickerBox = await page.getByRole("dialog").boundingBox();
for (let before = null; JSON.stringify(before) !== JSON.stringify(pickerBox);) {
  before = pickerBox;
  await page.waitForTimeout(300);
  pickerBox = await page.getByRole("dialog").boundingBox();
}
check("all connection options fit within the viewport", pickerBox.y >= 0 && pickerBox.y + pickerBox.height <= page.viewportSize().height, JSON.stringify(pickerBox));
await page.screenshot({ path: "/tmp/preflight-connection-picker.png" });
await page.setViewportSize({ width: 600, height: 800 });
await page.waitForTimeout(200);
const compactBox = await page.getByRole("dialog").boundingBox();
check("the popup stays usable when the viewport shrinks", compactBox.x >= 0 && compactBox.x + compactBox.width <= 600 && compactBox.y + compactBox.height <= 800);
await page.setViewportSize({ width: 1800, height: 1050 });
await page.waitForTimeout(300);
await page.keyboard.press("Escape");
check("Escape cancels without saving a default type", await page.getByRole("dialog").count() === 0 && (await read()).edges.length === 0);
await connect(source, target);
await choose("routes_to");
let doc = await read();
const original = doc.edges[0];
check("choosing a type creates exactly one correctly directed connection", doc.edges.length === 1 && original.type === "routes_to" && original.from === source && original.to === target);
// "Routes traffic to" is not written on the arrow, so the line itself is clicked.
const line = await onArrow(page, original.id);
await page.mouse.click(line.x, line.y);
await page.getByRole("dialog").waitFor();
check("clicking a connector shows its current type", await meaning.inputValue() === "routes_to");
await change("reads/writes");
doc = await read();
check("editing updates the existing connection without changing its ID or endpoints", doc.edges.length === 1 && doc.edges[0].id === original.id && doc.edges[0].type === "reads/writes" && doc.edges[0].from === source && doc.edges[0].to === target);
await connect(source, target);
await change("depends_on");
check("drawing the same connection edits rather than duplicates it", (await read()).edges.length === 1 && (await read()).edges[0].id === original.id);
await connect(source, target);
await page.getByRole("button", { name: "Close connection" }).click();
check("closing the card changes nothing", (await read()).edges.length === 1);
// The other way round works, so nobody is asked.
await connect(target, source, async () => { await page.waitForFunction(() => document.querySelectorAll(".react-flow__edge:not([data-id=connection-preview])").length === 2, null, { timeout: 3000 }); });
doc = await read();
check("an arrow that works is drawn without a question", await page.getByRole("dialog").count() === 0 && doc.edges.length === 2 && doc.edges[1].type === "routes_to" && doc.edges[1].purpose === undefined && doc.edges[1].from === target && doc.edges[1].to === source);
check("and that is said to a screen reader", (await page.getByTestId("connected").textContent()) === "Amazon EKS is connected to Amazon RDS.");
const works = await onArrow(page, doc.edges[1].id);
await page.mouse.click(works.x, works.y);
await card();
check("its card says what it means, and offers the rest", await meaning.inputValue() === "routes_to" && await meaning.locator('optgroup[label="Documented"] option[value="routes_to:request"]').waitFor({ state: "attached", timeout: 3000 }).then(() => true, () => false), await meaning.innerHTML());
await page.getByRole("button", { name: "Delete connection" }).click();
check("and it can be deleted there", (await read()).edges.length === 1 && (await read()).edges[0].id === original.id);
await page.locator(`.react-flow__edge[data-id="${original.id}"]`).focus();
await page.keyboard.press("Enter");
await page.getByRole("dialog").waitFor();
check("focused connections can be edited with the keyboard", await meaning.inputValue() === "depends_on");
await page.keyboard.press("Escape");
await tool(page, "canvas-json-toggle");
await mode(page, "simulate");
await page.locator(`.react-flow__edge[data-id="${original.id}"]`).dispatchEvent("click");
check("simulation cannot change connection types", await page.getByRole("dialog").count() === 0);
await mode(page, "design");
await tool(page, "theme");
await page.locator(`.react-flow__edge[data-id="${original.id}"]`).dispatchEvent("click");
await page.getByRole("dialog").waitFor();
await page.screenshot({ path: "/tmp/preflight-connection-picker-dark.png" });
await page.keyboard.press("Escape");
await close();
done("15-connection-picker");
