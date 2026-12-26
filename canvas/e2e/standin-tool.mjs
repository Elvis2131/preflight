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
    if (mode === "unclear") fail('Failed to initialize: unable to resolve docker endpoint: context "nope": context not found');
    if (mode === "full" && args[0] === "run") fail("docker: failed to register layer: write /usr/lib/x: no space left on device");
    if (mode === "silent") await wait(20000);
    const container = (name) => join(folder, `${name}.container`); // the process that stands for it
    if (args[0] === "version") console.log("29.0.0");
    if (args[0] === "run") {
      const name = args[args.indexOf("--name") + 1];
      if (existsSync(container(name))) fail(`docker: Error response from daemon: Conflict. The container name "/${name}" is already in use by container "0f3a". You have to remove (or rename) that container to be able to reuse that name.`);
      const port = args[args.indexOf("-p") + 1].split(":")[1];
      const child = spawn(process.execPath, [process.argv[1], "floci", port], { detached: true, stdio: "ignore" });
      child.unref();
      writeFileSync(container(args[args.indexOf("--name") + 1]), String(child.pid));
    }
    if (args[0] === "rm") for (const pid of args.slice(1).map(container).filter((f) => existsSync(f))) { try { process.kill(Number(readFileSync(pid, "utf8"))); } catch { /* it is gone */ } rmSync(pid); }
  } else {
    const say = (line) => console.log(JSON.stringify(line));
    const written = (block) => readdirSync(".").filter((f) => f.endsWith(".tf")).sort().flatMap((f) => [...readFileSync(f, "utf8").matchAll(block)]);
    // An override file writes a resource a second time.
    const blocks = new Map();
    for (const [, type, name, body] of written(/^resource "([^"]+)" "([^"]+)"([^]*?)^}/gm)) blocks.set(`${type}.${name}`, `${blocks.get(`${type}.${name}`) ?? ""}${body}`);
    const resources = [...blocks.keys()].map((addr) => ({ addr, resource_type: addr.split(".")[0] }));
    // What needs one of these, itself or through others, is left out with it.
    const without = (gone) => { const more = [...blocks].filter(([addr, body]) => !gone.includes(addr) && gone.some((g) => new RegExp(`\\b${g.replace(".", "\\.")}\\b`).test(body))).map(([addr]) => addr); return more.length ? without([...gone, ...more]) : gone; };
    if (args[0] === "version") say({ terraform_version: "1.10.0" });
    if (args[0] === "output") say(Object.fromEntries(written(/^output "([^"]+)"/gm).map(([, name]) => [name, { value: `standin-${name}` }])));
    if (args[0] === "apply" && args.includes("-json")) {
      // "refuses <type>[,<type>]", and what the local AWS answers when that matters.
      const [, types = "", answer = "InvalidParameterValue: the value is not valid"] = /^refuses (\S+) ?(.+)?$/.exec(mode) ?? [];
      const excluded = without(args.filter((a) => a.startsWith("-exclude=")).map((a) => a.slice(9)));
      const made = existsSync("made.json") ? JSON.parse(readFileSync("made.json", "utf8")) : [];
      const refused = resources.filter((r) => types.split(",").includes(r.resource_type) && !excluded.includes(r.addr)).map((r) => r.addr);
      const needRefused = without(refused);
      const planned = resources.filter((r) => !excluded.includes(r.addr) && !made.includes(r.addr));
      for (const resource of planned) say({ type: "planned_change", change: { action: "create", resource } });
      for (const resource of planned.filter((r) => refused.includes(r.addr) || !needRefused.includes(r.addr))) {
        say({ type: "apply_start", hook: { resource } });
        await wait(mode === "slow" ? 1500 : 60);
        if (refused.includes(resource.addr)) {
          say({ type: "apply_errored", hook: { resource } });
          say({ type: "diagnostic", diagnostic: { severity: "error", summary: `creating ${resource.addr}: api error ${answer}`, detail: "", address: resource.addr } });
        } else { made.push(resource.addr); say({ type: "apply_complete", hook: { resource, elapsed_seconds: 0.1 } }); }
      }
      writeFileSync("made.json", JSON.stringify(made));
      if (refused.length) fail("apply failed");
    }
  }
}
