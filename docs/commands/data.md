# Data: JSON, YAML, CSV, PDF and URLs

`json`, `yaml`, `csv`, `pdf`, `http` and `ws`. Without a query, the first three print the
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

The outline shows one example of a text field: `string "A-1041"`. When its values
repeat and there are only a few, it shows all of them, so there is no need to ask for
them with a query: `string, one of "paid", "pending"`, or `string, always "EUR"`.

`-r` prints strings without quotes, `--csv` prints objects as CSV rows, and
`--arg name=value` binds `$name` in the query. `--with name=file` binds it to the
content of another file, in any of the three formats:

```sh
kx json cart.json --with p=prices.csv \
  '($p | map({(.sku): .price}) | add) as $price | .items[] | $price[.sku]'
```

The end of the file's name tells the format: `.csv`, `.tsv` and `.tab` give an array of
rows, as `kx csv` does without flags; `.yaml` and `.yml` are YAML, and all else is JSON.
A file with several values, such as JSON lines or a list of numbers, gives an array of
them. A table of numbers needs a name that tells its format. `--slurp`, `--sep` and
`--no-header` are for the main file only. All files of a query can have 256 MB together.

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

A text column shows three of its values, or all of them when they repeat and there
are only a few: compare with `distinct`. Blank cells are counted under `empty`, not
shown; a query returns them as they are, `""` or spaces.

A query sees the file as an array of row objects. Numeric and boolean columns
are typed. The others stay strings, so `007` keeps its zeros. The separator is
detected, and a `.tsv` or `.tab` file with tabs is split at them; `--sep` sets it.
`--no-header` names the columns `c1`, `c2`, ….

## pdf

```sh
kx pdf text standard.pdf --pages 3:5             # the text of these pages
kx pdf text standard.pdf --find '(?i)loudness'   # only the lines that match, with their page
kx pdf info standard.pdf                         # what the file is, without its text
```

```console
$ kx pdf text report.pdf --pages 3
== page 3 of 5 ==
Results

Day 1  -23.1 LUFS
Day 2  -22.8 LUFS
It’s louder.
$ kx pdf text report.pdf --pages 1 --find 'measured twice' -C 0
p1: The loudness was measured
p1: twice, on two days.
1 match in 2 of 5 lines
```

`text` shows the text of a PDF, page by page.

- **`--pages`** takes `7`, `3:5`, `3:`, `-2:` for the last two, or several: `2,5:9`.
- **`--find`** looks for a regex (RE2) and shows each line that matches with the 2 lines
  before and after it; `-C N` sets how many. A match may go over the end of one line, also
  in a word that is broken there. If it would only match over more lines, or over the end
  of a page, a hint says so. No match gives exit code 1.
- **Order:** the lines come as the file has them. In most files that is the order of
  reading, one column after the other. Two spaces in a line stand for a wide gap, as
  between the columns of a table.
- **Never wrong in silence:** a letter of which the file does not say what it is becomes
  `�`, and a note says on which pages. This is so for some fonts of Chinese, Japanese and
  Korean. Where a letter is likely but not sure, a note says so, too. Other notes name the
  pages without text, those that cannot be read as a whole, and text that is left out
  because a viewer does not show it: outside of the page, or in a layer that is switched
  off. Comments that a viewer opens on demand are counted, not shown.
- **Forms:** what is filled in comes after the text of its page, also where the file
  leaves it to the viewer to draw it, or has an empty drawing of it. A password shows as
  `********`.
- **Limits:** 2,000,000 letters or 16 MB of text on one page; more gives exit code 8.
- **Scans** have no text. kx does not read pictures.
- **Encrypted** files that open without a password are read like any other. One that needs
  a password, or whose encryption is not a standard one, gives exit code 4 and the reason.
- With `--json`, `lines` has the `page` and `text` of each line; with `--find`, `found`
  has the `page`, `line`, `text` and `match`.

`info` tells what a PDF file is before you spend time on it:

```console
$ kx pdf info mixed.pdf
mixed.pdf: PDF 1.4, 5 pages, 595x842 pt and 1 other size
title: Loudness (draft)
author: Ada
text: on 2 of 5 pages; none on pages 2:3,5
```

- **Text:** a page without text is a scan or a drawing. A page with nothing but one
  symbol, used once or many times, may count as one, because in many files a space
  looks like that. A page counts as having text also if the text is hidden, lies
  outside of the page, or is in a form field or a comment whose appearance is in the
  file. If a part of a page cannot be read and the rest has no text, kx names the page.
- **Encrypted:** kx says so, and whether the author allows to copy text. If the file needs
  a password, or its encryption is not a standard one, the title cannot be read, and in
  some files not even the number of pages. With `--json`, `locked` is true then; else
  `may_copy` tells what the author allows.
- **Damaged:** if the table of the objects is wrong, kx looks for the objects itself and
  says so, as it does if some objects cannot be read. If pages are missing, it tells how
  many the file should have.
- **Size:** that of the first page as it is shown, in points of 1/72 inch. A4 is
  595x842.
- Nothing in a file is run or fetched. A file can have 1 GB; reading stops after a
  minute, or after `--timeout`, and at 1.5 GB of memory beside the file.

## http

```sh
kx http https://example.com                      # HTML as text
kx http https://example.com/terms --find '(?i)refund|cancel'   # only the lines that match
kx http 'https://go.dev/dl/?mode=json' --jq '.[0].version' -r
kx http https://example.com/standard.pdf         # the text of a PDF, page by page
kx http https://example.com/logo.png -o logo.png
kx http head https://example.com                 # the headers only
kx http get https://example.com -H 'Accept-Language: fr'
V=$(kx http 'https://go.dev/dl/?mode=json' --jq '.[0].version' -r -q)
```

`-q` leaves out the status line, and the final URL after a redirect, so a script gets
the result alone. When the exit code is not 0, the status is there. `ws` has it too,
where a `--jq` query that finds nothing, or only `null`, then exits 1.

`--find` looks for a regex (RE2) in what kx would show: the text of a page, its source
with `--html`, or indented JSON. It fetches the page once and shows each line that
matches with the 2 lines before and after it; `-C N` sets how many.

A PDF is recognised, whatever the server calls it, and shown as [`kx pdf text`](#pdf)
shows it, with the same notes; `-q` keeps them, as they say what is missing. `--find`
gives the page of each match. With `--json`, each of the `lines` has a `page` and a
`text`. kx needs the whole file: one larger than `--max-size` (10MB) gives exit code 8, and
the message says which size is enough. One that is damaged or cannot be decrypted gives exit code 4,
and can still be saved with `-o`. `--timeout` counts for the download, and again for
reading the text. To read only some pages, save the file with `-o` and use
`kx pdf text --pages`.

```console
$ kx http https://example.com/terms --find '(?i)refund' -C 1
200 OK, text/html; charset=utf-8, 48.2 KB in 85ms
211- 7. Cancellation
212: You may ask for a refund within 14 days of the purchase.
213- The request must be made in writing.
1 match in 1 of 562 lines
```

- The numbers are those of the whole page: `--offset 200` without `--find` reads on from
  line 201. With `--find`, `--offset` skips lines of its output.
- A long line is cut around each match, so a page on one line shows them all. `--width`
  shows more.
- No match gives exit code 1. When the page has typeset quotes, hyphens or spaces where
  the regex has plain ones, a hint says so.
- With `--json`, `found` has the `line`, `text` and `match` of each line; `match` is false
  for the lines around.
- `--find` cannot be combined with `--jq`, `-o` or `head`.

`--links` writes the address after the text of each link, as in `the full terms
<https://example.com/terms>`. Menus stay left out; `--html` has them.

A page without text says so, and whether a script probably draws it: kx runs no
scripts, so use the site's API or a browser. A site that wants to check your browser
first gives a page that is not the one you asked for, and a note says so. Another
note tells you when many lines are a number alone, as the style sheet may draw their
labels. Fractions in formulas are written as `(a+b)/2`. Soft hyphens and zero-width
spaces, which cannot be seen, are left out.

After a timeout (exit 6), the message says how far the request got: no connection,
connected without an answer, or how much of the body arrived.

Up to 5 redirects are followed. When you give a public address, none may lead to
your machine or a private network (exit 4): a web page must not choose what kx
reads there. When you give a private one, such as `http://localhost:3000`, all are
followed. Behind a proxy, kx does not see where a host name leads, and checks
only an IP address written in the URL. Another server does not learn the address that
the redirect came from: kx sends it a `Referer` only if you give one with `-H`. A
`Host` that you give is only for the server that you name.

## ws

Opens a WebSocket, sends messages, shows the answers and closes:

```sh
kx ws wss://example.com/api -s '{"op":"ping"}'   # one answer per message sent
kx ws wss://example.com/feed -n 0 -t 5s          # listen for 5 seconds
```

`--until` waits for the message a jq condition is true for, and `--jq` then
applies to that message alone; if the query finds nothing in it, as in an error
reply, the message itself is shown. This is what the Chrome DevTools protocol needs,
where events arrive between a call and its answer. With a browser or WebView
started with `--remote-debugging-port=9222`:

```console
$ kx http http://127.0.0.1:9222/json --jq '.[] | .webSocketDebuggerUrl' -r -q
ws://127.0.0.1:9222/devtools/page/C0A9173531E3
$ kx ws ws://127.0.0.1:9222/devtools/page/C0A9173531E3 -s '{"id":1,"method":"Runtime.evaluate","params":{"expression":"document.title"}}' --until '.id == 1' --jq .result.result.value -r
sent 1, received 1 message, 65 B in 2ms
Hello kx
```

A screenshot, straight to an image file:

```sh
kx ws ws://127.0.0.1:9222/devtools/page/ID -s '{"id":1,"method":"Page.captureScreenshot"}' --until '.id == 1' --jq .result.data --base64 -o shot.png
```

Several `-s` go out at once, so a screenshot can be taken before the script ahead of
it is done. `--wait` sends each message only after the reply to the one before:

```sh
kx ws ws://127.0.0.1:9222/devtools/page/ID --wait -s '{"id":1,"method":"Runtime.evaluate","params":{"expression":"scrollTo(0, 700)"}}' -s '{"id":2,"method":"Page.captureScreenshot"}' --until '.id == 2' --jq .result.data --base64 -o shot.png
```

The reply to a click or to `Page.navigate` comes before the new page is there.
`--wait-for N=COND` also waits, after the `-s` with that number (the first is 1), for a
message the jq condition is true for. Here a page is measured at the size of a phone,
then the one its link leads to, then the first again. The size ends with the
connection, so it takes one call:

```sh
kx ws ws://127.0.0.1:9222/devtools/page/ID -s '{"id":1,"method":"Page.enable"}' -s '{"id":2,"method":"Emulation.setDeviceMetricsOverride","params":{"width":390,"height":844,"deviceScaleFactor":1,"mobile":true}}' -s '{"id":3,"method":"Runtime.evaluate","params":{"expression":"document.querySelector(\"a\").click()"}}' -s '{"id":4,"method":"Runtime.evaluate","params":{"expression":"document.title + \" \" + innerWidth"}}' -s '{"id":5,"method":"Runtime.evaluate","params":{"expression":"history.back()"}}' -s '{"id":6,"method":"Runtime.evaluate","params":{"expression":"document.title + \" \" + innerWidth"}}' --wait-for '3=.method == "Page.loadEventFired"' --wait-for '5=.method == "Page.loadEventFired" or .params.type == "BackForwardCacheRestore"' --jq 'select(.id == 4 or .id == 6).result.result.value'
```

`--rawfile name=file` binds `$name` to the text of a file, as in jq. Each `-s` is then
a jq expression for one message, so a script of several lines needs no escaping:

```sh
kx ws ws://127.0.0.1:9222/devtools/page/ID --rawfile js=check.js -s '{id:1,method:"Runtime.evaluate",params:{expression:$js}}' --until '.id == 1' --jq .result.result.value
```

A text is sent as it is, so `-s '$js'` sends the text of the file, without the byte
order mark it may start with.

- With `--wait`, the reply is the JSON message with the same `id` and without a
  `method`, so give each message its own `id`. One without an `id` is not waited for;
  without `--wait-for`, at least one must have it. If a reply has an `.error`, what comes after it is not
  sent, and the exit code is 7. An exception in a script is no such error: DevTools
  reports it in `.result.exceptionDetails`.
- `--wait` alone ends at the last reply, or once all is sent if the last message has
  no `id`. If `--until` or `--count` is met earlier, the rest is still sent in order.
- `--wait-for` turns `--wait` on. The reply and the message may come in either order.
  Wait for each event a step causes: one that comes late counts for the next step.
  After the last `-s` it says when to stop, so it does not go with `--until` or
  `--count` there, and an error reply is exit code 7.
- Going back, Chrome may restore the page from its cache. It then sends no
  `Page.loadEventFired`, but a `Page.frameNavigated` with the type
  `BackForwardCacheRestore`.
- DevTools sends page events only once `Page.enable` is done. If it goes out at once
  with a quick `Page.navigate`, such as to `about:blank`, `Page.loadEventFired` never
  comes: use `--wait` or `--wait-for`.
- Without `--until` and `--wait`, each message counts as an answer, events included.
  When events are on, name the answer with `--until`.
- An error reply is an answer too, with exit code 0: look at its `.error`. Only
  `--wait` stops at one that is not the last, and `--wait-for` at the last too.
- Each call is a new connection. Send what belongs together, such as
  `Page.enable` and `Page.reload`, in one call with several `-s`.
- No `Origin` header is sent, as DevTools refuses unknown ones. For a server that
  wants one: `-H 'Origin: https://example.com'`.
- There is no `--offset`: another page would send the messages again. What is not
  shown is in a file, named with the `kx read` call for it. `-o FILE` saves the
  `--jq` results whole, or without `--jq` all text messages. Use it rather than
  `> file`, which gets the shortened output. If the query finds nothing, or
  only `null`, the file is not written and the exit code is 1.
- Exit code 6 means the time ran out before the expected answer, and 7 that the
  server closed first or refused. The messages received until then are shown.
- After 10 MB of messages the call stops with exit code 8; `--max-size` sets another
  limit.

## Long results

A result too long for one line is printed over several, and a query output up
to 4 KB is shown whole, as is a page of `http`. In a larger one, long strings and
lines are clipped, and a hint says how to see more, such as the `--width N` that
shows them whole.

## Limits

- Outlines list object keys sorted, not in file order. YAML dates become strings
  (`2026-12-01`).
- "Only a few" values are at most 8, of up to 30 characters each and 120 together.
- A query stops after 100,000 results, or at `--timeout` (30 s).
- `http` only reads (GET and HEAD) and runs no JavaScript: a page built in the
  browser shows little text.
- A body over `--max-size` (10 MB) is cut (exit 8). Paging with `--offset`
  fetches the URL again; save the body with `-o` to page through it locally.
- `ws` sends text messages only, without compression. Binary messages are counted
  and measured, not shown or saved.
- Charsets other than UTF-8 and Latin-1 are not converted.
