import { execFileSync } from "node:child_process";
import { mkdtempSync, existsSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { open, check, done, loadTemplate, tool } from "./lib.mjs";

// PC-177 against the REAL stack: the exported repository is built from the same bundle the local
// environment applies, then checked by the runner under OpenTofu AND Terraform, with tflint, and
// applied to a fresh Floci in Docker, before it is handed over. Needs Docker, tofu, terraform and
// network (the first run downloads the AWS provider for each tool).
const API = process.env.API_URL ?? "http://localhost:8099";
const { page, close } = await open({ initScript: () => { crypto.randomUUID = () => "e2e-export-repo"; } });
await loadTemplate(page, "local-orders-api");

await tool(page, "open-export");
const dialog = page.getByTestId("export-dialog");
check("Export as code opens the dialog", await dialog.isVisible());
check("it says the code is what the local environment applies, with no credentials", /builds it in a local AWS on\s+your machine\. It holds no credentials/.test(await dialog.innerText()));
await dialog.getByTestId("export-start").click();
await dialog.getByTestId("export-state").waitFor();
check("it lists what the load balancer still needs", /listener.*target group/.test(await dialog.getByTestId("export-omitted").innerText()), await dialog.innerText());
await dialog.getByTestId("export-ack-omitted").check();
await dialog.getByTestId("export-continue").click();
await page.waitForFunction(() => /^(ready|failed|needs_unverified)/.test(document.querySelector('[data-testid="export-state"]')?.getAttribute("data-status") ?? ""), null, { timeout: 900000 });
const status = await dialog.getByTestId("export-state").getAttribute("data-status");
if (status === "failed") console.log("EXPORT CHECK FAILED:\n" + (await dialog.innerText()));
check("the repository passed its checks (or only checks that could not run remain)", ["ready", "needs_unverified_acknowledgement"].includes(status), status);

const stepStatus = async (id) => dialog.getByTestId(`export-step-${id}`).getAttribute("data-status");
for (const id of ["tofu-fmt", "tofu-init", "tofu-validate", "tofu-test"]) check(`OpenTofu: ${id.split("-")[1]} passed`, (await stepStatus(id)) === "passed", await stepStatus(id));
for (const id of ["terraform-fmt", "terraform-init", "terraform-validate", "terraform-test"]) check(`Terraform: ${id.split("-")[1]} passed`, (await stepStatus(id)) === "passed", await stepStatus(id));
check("tflint passed", (await stepStatus("tflint")) === "passed", await stepStatus("tflint"));
check("applied to a fresh local AWS", (await stepStatus("floci-apply")) === "passed", await stepStatus("floci-apply"));

if (status === "needs_unverified_acknowledgement") {
  check("checks that could not run are named, and the zip is withheld until acknowledged", (await dialog.getByTestId("export-unverified").innerText()).length > 0 && (await dialog.getByTestId("export-download").count()) === 0);
  await dialog.getByTestId("export-ack-unverified").check();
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

// A design with parts the generator cannot emit: they are named, and need acknowledging first.
await dialog.getByTestId("export-close").click();
await loadTemplate(page, "three-tier-vpc");
await tool(page, "open-export");
await page.getByTestId("export-start").click();
await page.getByTestId("export-omitted").waitFor();
check("parts that cannot be generated are listed", (await page.getByTestId("export-omitted").innerText()).includes("Not in the repository"));
check("nothing is checked until the person acknowledges them", (await page.getByTestId("export-continue").isDisabled()) && (await page.getByTestId("export-steps").count()) === 0);
await close();
done("27-export-repo");
