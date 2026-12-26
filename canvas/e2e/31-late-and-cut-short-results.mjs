import { open, check, done, loadTemplate, mode, select, sessionLabel } from "./lib.mjs";

// Two ways a result can surprise the workspace: a journey with no hops at all, because the component it starts
// at is gone, and an answer that arrives after the design it was asked about has been replaced.
const { page, close } = await open();
const panel = page.locator("text=Journey flow & utilization").locator("..");

// ---- the first component of a journey is lost ---------------------------------------------------
await loadTemplate(page, "three-tier-vpc");
await mode(page, "failure_lab");
if ((await panel.count()) === 0) await page.getByRole("button", { name: "Journey panel", exact: true }).click();
await panel.locator("select").selectOption("api"); // load balancer -> app
await select(page, "aws_lb.web");
await page.getByRole("button", { name: "Kill selected node" }).click();
await page.getByTestId("simulation-status").waitFor();
check("the workspace is still there", (await page.getByTestId("failure-lab").count()) === 1);
check("the journey panel says where the journey stopped", (await panel.innerText()).includes("Blocked at Application Load Balancer"), await panel.innerText());
await page.getByTestId("follow-traffic").click();
await page.getByTestId("traffic-player").waitFor();
const replay = await page.getByTestId("traffic-player").innerText();
check("the replay says there are no hops, and why", replay.includes("No traffic hops returned.") && replay.includes("Does not flow: blocked at Application Load Balancer: it is lost in this fault"), replay);

// ---- an answer for a design that has been replaced ----------------------------------------------
// Holds the next answer from one endpoint until release() is called.
const hold = async (path) => {
  let release, asked;
  const reached = new Promise((r) => { asked = r; });
  const open = new Promise((r) => { release = r; });
  await page.route(`**${path}`, async (route) => { asked(); await open; await route.continue(); }, { times: 1 });
  return { reached, release: async () => { const answer = page.waitForResponse(`**${path}`); release(); await answer; await page.waitForTimeout(500); } };
};
const untouched = async (what) => {
  check(`${what}: no result and no "out of date" notice on the new design`, (await page.getByTestId("simulation-status").count()) === 0 && (await page.getByTestId("results-stale").count()) === 0);
  check(`${what}: the new design is not said to be assessed`, (await sessionLabel(page)).includes("design not assessed yet"), await sessionLabel(page));
};

await mode(page, "simulate");
const baseline = await hold("/simulate");
await page.getByTestId("run-baseline").click();
await baseline.reached;
await mode(page, "design");
await loadTemplate(page, "event-driven");
await baseline.release();
await untouched("a baseline for the old design");

await loadTemplate(page, "three-tier-vpc");
if ((await page.getByTestId("flow-trace-panel").count()) === 0) await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("aws_eks_cluster.app");
await page.getByTestId("flow-end").selectOption("aws_db_instance.db");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
await page.getByTestId("flow-port-aws_db_instance.db").fill("5432");
const check1 = await hold("/flow/check");
await page.getByTestId("flow-check").click();
await check1.reached;
await loadTemplate(page, "event-driven");
await check1.release();
await untouched("a traced flow for the old design");
check("and it does not take the new design into Simulate or start a replay", (await page.locator('[data-mode="design"]').getAttribute("class")).includes("active") && (await page.getByTestId("traffic-player").count()) === 0);

await close();
done("31-late-and-cut-short-results");
