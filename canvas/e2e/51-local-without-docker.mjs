import { open, check, done, project, tool, UI } from "./lib.mjs";
import { localTools } from "./localTools.mjs";

// The local environment says what this computer lacks before it starts anything, in every state of Docker and OpenTofu.
// Needs no Docker: the runner of this spec finds a stand-in for docker and for tofu (localTools.mjs). What decides is
// the product's own: the check, the words, the timeline and the page.
const box = (id, label, service_id, type, extra = {}) => ({ id, type, label, capability: {}, service_id, ...extra });
const canvas = {
  nodes: [
    box("net", "Shop network", "aws_vpc", "network_boundary", { cidr_block: "10.0.0.0/16" }),
    box("jobs", "Jobs", "aws_sqs_queue", "queue/stream"),
    box("orders", "Orders", "aws_dynamodb_table", "managed_database"),
  ],
  edges: [],
};
const tools = await localTools("stopped");
const { page, close } = await open();
await tools.use(page);
await page.goto(`${UI}/#/project/${await project({ canvas })}`);
await page.locator('.react-flow__node[data-id="jobs"]').waitFor();

const panel = page.getByTestId("local-run-panel"), build = page.getByTestId("local-run-build"), status = page.getByTestId("local-run-status");
const lacks = (code) => page.locator(`[data-testid="local-run-need"][data-code="${code}"]`);
const is = (...wanted) => page.waitForFunction((w) => w.includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status")), wanted, { timeout: 30000 });
const started = () => tools.calls().filter((c) => !/^(docker|tofu) version/.test(c));
const main = () => panel.locator(".primary-action").allInnerTexts();
const nothingMarked = async () => (await page.getByTestId("local-state-chip").count()) === 0 && (await page.getByTestId("local-failure").count()) === 0;

// ---- Docker is installed and not running ----------------------------------------------------
let at = Date.now();
await tool(page, "open-local-run");
await lacks("docker_stopped").waitFor();
check("opening the panel says that Docker is not running, within 2 seconds", Date.now() - at < 2500, `${Date.now() - at} ms`);
check("it is one sentence", (await panel.innerText()).includes("Docker is not running on this computer."));
check("it says what to do, down to the button", /(Open Docker Desktop, wait until it says it is running|Start Docker), then press Build locally\./.test(await panel.innerText()), await panel.innerText());
check("the button to try again is the main one", JSON.stringify(await main()) === '["Build locally"]' && await build.isEnabled());
check("there is nothing to cancel or to stop, so there is no button for it", (await page.getByTestId("local-run-cancel").count()) + (await page.getByTestId("local-run-stop").count()) === 0);
const details = panel.locator("summary", { hasText: "Details" });
check("what docker wrote is under Details, folded", !(await page.getByTestId("local-run-need-details").isVisible()) && await details.isVisible());
await details.click();
check("and it is docker's own text", (await page.getByTestId("local-run-need-details").innerText()).startsWith("failed to connect to the docker API"));

await build.click();
await page.waitForTimeout(1500);
check("pressing Build locally says the same and starts nothing", await lacks("docker_stopped").isVisible() && started().length === 0, JSON.stringify(started()));
check("no service is marked and no step has failed", await nothingMarked() && (await panel.locator('[data-status="failed"]').count()) === 0);
check("the sentence is there once", (await panel.innerText()).split("Docker is not running").length === 2);

// ---- the other states, which the open panel notices by itself ---------------------------------
tools.install("docker", false);
await lacks("docker_missing").waitFor();
check("a Docker that is not installed is another sentence, with the page to get it", (await panel.innerText()).includes("Docker is not installed on this computer.") && (await panel.locator('a[href="https://docs.docker.com/get-docker/"]').count()) === 1);
tools.install("docker", true);
tools.set("refused");
await lacks("docker_refused").waitFor();
check("a Docker that refuses is another one", (await panel.innerText()).includes("Docker is running, but it refused Preflight."));
tools.set("silent");
await lacks("docker_no_answer").waitFor();
at = Date.now();
await build.click();
await page.waitForFunction(() => !document.querySelector('[data-testid="local-run-status"]'), null, { timeout: 10000 });
check("a Docker that does not answer is told in 3 seconds at most", Date.now() - at < 3500, `${Date.now() - at} ms`);
tools.set("ok");
tools.install("tofu", false);
await lacks("tofu_missing").waitFor();
check("a missing OpenTofu is told the same way", (await panel.innerText()).includes("OpenTofu is not installed on this computer.") && (await lacks("docker_no_answer").count()) === 0);
check("until now nothing was started", started().length === 0, JSON.stringify(started()));

// ---- everything is there: the message goes away by itself, and the same button builds --------
tools.install("tofu", true);
await is("idle");
check("the message goes away by itself", (await page.getByTestId("local-run-needs").count()) === 0);
await build.click();
await is("ready");
check("the same button now builds", (await status.innerText()) === "Your environment is running.");
await page.waitForFunction(() => document.querySelectorAll('[data-testid="local-state-chip"][data-state="ready"]').length === 2);
check("Stop environment is there now, and Cancel is not", (await page.getByTestId("local-run-stop").count()) === 1 && (await page.getByTestId("local-run-cancel").count()) === 0);

// ---- a service the local AWS does not accept ---------------------------------------------------
tools.set("refuses aws_sqs_queue");
await build.click();
await is("failed");
const failure = page.getByTestId("local-failure");
check("the failure names the service by its label", (await failure.count()) === 1 && (await failure.locator("strong").innerText()) === "Jobs");
check("the failed step is open, and what was done is folded", await failure.isVisible() && (await page.getByTestId("local-step-create_resources").getAttribute("data-status")) === "failed" && !(await page.getByTestId("local-step-log-create_resources").isVisible()));
await page.getByTestId("local-run-notice").waitFor(); // said once what was started is cleaned up
const said = await panel.innerText();
check("no variable, address or raw error is on the page before Details is opened", !/aws_|raw error/i.test(said), said);
check("the environment from before is still there, and can be stopped", said.includes("Your previous environment is still running.") && (await page.getByTestId("local-run-stop").count()) === 1);
check("what helps next is the service itself", JSON.stringify(await main()) === '["Show"]');
await failure.locator("summary").click();
check("Details has what the tool wrote", (await page.getByTestId("local-failure-raw").innerText()).includes("InvalidParameterValue"));
await page.getByTestId("local-failure-jump").click();
await page.getByTestId("local-problem").waitFor();
check("Show selects it on the drawing and opens its settings", (await page.locator('.react-flow__node.selected[data-id="jobs"]').count()) === 1 && (await page.getByLabel("Name", { exact: true }).inputValue()) === "Jobs");
tools.set("ok");
await page.getByLabel("Name", { exact: true }).fill("Jobs to do");
await page.getByTestId("local-toast").waitFor();
check("a change is built by itself, and what came of it is said where the panel is not", (await page.getByTestId("local-toast").innerText()).includes("Your local environment is running."));
await page.getByTestId("local-toast").getByRole("button", { name: "Show" }).click();
check("Show brings the panel back", await panel.isVisible() && (await page.getByTestId("local-toast").count()) === 0);
await page.getByTestId("local-run-stop").click();
await is("stopped");
check("after Stop there is nothing to stop", (await page.getByTestId("local-run-stop").count()) === 0 && (await page.getByTestId("local-state-chip").count()) === 0);

// ---- a part nobody has tried in the local AWS: the build goes on without it (untried_locally) --------
const first = page.url();
await page.goto(`${UI}/#/project/${await project({ canvas: { nodes: [box("jobs", "Jobs", "aws_sqs_queue", "queue/stream"), box("db", "Orders database", "aws_rds_cluster", "managed_database", { service_settings: { engine: "aurora-postgresql" } })], edges: [] } })}`);
await page.locator('.react-flow__node[data-id="db"]').waitFor();
tools.set("refuses aws_rds_cluster InvalidAction: CreateDBCluster is not supported");
await tool(page, "open-local-run");
await is("idle");
await build.click();
await is("ready");
await page.getByTestId("local-left-out").waitFor();
const without = await panel.innerText(), chip = (id) => page.locator(`.react-flow__node[data-id="${id}"] [data-testid="local-state-chip"]`).getAttribute("data-state");
check("the rest runs, and the part that is not there is named once, by its label", (await status.innerText()) === "Your environment is running." && without.split("Orders database is not in the local environment.").length === 2, without);
check("it is not a failure, and says that the design may be right", (await page.getByTestId("local-failure").count()) === 0 && without.includes("does not mean that something is wrong with your design") && !/aws_|InvalidAction/.test(without), without);
check("the drawing says which one runs and which is not there", (await chip("jobs")) === "ready" && (await chip("db")) === "left_out");
await page.getByRole("button", { name: "Show Orders database" }).click();
check("Show opens its settings", (await page.getByLabel("Name", { exact: true }).inputValue()) === "Orders database");
await tool(page, "open-local-run");
await page.getByTestId("local-run-stop").click();
await is("stopped");
tools.set("ok");
await page.goto(first);
await page.locator('.react-flow__node[data-id="orders"]').waitFor();
await tool(page, "open-local-run");
await build.waitFor();

// ---- a Floci server of the person's own: Docker is only needed for the apps (ADR-007) ----------
const floci = await tools.floci();
const set = await fetch(`${tools.api}/settings/floci`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ mode: "external", endpoint: floci.url }) });
check("the address of a server of one's own is saved", set.ok, await set.text());
tools.set("stopped");
await build.click();
await is("ready");
check("with it, a design without apps builds although Docker is not running", (await status.innerText()) === "Your environment is running.");
const asked = async (c) => (await (await fetch(`${tools.api}/sessions/any/local/check`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ canvas: c }) })).json()).needs;
const app = { source: { kind: "local", path: "/tmp" }, dockerfile: "Dockerfile" };
const withApp = await asked({ nodes: [box("api", "API", "aws_lambda_function", "compute", { app_link: app })], edges: [] });
check("a linked app does need it, and that is said", withApp.length === 1 && withApp[0].code === "docker_stopped" && withApp[0].what.includes("app"), JSON.stringify(withApp));
await page.getByTestId("local-run-stop").click();
await is("stopped");
await floci.stop();
await build.click();
await lacks("server_silent").waitFor();
check("a server that does not answer is told before anything starts, and Settings is the way", JSON.stringify(await main()) === '["Open Settings"]');
await page.getByTestId("local-run-settings").click();
check("the button opens Settings", await page.getByTestId("settings-dialog").isVisible());

await close();
tools.close();
done("51-local-without-docker");
