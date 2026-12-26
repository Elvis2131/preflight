// The network is worked out by the server and put into the drawing. Nobody types an address range, a zone, a port or a
// rule: what is dropped gets them, and Undo takes the whole drop back. What somebody types all the same is taken, and what
// is wrong with it stands at the field, with one button that puts it right and changes nothing else.
import { readFile } from "node:fs/promises";
import { isDeepStrictEqual } from "node:util";
import { API, UI, open, project, check, done, connect, drop, fit, mode, select, testDesign, tool } from "./lib.mjs";

const { page, close } = await open();
const shots = async (name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/47-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const settings = page.locator(".inspector-panel"), offer = page.getByTestId("undo-offer");
const range = settings.getByLabel("Address range"), zone = settings.getByLabel("Availability Zone"), problems = settings.getByTestId("part-problem");
const mark = (id) => page.locator(`.react-flow__node[data-id="${id}"] [data-testid="part-mark"]`);
const words = async (locator) => (await locator.innerText()).replace(/\s+/g, " ").trim();
const read = async () => {
  await tool(page, "canvas-json-toggle");
  const doc = JSON.parse(await page.locator("pre").first().innerText());
  await tool(page, "canvas-json-toggle");
  const byID = (a, b) => a.id < b.id ? -1 : 1;
  return { nodes: doc.nodes.sort(byID), edges: doc.edges.sort(byID) };
};
const part = (doc, id) => doc.nodes.find((n) => n.id === id);
const placesOf = (doc, id) => doc.edges.filter((e) => e.type === "contained_in" && e.from === id).map((e) => e.to).sort().join();
const groupsOf = (doc, id) => doc.edges.filter((e) => e.type === "depends_on" && e.from === id).map((e) => part(doc, e.to).label).join();
// What a drop did is said in one line. The server has answered when it is there.
const line = async (text) => { await offer.getByText(text, { exact: true }).waitFor({ timeout: 5000 }).catch(() => {}); return (await words(offer)).replace(/ Undo ×$/, ""); };
// The settings follow the server too, a moment after that line.
const shows = async (text) => { for (let i = 0; i < 50 && !(await words(settings)).includes(text); i++) await page.waitForTimeout(100); return (await words(settings)).includes(text); };
const undo = async () => { await offer.getByRole("button", { name: "Undo" }).click(); await page.waitForTimeout(500); };
const middle = async (...ids) => {
  const stage = await page.locator(".canvas-stage").boundingBox();
  const all = await Promise.all(ids.map((id) => page.locator(`.react-flow__node[data-id="${id}"]`).boundingBox()));
  const at = (from, size) => all.reduce((sum, b) => sum + b[from] + b[size] / 2, 0) / all.length;
  return [at("x", "width") - stage.x, at("y", "height") - stage.y];
};
const goTo = async (id) => { await page.goto(`${UI}/#/project/${id}`); await page.getByTestId("project-menu").waitFor(); await page.waitForTimeout(1200); };
const ofIreland = { network_ranges: [{ region: "eu-west-1", cidr: "10.20.0.0/14" }] };

// ---- a network drawn by hand, on nothing -----------------------------------------------------------------------------------
await goTo(await project({ workload: ofIreland, view: { network: true } }));
const vpc = await drop(page, "network_boundary", "aws_vpc", 60, 80);
check("a VPC gets the first free part of the project's range", (await line("VPC gets 10.20.0.0/16.")) === "VPC gets 10.20.0.0/16.", await words(offer));
check("its settings show it, with the number of addresses", await shows("65,536 addresses") && await range.inputValue() === "10.20.0.0/16", await words(settings));
const box = await page.locator(`.react-flow__node[data-id="${vpc}"]`).boundingBox(), stage = await page.locator(".canvas-stage").boundingBox();
const first = await drop(page, "network_boundary", "aws_subnet", box.x - stage.x + 40, box.y - stage.y + 80);
check("a subnet gets a free part of the VPC and the first zone", (await line("Subnet gets 10.20.0.0/24 in eu-west-1a.")) === "Subnet gets 10.20.0.0/24 in eu-west-1a.", await words(offer));
check("of its addresses AWS keeps 5", await shows("251 addresses for you, 5 kept by AWS"), await words(settings));
const beside = await page.locator(`.react-flow__node[data-id="${first}"]`).boundingBox();
const second = await drop(page, "network_boundary", "aws_subnet", beside.x - stage.x + beside.width + 40, beside.y - stage.y + 40);
check("the next one the next part, and the next zone", (await line("Subnet 2 gets 10.20.1.0/24 in eu-west-1b.")) === "Subnet 2 gets 10.20.1.0/24 in eu-west-1b.", await words(offer));
await undo();
const without = await read();
check("one Undo takes back the subnet and what it got", !part(without, second) && part(without, first).cidr_block === "10.20.0.0/24");
await shots("by-hand");
await select(page, vpc);
for (const n of [2, 3, 4]) {
  await settings.getByRole("button", { name: "+ Subnet", exact: true }).click();
  await line(`Subnet ${n} gets 10.20.${n - 1}.0/24 in eu-west-1${"ab"[(n - 1) % 2]}.`);
  await select(page, vpc);
}
const grid = await page.locator(".react-flow__node").filter({ has: page.getByTestId("subnet-badge") }).evaluateAll((all) => all.map((n) => { const r = n.getBoundingClientRect(); return [n.innerText.includes("eu-west-1a") ? "a" : "b", Math.round(r.left), Math.round(r.top)]; }));
const inZone = (z) => grid.filter((g) => g[0] === z);
check("the button sets subnets two by two, one zone above each other", inZone("a").length === 2 && new Set(inZone("a").map((g) => g[1])).size === 1 && new Set(inZone("b").map((g) => g[1])).size === 1 && new Set(grid.map((g) => g[2])).size === 2, JSON.stringify(grid));
await fit(page);
await page.waitForTimeout(400);
const sizes = () => page.locator(".react-flow__node").filter({ has: page.getByTestId("subnet-badge") }).evaluateAll((all) => all.map((n) => `${n.offsetWidth}x${n.offsetHeight}`).join());
const empty = await sizes(), put = await drop(page, "compute", "aws_instance", ...await middle(first));
await page.waitForTimeout(500);
const [lies, inBox] = await Promise.all([put, first].map((id) => page.locator(`.react-flow__node[data-id="${id}"]`).boundingBox()));
check("a service that is let go in the middle of a subnet lies there, and nothing has to grow for it", await sizes() === empty && Math.abs(lies.x + lies.width / 2 - inBox.x - inBox.width / 2) < 15, `${empty} ${await sizes()} ${JSON.stringify([lies, inBox])}`);
await shots("by-hand-four");

// ---- a network that is there, and three services ---------------------------------------------------------------------------
const starter = async (more = {}) => (await (await fetch(`${API}/canvas/starter-network`, { method: "POST", body: JSON.stringify({ region: "eu-west-1", range: "10.20.0.0/14", zones: 2, database_subnets: true, ...more }) })).json()).canvas;
await goTo(await project({ canvas: await starter(), workload: ofIreland, view: { network: true } }));
check("the ready-made network says what its subnets are, and has nothing to fix", (await page.getByTestId("subnet-badge").allInnerTexts()).sort().join() === "isolated,isolated,private,private,public,public" && await page.getByTestId("part-mark").count() === 0, (await page.getByTestId("subnet-badge").allInnerTexts()).join());
const tops = () => page.locator(".react-flow__node").evaluateAll((all) => Object.fromEntries(all.map((n) => [n.getAttribute("data-id"), Math.round(n.getBoundingClientRect().top)])));
const inRows = async () => { const y = await tops(); return y["public-a"] === y["public-b"] && y["private-a"] === y["private-b"] && y["database-a"] === y["database-b"] && y["public-a"] < y["private-a"] && y["private-a"] < y["database-a"]; };
const balancer = await drop(page, "load_balancer", "aws_lb", ...await middle("private-a"));
let says = 'Elastic Load Balancing is in Public A and Public B and uses "Load balancer group".';
check("a load balancer goes to the public subnets, also when it is dropped somewhere else", (await line(says)) === says, await words(offer));
const server = await drop(page, "compute", "aws_instance", ...await middle("private-b"));
says = 'Amazon EC2 is in Private B and uses "Server group".';
check("a server stays in the private subnet it is dropped on", (await line(says)) === says, await words(offer));
const store = await drop(page, "managed_database", "aws_db_instance", ...await middle("public-a"));
says = 'Amazon RDS is in Database A and Database B and uses "Database group".';
check("a database goes to the database subnets of every zone", (await line(says)) === says, await words(offer));
check("its settings ask for no subnet group, because it has its subnets", !(await words(settings)).includes("DB subnet group") && (await words(settings)).includes("Database A"));
let doc = await read();
check("which is what the design says", placesOf(doc, balancer) === "public-a,public-b" && placesOf(doc, server) === "private-b" && placesOf(doc, store) === "database-a,database-b"
  && [balancer, server, store].map((id) => groupsOf(doc, id)).join() === "Load balancer group,Server group,Database group", JSON.stringify(doc.edges.filter((e) => [balancer, server, store].includes(e.from))));
await page.waitForTimeout(400);
check("the rows of subnets stay in line, and what was dropped is in sight", await inRows() && await page.locator(`.react-flow__node[data-id="${store}"]`).evaluate((n) => n.getBoundingClientRect().bottom < document.querySelector(".canvas-stage").getBoundingClientRect().bottom));
await shots("dropped");
await undo();
doc = await read();
check("Undo takes the database back with everything it got", !part(doc, store) && !doc.edges.some((e) => e.from === store || e.to === store) && await inRows());
const again = await drop(page, "managed_database", "aws_db_instance", ...await middle("database-a"));
await line(says);
await page.getByLabel("Close service settings").click();
await fit(page);
await connect(page, balancer, server);
await connect(page, server, again);
await testDesign(page);
check("the arrows work, and nobody typed a range, a zone, a port or a rule", (await words(page.getByTestId("test-headline"))) === "Everything works" && (await page.locator(".tested-chip").allInnerTexts()).map((t) => t.trim()).join() === "Works,Works", await words(page.getByTestId("test-results")));
await shots("works");
await mode(page, "design");

// Without a mouse: Enter in the library. There is one VPC, so there is no question where it goes.
await page.getByLabel("Search AWS services").fill("ElastiCache");
await page.locator(".service-library").getByRole("button", { name: /ElastiCache/ }).first().focus();
await page.keyboard.press("Enter");
await page.waitForTimeout(900);
check("a cache added with the keyboard goes to the database subnets too", /is in Database A and Database B/.test(await words(offer)), await words(offer));
await page.getByLabel("Search AWS services").fill("");

// ---- the settings of a VPC and a subnet ----------------------------------------------------------------------------------------
await select(page, "vpc");
await settings.getByRole("button", { name: "+ Subnets in another zone" }).click();
says = "Public C, Private C and Database C are new in eu-west-1c, like eu-west-1a, with the same routes.";
check("one press repeats the subnets in the next zone", (await line(says)) === says, await words(offer));
await page.waitForTimeout(700);
check("with the same roads out", (await page.getByTestId("subnet-badge").allInnerTexts()).sort().join() === "isolated,isolated,isolated,private,private,private,public,public,public");
await settings.getByRole("button", { name: "+ Subnet", exact: true }).click();
says = "Subnet gets 10.20.9.0/24 in eu-west-1a.";
check("one press adds a subnet that has its range and its zone", (await line(says)) === says, await words(offer));
await shots("vpc");

await select(page, "private-a");
check("the zones of the region are a list that says what is in each", (await zone.locator("option").allInnerTexts()).some((t) => t.startsWith("eu-west-1b, with ")) && await zone.inputValue() === "eu-west-1a", (await zone.locator("option").allInnerTexts()).join(" | "));
const before = JSON.stringify(await read());
const wrong = async (value) => { await range.fill(value); await problems.first().waitFor(); await page.waitForTimeout(500); return words(problems.first()); };
const overlap = await wrong("10.20.0.128/25");
check("a range another subnet has says so at the field, by name", overlap.includes("Public A") && await range.getAttribute("aria-invalid") === "true", overlap);
check("the box has a mark that says it too", (await mark("private-a").getAttribute("aria-label"))?.includes("10.20.0.128/25") === true, await mark("private-a").getAttribute("aria-label"));
await shots("overlap");
const unreadable = await wrong("10.20");
check("so does one nobody can read", /10\.20/.test(unreadable) && await problems.first().getByRole("button").count() > 0, unreadable);
await problems.first().getByRole("button").first().click();
await page.waitForTimeout(700);
check("one press gives it its own range, and nothing else in the design changes", JSON.stringify(await read()) === before && await problems.count() === 0 && await mark("private-a").count() === 0, await range.inputValue());
await undo();
check("and that can be undone", await range.inputValue() === "10.20", await range.inputValue());
await problems.first().getByRole("button").first().click();
await page.waitForTimeout(700);

// The server is slow, and somebody goes on: what they choose meanwhile stays, and the repair pressed after it comes too.
await wrong("10.20.0.0/24");
await page.route("**/canvas/derive", async (r) => { await new Promise((f) => setTimeout(f, 900)); await r.continue().catch(() => {}); });
await zone.selectOption("eu-west-1c");
await problems.first().getByRole("button", { name: "Give Private A its own range" }).click();
await page.waitForTimeout(2600);
await page.unroute("**/canvas/derive");
await problems.first().waitFor({ state: "hidden", timeout: 10000 }).catch(() => {});
check("a repair pressed while the server still looks at the drawing keeps what was chosen since", await zone.inputValue() === "eu-west-1c" && await range.inputValue() === "10.20.2.0/24" && await problems.count() === 0, `${await range.inputValue()} in ${await zone.inputValue()}`);
await zone.selectOption("eu-west-1a");
await page.waitForTimeout(900);
check("and the design is as it was", JSON.stringify(await read()) === before, await zone.inputValue());

await zone.selectOption({ label: "Another zone…" });
await settings.getByLabel("Zone code").fill("us-east-1a");
await problems.first().waitFor();
check("a zone of another region can be typed, and says what is wrong with it", (await words(problems.first())).includes("the project is in eu-west-1"), await words(problems.first()));
await shots("zone");
await problems.first().getByRole("button").first().click();
await page.waitForTimeout(700);
check("one press puts it back into the region", JSON.stringify(await read()) === before, await zone.inputValue());

// ---- a network ACL with a slip in it: 65353 where 65535 was meant ----------------------------------------------------------
const slip = JSON.parse(await readFile(new URL("../../server/testdata/acl-ports-too-low.json", import.meta.url), "utf8"));
await goTo(await project({ canvas: slip.canvas, workload: slip.workload, view: { network: true } }));
await page.locator('.react-flow__node[data-id="config-10"]').click({ position: { x: 12, y: 12 } });
await page.getByTestId("configuration-network_acl").locator(".resource-name").click();
const acl = page.getByTestId("nacl-editor"), hints = acl.getByTestId("rule-hint"), stopped = settings.getByTestId("part-problem");
const until = acl.getByLabel("To port of rule 1"), until2 = acl.getByLabel("To port of rule 2"), from = acl.getByLabel(/^IP range of rule 1,/);
const said = async (locator, text) => { await locator.filter({ hasText: text }).first().waitFor({ timeout: 5000 }).catch(() => {}); return (await locator.allInnerTexts()).join(" ").replace(/\s+/g, " "); };
const typed = JSON.stringify(await read());
check("the port can be read as it was typed", await until.evaluate((field) => field.scrollWidth <= field.clientWidth), await until.inputValue());
check("the message names the rule and where it stops", (await said(stopped, "stops at port")).includes("Rule 100 of the inbound rules stops at port 65353 and rule 100 of the outbound rules stops at port 65000. Replies use ports 1024 to 65535, so some of them are dropped."), await said(stopped, "stops at port"));
check("each field asks whether 65535 was meant", (await said(hints, "Did you mean 65535?")).match(/Did you mean 65535\? Use 65535/g)?.length === 2, await said(hints, "Did you mean"));
await until.scrollIntoViewIfNeeded();
await shots("acl-slip");
await stopped.getByRole("button", { name: "Extend 2 rules to port 65535", exact: true }).click();
await offer.getByText("The addresses stay the same.").waitFor();
const wider = JSON.parse(typed);
for (const rule of part(wider, "config-16").nacl_rules) rule.to_port = 65535;
check("one press extends the two rules, adds none and touches nothing else", isDeepStrictEqual(await read(), wider), JSON.stringify(part(await read(), "config-16")));
await page.waitForTimeout(700);
check("and nothing is wrong or asked any more", await stopped.count() === 0 && await hints.count() === 0, await words(settings));
await undo();
check("Undo gives both back as they were typed", JSON.stringify(await read()) === typed, await until.inputValue());
await until2.fill("65535");
await page.waitForTimeout(700);
await hints.getByRole("button", { name: "Use 65535", exact: true }).click();
check("the button at the field changes that field", await line('In "Private", rule 100 of the inbound rules goes to port 65535 instead of 65353.') === 'In "Private", rule 100 of the inbound rules goes to port 65535 instead of 65353.' && await until.inputValue() === "65535", await words(offer));
await until.fill("8080");
await page.waitForTimeout(700);
check("a port that is no slip is not asked about", await hints.count() === 0, await said(hints, ""));
await until.fill("65535");
await from.fill("0.0.0/0");
check("an address with a number missing says so at the field", (await said(hints, "Did you mean")).startsWith("An address has four numbers, and 0.0.0/0 has three. Did you mean 0.0.0.0/0?"), await said(hints, ""));
await shots("acl-address");
await hints.getByRole("button", { name: "Use 0.0.0.0/0", exact: true }).click();
await offer.getByText("is for 0.0.0.0/0").waitFor();
await page.waitForTimeout(700);
check("and one press completes it", await from.inputValue() === "0.0.0.0/0" && await hints.count() === 0, await from.inputValue());

// ---- the boxes make room, and nothing goes out of sight ------------------------------------------------------------------
await page.setViewportSize({ width: 1440, height: 900 });
const network = await (await fetch(`${API}/canvas/starter-network`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ region: "eu-west-1", range: "10.20.0.0/14", zones: 2, database_subnets: true }) })).json();
await goTo(await project({ canvas: network.canvas, workload: ofIreland, view: { network: true } }));
const inSight = async () => { await page.waitForTimeout(600); return page.locator(".network-box, .service-node").evaluateAll((all) => { const s = document.querySelector(".canvas-stage").getBoundingClientRect(); return all.every((e) => { const b = e.getBoundingClientRect(); return b.left >= s.left && b.right <= s.right && b.top >= s.top && b.bottom <= s.bottom; }); }); };
for (const what of ["the first server", "a second one under it"]) {
  await drop(page, "compute", "aws_instance", ...await middle("private-a"));
  check(`${what} leaves all of the network in sight`, await inSight());
}

// ---- what a failure leaves open can be said where the answer sends you -----------------------------------------------------
const caller = await page.locator('.react-flow__node:has([data-service-id="aws_instance"])').first().getAttribute("data-id");
const door = await drop(page, "load_balancer", "aws_lb", ...await middle("public-a"));
const lonely = await drop(page, "managed_database", "aws_db_instance", ...await middle("database-a"));
await page.waitForTimeout(900);
await settings.getByLabel("Close service settings").click();
await page.waitForTimeout(700);
await connect(page, door, caller);
await connect(page, caller, lonely);
const lab = page.getByTestId("failure-lab");
const loseOther = async () => { await mode(page, "failure_lab"); await lab.getByRole("button", { name: "Lose zone eu-west-1b", exact: true }).click(); await lab.getByTestId("failure-headline").waitFor(); await page.waitForTimeout(500); return words(lab.getByTestId("failure-answer")); };
const open1 = await loseOther();
check("nobody can say what a lost zone does to a database that does not say whether it has a standby", /as far as Preflight can check|can't say what this failure does/.test(open1), open1);
await lab.getByText("Which, and why", { exact: true }).click();
await shots("lost-zone-open");
await lab.getByRole("button", { name: "Settings of Amazon RDS" }).click();
const standby = settings.getByLabel("Standby in another zone (Multi-AZ)");
check("the button leads to where it can be said", await standby.inputValue() === "", await words(settings));
await standby.selectOption("true");
await shots("standby");
check("it is kept where the engine reads it", part(await read(), lonely).capability.multi_az === "true");
await mode(page, "failure_lab");
check("the likeliest failure stands first, not the service whose settings were open", (await lab.getByTestId("failures").getByRole("button").first().innerText()) === "Lose zone eu-west-1a", await lab.getByTestId("failures").innerText());
await page.locator(`.react-flow__node[data-id="${lonely}"]`).click();
check("a service that is clicked here comes first", (await lab.getByTestId("failures").getByRole("button").first().innerText()) === "Amazon RDS stops");
const answered = await loseOther();
check("and then there is an answer", /Everything still works/.test(answered), answered);

await close();
done("47-network-help");
