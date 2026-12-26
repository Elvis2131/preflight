// What the user reads after a run: components by the names on the drawing, no internal check names, and an answer for
// what is not known. The ids and check names stay under Details. Also: a saved scenario's result is out of date once
// the scenario is saved again with other faults, and the peak-rate rules are explained where rates are typed and read.
import { open, breakTogether, check, done, mode, moreAboutIt, select, loadTemplate, testDesign, trafficAndLoad, openWorkload } from "./lib.mjs";

const { page, close } = await open();
const shot = async (name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/33-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const INTERNAL = /aws_|azurerm_|<nil>|&\{|\[\w+ |_check\b|route_selection|[ns]\w+_ingress|[ns]\w+_egress|capability_level|not_assessable|REQUEST_SIMULATION|\bIR\b|CLAUDE|severed_paths/;
// innerText leaves out what a closed Details holds.
const plain = async (name, locator) => { const text = await locator.innerText(); check(name, text.length > 0 && !INTERNAL.test(text), `${INTERNAL.exec(text)?.[0]} in: ${text}`); return text; };
const panel = page.getByTestId("test-results");
const answered = async (path, act) => { const answer = page.waitForResponse((r) => r.url().endsWith(path)); await act(); await answer; await page.waitForTimeout(500); };

// ---- a design with a component whose traffic cannot be decided: a server without a security group ------------
await loadTemplate(page, "simple-aws-network");
await select(page, "aws_instance.simple");
await page.getByTestId("configuration-security_groups").getByRole("button", { name: /^Unassign / }).click();
await mode(page, "simulate");
await testDesign(page);
const first = await plain("the results use the drawing's names", panel);
check("and say what is missing, at the service it is missing at", first.includes("Private application (EC2) has no security group") && await panel.getByRole("button", { name: "Give Private application (EC2) a security group" }).count() === 1, first);
await trafficAndLoad(page);
const summary = await plain("so does what is under Traffic and load", panel);
check("which says why a traffic path could not be checked", /the design shows no security group with rules for .+, so what it accepts or sends is not known/i.test(summary.slice(summary.indexOf("Traffic you described"))), summary);
await shot("baseline");
const described = panel.locator('[data-testid^="journey-"]');
check("every described traffic path has its answer", (await described.count()) === 4, String(await described.count()));
for (const path of await described.all()) {
  await path.locator("summary", { hasText: "Steps and response time" }).click();
  await plain(`the steps of ${await path.getAttribute("data-testid")} use the drawing's names`, path);
}
const unknown = panel.getByTestId("journey-simple_app");
await unknown.locator("summary", { hasText: "Details" }).last().click();
check("Details keeps the id and the name of the check", /sg_dest_ingress/.test(await unknown.innerText()) && /aws_instance\.simple/.test(await unknown.innerText()), await unknown.innerText());

// ---- the load of a component traffic could not be followed to, and how rates add up ----------------------------
await mode(page, "design");
await openWorkload(page, "traffic");
const help = page.locator("#rates-help");
check("the form explains rates beside the inputs", /peak rates add up/.test(await help.innerText()) && /Enter 0 if a path's traffic is already counted in another/.test(await help.innerText()), await help.innerText());
await help.scrollIntoViewIfNeeded();
await shot("rates-form");
const rates = page.getByLabel("Requests per second at peak", { exact: true });
const count = await rates.count();
for (let i = 0; i < count; i++) await rates.nth(i).fill("");
await mode(page, "simulate");
await testDesign(page);
await trafficAndLoad(page);
let text = await plain("with no rate declared, the panel says what is missing", panel);
const names = await panel.locator('[data-testid^="journey-"] > strong').allInnerTexts();
check("for each traffic path, by name", text.includes("The load couldn't be worked out.") && names.length === count && names.every((name) => text.split("\n").find((line) => line.includes("no peak rate is stated"))?.includes(name)), text);
await shot("no-rates");
await mode(page, "design");
await openWorkload(page, "traffic");
for (let i = 0; i < count; i++) await rates.nth(i).fill("100");
await mode(page, "simulate");
await testDesign(page);
await trafficAndLoad(page);
text = await plain("the load table uses the drawing's names", panel);
check("explains that rates add up", /their peak rates add up/.test(text), text);
const database = await page.getByTestId("load-aws_db_instance.simple").innerText();
check("and lists a component the traffic could not be followed to, with what is not known", /load not known/i.test(database) && /the load is unknown/.test(database) && !/req\/s/.test(database), database);
const server = await page.getByTestId("load-aws_instance.simple").innerText();
check("a component that some traffic certainly reaches says that more may", /100 req\/s arriving, capacity not known/.test(server) && /More may arrive: whether all the traffic of "Full application request"/.test(server), server);
await shot("load-unknown");

// ---- a fault, and a scenario redefined under its own name --------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
const lab = await breakTogether(page, ["Database (Multi-AZ) stops"]);
await answered("/simulate", () => lab.getByTestId("run-scenario").click());
await moreAboutIt(page);
await plain("the failure's answer uses the drawing's names, also in full", page.getByTestId("failure-lab"));
await lab.getByTestId("scenario-name").fill("bad day");
await answered("/scenarios", () => lab.getByTestId("save-scenario").click());
await answered("/scenarios", () => lab.getByTestId("rerun-all").click());
const results = page.getByTestId("scenario-results");
const result = await plain("the scenario's result uses the drawing's names", results);
check("and says what was run", /Database \(Multi-AZ\) stops/.test(result) && !/out of date|has changed/.test(result), result);
check("the picked faults and the saved list do too", !INTERNAL.test(await lab.getByTestId("scenario-faults").innerText()) && !INTERNAL.test(await lab.getByTestId("saved-scenarios").innerText()), await lab.getByTestId("saved-scenarios").innerText());
await results.scrollIntoViewIfNeeded();
await shot("scenario-result");
await breakTogether(page, ["Application Load Balancer stops"]);
await lab.getByTestId("scenario-name").fill("bad day");
await answered("/scenarios", () => lab.getByTestId("save-scenario").click());
const outdated = await results.innerText();
check("saving the scenario again with another fault marks its result out of date", outdated.includes("This scenario has changed since it was run. Run it again.") && !/The fault breaks|broken by the fault/i.test(outdated), outdated);
await results.scrollIntoViewIfNeeded();
await shot("scenario-outdated");
await answered("/scenarios", () => lab.getByTestId("rerun-all").click());
check("running it again shows the result for the new faults", !(await results.innerText()).includes("has changed") && (await results.innerText()).includes("Database (Multi-AZ) stops, and Application Load Balancer stops"), await results.innerText());
await answered("/scenarios", () => lab.getByRole("button", { name: "Delete bad day", exact: true }).click());
check("deleting it says so", (await results.innerText()).includes("This scenario has been deleted."), await results.innerText());

// ---- a design too small to check -----------------------------------------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "serverless-api");
for (const wayIn of ["aws_route53_record.api", "aws_lb.api"]) {
  await select(page, wayIn);
  await page.keyboard.press("Backspace");
  await page.waitForTimeout(400);
}
await mode(page, "failure_lab");
await page.getByTestId("failures").locator("button").first().click();
const error = page.getByTestId("failure-answer").filter({ hasText: "can't try a failure" });
await error.waitFor();
check("a design with no way in gets advice, not a printed value", (await error.innerText()).replace(/\n+/g, " ") === "Preflight can't try a failure on this design yet This design is too small to check. Add an entry point (a DNS record or a load balancer), so there is a way in for traffic to follow.", await error.innerText());
await shot("too-small");

await close();
done("33-plain-results");
