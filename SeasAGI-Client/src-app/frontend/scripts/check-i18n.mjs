#!/usr/bin/env node
// i18n copy consistency check (pure Node, no third-party dependencies).
//
// Checks:
//   1. The key sets of the four locales (zh-CN / en / ja / ko) must be identical (report both missing and extra keys);
//   2. No key may have an empty string value;
//   3. The set of {{name}} placeholders for the same key must match across all four locales;
//   4. Values must not contain single-brace placeholders (e.g. {name}), which would break interpolation.
// On failure, print details and exit with code 1.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const rootDir = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const localesDir = resolve(rootDir, "src", "i18n", "locales");
const LOCALES = ["zh-CN", "en", "ja", "ko"];
const BASE_LOCALE = "zh-CN";
const PLACEHOLDER_RE = /\{\{([a-zA-Z0-9_]+)\}\}/g;
const SINGLE_BRACE_RE = /(?<!\{)\{[a-zA-Z0-9_]+\}(?!\})/;

const errors = [];

function loadLocale(locale) {
  const path = resolve(localesDir, `${locale}.json`);
  return JSON.parse(readFileSync(path, "utf8"));
}

function placeholders(value) {
  const found = new Set();
  for (const match of value.matchAll(PLACEHOLDER_RE)) {
    found.add(match[1]);
  }
  return found;
}

function sorted(values) {
  return [...values].sort();
}

function main() {
  const dicts = Object.fromEntries(
    LOCALES.map((locale) => [locale, loadLocale(locale)])
  );

  const baseKeys = new Set(Object.keys(dicts[BASE_LOCALE]));

  for (const locale of LOCALES) {
    const keys = new Set(Object.keys(dicts[locale]));

    const missing = sorted([...baseKeys].filter((key) => !keys.has(key)));
    const extra = sorted([...keys].filter((key) => !baseKeys.has(key)));
    if (missing.length > 0) {
      errors.push(`[key] ${locale} 缺少 ${missing.length} 个 key:`);
      for (const key of missing) errors.push(`  - ${key}`);
    }
    if (extra.length > 0) {
      errors.push(`[key] ${locale} 多出 ${extra.length} 个 key:`);
      for (const key of extra) errors.push(`  + ${key}`);
    }

    for (const [key, value] of Object.entries(dicts[locale])) {
      if (typeof value !== "string") {
        errors.push(`[type] ${locale}:${key} 的值不是字符串`);
        continue;
      }
      if (value.trim() === "") {
        errors.push(`[empty] ${locale}:${key} 的值为空字符串`);
        continue;
      }
      if (SINGLE_BRACE_RE.test(value)) {
        errors.push(`[brace] ${locale}:${key} 含单花括号占位符: ${value}`);
      }
    }
  }

  // Placeholder set consistency (only compare keys present in all four locales).
  for (const key of baseKeys) {
    const perLocale = new Map();
    let complete = true;
    for (const locale of LOCALES) {
      const value = dicts[locale][key];
      if (typeof value !== "string") {
        complete = false;
        break;
      }
      perLocale.set(locale, sorted(placeholders(value)));
    }
    if (!complete) continue;

    const reference = perLocale.get(BASE_LOCALE).join(",");
    for (const locale of LOCALES) {
      if (perLocale.get(locale).join(",") !== reference) {
        errors.push(
          `[placeholder] ${key} 占位符不一致: ${BASE_LOCALE}=[${reference}] ${locale}=[${perLocale
            .get(locale)
            .join(",")}]`
        );
      }
    }
  }

  if (errors.length > 0) {
    console.error(`[check-i18n] 发现 ${errors.length} 个问题:`);
    for (const line of errors) console.error(line);
    process.exit(1);
  }

  console.log(
    `[check-i18n] OK: ${LOCALES.length} 份语言、${baseKeys.size} 个 key，key/空值/占位符全部一致。`
  );
}

main();
