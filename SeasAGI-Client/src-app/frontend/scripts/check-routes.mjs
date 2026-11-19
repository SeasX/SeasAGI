#!/usr/bin/env node
// Route reachability check (pure Node, no third-party dependencies).
//
// Background: P1-1 "enterprise portal is dead code" — the sidebar has an entry,
// but the route redirects back to home, which neither type checking nor Go tests
// catch. This script turns "every sidebar entry must land on a real page" into a
// CI-enforceable gate:
//   1. Parse every `to` path of navEntries in Layout.tsx;
//   2. Parse <Route path=... element=...> in App.tsx;
//   3. Sidebar paths must exist, and element must not be <Navigate ...> (redirects count as unreachable).
// On failure, print details and exit with code 1.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const layoutPath = resolve(rootDir, "src", "components", "Layout.tsx");
const appPath = resolve(rootDir, "src", "App.tsx");

const errors = [];

const layout = readFileSync(layoutPath, "utf8");
const app = readFileSync(appPath, "utf8");

// Sidebar entries: { to: "/path", ... }
const navPaths = new Set();
for (const match of layout.matchAll(/\bto:\s*"([^"]+)"/g)) {
  const path = match[1];
  if (path.startsWith("/")) navPaths.add(path);
}

// Route table: <Route path="/path" element={<Component ... />} />
const routes = new Map();
for (const match of app.matchAll(/<Route\s+path="([^"]+)"\s+element=\{<([A-Za-z0-9_]+)/g)) {
  routes.set(match[1], match[2]);
}

if (navPaths.size === 0) {
  errors.push("未从 Layout.tsx 解析到任何侧栏路径，检查脚本正则或文件结构是否变化");
}
if (routes.size === 0) {
  errors.push("未从 App.tsx 解析到任何路由，检查脚本正则或文件结构是否变化");
}

for (const path of [...navPaths].sort()) {
  // "/" may also be registered as an index or an exact path.
  const component = routes.get(path) ?? (path === "/" ? routes.get("/") : undefined);
  if (!component) {
    errors.push(`侧栏入口 ${path} 没有对应路由`);
    continue;
  }
  if (component === "Navigate") {
    errors.push(`侧栏入口 ${path} 被重定向，页面不可达`);
  }
}

// token-market subpages do not appear directly in the sidebar but should still be reachable: spot-check the entry pages.
for (const required of ["/token-market", "/token-market/create"]) {
  if (!routes.has(required)) {
    errors.push(`缺少路由 ${required}`);
  }
}

if (errors.length > 0) {
  console.error("Route reachability check failed:");
  for (const message of errors) console.error(`  - ${message}`);
  process.exit(1);
}

console.log(`route check: ${navPaths.size} nav entries reachable (${routes.size} routes)`);
