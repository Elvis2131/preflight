import { open, check, done, loadTemplate, mode, select } from "./lib.mjs";

// "Trace a flow": pick a start and an end with NO declared journey, against the real server.
// The server finds the connections the design draws and gives the verdict; the browser only names the ends.
const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-trace-a-flow"; } });
const text = async (id) => (await page.getByTestId(id).innerText()).trim();

// ---- a design with no journey at all ---------------------------------------------------------
await loadTemplate(page, "serverless-api");
check("this design declares no journey, so Follow traffic is not offered", await page.getByTestId("follow-traffic").isDisabled());
check("but Trace a flow is", await page.getByTestId("open-flow-trace").isEnabled());
await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("internet");
await page.getByTestId("flow-end").selectOption("aws_dynamodb_table.items");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
const route = await text("flow-route");
check("the path the design draws is shown, end to end, in the design's own names", route.startsWith("Internet clients →") && route.includes("→"), route);
check("no declared journey uses these hops, so no port is made up", (await page.getByTestId("flow-port-aws_dynamodb_table.items").inputValue()) === "");
check("Check flow waits for a port instead of assuming one", await page.getByTestId("flow-check").isDisabled());
for (const port of await page.locator('[data-testid^="flow-port-"]').all()) await port.fill("443");
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
const verdict = await text("flow-verdict");
check("a Lambda has no network model, so the answer is 'could not check' with the reason, never 'does not flow'", verdict.startsWith("Could not check:") && /is not modelled/.test(verdict) && !/does not flow|blocked/i.test(verdict), verdict);
check("and it is shown as unknown, not as a failure", (await page.getByTestId("flow-verdict").getAttribute("data-tone")) === "unknown");
const replay = await text("traffic-player");
check("the replay says the hop could not be checked, not that traffic stopped there", replay.includes("Could not check hop 1") && !/Stopped at hop|Blocked at/.test(replay) && (await page.getByTestId("traffic-stop-marker").count()) === 0, replay);
check("the replay opens on the checked flow", (await page.getByTestId("traffic-player").count()) === 1);

// ---- a design where the whole chain is decided -------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
check("loading a template removes the previous design's path and verdict", (await page.getByTestId("flow-verdict").count()) === 0 && (await page.getByTestId("flow-route").count()) === 0 && (await page.getByTestId("flow-stale").count()) === 0);
if ((await page.getByTestId("flow-trace-panel").count()) === 0) await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("internet");
await page.getByTestId("flow-end").selectOption("aws_db_instance.db");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
check("the route goes through the load balancer and the cluster", (await text("flow-route")).split("→").length >= 4);
check("ports a declared journey already uses are pre-filled, and say so", (await page.getByTestId("flow-port-aws_db_instance.db").inputValue()) === "5432"
  && (await page.getByText('from "', { exact: false }).count()) >= 1);
check("Check flow is ready", await page.getByTestId("flow-check").isEnabled());
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
check("the whole chain flows", (await text("flow-verdict")) === "Flows end to end.");
check("no hop is traced into the DNS record: it is a lookup", (await page.getByText("looks up", { exact: false }).count()) >= 1);
check("the replay shows the checked flow, not a declared journey", (await page.getByLabel("Traffic journey").inputValue()) === "flow-check");

await page.getByTestId("flow-port-aws_db_instance.db").fill("6379");
check("changing a port forgets the old verdict", (await page.getByTestId("flow-verdict").count()) === 0);
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
const blocked = await text("flow-verdict");
check("a port the database does not allow stops the flow, with the reason", blocked.startsWith("Does not flow:"), blocked);
check("a real deny is shown as a failure", (await page.getByTestId("flow-verdict").getAttribute("data-tone")) === "bad");

// ---- editing the design after a check -----------------------------------------------------------
await mode(page, "design");
await select(page, "aws_db_instance.db");
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
check("editing the design marks the check as out of date", (await text("flow-stale")) === "Design changed. Test again.");
check("and the old verdict is no longer shown", (await page.getByTestId("flow-verdict").count()) === 0);
await mode(page, "simulate");
check("the replay of the old check says so too", (await text("traffic-progress")).includes("Design changed. Test again."));
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
await page.getByTestId("flow-start").selectOption("internet");
await page.getByTestId("flow-end").selectOption("aws_db_instance.db");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
await page.getByTestId("flow-port-aws_db_instance.db").fill("");
check("a blank port disables the check again", await page.getByTestId("flow-check").isDisabled());

// ---- a request that goes against the design -----------------------------------------------------
await page.getByTestId("flow-start").selectOption("aws_db_instance.db");
await page.getByTestId("flow-end").selectOption("aws_lb.web");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-no-path").waitFor();
check("with no connection drawn it says so, and offers nothing to check", (await text("flow-no-path")).includes("No connection is drawn") && (await page.getByTestId("flow-check").count()) === 0);

await close();
done("30-trace-a-flow");
