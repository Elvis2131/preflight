import { open, check, done, project, tool, UI } from "./lib.mjs";
import { localTools } from "./localTools.mjs";

// What the app says about the local environment is what is there: after a second build, after Docker was closed, and after
// Preflight itself was stopped. Needs no Docker (localTools.mjs).
const box = (id, label, service_id, type, extra = {}) => ({ id, type, label, capability: {}, service_id, ...extra });
const nodes = [box("jobs", "Jobs", "aws_sqs_queue", "queue/stream"), box("db", "Orders database", "aws_rds_cluster", "managed_database", { service_settings: { engine: "aurora-postgresql" } })];
const tools = await localTools("refuses aws_rds_cluster InvalidAction: CreateDBCluster is not supported");
const { page, close } = await open();
await tools.use(page);
await page.goto(`${UI}/#/project/${await project({ canvas: { nodes, edges: [] } })}`);
await page.locator('.react-flow__node[data-id="jobs"]').waitFor();

const panel = page.getByTestId("local-run-panel"), build = page.getByTestId("local-run-build"), status = page.getByTestId("local-run-status");
const is = (wanted) => page.waitForFunction((w) => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === w, wanted, { timeout: 30000 });
const chips = () => page.getByTestId("local-state-chip").evaluateAll((all) => all.map((c) => c.closest(".react-flow__node").dataset.id + " " + c.dataset.state).sort().join(", "));
const steps = () => page.locator(".local-step").evaluateAll((all) => all.map((s) => `${s.dataset.testid.slice(11)} ${s.dataset.status}`).join(", "));
const gone = "The local environment is gone, because Docker was stopped or its container was removed.";

// ---- the second build says as much as the first --------------------------------------------
await tool(page, "open-local-run");
await is("idle");
await build.click();
await is("ready");
await page.getByTestId("local-left-out").waitFor();
const first = { chips: await chips(), steps: await steps(), left: await page.getByTestId("local-left-out").innerText() };
check("the first build names the service that is not there", first.left.includes("Orders database") && first.chips === "db left_out, jobs ready", JSON.stringify(first));
await build.click();
await is("running");
await is("ready");
await page.waitForTimeout(1500); // the environment before it is removed in the meantime
const second = { chips: await chips(), steps: await steps(), left: await page.getByTestId("local-left-out").innerText() };
check("the second build says the same", JSON.stringify(second) === JSON.stringify(first), JSON.stringify(second));
check("only the new environment is left", tools.containers().length === 1, tools.containers().join(", "));

// ---- a change while Docker is paused: it is built when Docker goes on ------------------------
const builds = () => tools.calls().filter((c) => c.startsWith("docker run")).length;
tools.set("refused");
await page.locator('.react-flow__node[data-id="jobs"]').click();
await page.getByLabel("Name", { exact: true }).fill("Jobs to do");
await page.waitForTimeout(2500);
check("a change is not built while Docker refuses", builds() === 2, String(builds()));
tools.set("ok");
for (let i = 0; i < 100 && builds() < 3; i++) await page.waitForTimeout(100);
check("and is built without a press once it does not", builds() === 3, String(builds()));
await tool(page, "open-local-run");
await is("ready");
for (let i = 0; i < 100 && tools.containers().length !== 1; i++) await page.waitForTimeout(100);
await page.waitForTimeout(1500); // the panel looks at this computer once after a build; Docker is closed after that

// ---- Docker is closed ----------------------------------------------------------------------
tools.quitDocker();
await page.waitForFunction(() => !document.querySelector('[data-testid="local-state-chip"]'), null, { timeout: 20000 });
check("after Docker was closed no service is marked as running, without anything being pressed", true);
await is("stopped");
check("the panel says that the environment is gone and why", (await panel.innerText()).includes(gone), await panel.innerText());
await page.getByTestId("local-run-close").click();
await tool(page, "open-local-run");
await page.locator('[data-testid="local-run-need"][data-code="docker_stopped"]').waitFor({ timeout: 3000 });
check("opening the panel says at once that Docker is not running", true);
tools.set("ok");
await is("stopped");
check("when Docker is back the environment is not, and Build locally is what helps", (await panel.innerText()).includes(gone) && (await panel.locator(".primary-action").allInnerTexts()).join() === "Build locally" && await chips() === "");
await build.click();
await is("ready");
check("and it builds again", await chips() === "db ready, jobs ready", await chips());
check("what was left of the lost one is removed", tools.containers().length === 1, tools.containers().join(", "));

// ---- the runner is stopped, as with Ctrl-C ---------------------------------------------------
const at = Date.now();
await tools.stopRunner();
check("stopping Preflight removes the local AWS", tools.containers().length === 0, tools.containers().join(", "));
check("and does not take long", Date.now() - at < 15000, `${Date.now() - at} ms`);
await is("stopped");
await tools.startRunner();
check("the app says that it is gone", (await panel.innerText()).includes("Preflight was restarted, so the local environment is gone."), await panel.innerText());
await build.click();
await is("ready");
check("the build after that is followed from its first step", !(await steps()).includes("waiting") && (await steps()).startsWith("check_design done, prepare_infra done, start_aws done, create_resources done"), await steps());

// ---- Stop while the runner is not there: said once, and not for longer than it is true ---------
tools.endRunner();
await page.getByTestId("local-run-stop").click();
await page.locator('[data-testid="local-run-need"][data-code="runner_unavailable"]').waitFor();
check("that the runner is not there is said once", (await panel.innerText()).split("is not running").length === 2, await panel.innerText());
await tools.startRunner();
await is("stopped");
check("and not any more once it is back", !(await panel.innerText()).includes("Start the runner"), await panel.innerText());
check("that the removal is not certain is still said", (await panel.innerText()).includes("could not confirm that everything was removed"), await panel.innerText());
await build.click();
await is("ready");
check("a container that a killed runner left behind is no obstacle", tools.containers().length === 1, tools.containers().join(", "));

// ---- a Docker that is full, and one that says something nobody knows ---------------------------
tools.set("full");
await build.click();
await is("failed");
const full = await panel.innerText();
check("a full disk of Docker is not a full computer", full.includes("Docker has no disk space left.") && !full.includes("This computer has no disk space"), full);
tools.set("unclear");
await page.getByTestId("local-run-close").click();
await tool(page, "open-local-run");
await page.locator('[data-testid="local-run-need"][data-code="docker_unclear"]').waitFor();
check("an answer Preflight does not know is said to be that", !(await panel.innerText()).includes("Docker is running"), await panel.innerText());

await close();
tools.close();
done("53-local-comes-and-goes");
