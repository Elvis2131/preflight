// A runner and an assessd of a spec's own, which find a stand-in for docker and for tofu and nothing else. So the state of
// this computer is what the spec says it is, and no Docker is needed. Everything else is the product's own.
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readdirSync, readFileSync, renameSync, rmSync, writeFileSync, mkdirSync, openSync } from "node:fs";
import { createServer } from "node:net";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import { API } from "./lib.mjs";

const root = fileURLToPath(new URL("../..", import.meta.url));
const freePort = () => new Promise((resolve) => { const s = createServer(); s.listen(0, "127.0.0.1", () => { const { port } = s.address(); s.close(() => resolve(port)); }); });

export async function localTools(mode = "ok") {
  const dir = mkdtempSync(join(tmpdir(), "preflight-local-tools-")), bin = join(dir, "bin"), children = [];
  mkdirSync(bin);
  const standin = fileURLToPath(new URL("./standin-tool.mjs", import.meta.url));
  const set = (now) => writeFileSync(join(dir, "mode"), now);
  set(mode);
  for (const name of ["docker", "tofu"]) writeFileSync(join(bin, name), `#!/bin/sh\nexec "${process.execPath}" "${standin}" ${name} "${dir}" "$@"\n`, { mode: 0o755 });
  // For these specs nobody has created an Aurora cluster in the local AWS yet, whatever the provider data says today.
  const aurora = join(root, "providers/aws/aurora.yaml"), untried = join(dir, "aurora.yaml"), overlay = join(dir, "overlay.json");
  writeFileSync(untried, `${readFileSync(aurora, "utf8")}\nuntried_locally:\n  - {type: aws_rds_cluster, why: a spec says so}\n`);
  writeFileSync(overlay, JSON.stringify({ Replace: { [aurora]: untried } }));
  const built = spawnSync("go", ["build", "-overlay", overlay, "-o", `${dir}/`, "./cmd/assessd", "./cmd/runnerd"], { cwd: root, stdio: "inherit" });
  if (built.status !== 0) throw new Error("assessd and runnerd were not built");
  const start = (name, env) => {
    const log = openSync(join(dir, `${name}.log`), "w");
    const child = spawn(join(dir, name), [], { cwd: root, env, stdio: ["ignore", log, log] });
    children.push(child);
    return child;
  };
  const up = async (url) => {
    for (let i = 0; i < 100; i++) {
      if (await fetch(url).then((r) => r.ok, () => false)) return;
      await new Promise((r) => setTimeout(r, 100));
    }
    throw new Error(`nothing answers at ${url}`);
  };
  const [runner, port] = [await freePort(), await freePort()], api = `http://localhost:${port}`;
  const startRunner = () => start("runnerd", { ...process.env, PATH: bin, PREFLIGHT_RUNNERD_PORT: String(runner) });
  let theRunner = startRunner();
  const containers = () => readdirSync(dir).filter((name) => name.endsWith(".container"));
  const endContainers = () => { for (const f of containers()) try { process.kill(Number(readFileSync(join(dir, f), "utf8"))); } catch { /* it is gone */ } };
  start("assessd", { ...process.env, PREFLIGHT_DB_PATH: join(dir, "sessions.db"), PREFLIGHT_PRICING_DB_PATH: join(dir, "pricing.db"), PREFLIGHT_ASSESSD_PORT: String(port), PREFLIGHT_RUNNERD_URL: `http://127.0.0.1:${runner}` });
  await up(`http://127.0.0.1:${runner}/healthz`);
  await up(`${api}/templates`);
  return {
    api, set,
    // Whether a tool is installed. Only the stand-ins are on the runner's PATH.
    install: (name, there) => { const at = join(bin, name), away = join(dir, `${name}.away`); if (existsSync(at) !== there) renameSync(...there ? [away, at] : [at, away]); },
    calls: () => existsSync(join(dir, "calls")) ? readFileSync(join(dir, "calls"), "utf8").trim().split("\n") : [],
    containers,
    // Docker Desktop is closed: its containers end with it, and they are still there, stopped, when it is opened again.
    quitDocker: () => { set("stopped"); endContainers(); },
    // What Ctrl-C does to the runner, and starting it again.
    stopRunner: () => new Promise((r) => { theRunner.once("exit", r); theRunner.kill("SIGTERM"); }),
    endRunner: () => theRunner.kill("SIGKILL"), // it has no time to remove anything
    startRunner: async () => { theRunner = startRunner(); await up(`http://127.0.0.1:${runner}/healthz`); },
    // A Floci server of the person's own, on this computer.
    floci: async () => {
      const at = await freePort(), url = `http://127.0.0.1:${at}`, child = spawn(process.execPath, [standin, "floci", String(at)], { stdio: "ignore" });
      children.push(child);
      await up(`${url}/_floci/health`);
      return { url, stop: () => new Promise((r) => { child.once("exit", r); child.kill(); }) };
    },
    // What the page asks about the local environment goes to this pair, and the rest to the server all specs share.
    use: (page) => page.route((url) => url.href.startsWith(API) && /^\/sessions\/[^/]+\/local(\/|$)/.test(url.pathname), (route) => route.continue({ url: route.request().url().replace(API, api) })),
    close: () => {
      for (const c of children) c.kill();
      endContainers();
      rmSync(dir, { recursive: true, force: true });
    },
  };
}
