// PC-131: build a multi-fault scenario, run it, save it, then CHANGE the design and re-run:
// the same saved definition is re-evaluated against the current design (not replayed), and the
// report lists it with that current result.
import { open, check, done, mode, select, loadTemplate, sessionLabel, addPath } from "./lib.mjs";

const { page, close } = await open();
await loadTemplate(page, "event-driven");
await addPath(page, ["internet", "aws_route53_record.ingest", "aws_lb.ingest", "aws_lambda_function.producer"], 443, "Reach the producer"); // beside the two the template describes

await mode(page, "failure_lab");
const lab = page.locator('[data-testid="failure-lab"]');
await lab.locator('[data-testid="fault-kind"]').selectOption("node_loss");
for (const t of ["aws_lambda_function.producer", "aws_lambda_function.consumer"]) {
  await lab.locator('[data-testid="fault-target"]').selectOption(t);
  await lab.locator('[data-testid="add-fault"]').click();
}
check("a two-fault scenario is built", (await lab.locator('[data-testid="scenario-faults"] li').count()) === 2);
await lab.locator('[data-testid="fault-kind"]').selectOption("external_dependency_outage");
check("a kind with nothing to apply to offers no target", (await lab.locator('[data-testid="fault-target"]').count()) === 0);
await lab.locator('[data-testid="fault-kind"]').selectOption("node_loss");

await lab.locator('[data-testid="run-scenario"]').click();
await page.waitForTimeout(2200);
check("running it assesses the design (a version appears)", /^Version \d+$/.test(await sessionLabel(page)));
check("the server's structural result is shown in plain language", (await page.getByTestId("simulation-status").innerText()).includes("Cut off:") && (await page.getByTestId("simulation-status").innerText()).includes("With the fault"));

const assessed = await sessionLabel(page);
await lab.locator('[data-testid="run-scenario"]').click();
await page.waitForTimeout(2200);
check("running it again makes no new version: the design did not change", (await sessionLabel(page)) === assessed, `${assessed} -> ${await sessionLabel(page)}`);

await lab.locator('[data-testid="scenario-name"]').fill("lose both lambdas");
await lab.locator('[data-testid="save-scenario"]').click();
await page.waitForTimeout(600);
check("the scenario is saved", (await lab.locator('[data-testid="saved-scenarios"] li').count()) === 1);

await lab.locator('[data-testid="rerun-all"]').click();
await page.waitForTimeout(2200);
const first = await lab.locator('[data-testid="scenario-results"]').innerText();
check("nor does running the saved scenarios", (await sessionLabel(page)) === assessed, await sessionLabel(page));
check("re-run against the unchanged design is assessed", /Connections only: (No data store|Some data stores|No entry point)/.test(first) && !/Connections only: Couldn't check/.test(first), first.slice(0, 160));

const killed = page.locator(".react-flow__node", { hasText: "KILLED" });
const killedBefore = await killed.count();
await mode(page, "design");
await select(page, "aws_lambda_function.consumer");
await page.keyboard.press("Backspace"); // remove the consumer from the design
await page.waitForTimeout(400);
await mode(page, "failure_lab");
check("the marks the fault left on the canvas go when the design changes", killedBefore === 2 && (await killed.count()) === 0, `${killedBefore} -> ${await killed.count()}`);
check("the earlier results are marked out of date, not shown for the changed design", (await page.getByTestId("scenario-results-stale").innerText()).includes("Design changed. Test again.") && (await page.getByTestId("scenario-results").count()) === 0);
await lab.locator('[data-testid="rerun-all"]').click();
await page.waitForTimeout(2200);
const second = await lab.locator('[data-testid="scenario-results"]').innerText();
check("after the design changed, the SAME saved scenario is re-evaluated: could not be checked, naming the missing node",
  /Connections only: Couldn't check/.test(second) && /aws_lambda_function\.consumer/.test(second), second.slice(0, 200));

await mode(page, "report");
await page.waitForTimeout(2000);
const card = await page.locator('[data-testid="report-scenarios"]').innerText().catch(() => "");
check("the report lists the scenario with its CURRENT result", /lose both lambdas/.test(card) && /Couldn't check/.test(card), card.slice(0, 400));
await close();
done("03-failure-lab");
