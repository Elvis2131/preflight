import { execFileSync } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { open, check, done, loadTemplate, tool } from "./lib.mjs";

// PC-177 against the REAL stack: the exported repository is built from the same bundle the local
// environment applies, then checked by the runner under OpenTofu AND Terraform, with tflint, and
// applied to a fresh Floci in Docker, before it is handed over. Needs Docker, tofu, terraform and
// network (the first run downloads the AWS provider for each tool).
const API = process.env.API_URL ?? "http://localhost:8099";
const { page, close } = await open({ id: "e2e-export-repo" });
await loadTemplate(page, "local-orders-api");

await tool(page, "open-export");
const dialog = page.getByTestId("export-dialog");
check("Export as code opens the dialog", await dialog.isVisible());
check("it says the code is what the local environment applies, with no credentials", /builds it in a local AWS on\s+your machine\. It holds no credentials/.test(await dialog.innerText()));
const planned = dialog.locator('[data-testid="export-state"][data-status="planned"]');
await planned.waitFor();
const held = await dialog.getByTestId("export-included").innerText();
check("before anything runs it says what will be in the repository, by the names on the drawing", /Orders queue/.test(held) && /Orders API/.test(held) && !/aws_/.test(held), held);
check("it says which values are left to fill in", /terraform\.tfvars\.example/.test(await dialog.getByTestId("export-values").innerText()));
check("nothing is checked before the person says so", (await dialog.getByTestId("export-steps").count()) === 0);
await dialog.getByTestId("export-start").click();
await planned.waitFor({ state: "detached" });
await page.waitForFunction(() => /^(ready|failed|needs_unverified)/.test(document.querySelector('[data-testid="export-state"]')?.getAttribute("data-status") ?? ""), null, { timeout: 900000 });
const status = await dialog.getByTestId("export-state").getAttribute("data-status");
if (status === "failed") console.log("EXPORT CHECK FAILED:\n" + (await dialog.innerText()));
check("the repository passed its checks (or only checks that could not run remain)", ["ready", "needs_unverified_acknowledgement"].includes(status), status);

const stepStatus = async (id) => dialog.getByTestId(`export-step-${id}`).getAttribute("data-status");
for (const id of ["tofu-fmt", "tofu-init", "tofu-validate", "tofu-test"]) check(`OpenTofu: ${id.split("-")[1]} passed`, (await stepStatus(id)) === "passed", await stepStatus(id));
for (const id of ["terraform-fmt", "terraform-init", "terraform-validate", "terraform-test"]) check(`Terraform: ${id.split("-")[1]} passed`, (await stepStatus(id)) === "passed", await stepStatus(id));
check("tflint passed", (await stepStatus("tflint")) === "passed", await stepStatus("tflint"));
// The listener, the target group and the attachment are types the local AWS may not know yet. It then applies the rest, and the check is
// not called passed: it could not be made for those parts, and says for which.
const applied = await stepStatus("floci-apply");
check("applied to a fresh local AWS, or it says which parts the local AWS could not create", applied === "passed" || (applied === "not_verified" && /in the local environment/.test(await dialog.getByTestId("export-unverified").innerText())), applied);

if (status === "needs_unverified_acknowledgement") {
  check("checks that could not run are named with the reason, and the zip is withheld until the person exports without them", (await dialog.getByTestId("export-unverified").innerText()).length > 0 && (await dialog.getByTestId("export-download").count()) === 0);
  await dialog.getByTestId("export-unlock").click();
}
await dialog.getByTestId("export-ready").waitFor();

// The zip: contents, organisation, tests, CI, README, and no credentials.
const [download] = await Promise.all([page.waitForEvent("download"), dialog.getByTestId("export-download").click()]);
const dir = mkdtempSync(join(tmpdir(), "preflight-export-"));
const zipPath = join(dir, "infrastructure.zip");
await download.saveAs(zipPath);
const listing = execFileSync("unzip", ["-Z1", zipPath], { encoding: "utf8" }).split("\n").filter(Boolean);
for (const want of ["README.md", "providers.tf", "variables.tf", "outputs.tf", "messaging.tf", "data.tf", "compute.tf", "dns.tf", "tests/design.tftest.hcl", ".github/workflows/ci.yml", ".tflint.hcl", ".gitignore", "terraform.tfvars.example"]) {
  check(`the zip holds ${want}`, listing.includes(want), listing.join(","));
}
const read = (f) => execFileSync("unzip", ["-p", zipPath, f], { encoding: "utf8" });
check("the load balancer has its listener, its target group and its target", ["aws_lb_listener", "aws_lb_target_group", "aws_lb_target_group_attachment"].every((t) => read("compute.tf").includes(`resource "${t}"`)));
check("the provider block is the real AWS alone: no local-emulator settings, no credentials", !/floci|endpoints|access_key|secret_key|localhost/i.test(read("providers.tf").split("\n").filter((l) => !l.trim().startsWith("#")).join("\n")));
check("the README links back to the report version and says what the tests check", read("README.md").includes("session `e2e-export-repo`") && read("README.md").includes("What the tests check"));
check("the CI workflow runs both tools", /opentofu, terraform/.test(read(".github/workflows/ci.yml")));
const everything = listing.filter((f) => !f.endsWith("/")).map(read).join("\n");
check("no credential-shaped text anywhere in the zip", !/AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20}|BEGIN (RSA|OPENSSH|PRIVATE)/.test(everything));

// Push to a new branch of a repository the person names (a local bare repo stands in for a remote).
const remote = join(dir, "remote.git");
execFileSync("git", ["init", "--bare", "--quiet", remote]);
const exportID = new URL(await dialog.getByTestId("export-download").getAttribute("href"), API).pathname.split("/").at(-2);
const push = (branch, repo = remote) => fetch(`${API}/sessions/e2e-export-repo/export/repo/${exportID}/push`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ repo, branch }) });
const first = await push("preflight-export");
check("a push to a new branch succeeds", first.ok, await first.clone().text());
const tree = execFileSync("git", ["--git-dir", remote, "ls-tree", "-r", "--name-only", "preflight-export"], { encoding: "utf8" });
check("the branch holds the repository", tree.includes("tests/design.tftest.hcl") && tree.includes("README.md"));
const again = await push("preflight-export");
check("pushing to an existing branch is refused", !again.ok && (await again.text()).includes("already exists"));
const withCreds = await push("another", "https://user:ghp_secrettoken123456@github.com/o/r.git");
check("an address carrying credentials is refused before git runs", !withCreds.ok && /remove the username and password/i.test(await withCreds.text()));

// A design with parts the generator cannot emit: they are named once, before anything is checked, and the rest can be exported.
// In this one they are the devices in the vehicles and the maps.
await dialog.getByTestId("export-close").click();
await loadTemplate(page, "fleet-tracking");
await tool(page, "open-export");
await page.getByTestId("export-omitted").waitFor();
const missing = await page.getByTestId("export-omitted").innerText();
check("parts that cannot be written are listed, and are not listed as held", missing.includes("Not in the repository") && missing.includes("You can export the rest without") && missing.includes("Vehicles (Greengrass)"), missing);
check("the rest can be exported", await page.getByTestId("export-start").isEnabled() && (await page.getByTestId("export-steps").count()) === 0);
await close();
done("27-export-repo");
