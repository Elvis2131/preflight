// A connection nobody has found documented is a warning. A person accepts it with their name and a reason, and the
// timeline and the report still show the warning, with who accepted it and why. Changing the connection ends it.
import { open, check, done, mode, loadTemplate, API } from "./lib.mjs";

const { page, close } = await open();
const shot = async (name) => { if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/34-${name}-${process.env.E2E_THEME ?? "light"}.png` }); };
const FINDING = "finding.connection.copy";
const node = (id, type, service_id, more = {}) => ({ id, type, label: id, capability: {}, service_id, ...more });
const design = (engine) => ({
  schema_version: "1.0.0",
  nodes: [node("site", "dns", "aws_route53_record"), node("customers", "managed_database", "aws_db_instance", { service_settings: { engine } }), node("orders", "managed_database", "aws_dynamodb_table")],
  edges: [{ id: "copy", type: "reads/writes", from: "customers", to: "orders" }],
});
const workload = { schema_version: "1.0.0", name: "orders", criticality: "tier2", regions: ["eu-west-1"] };
const call = async (method, path, body) => {
  const res = await fetch(`${API}${path}`, { method, headers: { "Content-Type": "application/json" }, body: body && JSON.stringify(body) });
  const text = await res.text();
  return { status: res.status, body: text ? JSON.parse(text) : null };
};

// The session of the page, with a design that has the warning as its newest version.
await loadTemplate(page, "simple-aws-network");
await mode(page, "simulate");
const posted = page.waitForRequest((r) => r.method() === "POST" && /\/sessions\/[^/]+\/test$/.test(r.url()));
const ran = page.waitForResponse((r) => r.url().endsWith("/simulate"));
await page.getByTestId("run-baseline").click();
const path = new URL((await posted).url()).pathname.replace(/\/test$/, "");
await ran;
const assessed = await call("POST", `${path}/canvas`, { canvas: design("mysql"), workload });
check("the design has the warning", assessed.body?.scorecard?.entries?.some((e) => e.finding_id === FINDING && e.status === "no_documented_path"), JSON.stringify(assessed).slice(0, 400));

const refused = await call("PUT", `${path}/accepted-risks`, { finding_id: FINDING, accepted_by: "Ada Lovelace", reason: "" });
check("it cannot be accepted without a reason", refused.status === 422 && /Say why/.test(refused.body.message), JSON.stringify(refused));
const accepted = await call("PUT", `${path}/accepted-risks`, { finding_id: FINDING, accepted_by: "Ada Lovelace", reason: "Our own job copies the rows." });
check("and can with a name and a reason", accepted.status === 200 && accepted.body.state === "in_effect", JSON.stringify(accepted));

await mode(page, "analyze");
const note = page.getByTestId("accepted-risk");
await note.first().waitFor({ timeout: 10000 });
const today = new Date().toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
check("the timeline says it is still a warning, who accepted it, when and why", (await note.count()) === 1 && (await note.innerText()) === `Still a warning. Accepted by Ada Lovelace on ${today}: Our own job copies the rows.`, (await note.allInnerTexts()).join(" | "));
const row = page.getByTestId("timeline").locator(`tr[data-finding="${FINDING}"]`);
check("its status is accepted, not satisfied", /Warning accepted/.test(await row.innerText()) && !/satisfied|\bMet\b/.test(await row.innerText()) && await row.locator('.answer[data-tone="ok"]').count() === 0, await row.innerText());
const summary = page.getByTestId("timeline").locator('tr[data-finding="finding.connections.summary"]');
check("and the summary still warns", /No documented way/.test(await summary.innerText()), await summary.innerText());
check("no id and no code of the data in the table", !/finding\.|no_documented|not_assessable|aws_/.test(await page.getByTestId("timeline").innerText()), await page.getByTestId("timeline").innerText());
await row.scrollIntoViewIfNeeded();
await shot("timeline");

const n = assessed.body.version_number;
await page.goto(`${API}${path}/versions/${n}/report?format=html`);
const report = await page.locator("body").innerText();
check("the report page shows the warning and who accepted it", /No documented way: customers to orders/.test(report) && report.includes("Ada Lovelace") && report.includes("Our own job copies the rows."), report.slice(0, 600));
const risk = page.getByText("Ada Lovelace").first();
await risk.scrollIntoViewIfNeeded();
await shot("report");

// Another engine is another connection: the decision was not about this one.
const changed = await call("POST", `${path}/canvas`, { canvas: design("mariadb"), workload });
const entry = changed.body.scorecard.entries.find((e) => e.finding_id === FINDING);
const listed = await call("GET", `${path}/accepted-risks`);
check("changing the connection ends the acceptance, and says why", entry.status === "no_documented_path" && !entry.accepted && listed.body[0].state === "lapsed" && /no longer counts/.test(listed.body[0].why), JSON.stringify(listed.body));

await close();
done("34-accepted-connection-risk");
