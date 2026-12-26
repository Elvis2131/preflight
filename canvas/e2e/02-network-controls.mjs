// PC-138/PC-139 (+ PC-113): a canvas-built multi-hop design flows end to end through every SG,
// NACL and route-table step, and editing exactly one control through the Inspector blocks the
// journey at exactly that step with the server's own reason.
import { open, check, done, mode, select, loadTemplate, baseline, flowOf } from "./lib.mjs";

const { page, close } = await open();
await loadTemplate(page, "three-tier-vpc");
await mode(page, "simulate");
await baseline(page);
for (const j of ["web", "api", "data"]) check(`baseline: journey ${j} flows end to end`, (await flowOf(page, j)) === "Works");

await mode(page, "design");
await select(page, "aws_eks_cluster.app");
await page.getByTestId("configuration-subnets").getByRole("button", { name: "Edit Private A", exact: true }).click();
await page.getByTestId("configuration-route_table").getByRole("button", { name: "Edit Private route table", exact: true }).click();
const targets = await page.locator('[data-testid="routes-editor"] select option').allInnerTexts();
check("the routes editor offers only IGW/NAT targets", targets.length === 4 && targets[0] === "Choose a gateway…" && targets.slice(1).every((t) => /\((NAT|internet) gateway\)$/.test(t)), targets.join(" | "));
await page.locator('[data-testid="routes-editor"] button:has-text("×")').first().click();
await mode(page, "simulate");
await baseline(page);
const noRoute = await flowOf(page, "api");
// The private table kept only AWS's local route, which still covers the whole VPC (VPC User Guide, "Route
// table concepts"), so the load balancer still reaches the cluster. The engine says that route is an
// assumption. The NACL step below is what stops traffic.
check("removing the private route does not stop traffic inside the VPC (the local route remains)", noRoute === "Works", noRoute);

await mode(page, "design");
await select(page, "aws_eks_cluster.app");
await page.getByTestId("configuration-subnets").getByRole("button", { name: "Edit Private A", exact: true }).click();
await page.getByTestId("configuration-route_table").getByRole("button", { name: "Edit Private route table", exact: true }).click();
await page.locator('[data-testid="routes-editor"] button:has-text("Add a route")').click();
await page.locator('[data-testid="routes-editor"] input').first().fill("0.0.0.0/0");
await page.locator('[data-testid="routes-editor"] select').first().selectOption("aws_nat_gateway.nat_a");
await select(page, "aws_eks_cluster.app");
var privateSubnet = page.getByTestId("configuration-subnets").getByRole("button", { name: "Edit Private A", exact: true });
if (!await page.getByTestId("configuration-network_acl").count()) await privateSubnet.click();
await page.getByTestId("configuration-network_acl").locator(".resource-name").click();
check("the NACL editor shows the engine-owned catch-all as read-only", (await page.locator('[data-testid="nacl-catchall"]').innerText()).includes("deny all"));
await page.locator('[data-testid="nacl-editor"] select').nth(1).selectOption("deny");
await mode(page, "simulate");
await baseline(page);
const denied = await flowOf(page, "api");
check("restoring the route and denying the NACL blocks api at the NACL step, rule named", /^Blocked\. At .+: inbound network ACL rule 100 denies it/.test(denied), denied);

// out-of-range rule number is flagged in the editor (the server decides, and has its own test)
await mode(page, "design");
await select(page, "aws_eks_cluster.app");
var privateSubnet = page.getByTestId("configuration-subnets").getByRole("button", { name: "Edit Private A", exact: true });
if (!await page.getByTestId("configuration-network_acl").count()) await privateSubnet.click();
await page.getByTestId("configuration-network_acl").locator(".resource-name").click();
await page.locator('[data-testid="nacl-editor"] input[type=number]').first().fill("40000");
check("an out-of-range NACL rule number is flagged", (await page.locator('[data-testid="nacl-editor"]').innerText()).includes("A rule number has to be from 1 to 32766."));
await close();
done("02-network-controls");
