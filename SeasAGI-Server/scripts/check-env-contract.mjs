#!/usr/bin/env node
// 环境变量契约校验：代码里读取的每个环境变量都必须能在 deploy/.env.example 配置，
// 并出现在 README 的环境变量表中（与 check-env-docs.mjs 互补）。
//
// 规则：
//   1. 扫描 platform-api / relay-gateway 的非测试 Go 源码，提取 os.Getenv / os.LookupEnv 的键；
//   2. 键必须存在于 deploy/.env.example（运行环境内部变量走 allowlist）；
//   3. 键必须出现在 README 环境变量表中。
// 任一不满足即失败，避免「新增 env 只在代码里生效、部署模板没有」。

import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, extname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const envPath = resolve(rootDir, "deploy", ".env.example");
const readmePath = resolve(rootDir, "README.md");

const SCAN_DIRS = ["platform-api", "relay-gateway"];
const SKIP_DIRS = new Set(["vendor", "node_modules", "testdata", "admin_dist", "dist"]);

// 代码内部使用、不写进部署模板的变量：
//   - 进程运行环境与测试注入；
//   - 仅文档可选项（与 check-env-docs.mjs 的 DOC_ONLY_ALLOWLIST 一致）；
//   - 标准 OTEL SDK 变量，由运维按需注入；
//   - 旧版兼容别名（legacy CORS_ALLOW_ORIGIN，新配置用 CORS_ALLOWED_ORIGINS）。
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

  const sources = new Map(); // key -> 首个引用位置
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
