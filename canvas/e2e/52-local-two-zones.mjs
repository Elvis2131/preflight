import { open, openAsProject, check, done, tool } from "./lib.mjs";

// The design people draw first, against the REAL stack (assessd, the runner, OpenTofu, a real Floci in Docker): a load
// balancer, two instances and an Aurora database in two zones, with route tables, network ACLs, security groups and a
// role. "Build locally" needs no value from the person. What Preflight or the local AWS cannot make yet is said to be that,
// in a sentence, and is never a failure of the design. Needs Docker; the first run pulls Floci.
const box = (id, type, label, service_id, extra = {}) => ({ id, type, label, capability: {}, service_id, ...extra });
const net = (id, label, service_id, extra) => box(id, "network_boundary", label, service_id, extra);
const arrow = (type, from, to) => ({ id: `${type}:${from}:${to}`, type, from, to });
const rule = (direction, from_port, to_port, other) => ({ direction, protocol: "tcp", from_port, to_port, ...other });
const acl = (direction, number, from_port, to_port, cidr_block) => ({ direction, number, protocol: "tcp", from_port, to_port, cidr_block, action: "allow" });
const ANY = "0.0.0.0/0", ALL = "10.0.0.0/24";
const subnets = [["public-a", "Public A", "us-east-1a", "10.0.0.0/27"], ["public-b", "Public B", "us-east-1b", "10.0.0.32/27"], ["private-a", "Private A", "us-east-1a", "10.0.0.64/27"], ["private-b", "Private B", "us-east-1b", "10.0.0.96/27"]];
const side = (id) => id.split("-")[0];
const canvas = {
  nodes: [
    net("vpc", "Shop network", "aws_vpc", { cidr_block: ALL, service_settings: { enable_dns_hostnames: "true", enable_dns_support: "true" } }),
    ...subnets.map(([id, label, availability_zone, cidr_block]) => net(id, label, "aws_subnet", { availability_zone, cidr_block })),
    net("igw", "Internet gateway", "aws_internet_gateway"), net("nat", "NAT gateway", "aws_nat_gateway"),
    net("routes-public", "Public", "aws_route_table", { routes: [{ destination_cidr: ANY, target: "igw" }] }),
    net("routes-private", "Private", "aws_route_table", { routes: [{ destination_cidr: ANY, target: "nat" }] }),
    net("acl-public", "Public", "aws_network_acl", { nacl_rules: [acl("ingress", 100, 0, 65535, ANY), acl("egress", 100, 0, 65535, ANY)] }),
    net("acl-private", "Private", "aws_network_acl", { nacl_rules: [acl("ingress", 100, 0, 65535, ALL), acl("egress", 100, 0, 65535, ALL)] }),
    net("sg-web", "Web", "aws_security_group", { security_group_rules: [rule("ingress", 443, 443, { cidr_blocks: [ANY] }), rule("egress", 80, 80, { source_security_group: "sg-app" })] }),
    net("sg-app", "App", "aws_security_group", { security_group_rules: [rule("ingress", 80, 80, { source_security_group: "sg-web" }), rule("egress", 5432, 5432, { source_security_group: "sg-data" })] }),
    net("sg-data", "Data", "aws_security_group", { security_group_rules: [rule("ingress", 5432, 5432, { source_security_group: "sg-app" })] }),
    box("role", "identity", "App role", "aws_iam_role"),
    box("lb", "load_balancer", "Front door", "aws_lb", { sizing: { load_balancer_type: "application", region: "us-east-1" } }),
    box("app-a", "compute", "App A", "aws_instance"), box("app-b", "compute", "App B", "aws_instance"),
    box("db", "managed_database", "Orders database", "aws_rds_cluster", { sizing: { region: "us-east-1" }, service_settings: { engine: "aurora-postgresql" } }),
  ],
  edges: [
    ...subnets.flatMap(([id]) => [arrow("contained_in", id, "vpc"), arrow("depends_on", id, `routes-${side(id)}`), arrow("depends_on", id, `acl-${side(id)}`)]),
    arrow("contained_in", "igw", "vpc"), arrow("contained_in", "nat", "public-a"),
    arrow("contained_in", "lb", "public-a"), arrow("contained_in", "lb", "public-b"), arrow("depends_on", "lb", "sg-web"),
    ...["a", "b"].flatMap((z) => [arrow("contained_in", `app-${z}`, `private-${z}`), arrow("depends_on", `app-${z}`, "sg-app"), arrow("authenticates_via", `app-${z}`, "role"), arrow("routes_to", "lb", `app-${z}`), arrow("reads/writes", `app-${z}`, "db"), arrow("contained_in", "db", `private-${z}`)]),
    arrow("depends_on", "db", "sg-data"),
  ],
};
const NOT_YET = "The local AWS cannot create this kind of service yet, so your design is not the cause.";

const { page, close } = await open();
await openAsProject(page, canvas);
await tool(page, "open-local-run");
const panel = page.getByTestId("local-run-panel"), status = page.getByTestId("local-run-status");
await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "idle", null, { timeout: 30000 });
check("this computer has what a build needs", (await page.getByTestId("local-run-need").count()) === 0);
await page.getByTestId("local-run-build").click();
await page.waitForFunction(() => ["ready", "failed", "cancelled"].includes(document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status")), null, { timeout: Number(process.env.RUN_WAIT_MS ?? 600000) });
const end = await status.getAttribute("data-status"), said = await panel.innerText();
console.log(`${end}\n${said}`);

const failures = await page.getByTestId("local-failure").evaluateAll((all) => all.map((f) => ({ code: f.dataset.code, name: f.querySelector("strong")?.textContent, why: f.querySelector('[data-testid="local-failure-explanation"]')?.textContent })));
check("no value was asked for", !failures.some((f) => f.code === "inputs_missing"), JSON.stringify(failures));
check("it runs, or the page says which service the local AWS cannot create yet", end === "ready" || end === "failed" && failures.length > 0 && failures.every((f) => f.name && f.why === NOT_YET), JSON.stringify(failures));
check("no address, variable or raw error stands on the page", !/aws_|raw error/i.test(said), said);

// What stands on the drawing is running, or named as what is not there.
const states = await page.evaluate(() => Object.fromEntries([...document.querySelectorAll(".react-flow__node")].map((n) => [n.dataset.id, n.querySelector('[data-testid="local-state-chip"]')?.dataset.state])));
const left = (await page.locator('[data-testid="local-not-built"], [data-testid="local-left-out"]').allTextContents()).join(" ");
if (end === "ready") for (const [id, label] of [["lb", "Front door"], ["app-a", "App A"], ["app-b", "App B"], ["db", "Orders database"]]) {
  check(`${label} runs locally, or the page says that it is missing or not complete`, states[id] === "ready" || left.includes(label), `${states[id]} ${left}`);
}

if (await page.getByTestId("local-run-stop").count()) {
  await page.getByTestId("local-run-stop").click();
  await page.waitForFunction(() => document.querySelector('[data-testid="local-run-status"]')?.getAttribute("data-status") === "stopped", null, { timeout: 180000 });
}
await close();
done("52-local-two-zones");
