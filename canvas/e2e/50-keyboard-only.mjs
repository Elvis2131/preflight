// The first design of 49 without a mouse: from a name to "Everything works" with keys only. It counts the keys, so that a
// step that sends somebody through the whole page again is seen.
import { UI, open, check, done } from "./lib.mjs";

const { page, close } = await open();
const count = { keys: 0, letters: 0, choices: 0 };
const key = async (name, times = 1) => { for (let i = 0; i < times; i++) { await page.keyboard.press(name); count.keys++; } };
const type = async (words) => { await page.keyboard.type(words); count.letters += words.length; };
const focused = () => page.evaluate(() => { const e = document.activeElement; return (e.dataset.id ?? "") + "|" + (e.getAttribute("aria-label") ?? e.closest("label")?.innerText ?? e.innerText ?? "").trim(); });
// Presses Tab, or Shift and Tab, until the keys are on something.
const reach = async (what, way = "Tab", most = 40) => {
  for (let i = 0; i < most; i++) { if (what.test(await focused())) return; await key(way); }
  if (!what.test(await focused())) check(`the keys reach ${what}`, false, await focused());
};
const choose = async (label) => { await page.locator(":focus").selectOption({ label }); count.choices++; };
const offer = page.getByTestId("undo-offer"), settings = page.locator(".inspector-panel"), arrows = page.locator(".react-flow__edge");
const add = async (words) => {
  if (words) await type(words);
  const cards = await page.locator(".service-node").count();
  await key("Enter");
  await page.waitForFunction((n) => document.querySelectorAll(".service-node").length === n + 1, cards);
  await offer.waitFor();
};
// Enter on a card opens its settings, and once more goes to them.
const joinTo = async (from, names) => {
  if (!(await focused()).startsWith(`${from}|`)) await reach(new RegExp(`^${from}\\|`));
  await key("Enter");
  if (!await page.evaluate(() => !!document.activeElement.closest(".inspector-panel"))) await key("Enter");
  check(`the keys are in the settings of ${from}`, await page.evaluate(() => !!document.activeElement.closest(".inspector-panel")), await focused());
  await reach(/\|Connect to/);
  for (const name of names) {
    const before = await arrows.count();
    await choose(name);
    await page.waitForFunction((n) => document.querySelectorAll(".react-flow__edge").length === n + 1, before);
  }
  await key("Escape");
  check(`Escape takes the keys back to ${from}, whose settings stay open`, (await focused()).startsWith(`${from}|`) && await settings.isVisible(), await focused());
};

await page.goto(`${UI}/#/new`);
await page.locator("#project-name:focus").waitFor();
await type("Key shop");
await key("Tab");
await choose("Europe (Ireland), eu-west-1");
await reach(/Add database subnets/);
await key("Space");
await key("Enter");
await page.locator("[data-testid=library-search]:focus").waitFor();

await add("load");
await add("ec2");
await add("");
await add("rds");
// The mark of a card that asks for something stands before its name.
const ids = await page.locator(".service-node").evaluateAll((all) => Object.fromEntries(all.map((n) => [n.innerText.trim().split("\n").find((line) => line !== "!"), n.closest(".react-flow__node").dataset.id])));
const [door, first, second] = ["Elastic Load Balancing", "Amazon EC2", "Amazon EC2 2"].map((name) => ids[name]);
check("four services are on the drawing", !!door && !!first && !!second && !!ids["Amazon RDS"], JSON.stringify(ids));

await joinTo(door, ["Amazon EC2", "Amazon EC2 2"]);
await joinTo(first, ["Amazon RDS"]);
await joinTo(second, ["Amazon RDS"]);
await key("ControlOrMeta+Enter");
await page.getByTestId("test-headline").waitFor();
check("everything works", (await page.getByTestId("test-headline").innerText()).trim() === "Everything works", await page.getByTestId("test-headline").innerText());
check("the keys are on the button, not lost with the settings that went away", (await focused()).startsWith("|Test"), await focused());
check("within 70 keys, without what is typed", count.keys <= 70, JSON.stringify(count));
console.log(`  keys only: ${count.keys} keys, ${count.letters} letters, ${count.choices} choices in a list`);

await close();
done("50-keyboard-only");
