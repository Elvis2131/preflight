// Shared helpers for the end-to-end specs. Every spec drives the REAL workspace in a real
// (headless Chromium) browser against a REAL assessd — nothing is mocked — and asserts: a
// failed check prints what was expected and exits non-zero, so a spec is evidence, not a
// screenshot to eyeball.
import { chromium } from "playwright-core";

export const UI = process.env.UI_URL ?? "http://localhost:5183";
export const API = process.env.API_URL ?? "http://localhost:8099";

let failures = 0;
export function check(name, ok, detail = "") {
  if (ok) console.log(`  ok   ${name}`);
  else {
    failures++;
    console.log(`  FAIL ${name}${detail ? " — " + detail : ""}`);
  }
}
export function done(spec) {
  console.log(failures === 0 ? `PASS ${spec}` : `FAILED ${spec}: ${failures} check(s)`);
  process.exit(failures === 0 ? 0 : 1);
}

// Makes a project over HTTP and gives back its id. Its name and region are there; the rest is what the caller asks for.
export async function project({ id, name = "Spec design", region = "eu-west-1", workload = {}, ...content } = {}) {
  const send = (method, path, body) => fetch(`${API}/projects${path}`, { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const blank = { workload: { name, regions: [region], criticality: "", data_classification: "", ...workload }, canvas: { nodes: [], edges: [] }, ...content };
  let answer = await send("POST", "", { id, content: blank });
  // Another run against the same server left it: it starts blank again.
  if (answer.status === 409) answer = await send("PUT", `/${id}`, { revision: (await (await fetch(`${API}/projects/${id}`)).json()).revision, content: blank });
  if (!answer.ok) throw new Error(`the project was not made: ${await answer.text()}`);
  return (await answer.json()).id;
}

// Opens the workspace on a new blank project. id is for a spec that asks the server about the same design itself.
export async function open({ initScript, id } = {}) {
  const at = await project({ id });
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1800, height: 1050 }, colorScheme: process.env.E2E_THEME === "dark" ? "dark" : "light" });
  page.on("pageerror", (e) => check("no uncaught page error", false, e.message));
  page.on("dialog", (d) => d.accept());
  if (initScript) await page.addInitScript(initScript);
  await page.goto(`${UI}/#/project/${at}`);
  await page.getByTestId("project-menu").waitFor();
  await page.waitForTimeout(900);
  return { browser, page, id: at, close: () => browser.close() };
}

// Leaves what is open and opens a new project with this design in it.
export async function openAsProject(page, canvas = { nodes: [], edges: [] }) {
  await page.goto(`${UI}/#/project/${await project({ canvas })}`);
  await page.getByTestId("project-menu").waitFor();
  await page.waitForTimeout(1200);
}

export const mode = async (page, m) => {
  await page.locator(`[data-mode="${m}"]`).click();
  await page.waitForTimeout(600);
};
// Select a node by its stable id. The click event is dispatched straight to the node's own
// element, so an edge's SVG path or a label drawn over it can never intercept it (a real mouse
// click at a point under an edge selects the edge instead).
export const select = async (page, id) => {
  await page.locator(`.react-flow__node[data-id="${id}"]`).dispatchEvent("click");
  await page.waitForTimeout(300);
};
export const loadTemplate = async (page, id) => {
  await page.locator('[data-testid="template-picker"]').selectOption(id);
  const confirmation = page.getByRole("dialog", { name: "Replace your design?" });
  if (await confirmation.count()) await confirmation.getByRole("button", { name: "Open template", exact: true }).click();
  await page.waitForTimeout(1200);
};
export const fit = async (page) => {
  await page.locator(".react-flow__controls-fitview").click();
  await page.waitForTimeout(500);
};
// What stands in the menu under the project's name, and what stands in the More menu of the toolbar.
const PROJECT_MENU = ["project-details", "all-projects", "duplicate-project", "save-design", "open-design", "open-export", "open-settings", "theme"];
export const tool = async (page, testID) => {
  await page.getByTestId(PROJECT_MENU.includes(testID) ? "project-menu" : "more-tools").click();
  await page.getByTestId(testID).click();
};
// Tests the design on screen, from Design or from Simulate, and waits for every answer, the load included.
export const testDesign = async (page) => {
  await page.locator(".toolbar-test-action").click();
  await page.locator(".toolbar-test-action", { hasText: "Test again" }).waitFor();
  await page.waitForTimeout(500);
};
export const baseline = testDesign;
// The part of the results about paths, described traffic and load stands under a fold.
export const trafficAndLoad = async (page) => {
  const fold = page.getByTestId("traffic-and-load");
  if (await fold.getAttribute("open") === null) await fold.locator("> summary").click();
  return fold;
};
// "Check one path" stands in the same fold.
export const checkOnePath = async (page) => {
  const panel = page.getByTestId("flow-trace-panel");
  if (await panel.count() === 0) await (await trafficAndLoad(page)).getByTestId("open-flow-trace").click();
  return panel;
};
// The answer the results give for one described traffic path: "Works", or the word and why not.
export const flowOf = async (page, journey) => {
  await trafficAndLoad(page);
  const answer = page.getByTestId(`journey-${journey}`).locator(".test-journey-answer");
  return (await answer.innerText()).split("\n").map((l) => l.trim()).filter(Boolean).join(". ");
};
// Puts a service on the canvas and gives back its id. A type the app does not know places nothing, so that is an error here.
export const drop = async (page, nodeType, serviceID, x, y) => {
  // The box for the internet is only a picture and comes last, so it is not taken for the new service.
  const placed = page.locator('.react-flow__node:not([data-id^="traffic-display:"])');
  const before = await placed.count();
  await page.locator(".canvas-stage").evaluate((stage, item) => {
    const rect = stage.getBoundingClientRect();
    const data = new DataTransfer();
    data.setData("application/preflight-node-type", item.nodeType);
    data.setData("application/preflight-service-id", item.serviceID);
    stage.dispatchEvent(new DragEvent("drop", { bubbles: true, dataTransfer: data, clientX: rect.x + item.x, clientY: rect.y + item.y }));
  }, { nodeType, serviceID, x, y });
  await page.waitForTimeout(350);
  if (await placed.count() === before) throw new Error(`${serviceID} (${nodeType}) was not placed`);
  return placed.evaluateAll((all) => all.at(-1).getAttribute("data-id"));
};
// Draws an arrow by hand. One that works is drawn at once. The card opens for the others, and is told that traffic flows along it.
export const connect = async (page, from, to) => {
  const before = await page.locator(".react-flow__edge").count(), card = page.getByRole("dialog");
  const a = await page.locator(`.react-flow__node[data-id="${from}"] .react-flow__handle.source`).first().boundingBox();
  const b = await page.locator(`.react-flow__node[data-id="${to}"] .react-flow__handle.target`).first().boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 15 });
  await page.mouse.up();
  await page.waitForFunction((n) => document.querySelector("dialog[open]") || document.querySelectorAll(".react-flow__edge:not([data-id=connection-preview])").length > n, before);
  if (await card.count()) await card.locator('[data-connection-type="routes_to"]:not([data-purpose])').click();
  await card.waitFor({ state: "detached" });
};
// The middle of an arrow's line on the page. A straight line has no width, so it cannot be clicked as an element.
export const onArrow = (page, id) => page.locator(`.react-flow__edge[data-id="${id}"] .react-flow__edge-path`).evaluate((path) => {
  const { x, y } = path.getPointAtLength(path.getTotalLength() / 2).matrixTransform(path.getScreenCTM());
  return { x, y };
});
// Puts a service in a subnet, or in the subnet group a database has, and gives it a security group, in its own settings.
export const placeIn = async (page, id, subnet, group) => {
  await select(page, id);
  const settings = page.locator(".inspector-panel");
  await settings.getByRole("combobox", { name: /^Assign (Subnets|DB subnet group)$/ }).selectOption(subnet);
  await settings.getByRole("combobox", { name: "Assign Security groups", exact: true }).selectOption(group);
};
// "Version 3", or "" for a design that has no version yet.
export const sessionLabel = async (page) => (await page.getByTestId("session-label").allInnerTexts()).join("").trim();

// ---- See what breaks ----
// Presses one failure by its words, in the list or among the unlikely ones, and waits for the server's answer. What the
// drawing shows of it plays for a moment longer.
export const breakIt = async (page, failure) => {
  await mode(page, "failure_lab");
  const lab = page.getByTestId("failure-lab"), button = lab.getByRole("button", { name: failure, exact: true });
  if (await button.count() === 0) await lab.getByTestId("more-failures").locator("> summary").click();
  await button.click();
  await lab.locator('.failure-list button[aria-pressed="true"]').filter({ hasText: failure }).waitFor();
  return lab;
};
// Several failures at once: puts them together, in the words of the list, and gives back the fold they stand in.
export const breakTogether = async (page, failures) => {
  await mode(page, "failure_lab");
  const several = page.getByTestId("several-failures");
  if (await several.getAttribute("open") === null) await several.locator("> summary").click();
  for (const failure of failures) await several.getByTestId("add-failure").selectOption({ label: failure });
  return several;
};
// What the server says about a failure in full, under "More about this".
export const moreAboutIt = async (page) => {
  const more = page.getByTestId("failure-more");
  if (await more.getAttribute("open") === null) await more.locator("> summary").click();
  return more;
};

// The name, the region and the rest that is asked once for the whole project: opened, filled in and saved.
export const projectDetails = async (page, { name, region, importance }) => {
  await tool(page, "project-details");
  const dialog = page.getByRole("dialog", { name: "Project details" });
  if (name !== undefined) await dialog.getByLabel("Name", { exact: true }).fill(name);
  if (region) await dialog.getByLabel("Region", { exact: true }).selectOption(region);
  if (importance) {
    const importanceField = dialog.getByLabel("How important it is", { exact: true });
    if (!await importanceField.isVisible()) await dialog.getByText("More details", { exact: true }).click();
    await importanceField.selectOption(importance);
  }
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await dialog.waitFor({ state: "detached" });
};

// ---- The drawer "Traffic and limits" ----
export const workloadDrawer = (page) => page.getByRole("complementary", { name: "Traffic and limits" });
// Opens it at one of its tabs, "targets" or "traffic".
export const openWorkload = async (page, tab) => {
  if (await workloadDrawer(page).count() === 0) await tool(page, "open-workload");
  await page.getByTestId(`workload-tab-${tab}`).click();
  return workloadDrawer(page);
};
// Declares a traffic path with the form's own controls. steps are component ids, or "internet". Returns the id the
// form made for it.
export const addPath = async (page, steps, port, name = "") => {
  const drawer = await openWorkload(page, "traffic");
  await drawer.getByRole("button", { name: "+ Add a traffic path" }).click();
  const card = drawer.getByTestId("traffic-path").last();
  for (const step of steps) await card.getByRole("combobox", { name: /^(Where traffic starts|Next step)$/ }).selectOption(step);
  await card.getByLabel("Port", { exact: true }).fill(String(port));
  if (name) {
    await card.getByTestId("path-more").locator("summary").click();
    await card.getByLabel("Name", { exact: true }).fill(name);
  }
  return card.getAttribute("data-path-id");
};
// The port field of a path's last step, with the steps opened.
export const lastStepPort = async (page, id) => {
  const steps = (await openWorkload(page, "traffic")).locator(`[data-path-id="${id}"]`).getByTestId("path-steps");
  if (await steps.getAttribute("open") === null) await steps.locator("summary").click();
  return steps.getByRole("textbox", { name: /^Port to / }).last();
};
