# SPDX-License-Identifier: Apache-2.0
# Typical agent script: regex search in files matching a glob, skipping VCS dirs.
import fnmatch, os, re, sys
pattern, root, glob = re.compile(sys.argv[1]), sys.argv[2], sys.argv[3]
count = 0
for dirpath, dirnames, filenames in os.walk(root):
    dirnames[:] = sorted(d for d in dirnames if d not in (".git", "node_modules", "vendor"))
    for name in sorted(filenames):
        if not fnmatch.fnmatch(name, glob):
            continue
        path = os.path.join(dirpath, name)
        try:
            with open(path, encoding="utf-8", errors="replace") as f:
                for i, line in enumerate(f, 1):
                    if pattern.search(line):
                        print(f"{path}:{i}: {line.rstrip()}")
                        count += 1
        except OSError:
            pass
print(f"{count} matches")
