#!/usr/bin/env node
// Validates that deploy/.env.example stays consistent with the environment variable table in README.md.
//
// Rules:
//   1. Every KEY in .env.example must appear in the README environment variable table;
//   2. Every KEY in the README environment variable table must appear in .env.example, or be in the allowlist
//      (the allowlist contains only optional variables that components actually read but that need not be written to .env.example).
// On failure, print details and exit with code 1.

import { readFileSync, existsSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const envPath = resolve(rootDir, "deploy", ".env.example");
const readmePath = resolve(rootDir, "README.md");

// Optional variables that exist only in the docs and need not be written to .env.example.
const DOC_ONLY_ALLOWLIST = new Set([
  "SEASAGI_LOCALES_DIR",
  "BACKUP_DIR",
  "METRICS_TOKEN",
]);

function parseEnvKeys(text) {
  const keys = new Set();
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    const match = line.match(/^([A-Z][A-Z0-9_]*)\s*=/);
    if (match) keys.add(match[1]);
  }
  return keys;
}

function parseDocKeys(text) {
  const keys = new Set();
  for (const rawLine of text.split(/\r?\n/)) {
    const line = rawLine.trim();
    if (!line.startsWith("|")) continue;
    const cells = line.split("|");
    if (cells.length < 3) continue;
    const firstCell = cells[1];
    for (const match of firstCell.matchAll(/`([A-Z][A-Z0-9_]*)`/g)) {
      keys.add(match[1]);
    }
  }
  return keys;
}

function difference(a, b) {
  return [...a].filter((item) => !b.has(item)).sort();
}

function main() {
  const checks = [
    { name: ".env.example", path: envPath },
    { name: "README.md", path: readmePath },
  ];
  for (const check of checks) {
    if (!existsSync(check.path)) {
      console.error(`[env-docs] 缺少文件: ${check.path}`);
      process.exit(1);
    }
  }

  const envKeys = parseEnvKeys(readFileSync(envPath, "utf8"));
  const docKeys = parseDocKeys(readFileSync(readmePath, "utf8"));

  const missingInDocs = difference(envKeys, docKeys);
  const undocumented = difference(docKeys, envKeys).filter(
    (key) => !DOC_ONLY_ALLOWLIST.has(key)
  );

  let failed = false;
  if (missingInDocs.length > 0) {
    failed = true;
    console.error("[env-docs] 以下变量存在于 deploy/.env.example，但未写入 README 环境变量表:");
    for (const key of missingInDocs) console.error(`  - ${key}`);
  }
  if (undocumented.length > 0) {
    failed = true;
    console.error("[env-docs] 以下变量出现在 README 环境变量表，但不在 deploy/.env.example 或允许清单中:");
    for (const key of undocumented) console.error(`  - ${key}`);
  }

  if (failed) process.exit(1);

  console.log(
    `[env-docs] OK: .env.example ${envKeys.size} 个变量，README 文档 ${docKeys.size} 个变量，全部一致。`
  );
}

main();
