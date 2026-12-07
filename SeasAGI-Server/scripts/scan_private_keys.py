#!/usr/bin/env python3
"""Scan git-tracked text files and block private key material from entering the repo.

Covers two shapes:
  1. Private keys with a PEM header (-----BEGIN ... PRIVATE KEY-----)
  2. Bare PKCS#8 / DER base64 private keys without a PEM header (long MII... strings)

Shape 2 is the actual form of the waffo.md incident: with no PEM header, the usual
"grep BEGIN PRIVATE KEY" style check misses it, so this script detects it separately by length.
Only git-tracked files are scanned; untracked local credentials are handled by .gitignore and deployment rules.

By default the script scans its own repository (SeasAGI-Server); root-repo CI can use
`--root .` to cover the whole SeasAGI repository.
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

# Concatenated to avoid the script's own rule string being flagged as a hit.
PEM_PATTERN = re.compile("-----" + "BEGIN [A-Z0-9 ]*PRIVATE KEY-----")
# PKCS#8 / PKCS#1 DER base64 starts with MII; real private keys are usually far longer than 200 chars.
BARE_PATTERN = re.compile(r"\bMII[A-Za-z0-9+/]{200,}={0,2}\b")
# First line of the key body in a PEM private key (standard PEM wraps at 64 chars per line).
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
                # Report only the location and shape, never echo the matched content.
                findings.append((rel, idx + 1, "bare DER base64"))
                continue
            if PEM_PATTERN.search(line):
                # Code often contains formatted strings like "-----BEGIN ... PRIVATE KEY-----\n" + raw,
                # which are not key material. Only incriminate when a real base64 key body follows the header.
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
