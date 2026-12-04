#!/usr/bin/env python3
"""扫描 git 跟踪的文本文件，阻断私钥材料入库。

覆盖两类形态：
  1. 带 PEM 头的私钥（-----BEGIN ... PRIVATE KEY-----）
  2. 无 PEM 头的裸 PKCS#8 / DER base64 私钥（长 MII... 串）

第 2 类是 waffo.md 事故的实际形态：没有 PEM 头，常见的
「grep BEGIN PRIVATE KEY」式检查会漏报，因此这里按长度特征单独检出。
只扫描 git 跟踪的文件；未跟踪的本地凭据由 .gitignore 与部署规范约束。

默认扫描脚本所在仓库（SeasAGI-Server）；根仓库 CI 可用
`--root .` 覆盖为整个 SeasAGI 仓库。
"""

import argparse
import os
import re
import subprocess
import sys

DEFAULT_ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))

SKIP_DIRS = {".git", "node_modules", "vendor", "dist", "build", "testdata", "admin_dist"}
SKIP_SUFFIXES = (
    ".png", ".jpg", ".jpeg", ".gif", ".ico", ".pdf", ".woff", ".woff2",
    ".ttf", ".zip", ".gz", ".db", ".sqlite", ".lock", ".sum",
)

# 拼接是为了避免脚本自身的规则字符串被自己判为命中。
PEM_PATTERN = re.compile("-----" + "BEGIN [A-Z0-9 ]*PRIVATE KEY-----")
# PKCS#8 / PKCS#1 DER 的 base64 以 MII 开头；真实私钥通常远超 200 字符。
BARE_PATTERN = re.compile(r"\bMII[A-Za-z0-9+/]{200,}={0,2}\b")
# PEM 私钥的密钥体首行（标准 PEM 为 64 字符一行）。
PEM_BODY_PATTERN = re.compile(r"^[A-Za-z0-9+/=]{64,}$")


def tracked_files(root):
    raw = subprocess.check_output(["git", "-C", root, "ls-files", "-z"])
    return [p for p in raw.decode("utf-8", "replace").split("\0") if p]


def should_skip(path, self_rel):
    if path == self_rel:
        return True
    parts = path.split("/")
    if any(part in SKIP_DIRS for part in parts):
        return True
    return path.lower().endswith(SKIP_SUFFIXES)


def main():
    parser = argparse.ArgumentParser(description="Scan tracked files for private key material.")
    parser.add_argument("--root", default=DEFAULT_ROOT, help="repository root (default: script parent)")
    args = parser.parse_args()

    root = os.path.abspath(args.root)
    if not os.path.isdir(root):
        print(f"private-key scan: root not found: {root}", file=sys.stderr)
        return 2
    self_rel = os.path.relpath(os.path.abspath(__file__), root)

    findings = []
    files = tracked_files(root)
    for rel in files:
        if should_skip(rel, self_rel):
            continue
        try:
            with open(os.path.join(root, rel), encoding="utf-8", errors="replace") as fh:
                lines = fh.read().splitlines()
        except OSError:
            continue

        for idx, line in enumerate(lines):
            if BARE_PATTERN.search(line):
                # 只报位置与形态，绝不回显命中内容。
                findings.append((rel, idx + 1, "bare DER base64"))
                continue
            if PEM_PATTERN.search(line):
                # 代码里常有 "-----BEGIN ... PRIVATE KEY-----\n" + raw 之类的格式化
                # 字符串，它不是密钥材料。只有头后面跟着真实 base64 密钥体才定罪。
                following = lines[idx + 1 : idx + 4]
                if any(PEM_BODY_PATTERN.match(next_line.strip()) for next_line in following):
                    findings.append((rel, idx + 1, "PEM private key block"))

    if findings:
        print("Private key material detected in tracked files:", file=sys.stderr)
        for rel, lineno, kind in findings:
            print(f"  {rel}:{lineno} ({kind})", file=sys.stderr)
        print("Rotate the key immediately and remove it from git history.", file=sys.stderr)
        return 1

    print(f"private-key scan: clean ({len(files)} tracked files under {root})")
    return 0


if __name__ == "__main__":
    sys.exit(main())
