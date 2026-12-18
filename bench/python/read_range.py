# SPDX-License-Identifier: Apache-2.0
# Typical agent script: print lines a..b of a file with numbers.
import sys
path, a, b = sys.argv[1], int(sys.argv[2]), int(sys.argv[3])
with open(path, encoding="utf-8", errors="replace") as f:
    for i, line in enumerate(f, 1):
        if i > b:
            break
        if i >= a:
            print(f"{i}\t{line.rstrip()}")
