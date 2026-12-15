#!/usr/bin/env python3
"""Scan Go package dependency relations inside this repo and write to 1.txt."""

import argparse
import os
import re
import sys
from collections import defaultdict

ROOT = os.path.dirname(os.path.abspath(__file__))
MODULE = "github.com/kumo-go/turalyon"
# Dropped from the dependency graph unless --with-foundation is set.
FOUNDATION_PREFIXES = ("libutil/", "libsite/")

IMPORT_LINE = re.compile(r'^\s*(?:_\s+|\w+\s+)?"([^"]+)"')
GO_FILE = re.compile(r'\.go$')

# pkg dir (relative) -> set of internal pkg dirs it imports
deps = defaultdict(set)
# pkg dir -> set of external modules it imports
ext_deps = defaultdict(set)
# pkg dir -> set of internal pkg dirs that import it (reverse)
rdeps = defaultdict(set)

skip_dirs = {"web", "web-old", "node_modules", ".git", "bin"}


def pkg_name(dirpath):
    rel = os.path.relpath(dirpath, ROOT)
    return "." if rel == "." else rel.replace(os.sep, "/")


def parse_imports(path):
    internal, external = set(), set()
    in_block = False
    with open(path, encoding="utf-8", errors="ignore") as f:
        for line in f:
            s = line.strip()
            if s.startswith("import ("):
                in_block = True
                continue
            if in_block and s == ")":
                in_block = False
                continue
            if in_block or s.startswith("import "):
                m = IMPORT_LINE.match(s)
                if not m:
                    continue
                imp = m.group(1)
                if imp.startswith(MODULE + "/"):
                    sub = imp[len(MODULE):].lstrip("/")
                    internal.add(sub)
                elif imp.startswith(MODULE) or imp == MODULE:
                    internal.add(".")
                elif "." in imp.split("/")[0] and not imp.startswith("golang.org") \
                        and not imp.startswith("google.golang.org") and "internal" not in imp.split("/"):
                    external.add(imp)
                elif not imp.startswith(("golang.org", "google.golang.org")):
                    pass
    return internal, external


def ignore_foundation(pkg):
    return pkg.startswith(FOUNDATION_PREFIXES)


def main():
    parser = argparse.ArgumentParser(description="Scan internal Go package dependencies.")
    parser.add_argument(
        "--with-foundation",
        action="store_true",
        help="count libutil and libsite imports (ignored by default)",
    )
    args = parser.parse_args()

    pkg_of_file = {}
    for dirpath, dirnames, filenames in os.walk(ROOT):
        dirnames[:] = [d for d in dirnames if d not in skip_dirs and not d.startswith(".")]
        go_files = [fn for fn in filenames if GO_FILE.search(fn)]
        if not go_files:
            continue
        pkg = pkg_name(dirpath)
        for fn in go_files:
            internal, external = parse_imports(os.path.join(dirpath, fn))
            deps[pkg] |= internal
            ext_deps[pkg] |= external
            pkg_of_file[os.path.join(dirpath, fn)] = pkg

    # drop self-import (same package files)
    for pkg in deps:
        deps[pkg].discard(pkg)
        if not args.with_foundation:
            deps[pkg] = {d for d in deps[pkg] if not ignore_foundation(d)}

    # build reverse deps
    for pkg, its in deps.items():
        for target in its:
            rdeps[target].add(pkg)

    all_pkgs = sorted(set(deps) | set(rdeps))

    lines = []
    lines.append("=" * 100)
    note = "libutil and libsite imports ignored" if not args.with_foundation else "libutil and libsite imports included"
    lines.append("Module dependency scan  (repo: %s, module: %s, %s)" % (ROOT, MODULE, note))
    lines.append("=" * 100)
    lines.append("")

    lines.append("[Section 1] Packages with ZERO internal dependencies  ->  extraction candidates (libtly)")
    lines.append("-" * 100)
    zero = [p for p in all_pkgs if not deps.get(p)]
    for p in zero:
        n_ext = len(ext_deps.get(p, ()))
        lines.append("  %-22s external deps: %d" % (p, n_ext))
    lines.append("")

    lines.append("[Section 2] Packages with few internal dependencies (<= 2)  ->  near-independent candidates")
    lines.append("-" * 100)
    for p in all_pkgs:
        d = deps.get(p, ())
        if 0 < len(d) <= 2:
            lines.append("  %-22s depends on: %s" % (p, ", ".join(sorted(d)) or "-"))
    lines.append("")

    lines.append("[Section 3] Full dependency table: each package -> internal packages it imports")
    lines.append("-" * 100)
    for p in all_pkgs:
        d = sorted(deps.get(p, ()))
        fan_in = len(rdeps.get(p, ()))
        if d:
            lines.append("  %-22s (fan-in %d) -> %s" % (p, fan_in, ", ".join(d)))
        else:
            lines.append("  %-22s (fan-in %d) -> (none)" % (p, fan_in))
    lines.append("")

    lines.append("[Section 4] Reverse dependency table: each package <- packages importing it")
    lines.append("-" * 100)
    for p in all_pkgs:
        r = sorted(rdeps.get(p, ()))
        if r:
            lines.append("  %-22s <- %s" % (p, ", ".join(r)))
        else:
            lines.append("  %-22s <- (nobody)" % p)
    lines.append("")

    lines.append("[Section 5] libtly/* current usage (who imports libtly today)")
    lines.append("-" * 100)
    for p in all_pkgs:
        hit = [d for d in deps.get(p, ()) if d.startswith("libtly/")]
        if hit:
            lines.append("  %-22s uses: %s" % (p, ", ".join(sorted(hit))))
    lines.append("")

    lines.append("[Section 6] Top internal packages by fan-in (hardest to extract)")
    lines.append("-" * 100)
    for p in sorted(all_pkgs, key=lambda x: -len(rdeps.get(x, ()))):
        n = len(rdeps.get(p, ()))
        if n >= 3:
            lines.append("  %-22s fan-in: %d" % (p, n))
    lines.append("")

    lines.append("[Section 7] Top external dependencies of zero-dep packages")
    lines.append("-" * 100)
    ext_all = defaultdict(set)
    for p in zero:
        for e in ext_deps.get(p, ()):
            ext_all[e].add(p)
    for e in sorted(ext_all, key=lambda x: (-len(ext_all[x]), x)):
        lines.append("  %-55s used by %d zero-dep pkg(s)" % (e, len(ext_all[e])))
    lines.append("")

    out = os.path.join(ROOT, "1.txt")
    with open(out, "w", encoding="utf-8") as f:
        f.write("\n".join(lines))
    print("done: %d packages, wrote %d lines to %s" % (len(all_pkgs), len(lines), out))


if __name__ == "__main__":
    sys.exit(main())
