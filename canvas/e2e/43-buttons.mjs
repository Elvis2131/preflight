// Everything that can be pressed looks like a button, on every screen. There is one set of sizes: a regular button is
// 36 high with 8 by 14 of padding, a small one 28 with 4 by 10, a button that is only a sign is a square of 36 or 28.
// What opens a page is still a link and says that it opens a new tab. A fold has a chevron. The numbers stand here on
// purpose, not read from the tokens: a changed token is a changed design.
import { chromium } from "playwright-core";
import { check, done } from "./lib.mjs";
import { everyScreen } from "./screens.mjs";

// Runs in the page. Gives back what is wrong, as [rule, element].
function measure() {
  const root = document.documentElement, was = root.dataset.theme;
  const px = (v) => parseFloat(v) || 0;
  const said = (e) => `${e.tagName.toLowerCase()}${e.classList.length ? "." + [...e.classList].join(".") : ""} "${(e.getAttribute("aria-label") || e.innerText || "").replace(/\s+/g, " ").trim().slice(0, 40)}"`;
  const FIELDS = "select, textarea, input:not([type=checkbox], [type=radio], [type=hidden])";
  const CHOICE = "label:has(input[type=checkbox], input[type=radio])";
  const PRESSED = `button, a[href], summary, [role=button]:not(.react-flow__node, .react-flow__edge), [role=tab], [role^=menuitem], ${CHOICE}`;
  const seen = (e) => e.checkVisibility({ visibilityProperty: true }) && e.offsetWidth > 1;
  const all = [...document.querySelectorAll(PRESSED)].filter(seen);
  const wrong = [];
  const say = (rule, e, more = "") => wrong.push([rule, said(e) + (more && ` ${more}`)]);
  const clear = (colour) => /^rgba\(.*, 0\)$|^transparent$/.test(colour);
  const behind = (e) => { for (let p = e.parentElement; p; p = p.parentElement) if (!clear(getComputedStyle(p).backgroundColor)) return getComputedStyle(p).backgroundColor; return ""; };
  const shaped = (e) => {
    const s = getComputedStyle(e);
    return (px(s.borderTopWidth) > 0 && !clear(s.borderTopColor)) || (!clear(s.backgroundColor) && s.backgroundColor !== behind(e));
  };
  // A menu is one shape around its items.
  const still = document.head.appendChild(document.createElement("style"));
  still.textContent = "* { transition: none !important }";
  for (const theme of ["light", "dark"]) {
    root.dataset.theme = theme;
    for (const e of all) if (!e.matches(`${CHOICE}, [role^=menuitem]`) && !shaped(e)) say("shape", e, theme);
  }
  if (was) root.dataset.theme = was; else delete root.dataset.theme;

  for (const e of all) {
    const s = getComputedStyle(e), choice = e.matches(CHOICE);
    const [w, h] = [e.offsetWidth, e.offsetHeight];
    if (w < 24 || h < 24) say("target", e, `${w} by ${h}`);
    if (choice) continue;
    if ([e, ...e.querySelectorAll("*")].some((x) => getComputedStyle(x).textDecorationLine.includes("underline"))) say("underlined", e);
    const [top, right, bottom, left] = [s.paddingTop, s.paddingRight, s.paddingBottom, s.paddingLeft].map(px);
    if (e.matches(".icon-action, .react-flow__controls-button")) {
      if (w !== h || ![28, 36].includes(h)) say("size", e, `${w} by ${h}`);
    } else if (e.classList.contains("row-action")) {
      if (Math.min(top, bottom) < 8 || Math.min(left, right) < 14) say("padding", e, s.padding);
    } else {
      if (![28, 36].includes(h)) say("size", e, `${h} high`);
      const [tall, wide] = h > 28 ? [8, 14] : [4, 10];
      if (Math.min(top, bottom) < tall || Math.min(left, right) < wide) say("padding", e, `${s.padding} at ${h} high`);
      if (e.scrollWidth > e.clientWidth + 1 && !e.title) say("cut", e);
    }
    if (e.matches("summary") && ["none", "normal"].includes(getComputedStyle(e, "::before").content)) say("chevron", e);
    if (e.matches("a[target=_blank]")) {
      if (["none", "normal"].includes(getComputedStyle(e, "::after").content)) say("new tab", e, "has no sign");
      if (!e.closest(".react-flow__attribution") && !/opens in a new tab/.test(e.textContent)) say("new tab", e, "does not say it");
    }
  }

  // Neighbours, and one main button, in one surface: a panel, a dialog, a strip.
  const surface = (e) => { if (/absolute|fixed/.test(getComputedStyle(e).position)) return e; for (let p = e.parentElement; p; p = p.parentElement) { const s = getComputedStyle(p); if (/absolute|fixed|sticky/.test(s.position) || /auto|scroll/.test(s.overflowY) || p.matches("dialog, nav, [role=toolbar]")) return p; } return document.body; };
  const things = [...all.filter((e) => !e.matches(`${CHOICE}, [role^=menuitem]`)), ...[...document.querySelectorAll(FIELDS)].filter(seen)].map((e) => ({ e, on: surface(e), r: e.getBoundingClientRect() }));
  things.forEach((a, i) => things.slice(i + 1).forEach((b) => {
    if (a.on !== b.on || a.e.contains(b.e) || b.e.contains(a.e) || (a.e.matches(FIELDS) && b.e.matches(FIELDS))) return;
    const x = Math.max(a.r.left, b.r.left) - Math.min(a.r.right, b.r.right), y = Math.max(a.r.top, b.r.top) - Math.min(a.r.bottom, b.r.bottom);
    if (Math.max(x, y) < 7.5) say("neighbours", a.e, `and ${said(b.e)}: ${Math.max(x, y).toFixed(1)} apart`);
  }));
  const main = Map.groupBy(all.filter((e) => e.matches(".primary-action")), surface);
  for (const [, buttons] of main) if (buttons.length > 1) say("one main button", buttons[0], `and ${said(buttons[1])}`);
  for (const { e, on, r } of things) if (on !== document.body && !e.matches(FIELDS)) {
    const box = on.getBoundingClientRect();
    if (r.width && (r.right > box.right + 1 || r.left < box.left - 1)) say("cut", e, "stands out of its panel");
  }

  // A notice may not lie on a button. What is opened over the page may, and so may a heading that stays while its panel scrolls.
  const inSight = (e) => {
    const r = e.getBoundingClientRect(), at = { left: r.left, right: r.right, top: r.top, bottom: r.bottom };
    if (at.left < 0 || at.top < 0 || at.right > innerWidth || at.bottom > innerHeight) return false;
    for (let p = e.parentElement; p; p = p.parentElement) if (getComputedStyle(p).overflow !== "visible") { const b = p.getBoundingClientRect(); if (at.left < b.left - 1 || at.right > b.right + 1 || at.top < b.top - 1 || at.bottom > b.bottom + 1) return false; }
    return true;
  };
  for (const e of all.filter(inSight)) {
    const r = e.getBoundingClientRect(), y = (r.top + r.bottom) / 2;
    const over = [r.left + 4, (r.left + r.right) / 2, r.right - 4].map((x) => document.elementFromPoint(x, y)).find((top) => top && !e.contains(top) && !top.contains(e) && !top.closest("dialog, [role=dialog], [role=menu], .local-run-panel, .canvas-stage > pre, .skip-link, .workload-tabs"));
    if (over) say("covered", e, `by ${said(over.closest("[class]") ?? over)}`);
  }

  // Something that can be clicked and is none of these is a button nobody made one. The drawing has its own.
  for (const e of document.querySelectorAll("body *")) {
    if (e.closest(`${PRESSED}, select, .react-flow__viewport, .react-flow__pane, .react-flow__minimap`) || !seen(e)) continue;
    if (getComputedStyle(e).cursor === "pointer" && getComputedStyle(e.parentElement).cursor !== "pointer") say("not a button", e);
  }
  for (const e of all) {
    const s = getComputedStyle(e), sides = new Set([s.borderTopWidth, s.borderRightWidth, s.borderBottomWidth, s.borderLeftWidth].map((w) => px(w) > 0));
    if (sides.size > 1) say("shape", e, "has a border on some sides only");
  }
  still.remove();
  return wrong;
}

const RULES = {
  underlined: "nothing that can be pressed is underlined",
  shape: "each has a shape of its own, in light and in dark",
  size: "each is 36 or 28 high, or a square of that size",
  padding: "the padding is that of its size",
  target: "no target is under 24 by 24",
  cut: "no text is cut without a title, and nothing stands out of its panel",
  neighbours: "neighbours are 8 apart",
  covered: "nothing lies on a button",
  chevron: "a fold has a chevron",
  "new tab": "a link to a page has the sign for a new tab, and says it",
  "one main button": "a panel has one main button at most",
  "not a button": "nothing else asks for a click",
};

// ---- the measure itself finds what it is for
const browser = await chromium.launch();
{
  const page = await browser.newPage();
  await page.setContent(`<div style="position:fixed; width: 300px; background: #fff">
    <style>a, button, summary { background: none; border: 0; padding: 0; font: 13px sans-serif } summary { list-style: none } .primary-action { background: #000; padding: 8px 14px; height: 36px }</style>
    <a href="#" target="_blank">page</a><button style="width: 20px; overflow: hidden">too long a text</button>
    <details><summary>More</summary></details><span style="cursor: pointer">click</span>
    <button class="primary-action">One</button><button class="primary-action">Two</button><div style="position: absolute; inset: 60% 0 0; background: #eee"></div></div>`);
  const found = new Set((await page.evaluate(measure)).map(([rule]) => rule));
  check("the measure finds each kind of mistake", Object.keys(RULES).every((rule) => found.has(rule)), `not found: ${Object.keys(RULES).filter((rule) => !found.has(rule))}`);
  await page.close();
}

// ---- every screen, at two sizes
const wrong = new Map(Object.keys(RULES).map((rule) => [rule, new Map()]));
// Kinds of buttons, and the screens where they are tried by pointer and keyboard.
const KINDS = {
  "a template": { "zoom control": ".react-flow__controls-button", "group of the library": ".service-library [data-group] > summary", "credit": ".react-flow__attribution a", "one that is on": ".toolbar-main-row button[aria-pressed=true]" },
  "the test results": { regular: ".toolbar-main-row button:not(.primary-action)", main: ".toolbar-test-action", small: ".test-results button:not(.row-action, .icon-action, [aria-pressed])", fold: ".test-results summary", link: ".test-results a.button-link", row: ".test-results .row-action" },
  "your projects": { sign: ".theme-toggle", bin: ".project-list .icon-action", card: ".project-card", "main link": ".projects-head .primary-action" },
  "what breaks": { danger: ".danger-action" },
};
const feels = [];
let screens = 0;
await Promise.all([[1440, 900, "light"], [1280, 800, "dark"]].map(async ([width, height, colorScheme]) => {
  const page = await browser.newPage({ viewport: { width, height }, colorScheme });
  page.on("pageerror", (e) => check("no uncaught page error", false, e.message));
  page.on("dialog", (d) => d.accept());
  await everyScreen(page, async (name) => {
    screens++;
    for (const [rule, what] of await page.evaluate(measure)) if (!wrong.get(rule).has(what)) wrong.get(rule).set(what, `${name}, ${width}`);
    if (KINDS[name]) await feel(page, KINDS[name]);
  });
  await page.close();
}));
for (const [rule, text] of Object.entries(RULES)) check(text, wrong.get(rule).size === 0, `${wrong.get(rule).size}: ${[...wrong.get(rule)].slice(0, 200).map(([what, where]) => `\n         ${what} (${where})`).join("")}`);
check("every screen was walked at both sizes", screens > 130, String(screens));

// ---- a button answers to the pointer and the keyboard, and can still be read
async function feel(page, kinds) {
  const look = (e) => { const s = getComputedStyle(e); return [s.backgroundColor, s.borderColor, s.boxShadow].join(); };
  for (const [kind, selector] of Object.entries(kinds)) {
    const one = page.locator(`:is(${selector}):visible:not(:disabled)`).first();
    const fails = (what) => feels.push(`${kind}: ${what}`);
    if (!await one.count()) { fails("not on the screen"); continue; }
    await one.scrollIntoViewIfNeeded();
    await page.mouse.move(0, 0);
    await page.waitForTimeout(200);
    const before = await one.evaluate(look);
    await one.hover();
    await page.waitForTimeout(200);
    if (await one.evaluate(look) === before) fails("the same under the pointer");
    const contrast = await one.evaluate(readable);
    if (contrast < 4.5) fails(`contrast ${contrast.toFixed(1)} under the pointer`);
    await page.keyboard.press("Shift");
    await one.focus();
    if (!await one.evaluate((e) => getComputedStyle(e).outlineStyle !== "none" && parseFloat(getComputedStyle(e).outlineWidth) >= 2)) fails("no ring for the keyboard");
    await one.evaluate((e) => e.blur());
  }
}
// Runs in the page: how far the words or the sign stand out from what is painted behind them, as WCAG counts it.
function readable(e) {
  const pen = Object.assign(document.createElement("canvas"), { width: 1, height: 1 }).getContext("2d", { willReadFrequently: true });
  const paint = (colour) => { pen.fillStyle = colour; pen.fillRect(0, 0, 1, 1); return [...pen.getImageData(0, 0, 1, 1).data].slice(0, 3); };
  const light = (rgb) => rgb.map((v) => v / 255).map((v) => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
  const layers = []; for (let p = e; p; p = p.parentElement) layers.unshift(getComputedStyle(p).backgroundColor);
  const under = light(["#fff", ...layers].map(paint).at(-1)), over = light(paint(getComputedStyle(e).color));
  return (Math.max(under, over) + .05) / (Math.min(under, over) + .05);
}
check("each kind changes under the pointer, stays readable there, and has a ring for the keyboard", feels.length === 0, [...new Set(feels)].join("; "));

await browser.close();
done("43-buttons");
