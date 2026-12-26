// Runs the whole browser end-to-end suite: seeds a fixture pricing snapshot into a throwaway
// store, starts a REAL assessd and the Vite dev server on throwaway state, runs every spec in
// this directory, and tears everything down. Exit code is non-zero if any spec fails.
//
//   npm run e2e                      # from canvas/ — needs Go, Node and a Playwright Chromium
//   E2E_ONLY=02 npm run e2e          # just specs whose filename starts with 02
//   E2E_ONLY=09-narr,20 npm run e2e  # several, comma-separated (run in filename order)
//   E2E_SHARD=2/6 npm run e2e        # the second of six parts of about the same length (shard.mjs)
//   UI_URL=... API_URL=... npm run e2e   # use servers you already started (nothing is spawned)
import { spawn, spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, openSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { shard } from "./shard.mjs";

const here = dirname(fileURLToPath(import.meta.url));
const root = join(here, "..", "..");
const api = process.env.API_URL ?? "http://localhost:8099";
const ui = process.env.UI_URL ?? "http://localhost:5183";
const children = [];
const logs = [];

// A child's stdout/stderr goes to a log file in the throwaway dir, so a server that fails to come
// up leaves evidence instead of vanishing into stdio: "ignore".
function start(label, cmd, args, opts) {
  const log = join(tmp, `${label}.log`);
  const fd = openSync(log, "w");
  logs.push({ label, log });
  children.push(spawn(cmd, args, { ...opts, detached: true, stdio: ["ignore", fd, fd] }));
}
function dumpLogs() {
  for (const { label, log } of logs) {
    if (!existsSync(log)) continue;
    const text = readFileSync(log, "utf8").trim();
    console.error(`\n--- ${label} output ---\n${text.split("\n").slice(-40).join("\n") || "(empty)"}`);
  }
}

async function waitFor(url, label) {
  for (let i = 0; i < 90; i++) {
    try {
      // Without a per-attempt timeout, a server that accepts the connection but never answers
      // hangs this fetch forever and the 90-attempt limit never applies.
      const r = await fetch(url, { signal: AbortSignal.timeout(2000) });
      if (r.status < 500) return;
    } catch {}
    await new Promise((r) => setTimeout(r, 1000));
  }
  throw new Error(`${label} did not come up at ${url}`);
}
function stopAll() {
  for (const c of children) {
    try { process.kill(-c.pid, "SIGTERM"); } catch {}
  }
}
// A run killed mid-build leaves the local lab's containers and network behind (the runner never got
// to retire them), and the next run then fails on "container name already in use". Only our own
// preflight-* names are touched, and only after the runner has been told to stop.
function sweepLab() {
  const sh = (args) => spawnSync("docker", args, { encoding: "utf8" });
  const names = sh(["ps", "-a", "--filter", "name=^preflight-", "--format", "{{.Names}}"]).stdout?.split("\n").filter(Boolean) ?? [];
  if (names.length) sh(["rm", "-f", ...names]);
  const nets = sh(["network", "ls", "--filter", "name=^preflight-net-", "--format", "{{.Name}}"]).stdout?.split("\n").filter(Boolean) ?? [];
  if (nets.length) sh(["network", "rm", ...nets]);
}
process.on("exit", stopAll);
process.on("SIGINT", () => { stopAll(); process.exit(130); });

const spawnServers = !process.env.UI_URL && !process.env.API_URL;
let tmp;
try {
  if (spawnServers) {
    tmp = mkdtempSync(join(tmpdir(), "preflight-e2e-"));
    const pricingDB = join(tmp, "pricing.db");
    const seed = spawnSync("go", ["run", "./tests/e2e/seedpricing", pricingDB], { cwd: root, stdio: "inherit" });
    if (seed.status !== 0) throw new Error("seeding the fixture pricing snapshot failed");
    // PC-170: sent-code runs for the privacy spec, written before assessd opens the same database.
    const sessionsDB = join(tmp, "sessions.db");
    const seedRuns = spawnSync("go", ["run", "./tests/e2e/seedcodeprivacy", sessionsDB], { cwd: root, stdio: "inherit" });
    if (seedRuns.status !== 0) throw new Error("seeding the sent-code runs failed");
    const port = new URL(api).port || "8099";
    const uiPort = new URL(ui).port || "5183";
    const env = { ...process.env, PREFLIGHT_DB_PATH: sessionsDB, PREFLIGHT_PRICING_DB_PATH: pricingDB, PREFLIGHT_ASSESSD_PORT: port };
    // PC-154: a stand-in reason worker (no key, no network) so the narrative flows run against a real assessd.
    const stubPort = "8098";
    const control = join(tmp, "stub-mode");
    writeFileSync(control, "ok");
    process.env.STUB_CONTROL = control;
    start("stubreasond", "go", ["run", "./tests/e2e/stubreasond"], { cwd: root, env: { ...process.env, PREFLIGHT_REASOND_PORT: stubPort, STUB_CONTROL: control } });
    env.PREFLIGHT_REASOND_URL = `http://localhost:${stubPort}`;
    // PC-181: the REAL runner (P3), for the Settings screen's "Test connection". Loopback only.
    const runnerPort = "8097";
    start("runnerd", "go", ["run", "./cmd/runnerd"], { cwd: root, env: { ...process.env, PREFLIGHT_RUNNERD_PORT: runnerPort, PREFLIGHT_EXPORT_ALLOW_FILE_REMOTES: "1" } });
    env.PREFLIGHT_RUNNERD_URL = `http://127.0.0.1:${runnerPort}`;
    process.env.RUNNERD_URL = env.PREFLIGHT_RUNNERD_URL;
    start("assessd", "go", ["run", "./cmd/assessd"], { cwd: root, env });
    // Own dep-optimizer cache, so this Vite never shares node_modules/.vite with a dev server
    // that is already running from canvas/.
    start("vite", "npx", ["vite", "--port", uiPort, "--strictPort"], { cwd: join(root, "canvas"), env: { ...process.env, VITE_ASSESSD_URL: api, PREFLIGHT_VITE_CACHE_DIR: join(tmp, "vite-cache") } });
  }
  try {
    await waitFor(`${api}/templates`, "assessd");
    if (spawnServers) await waitFor(`${process.env.RUNNERD_URL}/healthz`, "runnerd");
    await waitFor(ui, "the Vite dev server");
  } catch (err) {
    dumpLogs();
    throw err;
  }

  const only = process.env.E2E_ONLY;
  const chosen = readdirSync(here).filter((f) => /^\d\d-.*\.mjs$/.test(f) && (!only || only.split(",").some((p) => f.startsWith(p)))).sort();
  const specs = process.env.E2E_SHARD ? shard(chosen, process.env.E2E_SHARD) : chosen;
  if (specs.length < chosen.length) console.log(`Part ${process.env.E2E_SHARD}: ${specs.length} of ${chosen.length} specs`);
  let failed = 0;
  for (const spec of specs) {
    console.log(`\n=== ${spec}`);
    const r = spawnSync("node", [join(here, spec)], { stdio: "inherit", env: { ...process.env, UI_URL: ui, API_URL: api } });
    if (r.status !== 0) failed++;
  }
  console.log(failed === 0 ? `\nALL ${specs.length} E2E SPECS PASSED` : `\n${failed} of ${specs.length} E2E SPECS FAILED`);
  process.exitCode = failed === 0 ? 0 : 1;
} finally {
  stopAll();
  if (spawnServers) sweepLab();
  if (tmp) rmSync(tmp, { recursive: true, force: true });
}
