#!/usr/bin/env node
// Environment variable contract check: every env var read in code must be configurable in deploy/.env.example
// and documented in README's environment variable table (complementary to check-env-docs.mjs).
//
// Rules:
//   1. Scan non-test Go sources under platform-api / relay-gateway and extract os.Getenv / os.LookupEnv keys;
//   2. Each key must exist in deploy/.env.example (runtime-internal vars go through the allowlist);
//   3. Each key must appear in README's environment variable table.
// Fail if any of the above is unmet, so a new env var can't work in code while missing from the deploy template.

import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, extname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const envPath = resolve(rootDir, "deploy", ".env.example");
const readmePath = resolve(rootDir, "README.md");

const SCAN_DIRS = ["platform-api", "relay-gateway"];
const SKIP_DIRS = new Set(["vendor", "node_modules", "testdata", "admin_dist", "dist"]);

// Variables used internally by the code and not written into the deploy template:
//   - process runtime environment and test injection;
//   - documentation-only options (aligned with DOC_ONLY_ALLOWLIST in check-env-docs.mjs);
//   - standard OTEL SDK variables, injected by operators as needed;
//   - legacy compatibility alias (CORS_ALLOW_ORIGIN; new configs use CORS_ALLOWED_ORIGINS).
const INTERNAL_ALLOWLIST = new Set([
  "GIN_MODE",
  "HOME",
  "TMPDIR",
  "CI",
  "SEASAGI_ALLOW_DEV_SECRETS",
  "SEASAGI_LOCALES_DIR",
  "BACKUP_DIR",
  "METRICS_TOKEN",
  "CORS_ALLOW_ORIGIN",
  "OTEL_EXPORTER_OTLP_ENDPOINT",
  "OTEL_EXPORTER_OTLP_HEADERS",
  "OTEL_SERVICE_NAME",
  "OTEL_TRACES_SAMPLER_ARG",
]);

const ENV_PATTERNS = [
  /os\.Getenv\("([A-Z][A-Z0-9_]*)"\)/g,
  /os\.LookupEnv\("([A-Z][A-Z0-9_]*)"\)/g,
];

function walkGoFiles(dir, out = []) {
  for (const name of readdirSync(dir)) {
    if (SKIP_DIRS.has(name)) continue;
    const path = join(dir, name);
    if (statSync(path).isDirectory()) {
      walkGoFiles(path, out);
      continue;
    }
    if (extname(name) !== ".go" || name.endsWith("_test.go")) continue;
    out.push(path);
  }
  return out;
}

function readEnvKeys(text) {
  const keys = new Set();
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    const match = line.match(/^([A-Z][A-Z0-9_]*)\s*=/);
    if (match) keys.add(match[1]);
  }
  return keys;
}

function readDocKeys(text) {
  const keys = new Set();
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line.startsWith("|")) continue;
    const cells = line.split("|");
    if (cells.length < 3) continue;
    for (const match of cells[1].matchAll(/`([A-Z][A-Z0-9_]*)`/g)) {
      keys.add(match[1]);
    }
  }
  return keys;
}

function main() {
  for (const [name, path] of [
    ["deploy/.env.example", envPath],
    ["README.md", readmePath],
  ]) {
    if (!existsSync(path)) {
      console.error(`[env-contract] 缺少文件: ${name} (${path})`);
      process.exit(1);
    }
  }

  const envKeys = readEnvKeys(readFileSync(envPath, "utf8"));
  const docKeys = readDocKeys(readFileSync(readmePath, "utf8"));

  const sources = new Map(); // key -> first reference location
  for (const dir of SCAN_DIRS) {
    const abs = resolve(rootDir, dir);
    if (!existsSync(abs)) continue;
    for (const file of walkGoFiles(abs)) {
      const text = readFileSync(file, "utf8");
      for (const pattern of ENV_PATTERNS) {
        pattern.lastIndex = 0;
        for (const match of text.matchAll(pattern)) {
          if (!sources.has(match[1])) {
            sources.set(match[1], relative(rootDir, file));
          }
        }
      }
    }
  }

  const missingInEnv = [...sources.keys()]
    .filter((key) => !envKeys.has(key) && !INTERNAL_ALLOWLIST.has(key))
    .sort();
  const missingInDocs = [...sources.keys()]
    .filter((key) => envKeys.has(key) && !docKeys.has(key) && !INTERNAL_ALLOWLIST.has(key))
    .sort();

  let failed = false;
  if (missingInEnv.length > 0) {
    failed = true;
    console.error("[env-contract] 以下变量被代码读取，但不在 deploy/.env.example：");
    for (const key of missingInEnv) console.error(`  - ${key} (${sources.get(key)})`);
  }
  if (missingInDocs.length > 0) {
    failed = true;
    console.error("[env-contract] 以下变量已可在 .env.example 配置，但未写入 README 环境变量表：");
    for (const key of missingInDocs) console.error(`  - ${key} (${sources.get(key)})`);
  }
  if (failed) process.exit(1);

  console.log(
    `[env-contract] OK: 源码读取 ${sources.size} 个变量，全部可在 .env.example 配置并已文档化。`
  );
}

main();
