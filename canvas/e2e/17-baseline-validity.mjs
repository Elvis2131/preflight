// PC-161: the result says whether traffic flowed BEFORE the fault, separately from what the fault did.
// A working design: journeys flow before and one is broken by the fault. Then the design is made to never
// carry one journey (a hop port its security group does not admit): the result names it as already blocked, withholds the
// survival verdict, and See what breaks does not list it as failed by the scenario.
import { open, breakIt, check, done, mode, moreAboutIt, select, loadTemplate, breakTogether, lastStepPort } from "./lib.mjs";

const { page, close } = await open();
await loadTemplate(page, "three-tier-vpc");
const lab = page.locator('[data-testid="failure-lab"]');
const LOST = "Database (Multi-AZ) stops";
const loseDatabase = async () => { await breakIt(page, LOST); await moreAboutIt(page); };
const status = (id) => page.locator(`[data-testid="baseline-journey-${id}"]`).getAttribute("data-status");

await loseDatabase();
const summary = page.getByTestId("baseline-summary");
check("the baseline is the first thing in what the check says", await summary.count() === 1 && (await page.getByTestId("simulation-status").innerText()).startsWith("Did traffic get through before the fault?"));
check("a working design: traffic flows before the fault", (await summary.getAttribute("data-state")) === "assessed" && (await summary.innerText()).includes("Yes, on every traffic path."));
check("web flowed before and after", (await status("web")) === "flows_before_and_after");
check("data flowed before and the fault breaks it", (await status("data")) === "broken_by_fault");

// A real deny: declare the api journey's last hop on a port its security group does not admit, so it
// never carried traffic.
const setApiHopPort = async (value) => {
  await mode(page, "design");
  await (await lastStepPort(page, "api")).fill(value);
};
await setApiHopPort("2222");
await loseDatabase();
check("api never carried traffic: already blocked, not a result of the fault", (await status("api")) === "already_blocked");
check("the summary says some journeys never carried traffic", (await summary.getAttribute("data-tone")) === "warn" && (await summary.innerText()).includes("did not get through even before the fault"));
const text = await page.getByTestId("simulation-status").innerText();
check("the survival verdict is withheld, not 'no impact'", text.includes("No answer for this fault") && !/every traffic path still gets through|no data store loses/i.test(text), text.slice(0, 400));

const before = await page.getByTestId("failure-before").innerText();
check("the short answer says what did not work before, and that Test says why", before.startsWith("1 did not work before either") && before.endsWith("Test says what is wrong."), before);

await breakTogether(page, [LOST]);
await lab.locator('[data-testid="scenario-name"]').fill("lose the database");
await lab.locator('[data-testid="save-scenario"]').click();
await page.waitForTimeout(600);
await lab.locator('[data-testid="rerun-all"]').click();
await page.waitForTimeout(2500);
const results = await lab.locator('[data-testid="scenario-results"]').innerText();
check("See what breaks lists api as already blocked", (await lab.locator('[data-testid="scenario-already-blocked"]').innerText()).includes("Load balancer to app"));
check("and does not list api as broken by the fault", !/broken by the fault:[^\n]*Load balancer to app/i.test(results), results.slice(0, 300));

// A hop the engine cannot DECIDE is "could not be checked", never "already blocked": unassign every security
// group from the cluster, so its own inbound posture is unknown (never assumed).
await setApiHopPort("");
await mode(page, "design");
await select(page, "aws_eks_cluster.app");
const clusterGroups = page.getByTestId("configuration-security_groups");
while (await clusterGroups.getByRole("button", { name: /^Unassign/ }).count()) await clusterGroups.getByRole("button", { name: /^Unassign/ }).first().click();
await loseDatabase();
check("an undecidable hop is 'could not be checked', not 'already blocked'", (await status("api")) === "not_assessable");
check("and the summary says the baseline was not fully checked", (await summary.getAttribute("data-state")) === "not_assessable" && (await summary.innerText()).includes("not fully checked"));


// With no failure there is nothing to survive. Whether the design works at all is the question of Test, so nothing of a
// failure stays here: no answer, no survival verdict and no "before the fault".
await page.getByTestId("clear-result").click();
await page.getByTestId("failure-tried").waitFor({ state: "detached" });
const noFault = await lab.innerText();
check("clearing goes back to the question, with every failure still to press", noFault.startsWith("What if something fails?") && await page.getByTestId("failures").locator('[aria-pressed="true"]').count() === 0, noFault);
check("and leaves no survival verdict, cascade or 'before the fault' text", await page.getByTestId("simulation-status").count() === 0 && !/before the fault|with the fault|survival|still flows|still gets through|cascade|affected|cut off|connections only/i.test(noFault), noFault);

await close();
done("17-baseline-validity");
