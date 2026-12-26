#!/usr/bin/env python3
"""Run one disjoint shard of a Go package's top-level tests.

Discover with Go itself (including fuzz seed tests and examples), not filenames
or source parsing. Every top-level test is assigned exactly once; subtests
remain with their parent. Keep the package's normal go test working directory.
"""
import argparse
import re
import subprocess


def partition(names, index, total):
    return sorted(set(names))[index::total]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("package")
    parser.add_argument("index", type=int)
    parser.add_argument("total", type=int)
    args = parser.parse_args()
    if not 0 <= args.index < args.total:
        parser.error("expected 0 <= index < total")
    command = ["go", "test", "-race", "-timeout", "30m"]
    listing = subprocess.check_output(
        [*command, "-list", "^(Test|Example|Fuzz)", args.package], text=True
    )
    names = [
        line for line in listing.splitlines()
        if re.fullmatch(r"(?:Test|Example|Fuzz)\w*", line)
    ]
    if not names:
        raise SystemExit(f"No tests discovered in {args.package}:\n{listing}")
    selected = partition(names, args.index, args.total)
    print(
        f"{args.package} shard {args.index + 1}/{args.total}: "
        f"{len(selected)}/{len(names)} tests",
        flush=True,
    )
    if selected:
        pattern = "^(" + "|".join(map(re.escape, selected)) + ")$"
        subprocess.check_call([*command, "-json", "-run", pattern, args.package])


if __name__ == "__main__":
    main()
