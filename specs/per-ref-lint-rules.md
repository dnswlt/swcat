# Lint rules per ref, scan settings per server

Status: ready for implementation.

## Problem

swcat serves several revisions of one catalog when it reads from git: the
default branch, tags, other branches, and `edit/…` branches for edit sessions.
For each ref, `loadStoreData` reads `swcat.yml` and the Starlark link scripts
from that ref's own store (`internal/web/server.go`, `internal/config/config.go`).
A ref's entities and its configuration always match.

`lint.yml` is the exception. `createLinter` (`cmd/swcat/main.go`) reads it
once at startup, from the default ref, and the server applies that single
`Linter` to every ref. When rules and entities change together, older refs get
judged by rules they were never written for.

For example, a catalog replaces two annotations, `example.com/old-a` and
`example.com/old-b`, with a single `example.com/new`. It updates an
error-severity rule that requires one of them, so that the rule now requires
the new one. Once that is on the default branch, every API in every older tag
shows an error, though those tags are correct by their own rules.

Branches and edit sessions have the opposite problem: a rule changed on a branch
has no effect until it is merged and the server is restarted, so a change to
rules and entities together can't be checked before merging.

`lint.yml` also holds settings that describe the deployment, not the catalog:
the Kubernetes, Prometheus and Bitbucket scans. Reading the whole file per ref
would suggest that these are versioned with the catalog too, when scans query
live systems.

## Proposal

1. Split `lint.yml` into rules and dashboard grouping, which belong to a ref,
   and scan settings, which belong to the server and move to a new file,
   `scans.yml`.
2. Read `lint.yml` from each ref, next to `swcat.yml`, and lint each ref's
   entities by that ref's rules.
3. Read `scans.yml` once at startup from the default ref, as `plugins.yml`
   already is (`createPluginRegistry` in `cmd/swcat/main.go`).

### Which keys go where

Today's `lint.Config` (`internal/lint/lint.go`):

| Key | File | Why |
|---|---|---|
| `celRules` | `lint.yml` (per ref) | Rules about entities. |
| `checkStatus` | `lint.yml` (per ref) | Turns a check on entities on or off. Observations are only loaded on the default ref, so this is a no-op elsewhere. |
| `checkDependencyCandidates` | `lint.yml` (per ref) | Same as `checkStatus`. |
| `reportedGroups` | `lint.yml` (per ref) | Names catalog `Group` refs, and `/lint` renders per ref (`/ui/lint` and `/ui/ref/<ref>/lint`). |
| `kube` | `scans.yml` (server) | Queries a live system. |
| `prometheus` | `scans.yml` (server) | Same as `kube`. |
| `bitbucket` | `scans.yml` (server) | Same as `kube`. |

`scans.yml` keeps today's key names and nesting, so moving a setting is a cut
and paste. Custom rules registered in code (`CustomRule`, `CustomCheckFunc`)
are unaffected.

### Behaviour

- **Per-ref rules.** `storeData` gets its own `*lint.Linter`, built in
  `loadStoreData` from the ref's `lint.yml`. If the ref has no `lint.yml`, that
  ref has no linter and no lint findings. An empty or comment-only `lint.yml`
  (or `scans.yml`) is treated as an empty config rather than an `io.EOF` error.
- **When rules reload.** Rules are compiled when a ref's `storeData` is built.
  It is cached per ref and dropped on refresh, so a change to rules on the
  default branch takes effect at the next refresh instead of the next restart.
  `updateStoreData`, which rebuilds after an entity edit, carries over the
  linter (and any `lint.yml` load warnings), as it does `config`.
- **Errors (follows the `-strict` / `storeData.warnings()` model).**
  - `lint.yml` is an enrichment, so `lint` loading has one code path with no
    default-ref branching:
    - Read or YAML parse errors in `lint.yml` (other than `fs.ErrNotExist`):
      leave `data.linter = nil` and record a warning on `storeData`.
    - Invalid `reportedGroups` entries or CEL rule compile errors: skip the
      offending entry/rule so valid rules still run, and record each failure in
      `Linter.Warnings() []string`.
  - `storeData.warnings()` includes `lint.yml` load warnings and
    `linter.Warnings()` alongside `config.Warnings()` and `repo.LinkWarnings()`.
  - Under `-strict=true` (default for `-root-dir`), `loadStoreData` fails on
    any warning—so startup (`ValidateCatalog("")`) and reload fail fast.
  - Under `-strict=false` (default for `-git-url`), the ref still loads, valid
    rules still run, and warnings are logged and surfaced in the footer `⚠ N`
    popover on every page (including `/lint`).
  - `scans.yml` is server-wide startup config (like `plugins.yml`), so an
    invalid explicit `scans.yml` always fails startup in either mode. If
    `scans.yml` is absent and the legacy fallback in `lint.yml` fails to read,
    decode, or validate (e.g. an invalid `kube.excludedWorkloads` regex, which
    `ValidateCatalog` ignores), `createScanner` fails startup under
    `-strict=true` and logs the error and starts without those scans under
    `-strict=false`.
- **Scans, dashboard, and `POST /catalog/findings`.**
  - Scans (`internal/web/scans.go`) read their settings from the server-wide
    scan config, not from a ref's linter. Link checks (`SCAN_LINK_CHECK`,
    `linkCheckEnabled`) depend only on having a link fetcher configured, not on
    `lint.yml`.
  - The rule-based parts of `/lint` (including `reportedGroups`) and
    `POST /catalog/findings` use `data.linter`.
  - **Avoid reporting incomplete lint results as clean:**
    - In `POST /catalog/findings` (`lintSection`), a missing `lint.yml` still
      returns `STATE_NOT_CONFIGURED`. If `lint.yml` failed to load or any CEL
      rule was skipped, keep returning findings from the valid rules, and set
      the lint section's status to `STATE_FAILED` with the reason. Other scan
      sections in the response remain independent.
    - On `/lint`, suppress the *"No lint findings! Your catalog is clean."*
      empty state whenever `lint.yml` failed to load or a CEL rule was skipped
      (while still showing findings from valid rules).
- **Lint UI and `lint:` queries.**
  - The Bug nav icon and `GET /lint` are enabled whenever
    `data.linter != nil || len(data.lintWarnings) > 0 || s.hasAnyScanEnabled()`,
    so server-wide scans and failed `lint.yml` refs stay reachable.
  - `newFinder` registers the `lint` query property unconditionally (returning
    no values when `data.linter == nil`), so `lint:` queries do not fail with
    "unknown attribute" when switching to a ref without `lint.yml`.

### Compatibility

- **Old refs.** `lint.ParseConfig` drops `dec.KnownFields(true)`, following the
  convention that unknown config keys are ignored so old configs keep loading
  (`AGENTS.md`). Tags whose `lint.yml` still contains `kube:`, `prometheus:` or
  `bitbucket:` load and apply their rules. `scans.yml` is only read from the
  default ref, so its parser keeps `KnownFields(true)` to catch typos at
  startup.
- **Existing deployments.** If the default ref has no `scans.yml`, the server
  reads scan keys from the default ref's `lint.yml` (with unknown keys ignored)
  and logs a deprecation warning only if scan keys are actually present. If
  both files have scan keys, `scans.yml` wins and the server warns that the
  scan keys in `lint.yml` are ignored.
- **Examples and docs.** `examples/flights` and the docs move to the new
  layout, so the fallback is only used by existing configs.

## Code changes (outline)

- `internal/lint`: separate scan settings from `Config` into `ScanConfig` (with
  strict `ParseScanConfig` and lenient fallback parsing, handling `io.EOF` as
  empty). Move scan methods (`ScanPrometheusWorkloads`, `FindBitbucketFiles`,
  `MatchBitbucketFiles`, `IsExcluded*Workload`, accessors) onto a `Scanner`
  type so `Linter` only lints entities and holds `reportedGroups`. Make
  `ValidateLink` and `ScanLinks` package-level functions.
- `internal/lint`: drop `KnownFields(true)` from `ParseConfig` (and handle
  `io.EOF` as empty). Collect invalid `reportedGroups` entries and per-rule CEL
  compile errors as `[]string` warnings on `Linter` (`Warnings()` for all
  warnings, `RuleWarnings()` for skipped CEL rules) instead of failing
  `NewLinter`.
- `internal/store`: add `ScansFile = "scans.yml"`.
- `cmd/swcat/main.go`: replace `createLinter` with
  `createScanner(source, opts.Strict)` (loading `scans.yml` with the `lint.yml`
  fallback, handling legacy fallback errors per `-strict`) and pass it via
  `web.WithScanner` instead of `web.WithLinter`.
- `internal/web`: add `linter` and `lintWarnings` to `storeData`, build them in
  `loadStoreData`, carry them over in `updateStoreData`, and include them in
  `storeData.warnings()` (so `-strict` and the footer popover handle them
  automatically). Update `getFindings`, `lintSection` (returning `STATE_FAILED`
  with valid findings preserved when `lint.yml` failed to load or a CEL rule
  was skipped), `serveLintFindings`, `templates/lint_findings.html` (suppress
  clean empty state when lint is absent or incomplete), `newFinder`, nav bar
  and `scans.go`. Remove `Server.linter` and `WithLinter`.
- `AGENTS.md`: include `lint.yml` in the lenient-ref-loading and unknown-key
  notes.

## Docs

- `docs/user-guide/linting/*`: say that rules and `reportedGroups` come from
  each revision's `lint.yml`, describe `scans.yml` (default ref only) on the
  Kubernetes, Prometheus and Bitbucket pages, and note that link checks no
  longer require `lint.yml`.
- `docs/user-guide/configuration.md` and `remote-catalog.md`: list the files
  read per ref and the files read from the default ref only.
- `CHANGELOG.md`: note `scans.yml`, per-ref `lint.yml`, and the deprecation.

## Tests

- A tag and the default branch with different `lint.yml` rules (and
  `reportedGroups`): each ref gets only its own findings on entity pages and
  `/lint`, and `POST /catalog/findings` uses the default ref's linter.
- A ref without `lint.yml`: no findings, `lint:` queries succeed with 0
  matches, and the nav icon / `/lint` appear only when a scan is enabled.
- An empty or comment-only `lint.yml` or `scans.yml` loads cleanly.
- Malformed `lint.yml`, invalid `reportedGroups`, or a CEL rule that fails to
  compile: fails `loadStoreData` under `-strict=true`; under `-strict=false`,
  the ref still loads, valid rules still run, and warnings appear in the footer
  popover. When `lint.yml` fails to load or a CEL rule is skipped, `/lint`
  suppresses the "clean" message and `POST /catalog/findings` returns
  `STATE_FAILED` (with reason and findings from valid rules) while leaving
  other scan sections independent; a missing `lint.yml` still returns
  `STATE_NOT_CONFIGURED`.
- A ref whose `lint.yml` still has `kube:` and `prometheus:` keys loads and
  applies its rules.
- Scan settings from `scans.yml`; fallback from `lint.yml` (warning only when
  scan keys are present); both present (`scans.yml` wins with warning); strict
  unknown-key rejection and startup failure on invalid explicit `scans.yml` in
  either mode; invalid legacy scan fallback in `lint.yml` (e.g. bad
  `kube.excludedWorkloads` regex) fails startup under `-strict=true` and logs
  and disables scans under `-strict=false`.
- Link check works with a fetcher configured even when `lint.yml` is absent.
- After an entity edit (`updateStoreData`), findings still come from the
  session's rules and `lint.yml` warnings are preserved.

## Not in scope

- Reading `plugins.yml` per ref, or merging `scans.yml` / `plugins.yml` /
  `kube.yml` into a single server config file.
- Ref-scoped `POST /catalog/findings` routes (currently default-ref only).
