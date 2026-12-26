// Can everybody use it: text is readable in both themes on every step (WCAG AA, measured), every control has a name in
// plain words, nothing lies over a service at the usual window sizes, and a design is drawn and tested without a mouse.
import { open, breakIt, breakTogether, check, checkOnePath, done, mode, loadTemplate, moreAboutIt, openWorkload, select, testDesign, tool, trafficAndLoad } from "./lib.mjs";

// ---- measuring ---------------------------------------------------------------------------------------------------
// The contrast of all visible text with what is behind it. Gives back the texts that are too faint.
const faintTexts = (page) => page.evaluate(() => {
  const pixel = document.createElement("canvas").getContext("2d", { willReadFrequently: true });
  const rgba = (color) => {
    pixel.clearRect(0, 0, 1, 1);
    pixel.fillStyle = color;
    pixel.fillRect(0, 0, 1, 1);
    const [r, g, b, a] = pixel.getImageData(0, 0, 1, 1).data;
    return [r, g, b, a / 255];
  };
  const over = ([r, g, b, a], back) => [r, g, b].map((v, i) => v * a + back[i] * (1 - a));
  const light = (c) => c.map((v) => v / 255 <= .03928 ? v / 255 / 12.92 : ((v / 255 + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
  const behind = (element) => {
    const layers = [];
    for (let e = element; e; e = e.parentElement) layers.push(rgba(getComputedStyle(e).backgroundColor));
    return layers.reverse().reduce((back, layer) => over(layer, back), [255, 255, 255]);
  };
  const dialog = document.querySelector("dialog:modal"), faint = new Set(), words = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  while (words.nextNode()) {
    const text = words.currentNode.textContent.trim(), element = words.currentNode.parentElement;
    if (!text || ["STYLE", "SCRIPT"].includes(element.tagName) || (dialog && !dialog.contains(element))) continue;
    // WCAG asks nothing of a control that is switched off, or of what nobody sees.
    if (!element.checkVisibility({ opacityProperty: true, visibilityProperty: true }) || element.closest(".visually-hidden, .skip-link, .navigation-tooltip, :disabled")) continue;
    const style = getComputedStyle(element), size = parseFloat(style.fontSize), back = behind(element), front = rgba(element instanceof SVGElement ? style.fill : style.color);
    for (let e = element; e; e = e.parentElement) front[3] *= +getComputedStyle(e).opacity;
    const [a, b] = [light(over(front, back)), light(back)], ratio = (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
    if (ratio < (size >= 24 || (size >= 18.66 && +style.fontWeight >= 700) ? 3 : 4.5) - .01) faint.add(`${ratio.toFixed(2)} "${text.slice(0, 40)}"`);
  }
  return [...faint];
});
// Every control needs a name, and the name is no code of the server.
const badNames = (page) => page.evaluate(() => [...document.querySelectorAll("button, a[href], input, select, textarea, summary, [role=button], [role=tab]")]
  .filter((e) => e.checkVisibility({ opacityProperty: true, visibilityProperty: true }))
  .map((e) => ({ e, name: (e.getAttribute("aria-label") || (e.getAttribute("aria-labelledby") ?? "").split(" ").map((id) => document.getElementById(id)?.textContent ?? "").join(" ").trim()
    || [...e.labels ?? []].map((l) => l.innerText).join(" ").trim() || (/^(INPUT|SELECT|TEXTAREA)$/.test(e.tagName) ? "" : e.innerText) || e.title).trim() }))
  .filter(({ name }) => !name || /\baws_\w+|\b[a-z]+(_[a-z]+)+\b|undefined|\[object/.test(name)).map(({ e, name }) => name || e.outerHTML.slice(0, 100)));
const themes = ["light", "dark"];
const look = async (page, step) => {
  for (const theme of themes) {
    await page.evaluate((t) => { document.documentElement.dataset.theme = t; }, theme);
    await page.waitForTimeout(250);
    const faint = await faintTexts(page);
    check(`${step}: all text is readable in the ${theme} theme`, faint.length === 0, faint.slice(0, 6).join(", "));
  }
  const names = await badNames(page);
  check(`${step}: every control has a name in plain words`, names.length === 0, names.slice(0, 5).join(", "));
};

// ---- every step, both themes ---------------------------------------------------------------------------------------
const { page, close } = await open();
// The measure itself has to see a faint text, or a green line below says nothing.
await page.evaluate(() => { const p = document.createElement("p"); p.id = "faint"; p.textContent = "too faint"; p.style = "color:#aaa;background:#fff;position:fixed;top:0"; document.body.append(p); });
check("the measure finds a faint text", (await faintTexts(page)).some((t) => t.includes("too faint")));
await page.evaluate(() => document.getElementById("faint").remove());
await look(page, "the empty drawing");
await loadTemplate(page, "three-tier-vpc");
await select(page, "aws_lb.web");
await look(page, "the settings of a service");
await openWorkload(page, "targets");
await look(page, "the targets");
await openWorkload(page, "traffic");
await look(page, "the traffic paths");
await page.getByLabel("Close traffic and limits").click();
await page.getByTestId("more-tools").click();
await look(page, "the More menu");
await page.keyboard.press("Escape");
// The load balancer is still selected.
await page.locator('.react-flow__node[data-id="aws_eks_cluster.app"]').focus();
await page.keyboard.press("Shift+Enter");
await look(page, "several services selected");
await page.keyboard.press("Shift+F10");
await look(page, "the menu of several services");
await page.keyboard.press("Escape");
await page.getByTestId("parts-bar").getByRole("button", { name: "Duplicate" }).click();
await look(page, "two copies, and the offer of their connections");
await page.getByTestId("undo-offer").getByRole("button", { name: "Undo" }).click();
await page.getByTestId("project-menu").click();
await look(page, "the menu of the project");
await page.keyboard.press("Escape");
await tool(page, "open-design");
await look(page, "opening a saved design");
await page.keyboard.press("Escape");
await testDesign(page);
await look(page, "the test results");
await trafficAndLoad(page);
await look(page, "traffic and load");
await checkOnePath(page);
await look(page, "one path");
await mode(page, "failure_lab");
await look(page, "what can fail");
await breakTogether(page, []);
await breakIt(page, "Application Load Balancer stops");
await page.locator(".node-sim-state", { hasText: "Cut off" }).first().waitFor({ timeout: 20000 });
await moreAboutIt(page);
await look(page, "what breaks");

// ---- the usual window sizes ------------------------------------------------------------------------------------------
const inTheWay = () => page.evaluate(() => {
  const found = [], root = document.documentElement;
  if (root.scrollWidth > innerWidth || root.scrollHeight > innerHeight + 1) found.push(`the page scrolls: ${root.scrollWidth} x ${root.scrollHeight}`);
  const boxes = [...document.querySelectorAll(".service-node")].map((e) => [e.innerText.split("\n")[1], e.getBoundingClientRect()]);
  for (const label of document.querySelectorAll(".arrow-label, .tested-chip, .react-flow__controls")) {
    const a = label.getBoundingClientRect();
    for (const [name, b] of boxes) if (Math.min(a.right, b.right) - Math.max(a.left, b.left) > 2 && Math.min(a.bottom, b.bottom) - Math.max(a.top, b.top) > 2) found.push(`"${label.innerText.trim() || "view buttons"}" lies on ${name}`);
  }
  return found;
});
const sizes = [[1600, 1000], [1440, 900], [1280, 800], [900, 800]];
for (const [width, height] of sizes) {
  await page.setViewportSize({ width, height });
  await page.waitForTimeout(700);
  const found = await inTheWay();
  check(`what breaks at ${width} x ${height}: the page does not scroll and no label lies on a service`, found.length === 0, found.join(", "));
}
await mode(page, "simulate");
for (const [width, height] of sizes) {
  await page.setViewportSize({ width, height });
  await page.waitForTimeout(700);
  const found = await inTheWay();
  check(`the test at ${width} x ${height}: the page does not scroll and no label lies on a service`, found.length === 0, found.join(", "));
}
await page.setViewportSize({ width: 1440, height: 900 });
await mode(page, "analyze");
await page.getByTestId("timeline").waitFor();
await look(page, "Analyze");
await mode(page, "report");
await page.getByTestId("report-findings").waitFor();
await look(page, "the report");
check("a rule that is not met says why, in the drawing's names", /NAT gateway redundancy[^\n]*Not met\nLosing one availability zone[^\n]*Data B[^\n]*NAT A[^\n]*Put a NAT gateway in each zone/.test(await page.getByTestId("report-findings").innerText()), await page.getByTestId("report-findings").innerText());
await close();

// ---- no mouse ----------------------------------------------------------------------------------------------------------
const { page: keys, close: closeKeys } = await open();
const focus = () => keys.evaluate(() => { const e = document.activeElement, s = getComputedStyle(e); return { name: (e.getAttribute("aria-label") || e.labels?.[0]?.innerText || e.innerText || "").trim(), id: e.dataset.id ?? "", service: e.dataset.service ?? "", 
  // An arrow has no box to draw a ring around, so its line glows.
  ring: s.outlineStyle !== "none" && parseFloat(s.outlineWidth) >= 2 || e.matches(".react-flow__edge") && getComputedStyle(e.querySelector(".react-flow__edge-path")).filter !== "none" }; });
const unmarked = [];
const tabTo = async (what, found, key = "Tab") => {
  for (let i = 0; i < 90; i++) {
    await keys.keyboard.press(key);
    const at = await focus();
    if (!at.ring) unmarked.push(at.name.slice(0, 40) || at.id);
    if (found(at)) return;
  }
  throw new Error(`the keyboard never reached ${what}`);
};
const addService = async (words, service) => {
  await keys.getByLabel("Search AWS services").focus();
  await keys.keyboard.press("ControlOrMeta+a");
  await keys.keyboard.type(words);
  await keys.keyboard.press("Enter");
  await keys.locator(`.react-flow__node:has([data-service-id="${service}"])`).waitFor();
  await keys.waitForTimeout(400);
};
await addService("load balancer", "aws_lb");
await addService("ec2", "aws_instance");
const stage = await keys.locator(".canvas-stage").boundingBox(), added = await keys.locator(".service-node").evaluateAll((all) => all.map((e) => e.getBoundingClientRect().toJSON()));
check("two services are on the drawing, side by side and clear of its edges", added.length === 2 && added[0].right < added[1].left && added.every((b) => b.top > stage.y + 50 && b.left > stage.x && b.right < stage.x + stage.width), JSON.stringify([stage, ...added]));
await tabTo("the connect list", (at) => at.name.startsWith("Connect to"));
const connectTo = keys.locator(".inspector-panel select:focus");
await connectTo.selectOption({ index: 1 });
await keys.locator(".react-flow__edge:not([data-id=connection-preview])").waitFor({ state: "attached" });
check("an arrow that works is drawn without a question, and the keyboard stays on the list", await keys.getByRole("dialog").count() === 0 && (await focus()).name.startsWith("Connect to"), JSON.stringify(await focus()));
await tabTo("Test design", (at) => at.name === "Test design", "Shift+Tab");
await keys.keyboard.press("Enter");
await keys.locator(".toolbar-test-action", { hasText: "Test again" }).waitFor();
await keys.waitForTimeout(300);
check("after the test the keyboard is still on the button", (await focus()).name === "Test again", JSON.stringify(await focus()));
check("and the answer is read out", (await keys.locator('[role="status"]').allInnerTexts()).some((t) => /things? to fix|Everything works/.test(t)), (await keys.locator('[role="status"]').allInnerTexts()).join(" | "));
await tabTo("a service on the drawing", (at) => !!at.id && at.ring);
check("a service with the keyboard on it is marked", (await focus()).ring);
check("everything the keyboard stopped at was marked", unmarked.length === 0, [...new Set(unmarked)].join(", "));
await closeKeys();

done("39-readable-and-by-keyboard");
