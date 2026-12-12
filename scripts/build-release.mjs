#!/usr/bin/env node
// Build the Ubuntu AMD64 release:
//   - Next.js is exported and embedded into the Go executable.
//   - Runtime configuration is refreshed from apps/server/.env (or the
//     example file when the local runtime configuration does not exist).
//   - Runtime data (SQLite) is created beside the executable on first start.

import { spawnSync } from "node:child_process";
import {
  copyFileSync,
  cpSync,
  existsSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  renameSync,
  rmSync,
  statSync,
} from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const serverDir = path.join(root, "apps", "server");
const webDir = path.join(root, "apps", "web");
const webRequire = createRequire(path.join(webDir, "package.json"));
const webOut = path.join(root, "apps", "web", "out");
const webDist = path.join(serverDir, "internal", "webui", "dist");
const releaseDir = path.join(root, "release");
const releaseBinary = path.join(releaseDir, "lure");
const temporaryBinary = path.join(releaseDir, ".lure.tmp");
const releaseEnv = path.join(releaseDir, ".env");
const envFile = path.join(serverDir, ".env");
const envTemplate = path.join(serverDir, ".env.example");

const options = new Set(process.argv.slice(2));
const supportedOptions = new Set(["--skip-web"]);
for (const option of options) {
  if (!supportedOptions.has(option)) fail(`unknown option: ${option}`);
}

const targetOS = process.env.GOOS || "linux";
const targetArch = process.env.GOARCH || "amd64";
const version = process.env.VERSION || "dev";
if (targetOS !== "linux" || targetArch !== "amd64") {
  fail(`this release target is linux/amd64, got ${targetOS}/${targetArch}`);
}
if (!/^[0-9A-Za-z._+-]+$/.test(version)) {
  fail("VERSION may contain only letters, numbers, dot, underscore, plus and hyphen");
}

function fail(message) {
  console.error(`[build] ${message}`);
  process.exit(1);
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { stdio: "inherit", ...options });
  if (result.error) fail(`${command} could not start: ${result.error.message}`);
  if (result.status !== 0) fail(`${command} exited with code ${result.status ?? "signal"}`);
}

function runPnpm(args) {
  const command = process.platform === "win32" ? "corepack.cmd" : "corepack";
  const corepackHome = process.env.COREPACK_HOME || path.join(root, ".build-corepack");
  mkdirSync(corepackHome, { recursive: true });
  run(command, ["pnpm", "--config.verify-deps-before-run=false", ...args], {
    cwd: root,
    env: {
      ...process.env,
      COREPACK_HOME: corepackHome,
      CI: "true",
    },
    shell: process.platform === "win32",
  });
}

function resolveNextCli() {
  const cli = webRequire.resolve("next/dist/bin/next");
  // A stale Windows junction can exist while its target is unreadable.
  readFileSync(cli);
  return cli;
}

function ensureNextCli() {
  try {
    return resolveNextCli();
  } catch {
    console.log("[build] Next.js entry is missing or unreadable; repairing dependencies...");
    // Force recreates incomplete pnpm links even when the lockfile is unchanged.
    runPnpm(["install", "--frozen-lockfile", "--force", "--reporter=append-only"]);
  }

  try {
    return resolveNextCli();
  } catch (error) {
    fail(`Next.js is still unavailable after dependency repair: ${error.message}`);
  }
}

function assertReleaseDirectory() {
  const allowed = new Set([".env", "lure", ".lure.tmp"]);
  const unexpected = readdirSync(releaseDir).filter((name) => !allowed.has(name));
  if (unexpected.length > 0) {
    fail(`release/ contains unexpected files: ${unexpected.join(", ")}`);
  }
}

mkdirSync(releaseDir, { recursive: true });
rmSync(temporaryBinary, { force: true });
assertReleaseDirectory();

if (!options.has("--skip-web")) {
  console.log("[build] building frontend...");
  // Resolve from the web workspace instead of relying on a stale .bin shim.
  run(process.execPath, [ensureNextCli(), "build"], { cwd: webDir });
} else {
  console.log("[build] reusing apps/web/out (--skip-web)");
}

if (!existsSync(path.join(webOut, "index.html"))) {
  fail("apps/web/out is missing; install dependencies and build without --skip-web");
}

console.log("[build] embedding frontend...");
rmSync(webDist, { recursive: true, force: true });
cpSync(webOut, webDist, { recursive: true });

const envSource = existsSync(envFile) ? envFile : envTemplate;
copyFileSync(envSource, releaseEnv);
console.log(`[build] refreshed release/.env from ${path.relative(root, envSource)}`);

console.log(`[build] compiling Go executable (${targetOS}/${targetArch})...`);
const goCache = process.env.GOCACHE || path.join(root, ".build-gocache");
mkdirSync(goCache, { recursive: true });
try {
  run(
    "go",
    [
      "build",
      "-mod=readonly",
      "-trimpath",
      "-tags=release",
      `-ldflags=-s -w -X main.version=${version}`,
      "-o",
      temporaryBinary,
      "./cmd/api",
    ],
    {
      cwd: serverDir,
      env: {
        ...process.env,
        CGO_ENABLED: "0",
        GOOS: targetOS,
        GOARCH: targetArch,
        GOCACHE: goCache,
      },
    },
  );

  const magic = readFileSync(temporaryBinary).subarray(0, 4);
  if (!magic.equals(Buffer.from([0x7f, 0x45, 0x4c, 0x46]))) {
    fail("compiled output is not a Linux ELF executable");
  }

  rmSync(releaseBinary, { force: true });
  renameSync(temporaryBinary, releaseBinary);
} finally {
  rmSync(temporaryBinary, { force: true });
}

assertReleaseDirectory();
const sizeMB = (statSync(releaseBinary).size / 1024 / 1024).toFixed(1);
console.log(`[build] done: release/lure (${sizeMB} MB) + release/.env`);
