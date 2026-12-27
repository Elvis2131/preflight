import { open, check, done, fit, loadTemplate, select, tool } from "./lib.mjs";

// The code that comes with the fleet tracking template (samples/fleet-tracking): one press links it to the five parts it is
// for, one Undo takes it back, and a part can get its own from its settings. Nothing is built here.
const { page, close } = await open();
await loadTemplate(page, "fleet-tracking");

const linked = page.getByTestId("app-link-badge"), undo = page.getByTestId("undo-offer"), offer = page.getByTestId("local-sample");
const shows = (testID, count) => page.waitForFunction(([id, n]) => document.querySelectorAll(`[data-testid="${id}"]`).length === n, [testID, count], { timeout: 4000 }).then(() => true, () => false);
const boxes = () => page.locator(".react-flow__node").evaluateAll((all) => all.map((n) => { const r = n.getBoundingClientRect(); return { id: n.dataset.id, x: r.x, y: r.y, w: r.width, h: r.height }; }));

await tool(page, "open-local-run");
check("the local panel offers the code for the five parts", (await offer.innerText()).includes("There is sample code for 5 parts of this design."));
if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/54-offer.png` });
await offer.getByRole("button", { name: "Use the sample code" }).click();
check("one press links all five", await shows("app-link-badge", 5));
check("the offer is gone, and the line says what was done", (await offer.count()) === 0 && (await undo.innerText()).includes("Sample code linked to 5 parts."));
await fit(page);
const cards = await boxes();
const over = cards.flatMap((a, i) => cards.slice(i + 1).filter((b) => a.x < b.x + b.w - 1 && b.x < a.x + a.w - 1 && a.y < b.y + b.h - 1 && b.y < a.y + a.h - 1).map((b) => `${a.id} and ${b.id}`));
check("the cards that grew lie on no other card", over.length === 0, over.join(", "));
if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/54-linked.png` });
await undo.getByRole("button", { name: "Undo" }).click();
check("one Undo takes all five back, and the offer is there again", (await shows("app-link-badge", 0)) && (await shows("local-sample", 1)));

await page.getByTestId("local-run-close").click();
await select(page, "aws_lambda_function.alert_handler");
const part = page.getByTestId("app-link-panel");
if (process.env.SHOTS) { await part.scrollIntoViewIfNeeded(); await page.screenshot({ path: `${process.env.SHOTS}/54-part.png` }); }
await part.getByRole("button", { name: "Use the sample code" }).click();
check("the settings of one part link the code of that part alone", (await shows("app-link-badge", 1)) && (await part.innerText()).includes("alert-handler/Dockerfile"));
check("a part that has its code is offered no other", (await part.getByRole("button", { name: "Use the sample code" }).count()) === 0);
if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/54-part-linked.png` });
await tool(page, "open-local-run");
check("the local panel offers the other four", (await offer.innerText()).includes("for 4 parts"));
await undo.getByRole("button", { name: "Undo" }).click();
check("and that is taken back too", await shows("app-link-badge", 0));

await close();
done("54-sample-code");
