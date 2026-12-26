import { open, check, done, loadTemplate, mode, select } from "./lib.mjs";

// "Check one path": pick a start and an end with NO declared journey, against the real server.
// The server finds the connections the design draws and gives the verdict; the browser only names the ends.
const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-trace-a-flow"; } });
const text = async (id) => (await page.getByTestId(id).innerText()).trim();

// ---- a design with no journey at all ---------------------------------------------------------
// Every sample declares its journeys and has a load balancer in front of its function. This is the design people draw
// first: a name, a function and a table, with nothing else stated.
await page.route("**/templates/serverless-api", async (route) => {
  const response = await route.fetch();
  const t = await response.json();
  const [dns, fn, table] = ["aws_route53_record.api", "aws_lambda_function.handler", "aws_dynamodb_table.items"];
  t.canvas.nodes = t.canvas.nodes.filter((n) => [dns, fn, table].includes(n.id));
  t.canvas.edges = [{ id: "r1", type: "routes_to", from: dns, to: fn }, ...t.canvas.edges.filter((e) => e.from === fn)];
  for (const n of t.canvas.nodes) delete n.service_settings;
  t.workload.journeys = [];
  await route.fulfill({ response, json: t });
});
await loadTemplate(page, "serverless-api");
check("Check one path belongs to testing, not to drawing", await page.getByTestId("open-flow-trace").count() === 0);
await mode(page, "simulate");
check("this design describes no traffic, so no Follow is offered", await page.getByTestId("follow-traffic").count() === 0);
check("but Check one path is", await page.getByTestId("open-flow-trace").isEnabled());
await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("internet");
await page.getByTestId("flow-end").selectOption("aws_dynamodb_table.items");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
const route = await text("flow-route");
check("the path the design draws is shown, end to end, in the design's own names", route.startsWith("Internet clients →") && route.includes("→"), route);
const boxes = page.locator('[data-testid^="flow-port-"]');
check("nothing states or documents a port for the first hop, so its box is empty", (await boxes.count()) === 1 && (await boxes.first().inputValue()) === "");
check("the hop to the table needs no port, and says why", (await page.getByTestId("flow-trace-panel").innerText()).includes("no port needed; calls to"));
check("Check path waits for the missing port", await page.getByTestId("flow-check").isDisabled());
for (const port of await page.locator('[data-testid^="flow-port-"]').all()) await port.fill("443");
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
const verdict = await text("flow-verdict");
check("nobody said whether the function runs in a VPC, so the answer is 'could not check' and names that fact, never 'does not flow'", verdict.startsWith("Couldn't check") && /does not state the VPC attachment/.test(verdict) && !/does not flow|blocked/i.test(verdict), verdict);
check("and it is shown as unknown, not as a failure", (await page.getByTestId("flow-verdict").getAttribute("data-tone")) === "unknown");
const steps = page.getByTestId("step-answers").locator("li");
const twoAnswers = (t) => t.includes("Does it make sense?") && t.includes("Is the network open?");
check("the step it stopped at has both answers", (await steps.count()) === 2 && twoAnswers(await steps.nth(1).innerText()), (await steps.allInnerTexts()).join(" | "));
await page.getByRole("button", { name: "Next step", exact: true }).click();
const replay = await text("traffic-player");
check("the replay says the step could not be checked, not that traffic stopped there", replay.includes("Couldn't check step 2") && !/Stopped at step|Blocked at/.test(replay) && (await page.getByTestId("traffic-stop-marker").count()) === 0, replay);
check("the replay opens on the checked flow", (await page.getByTestId("traffic-player").count()) === 1);

// ---- a design where the whole chain is decided -------------------------------------------------
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
await mode(page, "simulate");
check("loading a template removes the previous design's path and verdict", (await page.getByTestId("flow-verdict").count()) === 0 && (await page.getByTestId("flow-route").count()) === 0 && (await page.getByTestId("flow-stale").count()) === 0);
if ((await page.getByTestId("flow-trace-panel").count()) === 0) await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("internet");
await page.getByTestId("flow-end").selectOption("aws_db_instance.db");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
check("the route goes through the load balancer and the cluster", (await text("flow-route")).split("→").length >= 4);
check("ports a declared journey already uses are pre-filled, and say so", (await page.getByTestId("flow-port-aws_db_instance.db").inputValue()) === "5432"
  && (await page.getByText('from "', { exact: false }).count()) >= 1);
check("Check path is ready", await page.getByTestId("flow-check").isEnabled());
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
check("the whole chain flows", (await text("flow-verdict")) === "Works");
check("each step has both answers, side by side", (await steps.count()) === 3 && (await steps.allInnerTexts()).every((t) => twoAnswers(t) && t.includes("Yes, open")), (await steps.allInnerTexts()).join(" | "));
check("no hop is traced into the DNS record: it is a lookup", (await page.getByText("looks up", { exact: false }).count()) >= 1);
check("the replay shows the checked flow, not a declared journey", (await page.getByLabel("Traffic path").inputValue()) === "flow-check");

await page.getByTestId("flow-port-aws_db_instance.db").fill("6379");
check("changing a port forgets the old verdict", (await page.getByTestId("flow-verdict").count()) === 0);
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
const blocked = await text("flow-verdict");
check("a port the database does not allow stops the flow, with the reason", /^Blocked\s+At /.test(blocked), blocked);
check("a real deny is shown as a failure", (await page.getByTestId("flow-verdict").getAttribute("data-tone")) === "bad");

// ---- a documented default port, and more paths than are listed ------------------------------------
// The inspector has no field for a database engine yet, so the request is given one here, with six more functions
// between the load balancer and the database. The answers are the server's own.
await page.route("**/sessions/*/canvas", async (route) => {
  const body = route.request().postDataJSON();
  body.canvas.nodes.find((n) => n.id === "aws_db_instance.db").service_settings = { engine: "postgres" };
  for (const i of [1, 2, 3, 4, 5, 6]) {
    body.canvas.nodes.push({ id: `worker${i}`, type: "compute", label: `Worker ${i}`, capability: {}, service_id: "aws_lambda_function" });
    body.canvas.edges.push({ id: `in${i}`, type: "routes_to", from: "aws_lb.web", to: `worker${i}` }, { id: `out${i}`, type: "reads/writes", from: `worker${i}`, to: "aws_db_instance.db" });
  }
  body.workload.journeys = [];
  await route.continue({ postData: JSON.stringify(body) });
});
await mode(page, "design");
await loadTemplate(page, "serverless-api");
await loadTemplate(page, "three-tier-vpc");
await mode(page, "simulate");
if ((await page.getByTestId("flow-trace-panel").count()) === 0) await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("aws_lb.web");
await page.getByTestId("flow-end").selectOption("aws_db_instance.db");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
check("a list of paths that was cut short says so", (await page.locator('[name="flow-path"]').count()) === 5 && (await text("flow-paths-truncated")).startsWith("Only the 5 shortest paths are listed"));
await page.getByTestId("flow-path-1").check();
const defaultPort = page.getByTestId("flow-port-aws_db_instance.db");
const defaultNote = page.getByTestId("flow-default-aws_db_instance.db");
check("the documented default port is filled in, called a default, with a link to its source", (await defaultPort.inputValue()) === "5432"
  && (await defaultNote.innerText()).includes("documented default") && (await defaultNote.locator("a").getAttribute("href")).startsWith("https://docs.aws.amazon.com/"));
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
check("the answer repeats that nobody stated the port", /5432 .*was not stated/.test(await text("flow-assumption")), await page.getByTestId("flow-trace-panel").innerText());
const protocol = page.getByRole("combobox", { name: "Protocol", exact: true });
await protocol.selectOption("udp");
check("the TCP default is not offered for UDP", (await defaultPort.inputValue()) === "" && (await defaultNote.count()) === 0 && await page.getByTestId("flow-check").isDisabled());
await protocol.selectOption("tcp");
check("and it comes back with TCP", (await defaultPort.inputValue()) === "5432" && (await defaultNote.count()) === 1);
await defaultPort.fill("6000");
check("a port you change is yours, not a default", (await defaultNote.count()) === 0);
await page.unroute("**/sessions/*/canvas");

// ---- editing the design after a check -----------------------------------------------------------
await mode(page, "design");
await select(page, "aws_db_instance.db");
await page.keyboard.press("Backspace");
await page.waitForTimeout(400);
await mode(page, "simulate");
check("editing the design marks the check as out of date", (await text("flow-stale")) === "Design changed. Test again.");
check("and the old verdict is no longer shown", (await page.getByTestId("flow-verdict").count()) === 0);
check("and its replay is gone", (await page.getByTestId("traffic-player").count()) === 0 && (await page.getByTestId("step-answers").count()) === 0);
await mode(page, "design");
await loadTemplate(page, "three-tier-vpc");
await mode(page, "simulate");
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

// ---- a call to a service at AWS's own address ----------------------------------------------------
// The request states where the function runs. The answer is the server's own.
let attached;
await page.route("**/sessions/*/canvas", async (route) => {
  const body = route.request().postDataJSON();
  body.canvas.nodes.find((n) => n.id === "aws_lambda_function.handler").service_settings = { vpc_attached: attached };
  await route.continue({ postData: JSON.stringify(body) });
});
const functionToTable = async (value) => {
  attached = value;
  await mode(page, "design");
  await loadTemplate(page, "three-tier-vpc");
  await loadTemplate(page, "serverless-api");
  await mode(page, "simulate");
  if ((await page.getByTestId("flow-trace-panel").count()) === 0) await page.getByTestId("open-flow-trace").click();
  await page.getByTestId("flow-start").selectOption("aws_lambda_function.handler");
  await page.getByTestId("flow-end").selectOption("aws_dynamodb_table.items");
  await page.getByTestId("flow-find").click();
  await page.getByTestId("flow-route").waitFor();
  await page.getByTestId("flow-check").click();
  await page.getByTestId("flow-verdict").waitFor();
  return text("flow-verdict");
};
const outside = await functionToTable("false");
check("a function outside a VPC reaches the table", outside === "Works", outside);
const inside = await functionToTable("true");
check("a function in a VPC that is drawn in no subnet could not be checked", inside.startsWith("Couldn't check") && /subnet/.test(inside), inside);

// ---- steps after the one that could not be checked ---------------------------------------------------
await page.unroute("**/sessions/*/canvas");
await mode(page, "design");
await page.route("**/templates/event-driven", async (route) => {
  const response = await route.fetch(), t = await response.json();
  for (const n of t.canvas.nodes) delete n.service_settings; // so nobody says where the first function runs
  await route.fulfill({ response, json: t });
});
await loadTemplate(page, "event-driven");
await mode(page, "simulate");
if ((await page.getByTestId("flow-trace-panel").count()) === 0) await page.getByTestId("open-flow-trace").click();
await page.getByTestId("flow-start").selectOption("aws_lambda_function.producer");
await page.getByTestId("flow-end").selectOption("aws_lambda_function.consumer");
await page.getByTestId("flow-find").click();
await page.getByTestId("flow-route").waitFor();
for (const port of await page.locator('[data-testid^="flow-port-"]').all()) await port.fill("443");
await page.getByTestId("flow-check").click();
await page.getByTestId("flow-verdict").waitFor();
check("the steps after it are listed as not checked, never left out or shown as fine", (await steps.count()) > 1 && /Not checked, because the check stopped before this step\./.test(await steps.last().innerText()), (await steps.allInnerTexts()).join(" | "));

await close();
done("30-trace-a-flow");
