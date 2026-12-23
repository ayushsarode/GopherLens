# GopherLens

GopherLens is a Go code review tool. It looks for the kinds of problems that
compile cleanly and pass `go vet` but still bite in production: a `defer`
inside a loop, an error that loses its chain, a `WaitGroup.Add` racing with
`Wait`, an HTTP call with no timeout.

Findings carry a severity, a category and a concrete suggestion, so the output
works both as a review checklist and as a CI gate.

## Status

Early and deliberately small: eight rules, a CLI, text, table and JSON output,
an interactive review mode, and an extensible rule registry. The foundation is
built on Go's own analysis framework, so rules can grow without changing the
engine.

## Requirements

- Go 1.26 or newer to build the tool
- The `go` command must be on `PATH` at runtime, since packages are loaded
  through `go list` (export data and build settings come from the local
  toolchain)

## Build and install

To put `gopherlens` on your `PATH`, install it into your Go binary directory
(`GOBIN`, or `$(go env GOPATH)/bin` by default) and make sure that directory is
on `PATH`:

```sh
go install ./cmd/gopherlens
```

For a local build only:

```sh
go build -o bin/gopherlens ./cmd/gopherlens
```

Or run it directly:

```sh
go run ./cmd/gopherlens scan ./...
```

## Usage

```sh
gopherlens scan [flags] [packages...]   # analyze packages (default: ./...)
gopherlens rules [flags]                # list available rules
gopherlens version                      # version + Go toolchain
gopherlens help
```

`gopherlens ./...` is shorthand for `gopherlens scan ./...`.

### Flags for `scan`

| Flag | Default | Meaning |
| --- | --- | --- |
| `-format` | `tui` | `tui` (interactive), `table`, `text` or `json` |
| `-min-severity` | `low` | `low`, `medium` or `high` |
| `-exclude` | none | comma-separated rule IDs to disable |
| `-tests` | `false` | also analyze `_test.go` files |
| `-include-generated` | `false` | also report findings in generated files (`// Code generated ... DO NOT EDIT.`, such as `*.pb.go`), which are skipped by default |
| `-no-color` | `false` | disable terminal styling; keep table borders |
| `-timeout` | `5m` | overall scan timeout (`0` disables it; negative durations are invalid) |
| `-target-go` | `auto` | Go version to compare `go.mod` against for upgrade suggestions (`1.27`); `auto` asks the `go` toolchain, `off` disables |
| `-config` | `.gopherlens.json` if present | project config file (see below) |
| `-baseline` | none | hide findings recorded in this baseline file; report only new ones |
| `-write-baseline` | none | record every current finding in this file and exit |
| `-ai-model` | `deepseek-ai/deepseek-v4.1-flash-1214` | GMI Cloud model for AI fixes (enabled by `GMICLOUD_API_KEY`; see below) |

`gopherlens scan -h` and `gopherlens rules -h` print the corresponding flags to stderr and exit `0`.

### Modernizing and Go version upgrades

Two rules keep code current with the Go it can use:

- **`modernize`** runs the `golang.org/x/tools` modernize suite (the checks
  gopls offers): range over int, `min`/`max`, `slices.Contains`,
  `strings.SplitSeq`, `WaitGroup.Go`, `errors.AsType`, `new(expr)` and more.
  Each check suggests only what the file's Go version allows (the `go`
  directive in `go.mod`, or a `//go:build go1.N` line), and most carry an
  automatic fix. Findings are named per check, such as `modernize/rangeint`;
  `-exclude modernize` or `//gopherlens:ignore modernize` covers them all.
- **`goversion`** handles the case where the toolchain is newer than
  `go.mod`, for example go 1.27 installed and `go 1.26` declared. The suite
  runs a second time as if the module declared the newer version, and every
  suggestion only that run makes is reported where it applies
  (`with go 1.27: … (stringsseq)`), together with one finding on the `go`
  line of `go.mod`:

  ```
  go.mod:3:1: low: go.mod declares go 1.22; the toolchain supports go 1.27, which would
  enable 6 modernization(s): newexpr 2, stringsseq 2, errorsastype 1, waitgroupgo 1 [goversion]
  ```

  That finding's fix raises the directive (keeping `1.27` or `1.27.0` style, and
  removing a `toolchain` line the new version would make invalid). After the
  rescan, the suggestions turn into `modernize` findings with fixes, so in the
  review: select the go.mod finding, `a`, `y`, then `/ modernize` and `A`.
  Raising the directive means the module needs that toolchain to build, so
  it is never applied in bulk without you choosing it.

The target version comes from `go env GOVERSION` (the toolchain that builds
the project); `-target-go 1.26` picks another, `-target-go off` disables it.

### Silencing findings

**Inline**, for a single accepted exception. The reason is optional but
reviewers will thank you for it:

```go
//gopherlens:ignore errorcompare exact match is intended: Read returns io.EOF itself
if err == io.EOF {

resp, err := http.Get(url) //gopherlens:ignore httpdefaultclient,errorwrap
```

On its own line, a directive covers the next line, and the whole statement or
declaration when one starts there (above a `func` it covers the function). After
code, it covers only that line. `all` names every rule.
`//gopherlens:ignore-file rule reason` anywhere in a file covers the file.

**Config file**: `.gopherlens.json` in the directory you scan from (or
`-config path`) holds settings the whole team shares. Flags given on the
command line win; `-exclude` adds to the file's list. Unknown keys are errors,
so typos do not pass silently.

```json
{
  "exclude": ["ctxfirst"],
  "minSeverity": "low",
  "tests": false,
  "includeGenerated": false,
  "baseline": ".gopherlens-baseline.json",
  "ignore": [
    { "paths": ["internal/legacy/**"], "reason": "scheduled for deletion" },
    { "paths": ["*_mock.go", "**/testdata/**"], "rules": ["errorwrap"] }
  ]
}
```

A path pattern without `/` matches the file name at any depth, as in
`.gitignore`; `**` matches any number of directories.

**Baseline**, to adopt gopherlens on an existing codebase without fixing
everything first:

```sh
gopherlens scan -write-baseline .gopherlens-baseline.json ./...   # once; commit the file
gopherlens scan -format text -baseline .gopherlens-baseline.json ./...   # in CI: only new findings fail
```

Findings are matched by rule, file, message and the text of their source
line, not by line number, so editing code above a baselined finding does not
make it reappear, while a second copy of the same problem is still reported.
Fix a baselined finding and it simply stops matching; rewrite the baseline to
drop it from the file.

Silenced findings are counted, never invisible: the summary prints
`N suppressed by ignore directives or config; M hidden by the baseline`, and
the review header shows `N hidden`.

A rule that fails or panics on a package no longer aborts the scan: its
results for that package are dropped, the failure is listed with the package
errors (`e` in the review), and the scan exits `2` as incomplete.

### Scan exit codes and reports

| Code | Meaning |
| --- | --- |
| `0` | scan completed, no findings |
| `1` | scan completed, findings were reported |
| `2` | scan failed or was incomplete (invalid flags, missing target, package load or type errors, timeout, or report write failure) |

If a package fails to load or type-check, GopherLens still reports findings
from the packages it analyzed. **Package errors take precedence over findings:**
the scan exits `2` even if it found issues or no packages could be analyzed.
Targets are still loaded and type-checked when `-exclude` or `-min-severity`
filters out every rule. Use the built binary in CI when you need the exact exit
code; `go run` does not preserve the program's nonzero exit codes.

- Text and table modes write findings and suggestions to stdout and the summary
  to stderr. Clean scans print only the summary.
- Table mode keeps `file:line:column` together when it fits, wraps messages,
  and lists each rule's suggestion once. On narrow terminals, each finding
  stacks the location, severity and rule, and message in a single cell.
  Output redirected to a file or pipe uses a 120-column budget without color.
- JSON mode writes a single document to stdout with `tool`, `version`,
  `packages` (number analyzed), `findings` (an array, empty if none), and
  `summary`. When there are package errors, `loadErrors` contains an array of
  diagnostic strings. Otherwise the field is omitted. The summary counts only
  findings, not package errors.
- All formats send warnings and diagnostics to stderr. If the scan fails before
  producing a result (for example, on invalid flags), there is no report.
- `tui` (the default) opens an interactive review session on a terminal. When
  stdout is a pipe, a file or a CI log, it prints the table instead — silently,
  unless `-format tui` was passed explicitly. Exit codes are unchanged.

### Interactive review

```sh
gopherlens scan ./...
```

`tui` shows the findings in a list beside a detail pane with the message,
suggestion and a source snippet around the reported line. Findings that carry
a machine-applicable patch are marked with `✦` in the list, and their Diff tab
renders the real patch. Everything is rendered with Bubble Tea and Lip Gloss;
the static `table` format uses Lip Gloss without an event loop.

| Key | Action |
| --- | --- |
| `j` / `k`, `↓` / `↑` | next / previous finding |
| `g` / `G`, `home` / `end` | first / last finding |
| `pgup` / `pgdown` | jump one page |
| `/` | search by rule, file, message or category |
| `s` / `f` | cycle the severity filter: all, medium and above, high |
| `x` | show only findings that have an automatic fix (marked `✦`) |
| `1` / `2` / `3` | detail, diff and rule tabs |
| `tab` | switch focus between the list and the detail pane |
| `i` | hide the selected finding for this session |
| `a` | apply the suggested fix (asks for confirmation with `y`/`n`); generates an AI fix for report-only findings when `GMICLOUD_API_KEY` is set |
| `A` | apply every available fix in the current view at once (one `y`/`n` confirmation), then rescan |
| `r` | rescan with the original options |
| `y` | copy the suggestion to the clipboard (OSC 52) |
| `o` | open the finding in `$VISUAL` / `$EDITOR` |
| `e` | list package errors (only when the scan is incomplete) |
| `?` | show or hide the key list |
| `esc` | back: close help or errors, clear the search, clear the filters, return focus to the list; quits when there is nothing left |
| `q` | quit |

When packages fail to load or type-check, the header shows
`incomplete: N package error(s)` in red, and `e` lists them.

#### Applying fixes

For rules that emit a patch (`errorwrap` rewrites `%v`/`%s` to `%w`,
`errorcompare` rewrites `err == target` to `errors.Is(err, target)` and adds
the import, and the signature-compatible `io/ioutil` replacements), the
Detail tab says so under the message and the Diff tab shows the exact change with red deletions and
green insertions, and `a` applies it after a `y`/`n` confirmation. Patches are
bound to the scanned file content by a SHA-256 hash: if the file changed since
the scan, nothing is written and the UI asks you to press `r` to rescan. After
every apply the session rescans automatically, so sibling fixes in the same
file refresh and the list always reflects the code on disk. `r` also works on
its own; a rescan resets session ignores, which refer to the previous scan.

`A` applies every available fix in the current view at once, after a single
`y`/`n` confirmation. Fixes in the same file are merged into one patch
(identical edits apply once); stale or overlapping fixes are skipped and
counted in the status line. The batch respects the search, severity and fixable filters
and session ignores (so `/ errorwrap` then `A` fixes one rule), and includes AI fixes already generated — generating
new ones stays per-finding with `a`.

Fixes that would change behavior (such as `ioutil.ReadDir`, whose replacement
returns a different type) stay report-only unless AI-assisted fixes are
enabled (see below).

#### AI-assisted fixes

Rules without a deterministic patch can still get a fix from a model, via
[GMI Cloud](https://www.gmicloud.ai/en)'s OpenAI-compatible inference API.
AI fixes are built into the review: they activate automatically when
`GMICLOUD_API_KEY` is set (the older `GMI_API_KEY` name still works). Scans stay deterministic and offline, and nothing is
sent anywhere until you press `a` on a finding.

```sh
export GMICLOUD_API_KEY=...   # create one in the GMI Cloud console: Settings → API Keys
gopherlens scan ./...
```

On a finding without a patch, `a` asks the model for one (the header shows
`asking AI…` and keys are locked until it answers). The result lands in the
Diff tab with the status `AI fix ready: review the diff, then press a to
apply`. A second `a` runs the normal `y`/`n` confirmation, writes the file
and rescans — and the rescan type-checks the patched code, so a broken AI
patch shows up immediately as a package error.

Safety is the same as for deterministic fixes: the model only returns
`oldText`/`newText` snippets, each must occur exactly once in the file, edits
must not overlap, and the patch is bound to the file content by hash. If the
model cannot propose a safe change, the status line explains why instead of
writing anything.

The default model is `deepseek-ai/deepseek-v4.1-flash-1214`; override it with
`GMICLOUD_MODEL` or `-ai-model`, which wins (any chat model from the GMI catalog, e.g.
`-ai-model deepseek-ai/DeepSeek-V4-Pro`). Files larger than 100 KB
are refused, and each AI request — including retries — is bounded by 2
minutes. Transient API failures (rate limits, `503` when no worker is
available, and Cloudflare edge errors such as `522`) usually mean a
serverless cold start: they are retried up to three times with growing
backoff (honoring `Retry-After`) before the status line reports a failure.
Authentication rejections — even when GMI's router wraps them in a `503` —
fail immediately with a hint to check `GMICLOUD_API_KEY`.

**Privacy and cost:** pressing `a` on a report-only finding (with
`GMICLOUD_API_KEY` set) sends the finding (rule, message, suggestion, location)
and the full content of that one file to `api.gmi-serving.com`. Your API key
is read from `GMICLOUD_API_KEY` and sent only as an Authorization header. Normal
GMI Cloud inference billing applies to each request. Without `GMICLOUD_API_KEY`,
GopherLens makes no network calls at all.

The layout is responsive: below 100 columns the list stacks above the details,
and below 24x10 the program asks for a larger terminal. With the detail pane
focused, `j`/`k` scroll the snippet instead of changing the selection.
Long locations are shortened from the left so the file name and line number
stay visible. `-no-color` drops all styling (bold included) but keeps the
box-drawing borders.

`-timeout` covers each scan (the initial one and every rescan); the review
session itself waits for the user. Quitting keeps the usual exit codes, so
`tui` still works as a CI gate. The exit code and the final summary reflect
the initial scan, not fixes applied during the session.

### Examples

```sh
gopherlens scan ./...                       # interactive review (default; AI fixes with GMICLOUD_API_KEY)
gopherlens scan -format table ./...         # static table
gopherlens scan -min-severity medium ./internal/...
gopherlens scan -format json ./... | jq '.summary'
gopherlens scan -exclude ctxfirst,ioutil ./...
```

Text output (`gopherlens scan -format text ./...`):

```text
internal/server.go:42:9: medium: HTTP request uses http.DefaultClient, which has no timeout; a stalled request can block indefinitely [httpdefaultclient]
    suggestion: use an http.Client with an explicit Timeout, or pass a context with a deadline
```

Table output (`gopherlens scan -format table ./...`; also what the default
TUI prints when piped):

```text
╭──────────────┬──────────┬──────────────┬─────────────────────────────────────────────────────────────────────────╮
│ LOCATION     │ SEVERITY │ RULE         │ MESSAGE                                                                 │
├──────────────┼──────────┼──────────────┼─────────────────────────────────────────────────────────────────────────┤
│ main.go:5:12 │ low      │ errorcompare │ Direct error comparison with !=; use errors.Is if wrapped errors should │
│              │          │              │ also match.                                                             │
│ main.go:6:16 │ low      │ errorcompare │ Direct error comparison with ==; use errors.Is if wrapped errors should │
│              │          │              │ also match.                                                             │
╰──────────────┴──────────┴──────────────┴─────────────────────────────────────────────────────────────────────────╯

Suggestions:
  errorcompare  use errors.Is(err, target) or !errors.Is(err, target) for wrapped errors; keep == or != for exact
                matches
```

## Rules

| ID | Severity | Category | What it reports |
| --- | --- | --- | --- |
| `ctxfirst` | low | style | `context.Context` is not the first parameter |
| `deferinloop` | medium | bug | a loop can reach the same `defer` again before the function returns |
| `errorcompare` | low | error-handling | direct error comparisons (except `nil` and `io.EOF`); consider `errors.Is` only if wrapped errors should match |
| `errorwrap` | low | error-handling | `fmt.Errorf` prints an error with `%v`/`%s` without wrapping that operand |
| `httpdefaultclient` | medium | reliability | request through `http.DefaultClient`, which has no timeout |
| `ioutil` | low | style | use of the deprecated `io/ioutil` package |
| `regexpinloop` | low | performance | repeated compilation of a constant pattern in a loop body, condition, or post statement |
| `wgadd` | medium | concurrency | `go wg.Add(...)` or a potentially positive `Add` on a shared `sync.WaitGroup` in a goroutine literal |

Rules are intentionally narrow and evidence-based: each diagnostic points at
the exact expression that triggers it, and none of them guesses at runtime
state.

## Architecture

A hand-drawn Excalidraw version of this diagram, including the fix and AI flow,
lives in [`architecture.excalidraw`](architecture.excalidraw): drag it
onto [excalidraw.com](https://excalidraw.com) to view, edit, or export PNG/SVG.

```mermaid
flowchart TD
    cli[cmd/gopherlens] --> cliPkg[internal/cli]
    cliPkg --> engine[internal/engine]
    engine --> rules[internal/rules]
    engine --> packages["go/packages (x/tools)"]
    engine --> diag[internal/diag]
    rules --> diag
    rules --> analysis["go/analysis (x/tools)"]
    cliPkg --> report[internal/report]
    report --> diag
    cliPkg --> tui[internal/tui]
    cliPkg --> ai[internal/ai]
    ai --> diag
    ai --> fix
    tui --> diag
    tui --> fix[internal/fix]
    tui --> diff[internal/diff]
    engine --> fix
    tui --> bubbles["bubbletea + lipgloss (charm.land)"]
```

| Package | Responsibility |
| --- | --- |
| `cmd/gopherlens` | Thin entry point; delegates to `internal/cli`. |
| `internal/cli` | Flag parsing, exit codes, signal/timeout handling, wiring. |
| `internal/engine` | Loads packages, runs analyzers, filters by severity, dedupes and sorts; materializes suggested fixes into content-bound patches. |
| `internal/rules` | Rule registry (metadata + analyzers) and all analysis logic. |
| `internal/diag` | Shared finding model: severity, category, sorting, summaries, fix edits. |
| `internal/fix` | Verifies patches against the scanned content (SHA-256) and applies them atomically; drops imports left unused. |
| `internal/diff` | Line diffs with context hunks for the Diff tab. |
| `internal/report` | Text, table and JSON rendering, color detection. |
| `internal/tui` | Interactive review session: navigation, filtering, source snippets, applying fixes and rescanning. |
| `internal/ai` | Opt-in GMI Cloud client that turns report-only findings into content-bound candidate patches. |

### Execution flow

1. `cli.Run` parses flags and builds an `engine.Options` value.
2. `engine.Run` validates the registry, selects rules by severity and exclusions,
   and loads packages with `packages.Load` (syntax, type info, type sizes, module info).
3. The engine records package errors in `LoadErrors` and skips packages it
   cannot analyze.
4. Each analyzable package is processed by a bounded worker pool. Within a
   package, rules run sequentially; diagnostics are translated into
   `diag.Finding` values using the registry metadata.
5. Findings are deduplicated (test variants can analyze the same file twice)
   and sorted by file/line/column/rule.
6. `internal/report` renders text, a table or JSON, and `internal/tui` opens the
   interactive review session. The CLI checks for write failures
   and `LoadErrors` before using the finding count to choose the exit code.

### Why `go/analysis`?

Rules are written as `analysis.Analyzer` values. That gives each rule a `Pass`
with syntax trees, type information and a `Report` callback, and it keeps the
door open to facts, suggested fixes and standard tooling later. The engine
implements a small driver because it needs severity/category metadata and
custom output, which `singlechecker` does not offer.

### False positives

The rule set follows a "high signal, explicit location" rule: if a rule cannot
point at the exact expression that is wrong, it does not ship. Each analyzer
has `analysistest` fixtures that include both violating and safe cases,
including similar-looking code that must not match (for example a
caller-supplied `*http.Client`, a `defer` inside a function literal in a loop,
a local variable named `ioutil`).

`deferinloop` checks control flow within each function. For example, a retry
loop that registers cleanup only on success and immediately breaks can safely
keep the resources alive for use after the loop. A `break` that exits only a
`switch` or an inner loop may still allow the same `defer` to repeat.

## Adding a rule

1. Add an analyzer in `internal/rules`, with `Name` equal to the intended rule
   ID and a non-empty `Doc`.
2. Register it in `registry` in `internal/rules/rules.go` with title, category,
   severity and a suggestion.
3. Add a package under `internal/rules/testdata/src/<name>/` and a test in
   `internal/rules/rules_test.go` using `analysistest.Run`.
4. Run `go test ./...` and `gopherlens scan ./...` (the tool scans itself).

`rules.Validate` fails fast if an analyzer's name disagrees with its registry
ID, if an ID is duplicated, or if prerequisite analyzers are declared (the
driver does not run prerequisites).

## Testing

```sh
go test ./...        # unit tests, analysistest fixtures and CLI end-to-end tests
go vet ./...
```

The test suite covers:

- every analyzer against `analysistest` fixtures (positive and negative cases)
- registry integrity (unique IDs, sorted output, analyzer/ID agreement)
- the engine end to end on temporary modules (findings, severity filtering,
  exclusions, ill-typed packages, unmatched patterns)
- text, table and JSON formatting and severity JSON round-tripping
- the CLI (exit codes, JSON validity, rule listing, warnings)
- the review model (navigation, filtering, wide and stacked layouts, source
  snippets, terminal-size guards)

## Known limitations

- Analysis is intra-procedural. Aliases are not tracked: `c := http.DefaultClient`
  followed by `c.Get(...)` is not reported.
- All rules skip packages with type errors; the scan exits `2`.
- `deferinloop` checks for a path back to a `defer`, not whether a condition
  can be true twice at runtime. It assumes calls can return.
- `errorwrap` only inspects constant formats with explicit arguments. It does not
  infer whether distinct expressions refer to the same error.
- `wgadd` checks call sites, not the runtime counter or the order of `Wait` calls.
- Test files are opt-in because test helpers legitimately do things production
  code should not (for example short-timeout HTTP calls).
- `modernize` keeps facts within a package: a pointer helper such as
  `func intPtr(v int) *int` is recognized for `new(expr)` only where it is
  declared, not at call sites in other packages.
- Directives naming an unknown rule, and directives or baseline entries that
  no longer match anything, are not reported yet.
- `errorwrap`, `errorcompare` and the signature-compatible `io/ioutil`
  replacements carry automatic fixes; other rules report suggestions as text. Fixes apply only while
  the file is unchanged since the scan (verified by hash), and the JSON report
  format does not include patches.
- `tui` needs a terminal for stdout and an interactive stdin; redirected output
  falls back to the table. Source snippets are read from the scan directory, so
  findings in generated or vendored trees may show `source unavailable`.

## Roadmap

- Config file, inline suppressions and a findings baseline for incremental adoption
- More rules: `context` cancellation, `http.Response.Body`/`sql.Rows` closing,
  unbounded goroutines, `time.Timer` leaks, `math/rand` in security contexts
- Broader `analysis.SuggestedFix` coverage so `gopls` and editors can apply
  fixes beyond the review UI
- SARIF output for code-scanning integrations
- Cross-package facts for interprocedural rules