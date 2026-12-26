// What answers as docker, tofu or Floci in the specs that must not need them (localTools.mjs). It does what `mode` in
// its folder says, and writes down every call, so that a spec can tell what was started.
//   standin-tool.mjs docker|tofu <folder> [the arguments of the real command]
//   standin-tool.mjs floci <port>
import { spawn } from "node:child_process";
import { appendFileSync, existsSync, readdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";

const [tool, folder, ...args] = process.argv.slice(2);
const wait = (ms) => new Promise((r) => setTimeout(r, ms));
const fail = (text) => { process.stderr.write(`${text}\n`); process.exit(1); };

if (tool === "floci") {
  const version = readFileSync(new URL("../../validate/floci.ref", import.meta.url), "utf8").trim().split(":")[1].split("@")[0];
  createServer((req, res) => {
    if (req.url === "/_floci/health") { res.end(JSON.stringify({ version })); return; }
    res.setHeader("Content-Type", "text/xml");
    res.end("<GetCallerIdentityResponse><GetCallerIdentityResult><Account>000000000000</Account></GetCallerIdentityResult></GetCallerIdentityResponse>");
  }).listen(Number(folder), "127.0.0.1");
} else {
  const mode = readFileSync(join(folder, "mode"), "utf8").trim();
  appendFileSync(join(folder, "calls"), `${tool} ${args.join(" ")}\n`);
  if (tool === "docker") {
    // The words are those of docker 29.
    if (mode === "stopped") fail("failed to connect to the docker API at unix:///var/run/docker.sock; check if the path is correct and if the daemon is running: dial unix /var/run/docker.sock: connect: no such file or directory");
    if (mode === "refused") fail("permission denied while trying to connect to the docker API at unix:///var/run/docker.sock");
    if (mode === "silent") await wait(20000);
    const pid = join(folder, "floci.pid");
    if (args[0] === "version") console.log("29.0.0");
    if (args[0] === "run") {
      const port = args[args.indexOf("-p") + 1].split(":")[1];
      const child = spawn(process.execPath, [process.argv[1], "floci", port], { detached: true, stdio: "ignore" });
      child.unref();
      writeFileSync(pid, String(child.pid));
    }
    if (args[0] === "rm" && existsSync(pid)) { try { process.kill(Number(readFileSync(pid, "utf8"))); } catch { /* it is gone */ } rmSync(pid); }
  } else {
    const say = (line) => console.log(JSON.stringify(line));
    const written = (block) => readdirSync(".").filter((f) => f.endsWith(".tf")).sort().flatMap((f) => [...readFileSync(f, "utf8").matchAll(block)]);
    // An override file writes a resource a second time.
    const resources = [...new Set(written(/^resource "([^"]+)" "([^"]+)"/gm).map(([, type, name]) => `${type}.${name}`))].map((addr) => ({ addr, resource_type: addr.split(".")[0] }));
    if (args[0] === "version") say({ terraform_version: "1.10.0" });
    if (args[0] === "output") say(Object.fromEntries(written(/^output "([^"]+)"/gm).map(([, name]) => [name, { value: `standin-${name}` }])));
    if (args[0] === "apply" && args.includes("-json")) {
      // "refuses <type>", and what the local AWS answers when that matters.
      const [, type, answer = "InvalidParameterValue: the value is not valid"] = /^refuses (\S+) ?(.+)?$/.exec(mode) ?? [];
      const refused = resources.find((r) => r.resource_type === type);
      for (const resource of resources) say({ type: "planned_change", change: { action: "create", resource } });
      for (const resource of resources) {
        say({ type: "apply_start", hook: { resource } });
        await wait(mode === "slow" ? 1500 : 60);
        if (resource === refused) say({ type: "diagnostic", diagnostic: { severity: "error", summary: `creating ${resource.addr}: api error ${answer}`, detail: "", address: resource.addr } });
        else say({ type: "apply_complete", hook: { resource, elapsed_seconds: 0.1 } });
      }
      if (refused) fail("apply failed");
    }
  }
}
