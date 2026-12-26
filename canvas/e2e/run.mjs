// Runs the browser end-to-end suite: every spec in this directory drives a real headless Chromium against a REAL
// assessd, runnerd and canvas on throwaway state, on free ports, so an app that is already running is left alone.
// Several specs run at the same time, each worker with its own servers and stores. Exit code is non-zero if any fails.
//
//   npm run e2e                      # from canvas/; needs Go, Node and a Playwright Chromium
//   E2E_ONLY=02 npm run e2e          # just specs whose filename starts with 02
//   E2E_ONLY=09-narr,20 npm run e2e  # several, comma-separated
//   E2E_JOBS=1 npm run e2e           # one after the other; without it up to six at a time, as the cores allow, and one on GitHub
//   E2E_SHARD=2/6 npm run e2e        # the second of six parts of about the same length (shard.mjs)
//   E2E_DEV=1 npm run e2e            # against Vite's dev server instead of the built canvas (slower)
//   UI_URL=... API_URL=... npm run e2e   # use servers you already started (nothing is spawned)
//
// The specs that build in the local AWS need Docker. Without it they are left out, and the last line says so; on GitHub
// they are never left out.
import { spawn, spawnSync } from "node:child_process";
import { closeSync, existsSync, mkdirSync, mkdtempSync, openSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:net";
import { availableParallelism, tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { longestFirst, needsDocker, shard } from "./shard.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, "..", "..");
const canvas = join(root, "canvas");
const vite = join(canvas, "node_modules", "vite", "bin", "vite.js");
const onGitHub = !!process.env.CI;
const own = !process.env.UI_URL && !process.env.API_URL;
const tmp = mkdtempSync(join(tmpdir(), "preflight-e2e-"));
const running = new Set();

// detached: the process and all it starts are one group, which stop() ends.
function start(cmd, args, opts) {
  const child = spawn(cmd, args, { ...opts, detached: true });
  running.add(child);
  child.on("close", () => running.delete(child));
  return child;
}
function stop(child) {
  try { process.kill(-child.pid, "SIGTERM"); } catch {}
}
function run(cmd, args, opts, what) {
  if (spawnSync(cmd, args, { stdio: ["ignore", "ignore", "inherit"], ...opts }).status !== 0) throw new Error(`${what} failed`);
}

const docker = (args) => spawnSync("docker", args, { encoding: "utf8", timeout: 20000 });
const names = (args) => docker(args).stdout?.split("\n").filter(Boolean) ?? [];
// Only what a local environment starts: with `docker compose up` Preflight itself is preflight-assessd-1 and the like.
const containers = () => names(["ps", "-a", "--filter", "name=^preflight-(app|k6|locallab|proxy)-", "--format", "{{.Names}}"]);
const networks = () => names(["network", "ls", "--filter", "name=^preflight-net-", "--format", "{{.Name}}"]);

function freePort() {
  return new Promise((resolve, reject) => {
    const s = createServer().once("error", reject).listen(0, "127.0.0.1", () => { const { port } = s.address(); s.close(() => resolve(port)); });
  });
}
async function waitFor(url, label, dir) {
  for (let i = 0; i < 450; i++) {
    try {
      // Without a limit for each try, a server that accepts and never answers would be waited for for ever.
      if ((await fetch(url, { signal: AbortSignal.timeout(2000) })).status < 500) return;
    } catch {}
    await new Promise((r) => setTimeout(r, 200));
  }
  for (const f of readdirSync(dir).filter((f) => f.endsWith(".log"))) console.error(`\n--- ${f} ---\n${readFileSync(join(dir, f), "utf8").trim().split("\n").slice(-40).join("\n") || "(empty)"}`);
  throw new Error(`${label} did not come up at ${url}`);
}

// One worker's servers: a stand-in reason worker (PC-154: no key, no network), the real runner (P3) on loopback, the real
// engine, and the canvas built for that engine's address.
async function servers(k) {
  const dir = join(tmp, `worker-${k}`), bin = (name) => join(tmp, "bin", name);
  mkdirSync(dir);
  const [api, reason, runner, ui] = await Promise.all([freePort(), freePort(), freePort(), freePort()]);
  const url = { api: `http://localhost:${api}`, ui: `http://localhost:${ui}`, runner: `http://127.0.0.1:${runner}` };
  const control = join(dir, "stub-mode"), pricing = join(dir, "pricing.db"), sessions = join(dir, "sessions.db");
  writeFileSync(control, "ok");
  run(bin("seedpricing"), [pricing], { cwd: root }, "seeding the fixture pricing snapshot");
  // PC-170: sent-code runs for the privacy spec, written before assessd opens the same database.
  run(bin("seedcodeprivacy"), [sessions], { cwd: root }, "seeding the sent-code runs");
  const server = (label, cmd, args, cwd, env) => {
    const fd = openSync(join(dir, `${label}.log`), "w"); // a server that does not come up leaves its words here
    start(cmd, args, { cwd, env: { ...process.env, ...env }, stdio: ["ignore", fd, fd] });
    closeSync(fd);
  };
  server("stubreasond", bin("stubreasond"), [], root, { PREFLIGHT_REASOND_PORT: reason, STUB_CONTROL: control });
  server("runnerd", bin("runnerd"), [], root, { PREFLIGHT_RUNNERD_PORT: runner, PREFLIGHT_EXPORT_ALLOW_FILE_REMOTES: "1" });
  server("assessd", bin("assessd"), [], root, { PREFLIGHT_DB_PATH: sessions, PREFLIGHT_PRICING_DB_PATH: pricing, PREFLIGHT_ASSESSD_PORT: api, PREFLIGHT_REASOND_URL: `http://localhost:${reason}`, PREFLIGHT_RUNNERD_URL: url.runner });
  const env = { ...process.env, VITE_ASSESSD_URL: url.api, PREFLIGHT_VITE_CACHE_DIR: join(dir, "vite") }, at = ["--port", ui, "--strictPort"];
  if (!process.env.E2E_DEV) run(process.execPath, [vite, "build", "--outDir", join(dir, "ui"), "--logLevel", "error"], { cwd: canvas, env }, "building the canvas");
  server("canvas", process.execPath, process.env.E2E_DEV ? [vite, ...at] : [vite, "preview", "--outDir", join(dir, "ui"), ...at], canvas, env);
  await waitFor(`${url.api}/templates`, "assessd", dir);
  await waitFor(`${url.runner}/healthz`, "runnerd", dir);
  await waitFor(url.ui, "the canvas", dir);
  return { UI_URL: url.ui, API_URL: url.api, RUNNERD_URL: url.runner, STUB_CONTROL: control };
}

// Prints what a spec says at once when it is alone, else when it has finished, so that two specs never mix their lines.
function runSpec(spec, env, alone) {
  return new Promise((resolve) => {
    const child = start(process.execPath, [join(here, spec)], { env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "pipe"] });
    const from = Date.now(), said = [];
    if (alone) console.log(`\n=== ${spec}`);
    for (const s of [child.stdout, child.stderr]) s.on("data", (d) => (alone ? process.stdout.write(d) : said.push(d)));
    child.on("close", (code) => {
      if (!alone) console.log(`\n=== ${spec}\n${Buffer.concat(said)}`.trimEnd());
      console.log(`    ${((Date.now() - from) / 1000).toFixed(0)} s`);
      resolve(code === 0);
    });
  });
}

let before; // containers and networks that were there before: somebody's own local environment, never touched
function tidy() {
  for (const c of running) stop(c);
  if (before) {
    // A run killed in the middle of a build leaves its containers and network behind, and the next one finds the name taken.
    const left = containers().filter((n) => !before.containers.includes(n)), nets = networks().filter((n) => !before.networks.includes(n));
    if (left.length) docker(["rm", "-f", ...left]);
    if (nets.length) docker(["network", "rm", ...nets]);
  }
  rmSync(tmp, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
for (const s of ["SIGINT", "SIGTERM"]) process.on(s, () => { tidy(); process.exit(130); });

try {
  const only = process.env.E2E_ONLY?.split(",");
  const every = readdirSync(here).filter((f) => /^\d\d-.*\.mjs$/.test(f) && (!only || only.some((p) => f.startsWith(p)))).sort();
  let specs = process.env.E2E_SHARD ? shard(every, process.env.E2E_SHARD) : every;
  if (specs.length < every.length) console.log(`Part ${process.env.E2E_SHARD}: ${specs.length} of ${every.length} specs`);
  const wantDocker = specs.filter(needsDocker), hasDocker = wantDocker.length > 0 && docker(["info"]).status === 0;
  const leftOut = own && !onGitHub && !hasDocker ? wantDocker : [];
  specs = specs.filter((s) => !leftOut.includes(s));
  if (hasDocker) before = { containers: containers(), networks: networks() };

  const jobs = own ? Math.max(1, Math.min(Number(process.env.E2E_JOBS) || (onGitHub ? 1 : Math.min(6, Math.ceil(availableParallelism() * 0.6))), specs.length)) : 1;
  if (own) {
    mkdirSync(join(tmp, "bin"));
    run("go", ["build", "-o", join(tmp, "bin") + "/", "./cmd/assessd", "./cmd/runnerd", "./tests/e2e/stubreasond", "./tests/e2e/seedpricing", "./tests/e2e/seedcodeprivacy"], { cwd: root }, "building the servers");
  }
  // The first worker takes the specs that need Docker, one after the other: two builds at once would fight over it.
  const withDocker = specs.filter(needsDocker), others = longestFirst(specs.filter((s) => !needsDocker(s)));
  const failed = [];
  await Promise.all(Array.from({ length: jobs }, async (_, k) => {
    const env = own ? await servers(k) : {};
    for (let spec; (spec = (k === 0 && withDocker.shift()) || (jobs === 1 ? others.sort() : others).shift()); ) if (!(await runSpec(spec, env, jobs === 1))) failed.push(spec);
  }));
  console.log(failed.length === 0 ? `\nALL ${specs.length} E2E SPECS PASSED` : `\n${failed.length} of ${specs.length} E2E SPECS FAILED: ${failed.sort().join(", ")}`);
  if (leftOut.length) console.log(`NOT RUN, because Docker is not running: ${leftOut.join(", ")}`);
  process.exitCode = failed.length === 0 ? 0 : 1;
} finally {
  tidy();
}
