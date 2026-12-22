# Data: JSON, YAML, CSV and URLs

`json`, `yaml`, `csv` and `http`. Without a query, the first three print the
structure of a file. With a query they run jq, built in.

## json and yaml

```sh
kx json package.json                             # paths, types, array lengths
kx json package.json '.dependencies | keys'
kx json data.json '.items[] | select(.size > 10) | .name' -r
kx json events.jsonl --slurp 'length'            # all values as one array
kx yaml .github/workflows/ci.yml '.jobs | keys'
kx yaml k8s.yaml 'select(.kind == "Service") | .metadata.name' -r
```

`-r` prints strings without quotes, `--csv` prints objects as CSV rows, and
`--arg name=value` binds `$name` in the query.

## csv

```console
$ kx csv sales.csv --limit 5
sales.csv: CSV, 250 B, 6 rows, 6 columns, sep ","
column   type    empty  distinct  values
id       int     0      6         1 .. 6
region   string  0      3         "east", "west", "north"
product  string  0      3         "widget", "gadget", "gizmo, large"
amount   float   1      5         15.25 .. 300
… truncated: lines 1-5 of 14 shown. next: kx csv sales.csv --limit 5 --offset 5
```

```sh
kx csv sales.csv 'map(select(.amount > 100)) | length'
kx csv sales.csv 'group_by(.region) | map({region: .[0].region, n: length})' --csv
```

A query sees the file as an array of row objects. Numeric and boolean columns
are typed. The others stay strings, so `007` keeps its zeros. The separator is
detected; `--sep` sets it, and `--no-header` names the columns `c1`, `c2`, ….

## http

```sh
kx http https://example.com                      # HTML as text
kx http 'https://go.dev/dl/?mode=json' --jq '.[0].version' -r
kx http https://example.com/logo.png -o logo.png
kx http head https://example.com                 # the headers only
kx http get https://example.com -H 'Accept-Language: fr'
```

## Long results

A result too long for one line is printed over several, and a query output up
to 4 KB is shown whole. In a larger one, long strings are clipped; `--width N`
shows more.

## Limits

- Outlines list object keys sorted, not in file order. YAML dates become strings
  (`2026-12-01`).
- A query stops after 100,000 results, or at `--timeout` (30 s).
- `http` only reads (GET and HEAD) and runs no JavaScript: a page built in the
  browser shows little text.
- A body over `--max-size` (10 MB) is cut (exit 8). Paging with `--offset`
  fetches the URL again; save the body with `-o` to page through it locally.
- Charsets other than UTF-8 and Latin-1 are not converted.
