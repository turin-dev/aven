#!/usr/bin/env python3
"""Check that install-server.sh reaches its first question through sudo on a terminal.

Run as a regular user with passwordless sudo. Nothing is installed: the installer asks before it
changes anything, and this test presses Ctrl-C at the first question. sudo needs "Defaults use_pty"
(the default on Ubuntu 24.04) to cover the background case.
"""
import os
import pty
import select
import sys
import time

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "install-server.sh")
QUESTION = b"Language"
CASES = {
    "regular user": 'sh "$1"; exit $?',
    "piped into sudo sh": 'cat "$1" | sudo sh; exit $?',
}


def reaches_question(command):
    pid, fd = pty.fork()
    if pid == 0:
        os.environ.update(TERM="xterm", LC_ALL="C")
        os.execvp("sh", ["sh", "-c", command, "sh", SCRIPT])
    output = b""
    deadline = time.monotonic() + 30
    while QUESTION not in output and time.monotonic() < deadline:
        if not select.select([fd], [], [], 1)[0]:
            continue
        try:
            data = os.read(fd, 4096)
        except OSError:  # the terminal closed: the installer exited
            break
        if not data:
            break
        output += data
    found = QUESTION in output
    if found:
        time.sleep(1)
        try:
            os.write(fd, b"\x03")
            time.sleep(1)
        except OSError:
            pass
    os.close(fd)  # hangs up whatever still runs on the terminal
    os.waitpid(pid, 0)
    return found, output.decode(errors="replace")


if os.getuid() == 0:
    sys.exit("run as a regular user with passwordless sudo")
failed = False
for name, command in CASES.items():
    ok, output = reaches_question(command)
    print(f"{'ok' if ok else 'FAILED'}: {name}")
    if not ok:
        failed = True
        print(output)
sys.exit(failed)
