# Benchmarks

These compare kx with a short script, not with dedicated tools such as ripgrep,
jq or ffmpeg.

`make bench` compares kx with the Python script an agent would typically write
for the same job (`bench/python`). Startup is the median of 100 runs, the rest
of 20. Measured on one machine, Linux amd64 under WSL 2, in December 2026:

| Task | kx | Python | Speedup |
|---|---|---|---|
| startup (`kx help`, `python3 -c pass`) | 5.0 ms | 14.7 ms | 2.9× |
| read lines 40-80 | 5.1 ms | 15.6 ms | 3.1× |
| regex search over `*.go` (this repository) | 11.7 ms | 27.4 ms | 2.3× |
| tree, depth 2, with sizes | 7.8 ms | 21.8 ms | 2.8× |
| unique exact edit (atomic, fsync) | 8.7 ms | 15.5 ms | 1.8× |
| run a program, 5000 lines, head + tail | 22.9 ms | 40.7 ms | 1.8× |

How to read them:

- Absolute times vary with the machine's load. An earlier run on the same
  machine measured startup at 2.7 ms for kx and 10.2 ms for Python (3.8×).
- kx `search` and `tree` also apply `.gitignore`; the Python scripts do not.
- The search output is 80% smaller (10.4 KB, not 53.6 KB): paths are printed
  once, and the output stops at 200 lines.
- The search corpus is this repository, so it grows with it.
- The tree-sitter runtime of `symbols` adds about 0.5 ms to every start and
  8.6 MB to the binary (see [DEPENDENCIES.md](../DEPENDENCIES.md)).
