#!/usr/bin/env python3
"""Records a real terminal session for the docs videos. See README.md.

usage: record.py <scenario.json> <out.json> -- <command that opens a shell, e.g. ssh -tt …>

A scenario is {"cols", "rows", "steps"}. Steps run in order:
  {"type": "text"}      type the text like a person would, then press Enter ("enter": false to leave it)
  {"keys": "\u001b[B"}  send keys at once, for example an arrow or Enter ("\r") in a menu
  {"wait": "regex"}     read output until the pattern appears ("timeout" in seconds, default 60)
  {"pause": 1.5}        let the viewer read
  {"clear": true}       wipe the recording so far (setup that viewers do not need)
  {"chapter": "name"}   note the current time; render.mjs prints these as chapter times
"""
import json
import random
import sys
import time

import pexpect


def main():
    scenario_path, out_path = sys.argv[1:3]
    command = sys.argv[sys.argv.index("--") + 1:]
    scenario = json.load(open(scenario_path))
    cols, rows = scenario.get("cols", 100), scenario.get("rows", 28)
    events, start = [], time.monotonic()

    class Tape:
        def write(self, data):
            events.append([round(time.monotonic() - start, 3), "o", data])

        def flush(self):
            pass

    child = pexpect.spawn(command[0], command[1:], dimensions=(rows, cols), encoding="utf-8", codec_errors="replace")
    child.logfile_read = Tape()
    child.delaybeforesend = 0

    def drain(seconds):
        end = time.monotonic() + seconds
        while (left := end - time.monotonic()) > 0:
            try:
                child.read_nonblocking(65536, timeout=left)
            except pexpect.TIMEOUT:
                return
            except pexpect.EOF:
                return

    for step in scenario["steps"]:
        if "type" in step:
            for ch in step["type"]:
                child.send(ch)
                drain(random.uniform(0.03, 0.08))
            drain(0.4)
            if step.get("enter", True):
                child.send("\r")
        elif "wait" in step:
            try:
                child.expect(step["wait"], timeout=step.get("timeout", 60))
            except (pexpect.TIMEOUT, pexpect.EOF) as err:
                print(f"no match for {step['wait']!r}: {type(err).__name__}\n{(child.before or '')[-3000:]}", file=sys.stderr)
                sys.exit(1)
        elif "pause" in step:
            drain(step["pause"])
        elif "keys" in step:
            child.send(step["keys"])
        elif "clear" in step:
            drain(0.3)
            events.clear()
            start = time.monotonic()
        elif "chapter" in step:
            events.append([round(time.monotonic() - start, 3), "c", step["chapter"]])
    child.close(force=True)
    json.dump({"cols": cols, "rows": rows, "events": events}, open(out_path, "w"), ensure_ascii=False)
    print(f"{out_path}: {len(events)} events, {events[-1][0]:.0f}s")


main()
