# Lenient ref loading, strict authoring

Status: ready for implementation.

## Problem

When `loadStoreData` (`internal/web/server.go`) loads a ref, any failure in an
enrichment—custom-content templates or generated-link templates and Starlark
scripts—fails the entire ref load and returns HTTP 500 for every page on that
ref (including the footer ref-switcher):

- **Generated links** (`annotationBasedLinks`, `automaticLinks`,
  `starlarkLinks`) run eagerly for every entity inside `repo.Validate()`. A
  missing `.star` file, syntax error, bad annotation value, or invalid URL on
  one entity bricks the entire ref—even `main` on refresh.
- **Custom content** (`ui.annotationBasedContent`, `ui.statusBasedContent`)
  isolates runtime errors into an inline error card (`ui_custom.go`), but a
  parse error or missing `templateFile` in `config.Load` bricks the whole ref.
- **Empty configs:** `config.Load` uses `yaml.Decoder.Decode` without checking
  `io.EOF`, so an empty or comment-only `swcat.yml` fails to load.

At the same time, swcat has two modes of use:

1. **Serving committed refs** (`-git-url`): tags, branches, and `main` may
   predate the running swcat version; a broken enrichment should be surfaced
   visibly, not brick the ref.
2. **Local authoring** (`-root-dir`): mistakes in configs, templates, or link
   scripts should fail fast at startup and reload before changes are committed.

## Proposal

1. Loaders (`config`, `repo`) have **one code path** with no mode branching.
   Core catalog invariants (`catalog/*.yml` parsing, duplicate/dangling refs,
   `catalog.validation`, malformed `swcat.yml` YAML) remain hard errors.
   Enrichment errors (custom-content template parse errors, generated-link
   compile and runtime errors) are skipped locally and recorded as `[]string`
   warnings.
2. Strictness is enforced in one place via a `-strict` flag (`SWCAT_STRICT`,
   `ServerOptions.Strict`), defaulting to `true` for `-root-dir` and `false`
   for `-git-url`.
3. Non-fatal warnings are logged and shown in a small `⚠ N` popover next to the
   ref selector in `templates/footer.html`, so nothing fails silently.

### Behaviour

- **Default of `-strict`.** When `-strict` / `SWCAT_STRICT` is unset, `main.go`
  defaults it to `true` for `-root-dir` and `false` for `-git-url`. It can be
  overridden explicitly in either direction (e.g. `-git-url` with `-strict=true`
  in CI, or `-root-dir` with `-strict=false` to inspect an old checked-out tag).
- **Enforcing `-strict`.** In `loadStoreData`, if `s.opts.Strict && len(warnings) > 0`,
  the load returns an error summarizing the warnings. Startup
  (`ValidateCatalog("")`) and `POST /catalog/reload` both go through
  `loadStoreData`, so local authoring stays fail-fast.
- **Empty `swcat.yml`.** `config.Load` treats `io.EOF` as an empty `Bundle`.
  Unknown keys in `swcat.yml` remain ignored, as today (`AGENTS.md`).
- **Custom-content template parse errors.** `config.Load` stores any read/parse
  error on `CustomContent` (`ParseErr()`) and appends a warning to
  `Bundle.Warnings()`. `ui_custom.go` checks `c.ParseErr()` before `c.Tmpl()`
  and renders the existing inline error card on affected entities.
- **Generated-link errors.** `LoadStarlarkLinks` stores any file/compile error
  on `StarlarkLink` instead of failing `config.Load`. `addGeneratedLinks` skips
  failed generators (compile, filter, template) and failed per-entity
  executions (Starlark runtime error, template exec error, invalid URL, bad
  legacy `swcat/data-*` JSON), recording each once as a string in
  `Repository.LinkWarnings()`.
- **UI entity edits (`createEntity`, `updateEntity`, `deleteEntity`).**
  - Submitted entity YAML (`KnownFields(true)`), structural validation, and
    `catalog.validation` remain strict.
  - Under `-strict=true`, edits also reject if `len(newRepo.LinkWarnings()) > 0`.
    Under `-strict=false`, link warnings don't block saving and appear in the
    footer popover (matching how custom-content runtime errors and lint
    findings behave on UI edits).
  - Validate against the current cached `storeData` under `s.mu.Lock()`,
    persist to the store first, and call `s.updateStoreData` only after
    persistence succeeds so a write failure never leaves unpersisted state in
    the cache.
- **Surfacing warnings in the UI.**
  - `storeData` combines `config.Warnings()` (carried over in
    `updateStoreData`) with `data.repo.LinkWarnings()` (recomputed on edit, so
    fixing a broken entity clears its warning immediately).
  - Warnings are logged on ref load and rendered as a small amber `⚠ N`
    popover next to the ref selector in `templates/footer.html` when non-empty.
    Clean refs show nothing.

## Code changes (outline)

- `internal/config`:
  - Treat `io.EOF` as an empty `Bundle` in `Load`.
  - Keep `Load`'s `(*Bundle, error)` signature; expose `Bundle.Warnings() []string`.
  - Store template read/parse errors on `CustomContent` (`ParseErr()`) and add
    them to `Bundle.Warnings()` instead of failing `Load`.
  - Call `bundle.Catalog.LoadStarlarkLinks` without failing `Load`.
- `internal/repo`:
  - Store file/compile errors on `StarlarkLink` (`loadErr`) in
    `LoadStarlarkLinks`.
  - In `addGeneratedLinks`, skip failed generators and per-entity failures,
    collecting `[]string` warnings on `Repository` (`r.LinkWarnings()`). Emit
    `StarlarkLink.loadErr` here so each failure is reported once.
- `internal/web`:
  - Add `Strict bool` to `ServerOptions`.
  - In `loadStoreData`, combine `cfg.Warnings()` and `repo.LinkWarnings()`;
    fail if `s.opts.Strict && len(warnings) > 0`, otherwise log them.
  - In `createEntity`, `updateEntity`, and `deleteEntity`, validate under
    `s.mu.Lock()` against the current cached `storeData`, reject if
    `s.opts.Strict && len(newRepo.LinkWarnings()) > 0`, persist to the store
    first, then call `s.updateStoreData`.
  - In `ui_custom.go`, check `c.ParseErr()` before `c.Tmpl()` and render via
    `errorCustomContent`.
  - Pass ref warnings into `serveHTMLPage` and render the `⚠ N` popover in
    `templates/footer.html`.
- `cmd/swcat/main.go`: add `-strict` flag (`SWCAT_STRICT`), defaulting to
  `opts.GitURL == ""` when unset, and pass it in `web.ServerOptions`.
- `AGENTS.md`: document the strict/lenient model and the additive-only contract
  for `catalog_pb.Entity`, Starlark builtins, template helpers, and query
  attributes.

## Docs

- `docs/user-guide/command-line.md`: document `-strict` / `SWCAT_STRICT` and
  its default for `-root-dir` vs `-git-url`.
- `docs/user-guide/remote-catalog.md`: note that non-fatal config/link problems
  on git refs show as warnings rather than blocking the ref.
- `docs/user-guide/starlark-links.md`: update "Failure behavior and
  restrictions" to reflect `-strict` (failures block loading under
  `-strict=true`, and become non-fatal warnings under `-strict=false`).

## Tests

- Empty / comment-only `swcat.yml` loads cleanly.
- Broken `ui.*Content` template or missing `templateFile`: fails under
  `-strict=true`; under `-strict=false`, ref loads with warning and entity page
  shows inline error card.
- Broken Starlark script (missing file, syntax error, invalid filter, runtime
  error on one entity) and broken `annotationBasedLinks` template/URL: fails
  under `-strict=true`; under `-strict=false`, ref loads, unaffected links
  still generate, each failure is warned once, and warning appears in footer.
- UI edits: persistence failure leaves cached repository unchanged; fixing a
  broken entity clears its link warning; `-strict=true` rejects edits with link
  warnings while `-strict=false` saves and shows the warning.
- `-strict` CLI flag default (`true` for `-root-dir`, `false` for `-git-url`)
  and explicit override via flag and `SWCAT_STRICT`.

## Not in scope

- Per-ref `lint.yml` (`specs/per-ref-lint-rules.md`, which will feed its
  rule-compile warnings into the same `storeData` warning list).
- Lenient unknown-field parsing for `catalog/*.yml` entity files (entity YAML
  stays strict).
- Custom HTML error page for refs that fail core catalog validation.
- Server-wide configs (`plugins.yml`, `kube.yml`, `scans.yml`).
