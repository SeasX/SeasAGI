#!/usr/bin/env node
// 源码行数上限：阻止单个产品源文件无限膨胀，降低评审与维护成本。
// 只统计 git 跟踪的 .go / .ts / .tsx 文件，跳过依赖、产物、生成目录与测试文件
// （测试文件天然偏长，不计入产品源码上限）。
//
// 阈值可用 MAX_SOURCE_LINES 覆盖（默认 1500）。
//
// FROZEN 是「已超限但暂不拆分」的冻结清单：按路径后缀匹配，值是该文件冻结时的行数。
// 冻结文件允许保持原样，但一旦继续增长即失败；新文件超过上限同样失败。
// 这样 CI 可以阻断「继续膨胀」，同时给存量文件留出拆分时间。

import { execSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { extname } from "node:path";

const MAX_LINES = Number(process.env.MAX_SOURCE_LINES ?? 1500);
const SUFFIXES = new Set([".go", ".ts", ".tsx"]);
const SKIP_PARTS = new Set([
  "node_modules",
  "vendor",
  "dist",
  "admin_dist",
  ".git",
  "testdata",
  "reference",
]);

// 路径后缀 → 冻结行数（脚本按 split(/\r?\n/) 计数，包含末尾空行）。
const FROZEN = new Map([
  ["SeasAGI-Client/src-app/frontend/src/pages/SettingsPage.tsx", 1737],
]);

function isTestFile(rel) {
  return rel.endsWith("_test.go") || rel.endsWith(".test.ts") || rel.endsWith(".test.tsx");
}

function trackedFiles() {
  const raw = execSync("git ls-files -z", { encoding: "utf8" });
  return raw.split("\0").filter(Boolean);
}

function frozenLimit(rel) {
  for (const [suffix, limit] of FROZEN) {
    if (rel === suffix || rel.endsWith(`/${suffix}`)) return limit;
  }
  return null;
}

function main() {
  if (!Number.isFinite(MAX_LINES) || MAX_LINES <= 0) {
    console.error(`[file-size] 无效的 MAX_SOURCE_LINES=${process.env.MAX_SOURCE_LINES}`);
    process.exit(1);
  }

  const violations = [];
  const frozen = [];
  const thawable = [];
  for (const rel of trackedFiles()) {
    if (!SUFFIXES.has(extname(rel))) continue;
    if (isTestFile(rel)) continue;
    if (rel.split("/").some((part) => SKIP_PARTS.has(part))) continue;
    const lines = readFileSync(rel, "utf8").split(/\r?\n/).length;
    const limit = frozenLimit(rel);
    if (limit !== null) {
      if (lines > limit) {
        violations.push({ rel, lines, frozen: limit });
      } else {
        frozen.push({ rel, lines, limit });
        if (lines <= MAX_LINES) thawable.push(rel);
      }
      continue;
    }
    if (lines > MAX_LINES) violations.push({ rel, lines, frozen: null });
  }

  if (violations.length === 0) {
    console.log(`[file-size] OK: 新文件均未超过 ${MAX_LINES} 行（冻结 ${frozen.length} 个）。`);
    for (const rel of thawable) {
      console.log(`[file-size] 提示：${rel} 已回落到上限内，可从 FROZEN 移除。`);
    }
    return;
  }

  violations.sort((a, b) => b.lines - a.lines);
  console.error(`[file-size] 以下文件违反行数约束，请拆分：`);
  for (const item of violations) {
    const tail = item.frozen === null ? "" : `（冻结 ${item.frozen} 行，禁止继续增长）`;
    console.error(`  - ${item.rel}: ${item.lines} 行${tail}`);
  }
  process.exit(1);
}

main();
