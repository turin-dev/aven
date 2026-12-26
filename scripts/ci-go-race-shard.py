#!/usr/bin/env python3
"""Run one disjoint shard of a Go package's top-level tests.

Discover with Go itself (including fuzz seed tests and examples), not filenames
or source parsing. Every top-level test is assigned exactly once; subtests
remain with their parent. Keep the package's normal go test working directory.
"""
import argparse
import json
from pathlib import Path
import re
import subprocess
from statistics import median


def partition(names, index, total, weights=None):
    """Longest-processing-time scheduling, using historical seconds only as hints."""
    if not 0 <= index < total:
        raise ValueError("expected 0 <= index < total")
    weights = weights or {}
    fallback = median(weights.values()) if weights else 1.0

    def cost(name):
        return max(0.05, weights.get(name, fallback))

    shards = [[] for _ in range(total)]
    loads = [0.0] * total
    for name in sorted(set(names), key=lambda name: (-cost(name), name)):
        target = min(range(total), key=lambda i: (loads[i], len(shards[i]), i))
        shards[target].append(name)
        loads[target] += cost(name)
    return sorted(shards[index])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("package")
    parser.add_argument("index", type=int)
    parser.add_argument("total", type=int)
    parser.add_argument("--no-race", action="store_true", help="run regular tests instead of race tests")
    args = parser.parse_args()
    if not 0 <= args.index < args.total:
        parser.error("expected 0 <= index < total")
    command = ["go", "test", "-timeout", "30m"]
    if not args.no_race:
        command.append("-race")
    listing = subprocess.check_output(
        [*command, "-list", "^(Test|Example|Fuzz)", args.package], text=True
    )
    names = [
        line for line in listing.splitlines()
        if re.fullmatch(r"(?:Test|Example|Fuzz)\w*", line)
    ]
    if not names:
        raise SystemExit(f"No tests discovered in {args.package}:\n{listing}")
    # Recorded from a full successful run; new tests get an estimated weight.
    # No tests are filtered by this file, and unknown names are still discovered.
    timings = json.loads(Path(__file__).with_name("ci-go-race-weights.json").read_text())
    package_name = args.package.rsplit("/", 1)[-1]
    selected = partition(names, args.index, args.total, timings.get(package_name))
    print(
        f"{args.package} shard {args.index + 1}/{args.total}: "
        f"{len(selected)}/{len(names)} tests",
        flush=True,
    )
    if selected:
        pattern = "^(" + "|".join(map(re.escape, selected)) + ")$"
        # Reuse compilation artifacts, never a previous test result.
        subprocess.check_call([*command, "-count=1", "-json", "-run", pattern, args.package])


if __name__ == "__main__":
    main()
