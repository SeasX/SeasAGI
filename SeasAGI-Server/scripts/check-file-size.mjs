#!/usr/bin/env node
// Source line limit: prevent a single product source file from growing without bound and keep review/maintenance cheap.
// Only git-tracked .go / .ts / .tsx files are counted; dependencies, build outputs, generated dirs, and test files are skipped
// (test files are naturally long and don't count toward the product source limit).
//
// The threshold can be overridden with MAX_SOURCE_LINES (default 1500).
//
// FROZEN is the frozen list of "already over the limit but not yet split": matched by path suffix, valued at the line count when frozen.
// Frozen files may stay as-is but fail once they grow further; new files over the limit fail too.
// This lets CI block "continued growth" while giving existing files time to be split.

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

// Path suffix → frozen line count (the script counts with split(/\r?\n/), including a trailing empty line).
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
