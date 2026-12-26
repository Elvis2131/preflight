// What the user reads after a run: components by the names on the drawing, no internal check names, and an answer for
// what is not known. The ids and check names stay under Details. Also: a saved scenario's result is out of date once
// the scenario is saved again with other faults, and the peak-rate rules are explained where rates are typed and read.
import { open, check, done, mode, select, loadTemplate } from "./lib.mjs";

const { page, close } = await open();
const shot = async (name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/33-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const INTERNAL = /aws_|azurerm_|<nil>|&\{|\[\w+ |_check\b|route_selection|[ns]\w+_ingress|[ns]\w+_egress|capability_level|not_assessable|REQUEST_SIMULATION|\bIR\b|CLAUDE|severed_paths/;
// innerText leaves out what a closed Details holds.
const plain = async (name, locator) => { const text = await locator.innerText(); check(name, text.length > 0 && !INTERNAL.test(text), `${INTERNAL.exec(text)?.[0]} in: ${text}`); return text; };
const panel = page.locator("text=Journey flow & utilization").locator("..");
const status = page.getByTestId("simulation-status");
const answered = async (path, act) => { const answer = page.waitForResponse((r) => r.url().endsWith(path)); await act(); await answer; await page.waitForTimeout(500); };

// ---- a design with a service whose traffic is not modelled ---------------------------------------------------
await loadTemplate(page, "simple-aws-network");
await mode(page, "simulate");
await answered("/simulate", () => page.getByTestId("run-baseline").click());
const summary = await plain("the baseline answer uses the drawing's names", status);
check("and says why a journey could not be checked", /the network traffic of .+ is not modelled/.test(summary), summary);
await status.locator("summary").click();
check("Details keeps the id and the name of the check", /capability_check/.test(await status.innerText()) && /aws_instance\.simple/.test(await status.innerText()));
await status.locator("summary").click();
if ((await panel.count()) === 0) await page.getByRole("button", { name: "Journey panel", exact: true }).click();
for (const journey of await panel.locator("select option:not([disabled])").evaluateAll((all) => all.map((o) => o.value))) {
  await panel.locator("select").selectOption(journey);
  await plain(`the journey panel for ${journey} uses the drawing's names`, panel);
}
await shot("baseline");

// ---- the load of a component traffic could not be followed to, and how rates add up ----------------------------
await mode(page, "design");
const workload = page.getByRole("toolbar", { name: "Architecture tools" }).getByRole("button", { name: "Workload", exact: true });
if (await workload.getAttribute("aria-pressed") === "false") await workload.click();
const help = page.locator("#rates-help");
check("the form explains rates beside the inputs", /peak rates add up/.test(await help.innerText()) && /0 means the journey's traffic is already counted/.test(await help.innerText()), await help.innerText());
await help.scrollIntoViewIfNeeded();
await shot("rates-form");
const rates = page.getByLabel("Peak rate, in requests per second");
const count = await rates.count();
for (let i = 0; i < count; i++) await rates.nth(i).fill("");
await mode(page, "simulate");
await answered("/simulate", () => page.getByTestId("run-baseline").click());
if ((await panel.count()) === 0) await page.getByRole("button", { name: "Journey panel", exact: true }).click();
let text = await plain("with no rate declared, the panel says what is missing", panel);
check("for each journey", text.includes("No load could be worked out.") && text.split("declares no peak rate").length === count + 1, text);
await shot("no-rates");
await mode(page, "design");
if (await workload.getAttribute("aria-pressed") === "false") await workload.click();
for (let i = 0; i < count; i++) await rates.nth(i).fill("100");
await mode(page, "simulate");
await answered("/simulate", () => page.getByTestId("run-baseline").click());
if ((await panel.count()) === 0) await page.getByRole("button", { name: "Journey panel", exact: true }).click();
text = await plain("the load table uses the drawing's names", panel);
check("explains that rates add up", /their peak rates add up/.test(text), text);
const database = await page.getByTestId("load-aws_db_instance.simple").innerText();
check("and lists a component the traffic could not be followed to, with what is not known", /utilization could not be checked/.test(database) && /the load is unknown/.test(database) && !/req\/s/.test(database), database);
const server = await page.getByTestId("load-aws_instance.simple").innerText();
check("a component that some traffic certainly reaches says that more may", /100 req\/s arriving, capacity unknown/.test(server) && /More may arrive: whether all the traffic of "Full application request"/.test(server), server);
await shot("load-unknown");

// ---- a fault, and a scenario redefined under its own name --------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
await mode(page, "failure_lab");
const lab = page.getByTestId("failure-lab");
const addNodeLoss = async (id) => { await lab.getByTestId("fault-kind").selectOption("node_loss"); await lab.getByTestId("fault-target").selectOption(id); await lab.getByTestId("add-fault").click(); };
await addNodeLoss("aws_db_instance.db");
await answered("/simulate", () => lab.getByTestId("run-scenario").click());
await plain("the fault's answer uses the drawing's names", status);
await lab.getByTestId("scenario-name").fill("bad day");
await answered("/scenarios", () => lab.getByTestId("save-scenario").click());
await answered("/scenarios", () => lab.getByTestId("rerun-all").click());
const results = page.getByTestId("scenario-results");
const first = await plain("the scenario's result uses the drawing's names", results);
check("and says what was run", /lose /.test(first) && !/out of date|has changed/.test(first), first);
check("the picked faults and the saved list do too", !INTERNAL.test(await lab.getByTestId("scenario-faults").innerText()) && !INTERNAL.test(await lab.getByTestId("saved-scenarios").innerText()), await lab.getByTestId("saved-scenarios").innerText());
await results.scrollIntoViewIfNeeded();
await shot("scenario-result");
await addNodeLoss("aws_lb.web");
await lab.getByTestId("scenario-name").fill("bad day");
await answered("/scenarios", () => lab.getByTestId("save-scenario").click());
const outdated = await results.innerText();
check("saving the scenario again with another fault marks its result out of date", outdated.includes("This scenario has changed since it was run. Run it again.") && !/The fault breaks|broken by the fault/.test(outdated), outdated);
await results.scrollIntoViewIfNeeded();
await shot("scenario-outdated");
await answered("/scenarios", () => lab.getByTestId("rerun-all").click());
check("running it again shows the result for the new faults", !(await results.innerText()).includes("has changed") && (await results.innerText()).split("lose ").length === 3, await results.innerText());
await answered("/scenarios", () => lab.getByRole("button", { name: "delete", exact: true }).click());
check("deleting it says so", (await results.innerText()).includes("This scenario has been deleted."), await results.innerText());

// ---- a design too small to check -----------------------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "serverless-api");
await select(page, "aws_route53_record.api");
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
await mode(page, "failure_lab");
await select(page, "aws_dynamodb_table.items");
await page.getByRole("button", { name: "Kill selected node" }).click();
const error = page.getByRole("alert").filter({ hasText: "Simulation could not run" });
await error.waitFor();
check("a design with no way in gets advice, not a printed value", (await error.innerText()) === "Simulation could not run: This design is too small to check. Add an entry point (a DNS record or a load balancer), so there is a way in for traffic to follow.", await error.innerText());
await shot("too-small");

await close();
done("33-plain-results");
