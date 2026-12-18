# SPDX-License-Identifier: Apache-2.0
# Typical agent script: run a command, print head and tail of its output.
import subprocess, sys
p = subprocess.run(sys.argv[1:], capture_output=True, text=True, timeout=120)
lines = (p.stdout + p.stderr).splitlines()
print(f"exit {p.returncode}, {len(lines)} lines")
if len(lines) > 200:
    print("\n".join(lines[:50]))
    print(f"... {len(lines) - 200} lines omitted")
    print("\n".join(lines[-150:]))
else:
    print("\n".join(lines))
