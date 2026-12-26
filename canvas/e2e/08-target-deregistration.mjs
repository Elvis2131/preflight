// PC-130: See what breaks offers target deregistration for a load balancer whose targets are
// drawn on the canvas, names exactly the target to drop, and shows the SERVER's answer: the
// journey that crossed that LB -> target hop fails; the one that did not is untouched.
import { open, breakTogether, check, done, loadTemplate } from "./lib.mjs";

const { page, close } = await open();
await loadTemplate(page, "three-tier-vpc");
const lab = await breakTogether(page, []);
const targets = (await lab.getByTestId("add-failure").locator("option").allInnerTexts()).filter((o) => o.startsWith("Take "));
check("only the load balancer that has drawn targets is offered, with its registered targets and only those", targets.length === 1 && targets[0] === "Take App cluster out of Application Load Balancer", targets.join(" | "));

await breakTogether(page, targets);
const listed = await lab.locator('[data-testid="scenario-faults"] li').allInnerTexts();
check("the declared fault is described in words", listed.length === 1 && /take App cluster out of Application Load Balancer/i.test(listed[0]), listed.join(" | "));

await lab.locator('[data-testid="run-scenario"]').click();
await page.waitForTimeout(2500);
await lab.locator('[data-testid="scenario-name"]').fill("deregister the app from the LB");
await lab.locator('[data-testid="save-scenario"]').click();
await page.waitForTimeout(600);
await lab.locator('[data-testid="rerun-all"]').click();
await page.waitForTimeout(2500);
const result = await lab.locator('[data-testid="scenario-results"]').innerText();
// PC-161 renamed the label from "failed journeys" to "broken by the fault": a journey that never worked is not listed here.
const failed = (result.match(/Broken by the fault:[^\n]*/) ?? ["(none)"])[0];
check("the server reports the LB -> app journey (api) as failed", failed.includes("Load balancer to app"), failed);
check("the journeys that do not cross that hop are not reported failed", !/Clients to load balancer|App to database/.test(failed), failed);
await close();
done("08-target-deregistration");
