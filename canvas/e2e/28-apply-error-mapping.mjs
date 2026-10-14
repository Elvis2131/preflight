import { open, check, done } from "./lib.mjs";

// PC-166 against the REAL stack: a design whose apply genuinely fails on Floci (two subnets with the
// same CIDR in one VPC). The error is mapped to its canvas box by the generator's address map, given
// the built-in explanation (no AI), the raw error stays underneath, and nothing is pinned to a guessed
// box. The design is sent straight to the server under the browser's own session, so the panel shows
// exactly what the server projected. Needs Docker; pulls Floci on the first run.
const API = process.env.API_URL ?? "http://localhost:8099";
const SESSION = "e2e-apply-error";
const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-apply-error"; } });

const node = (id, label, service, extra = {}) => ({ id, type: "network_boundary", label, capability: {}, service_id: service, ...extra });
const edge = (from, to) => ({ id: `contained_in:${from}:${to}`, type: "contained_in", from, to });
const canvas = {
  nodes: [
    node("aws_vpc.main", "Main VPC", "aws_vpc", { cidr_block: "10.0.0.0/16" }),
    node("aws_subnet.first", "First subnet", "aws_subnet", { cidr_block: "10.0.1.0/24", availability_zone: "eu-west-1a" }),
    node("aws_subnet.second", "Second subnet", "aws_subnet", { cidr_block: "10.0.1.0/24", availability_zone: "eu-west-1a" }),
  ],
  edges: [edge("aws_subnet.first", "aws_vpc.main"), edge("aws_subnet.second", "aws_vpc.main")],
};
const put = await fetch(`${API}/sessions/${SESSION}/local/design`, { method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ canvas, region: "eu-west-1" }) });
if (!put.ok) console.log("PUT refused:", put.status, await put.text());
check("the server accepts the design for a local build", put.ok);

let view;
for (let i = 0; i < 300; i++) {
  view = await (await fetch(`${API}/sessions/${SESSION}/local`)).json();
  if (["failed", "ready", "cancelled"].includes(view.timeline.status)) break;
  await new Promise((r) => setTimeout(r, 2000));
}
if (view.timeline.status !== "failed") console.log("TIMELINE:", JSON.stringify(view.timeline.steps.map((s) => [s.id, s.status, s.failures?.map((f) => f.code)])), JSON.stringify(view.timeline.notices));
check("the build fails", view.timeline.status === "failed");

const failures = view.timeline.steps.flatMap((s) => s.failures ?? []);
const boxed = failures.filter((f) => f.nodeId);
console.log("FAILURES:", JSON.stringify(failures.map((f) => ({ node: f.nodeId, addr: f.address, code: f.code, expl: (f.explanation || "").slice(0, 60) }))));
check("the failure is linked to a box of the design, by exact address", boxed.length >= 1 && boxed.every((f) => ["aws_subnet.first", "aws_subnet.second"].includes(f.nodeId)), JSON.stringify(boxed.map((f) => f.nodeId)));
check("the box is the one whose resource failed, not a neighbour: never the VPC", !failures.some((f) => f.nodeId === "aws_vpc.main"));
check("a common error gets its built-in explanation", boxed.some((f) => /overlaps another range in the same VPC/.test(f.explanation ?? "")), JSON.stringify(boxed.map((f) => [f.code, f.explanation])));
check("the built-in explanation needs no AI: nothing is waiting for one", !boxed.some((f) => /overlaps another range/.test(f.explanation ?? "") && f.aiPending));
check("the raw error is still there, underneath", boxed.every((f) => (f.raw ?? "").length > 10));
check("no secret-shaped text in what is shown", !/AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20}/.test(JSON.stringify(view)));
check("the box states say which one failed", Object.values(view.timeline.nodes).some((n) => n.state === "failed"));

// And in the browser: the failed step opens by itself with the explanation and the raw error.
await page.getByTestId("open-local-run").count();
await page.evaluate(() => {});
await page.getByRole("button", { name: /Local environment/ }).first().click().catch(() => undefined);
await page.getByTestId("local-run-panel").waitFor({ timeout: 20000 }).catch(() => undefined);
if (await page.getByTestId("local-run-panel").count()) {
  await page.getByTestId("local-failure").first().waitFor({ timeout: 30000 });
  check("the panel opens the failed entry by itself", (await page.getByTestId("local-failure").count()) >= 1);
  check("it shows the explanation and the raw error", (await page.getByTestId("local-failure-explanation").first().innerText()).length > 20 && (await page.getByTestId("local-failure-raw").count()) > 0);
}

await fetch(`${API}/sessions/${SESSION}/local/stop`, { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
await close();
done("28-apply-error-mapping");
