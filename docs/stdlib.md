# psyduck standard library

The standard library is the built-in plugin — no `plugin {}` block needed. Every
resource here is available in any `.psy` file.

Rather than one resource per format (`write-tar`, `gz-lines`, `base64-encode`,
…), the stdlib is a small set of **generic primitives** whose behaviour is
driven by a shared codec and framing system. `recode { decode = "gzip|json" }`
replaces a dozen encode/decode items; `pick { path = [...] }` and
`pick-map { fields = {...} }` cover field extraction and reshaping; one `file`
resource reads *and* writes.

## The data model

Under the hood every message is decoded into one of two shapes:

- **Continuous** — array-like data referenced by index or linear pattern:
  bytes, strings, lists, and encoded byte forms (base64, gzip, …).
- **Discrete** — struct-like data referenced by key: JSON objects.

Selection mirrors this split, and the rule is used everywhere a resource names a
value inside a message:

- **`path = ["a","b","0"]`** walks discrete/object data by key (numeric segments
  index into continuous data).
- **`by = "<jq>"`** selects continuous/linear data with a jq expression.

### Codecs (`decode` / `encode`)

Codec-aware transformers take `decode` and `encode` chain specs. A chain is
`|`-separated and applies left-to-right on decode, right-to-left on encode:

| Codec | Meaning |
|---|---|
| `bytes` | raw bytes (identity) |
| `utf-8` / `ascii` / `latin1` | text; invalid bytes error (see `on-error`) |
| `json` / `json-pretty` | JSON object/list/scalar |
| `csv` | CSV row(s) → list |
| `base64` / `base64-url` / `hex` / `url` | binary/text encodings |
| `gzip` | compression |

Example: `decode = "gzip|json"` gunzips then parses JSON; `encode = "json|gzip"`
serializes then compresses.

### Framing (transports)

Transports cut a byte stream into messages with mutually-exclusive separators
plus grouping:

| Attribute | Required | Meaning |
|---|---|---|
| `sep` | one of these three | string separator |
| `sep-byte` | one of these three | single byte 0..255 |
| `sep-byte-index` | one of these three | fixed chunk size in bytes |
| `group` | no (default 0) | pieces per emitted message (`0`/`1` = one) |

Exactly one of `sep`, `sep-byte`, or `sep-byte-index` must be set.
Set `sep = ""` for whole-stream (one message). On write, the same options join
messages back together.

### Errors (`on-error`)

Codec-aware and text transformers take `on-error`: `"raise"` (default — surface
the error) or `"drop"` (swallow the failed message). The set is deliberately
small and open to more modes later.

---

## Producers

### Dev / testing

| Resource | Attributes |
|---|---|
| `constant` | `value`, `stop-after` |
| `sequence` | `start`, `step`, `stop-after` — arithmetic integer sequence |
| `generate` | `values` (list), `loop`, `stop-after` — emit literals |
| `ticker` | `interval-ms`, `format` (`unix`/`unix-ms`/`rfc3339`), `stop-after` |

### Transports

| Resource | Roles | Key attributes |
|---|---|---|
| `file` | produce + consume | `location` (path, `-` stdin/stdout, `--` stderr, or a socket URI), `follow` (tail), `append`, `create` (local files only), + framing |
| `socket` | produce + consume | `location` (`tcp://`/`udp://`/`unix://`), + framing |
| `listen` | produce | `location` (`tcp://`/`unix://`/`udp://`), `create` (Unix sockets), + framing |
| `request` | produce + consume | `url`, `method`, `headers`, `body`, `query-params`, `timeout-ms`, `success-codes`, `follow-redirects`, `interval-ms` |
| `http-listen` | produce | `address`, `path`, `method`, `status`, `reply`, `max-body-bytes`, `read-timeout-ms`, `write-timeout-ms`, `idle-timeout-ms` |

`produce "file" {}` reads; `consume "file" {}` writes — you write files the way
you read them, and POST the way you GET.

For Unix sockets, set `create = true` only on `listen` to remove a stale
socket file before binding. Both `produce` and `consume` dial when using
`socket` or a `file` with a socket URI. They reject `create = true` and
leave the listener's path alone.

When a `socket` or `file` resource dials a socket URI, it retries refused
connections and missing Unix sockets for up to `connect-timeout` (default
`"3s"`), waiting `connect-backoff` (default `"50ms"`) between attempts.
This lets the dialing pipeline start before its listener. Set
`connect-timeout = 0` to dial once. Cancellation stops the wait. Local files
and standard streams still open once. Retries apply only to establishing
the connection, so no messages are replayed.

`request`'s consumer and `fetch` (below) both build one HTTP request per
message: each message decodes as JSON into the same attributes as the block
itself and is layered over it — a message can set `url`, add or override a
header, or leave everything to the block. Whatever neither sets falls back
to GET, a 30s timeout, success on 200, and redirects followed. A bare
`request` consumer defaults to POST instead of GET.

---

## Consumers

`trash` discards everything. Writing is done by the dual-role transports above
(`file`, `socket`, `request`).

---

## Transformers

### Shape (codec-aware)

| Resource | Attributes | Purpose |
|---|---|---|
| `recode` | `decode`, `encode` | universal format converter |
| `pick` | `path` \| `by`, `decode`, `encode` | extract one value |
| `pick-map` | `fields = { dst = [src,path] }` | reshape into a new object |
| `set` | `values = { field = literal }` | add/overwrite fields |
| `drop` | `fields = [..]` | remove fields |
| `slice` | `start`, `stop`, `step` | sub-range of continuous data |
| `chunk` | `size`, `keep-tail` | fixed windows → list |
| `every` | `step`, `size` | sliding windows → list |
| `render` | `engine` (`template`/`printf`/`jq`), `format` | format a message |

### HTTP

| Resource | Attributes | Purpose |
|---|---|---|
| `fetch` | `url`, `method`, `headers`, `body`, `query-params`, `timeout-ms`, `success-codes`, `follow-redirects`, `on-error` | build and perform a request per message (see request composition above), emit the response body |

`fetch` is the transformer counterpart to `request`'s consumer: same
per-message request composition, but the response body becomes the
transformed message, unencoded, for a follow-on `jq`/`pick`/`pick-map` stage
to reshape rather than being discarded.

### jq escape hatches

| Resource | Attributes |
|---|---|
| `jq` | `expression` — full reshape |
| `filter` | `expression` — drop when false/null |

### Keyed

| Resource | Attributes |
|---|---|
| `dedupe` | `by` \| `path`, `window` |
| `uniq` | `by` \| `path` — drop consecutive duplicates |
| `batch` | `size` — collect into a JSON array |

### Flow control

| Resource | Attributes |
|---|---|
| `wait` | `milliseconds` |
| `throttle` | `per-second` |
| `head` | `count` |
| `tail` | `skip` |
| `sample` | `rate` |

### Text (string-domain)

`split`, `join`, `replace`, `regex`, `trim`, `upper`, `lower`, `hash`. All take a
string `decode` (default `utf-8`); rune-vs-byte behaviour is the codec's
contract, and invalid bytes follow `on-error`.

### Dev / testing

`inspect` (`prefix`, `output`), `assert` (`expression`, `message`),
`count` (`every`, `prefix`).

---

## Example: data → local socket → meta-producer

One pipeline generates producer HCL and writes it to a unix socket; another
listens on that socket and uses the stream as its `produce-from` description.
Many writers can fan into one listener. A NUL byte separates the multiline
HCL blocks on both sides.

```hcl
# generator: turn a sequence into produce {} blocks, write to a socket
produce "sequence" "pages" { stop-after = 50 }

transform "render" "cfg" {
  engine = "template"
  decode = "bytes"
  format = <<-EOF
  produce "request" "page" {
    url        = "https://api.example.com/items?page={{.}}"
    stop-after = 1
  }
  EOF
}

consume "socket" "meta" {
  location = "unix:///tmp/psyduck-meta.sock"
  sep-byte = 0
}

pipeline "config-gen" {
  produce   = [produce.sequence.pages]
  transform = [transform.render.cfg]
  consume   = [consume.socket.meta]
}

# consumer: read configs off the socket, run them as producers
produce "listen" "meta-in" {
  location = "unix:///tmp/psyduck-meta.sock"
  create   = true
  sep-byte = 0
}

consume "file" "results" {
  location = "results.jsonl"
  sep      = "\n"
}

pipeline "scrape" {
  produce-from = produce.listen.meta-in
  consume      = [consume.file.results]
}
```
