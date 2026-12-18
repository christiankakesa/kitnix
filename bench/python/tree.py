# SPDX-License-Identifier: Apache-2.0
# Typical agent script: directory tree to a depth, with aggregated sizes.
import os, sys
root, depth = sys.argv[1], int(sys.argv[2])
def size_of(path):
    total = files = 0
    for dp, dn, fn in os.walk(path):
        dn[:] = [d for d in dn if not d.startswith(".")]
        for n in fn:
            if not n.startswith("."):
                total += os.path.getsize(os.path.join(dp, n)); files += 1
    return total, files
def walk(path, level, indent):
    entries = sorted(e for e in os.listdir(path) if not e.startswith("."))
    for e in entries:
        p = os.path.join(path, e)
        if os.path.isdir(p):
            s, n = size_of(p)
            print(f"{indent}{e}/ {n} files, {s} B")
            if level < depth:
                walk(p, level + 1, indent + "  ")
        else:
            print(f"{indent}{e} {os.path.getsize(p)} B")
s, n = size_of(root)
print(f". {n} files, {s} B")
walk(root, 1, "")
