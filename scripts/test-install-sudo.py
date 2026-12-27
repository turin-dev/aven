#!/usr/bin/env python3
"""Check that install-server.sh reaches its first question through sudo on a terminal.

Run as a regular user with passwordless sudo. Nothing is installed: the installer asks before it
changes anything, and this test presses Ctrl-C at the first question. sudo needs "Defaults use_pty"
(the default on Ubuntu 24.04) to cover the background case. Under sudo-rs, piping into "sudo sh" has to
stop with the advice to use plain "sh" instead.
"""
import os
import pty
import select
import subprocess
import sys
import time

SCRIPT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "install-server.sh")
QUESTION = b"Language"
ADVICE = b"Pipe it into plain 'sh' instead"


def shows(expected, command):
    pid, fd = pty.fork()
    if pid == 0:
        os.environ.update(TERM="xterm", LC_ALL="C")
        os.execvp("sh", ["sh", "-c", command, "sh", SCRIPT])
    output = b""
    deadline = time.monotonic() + 30
    while expected not in output and time.monotonic() < deadline:
        if not select.select([fd], [], [], 1)[0]:
            continue
        try:
            data = os.read(fd, 4096)
        except OSError:  # the terminal closed: the installer exited
            break
        if not data:
            break
        output += data
    found = expected in output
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
# sudo-rs prints its version to stderr
version = subprocess.run(
    ["sudo", "-V"], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True
).stdout.split("\n")[0]
print(version)
cases = [
    ("regular user", 'sh "$1"; exit $?', QUESTION),
    ("piped into sudo sh", 'cat "$1" | sudo sh; exit $?', ADVICE if "sudo-rs" in version else QUESTION),
]
failed = False
for name, command, expected in cases:
    ok, output = shows(expected, command)
    print(f"{'ok' if ok else 'FAILED'}: {name}")
    if not ok:
        failed = True
        print(output)
sys.exit(failed)
