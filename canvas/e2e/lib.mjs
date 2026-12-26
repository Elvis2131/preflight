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

export async function open({ initScript } = {}) {
  const browser = await chromium.launch();
  const page = await browser.newPage({ viewport: { width: 1800, height: 1050 }, colorScheme: process.env.E2E_THEME === "dark" ? "dark" : "light" });
  page.on("pageerror", (e) => check("no uncaught page error", false, e.message));
  page.on("dialog", (d) => d.accept());
  if (initScript) await page.addInitScript(initScript);
  await page.goto(UI);
  await page.waitForTimeout(900);
  return { browser, page, close: () => browser.close() };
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
// The toolbar buttons that live in the More menu.
export const tool = async (page, testID) => {
  await page.getByTestId("more-tools").click();
  await page.getByTestId(testID).click();
};
// Tests the design on screen, from Design or from Simulate, and waits for every answer, the load included.
export const testDesign = async (page) => {
  await page.locator(".toolbar-test-action").click();
  await page.locator(".toolbar-test-action", { hasText: "Test again" }).waitFor();
  await page.waitForTimeout(500);
};
export const baseline = testDesign;
// The answer the results give for one described traffic path: "Works", or the word and why not.
export const flowOf = async (page, journey) => {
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
// Draws an arrow by hand and says that traffic flows along it.
export const connect = async (page, from, to) => {
  const a = await page.locator(`.react-flow__node[data-id="${from}"] .react-flow__handle.source`).first().boundingBox();
  const b = await page.locator(`.react-flow__node[data-id="${to}"] .react-flow__handle.target`).first().boundingBox();
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 15 });
  await page.mouse.up();
  await page.getByRole("dialog").locator('[data-connection-type="routes_to"]:not([data-purpose])').click();
  await page.getByRole("dialog").waitFor({ state: "detached" });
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
export const sessionLabel = async (page) => (await page.locator('[data-testid="session-label"]').innerText()).trim();

// ---- The Workload drawer ----
// Opens it at one of its tabs, "targets" or "traffic".
export const openWorkload = async (page, tab) => {
  const button = page.getByRole("toolbar", { name: "Architecture tools" }).getByRole("button", { name: "Workload", exact: true });
  if (await button.getAttribute("aria-pressed") === "false") await button.click();
  await page.getByTestId(`workload-tab-${tab}`).click();
  return page.getByRole("complementary", { name: "Workload" });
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
