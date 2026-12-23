# Working on swcat

swcat is a software catalog: a Go server reads YAML entities (domains, systems,
components, APIs, resources, groups) from a directory or git repo and serves a
browsable UI with relationship diagrams.

**Scope of this file:** the build, the conventions, and decisions whose rationale
is not obvious from the code. Not a changelog — git history says what changed.
Correct what goes stale rather than appending to it.

## Build and test

```
make build          # go build ./cmd/swcat
make build-web      # vite build -> static/dist (gitignored)
make test           # go test ./... plus the frontend tests
make test-web       # the frontend tests, on node's runner (no dependencies)
make test-integration  # -tags=integration; needs graphviz `dot` on PATH
```

`embed.go` embeds `static/` and `templates/`, so a release runs `make build-web`
first. `-base-dir .` serves both from disk during development.

## Layout

- `internal/catalog` — entity types, refs, validation
- `internal/repo` — the in-memory catalog and its relationship index
- `internal/store` — where entities are read from (disk, git)
- `internal/web` — HTTP handlers, templates, session/edit flows
- `internal/svg` — builds diagrams from the catalog
- `internal/dot` — writes graphviz source and runs `dot`
- `internal/sysview` — lays out and renders the external views and a component's
  neighbors in process
- `internal/font` — text measurement against the embedded frontend fonts
- `internal/plugins`, `internal/lint`, `internal/query` — extensions, checks, search

## Frontend

Go `html/template` + HTMX + vanilla JS. No component framework.

- Tailwind utilities go in the markup. Stylesheets are only for markup we do
  not control: `web/style.css` for graphviz's SVG output and elements JS creates
  (`#rich-tooltip`), `web/markdown.css` for rendered Markdown (`.markdown`), and
  `web/custom-content.css` for user-defined custom content.
  Repeat utilities rather than adding component classes; extract a template
  partial if the duplication becomes real.
- Tailwind scans `templates/`, so a new utility class needs `make build-web`.
- Assets are content-hashed and resolved through the `asset` template function.

**Behavior is keyed to markup, not to pages.** `web/features.js` lists, per
feature, the selector it needs; a page gets a diagram or an editor by containing
one. Adding a feature to a page is a template change. The scan runs again on
every `svgUpdated` event, because a swap can bring in markup the page did not
have — so everything it starts has to be safe to run twice, which is what
`claim()` in `web/dom.js` is for. Only genuinely page-specific behavior (see
`document.body.dataset.page` in `web/diagram.js`) asks what page it is on.

htmx requests that carry view state rebuild their query params from the URL, so
the URL stays the single source of truth: see `onConfigRequest` in
`web/url-params.js`, used by the graph page and the relationship views.

## Diagrams

Every view is an SVG plus a JSON sidecar (`#relationships-svg-sidecar`) holding
labels, tooltips and URLs. The frontend looks elements up by id, so renderers
must emit:

- node `<g>`: id is the entity ref (`component:ns/name`), class `clickable-node`
- edge `<g>`: id is `svg-edge-N`, class `edge`
- cluster `<g>`: id is `svg-cluster-N`, class `cluster`
- port `<g>`: id is `svg-port-N`, class `api-port`; it and the edge attached to it
  name their API in `data-api` (neighbors view only)
- wrapping `<g>`: class `graphviz-svg`, which pins the font

A node's sidecar entry can carry a `badge`, which the frontend draws on the
box's corner (`web/badges.js`), growing the SVG where it reaches past the edge.
It is drawn there rather than by the renderers so that it does not change the
layout, and works the same for graphviz and `sysview` output.

Most views go through graphviz. The **external** views of a system and of a
domain do not: both are two columns of neighbors around a focal entity, so
`internal/sysview` lays them out directly — aligned columns, orthogonal routing,
no subprocess per request. Their **internal** views (what a system or domain is
made of, and how those parts relate) are general graphs, which is what graphviz
is good at, so they stay with `dot`.

Before changing `internal/sysview`:

- Text is measured with the Noto Sans subsets in `internal/font/fonts/`, copied
  from what `web/package.json` installs. Keep them in sync or labels outgrow their
  boxes. They are embedded so layout never depends on host fonts.
- Coordinates are points (`width="600pt"` with a matching viewBox), so the browser
  scales by 4/3 as it did for graphviz output.

An external view takes two params: `s=` selects neighbors (none selected = all),
and `detail=` picks a rung of one ladder — `domains`, `systems`, `apis`, `all` —
of which each view offers the part that makes sense for it: a domain view
`domains | systems` (default `systems`), a system view `systems | apis | all`
(default `apis`). Entities a level omits are represented by whatever contains
them, and their edges attach to that container's frame.

Two boxes are connected by **one** arrow per direction, whatever number of
relationships it stands for: several arrows between the same pair would be
indistinguishable once the entities that told them apart are no longer drawn.
Pairs that depend on each other get an arrow each way, never one arrow for
both: it would point one way while standing for the other. Its tooltip lists the
APIs (and other entities) those relationships use, which can be any number; an
arrow ending at a drawn API names the hidden providers and consumers instead.
The hover tooltip follows the cursor and cannot be entered, so it cuts the list
short; pinning the edge (a click) opens a second, scrollable tooltip with all of
them, linked.

A component's **neighbors** view (`?view=neighbors`, `internal/sysview/neighbors.go`)
trades API uniqueness for a diagram without crossings: an API is not a box but a
numbered port on its provider, repeated for every line that uses it. That is why
ports have ids of their own, and why it draws one line per API rather than one
arrow per direction: the number tells them apart. Entities that use the component
are on the left, those it uses on the right. Lines cannot cross because ports
follow the order of the neighbors and all curves share the same control points
horizontally; keep both when changing it. A port marks the end that provides the
API. Where there is none, an arrowhead marks the end that is used: on the dashed
line of a `dependsOn`, and on the solid one to an API drawn as a box, which is
one that nothing in the catalog provides.

A consumed API with more than `svg.MaxProviders` providers is collapsed: a stack
of boxes stands for its providers. Consumers of a provided API are not, since a
change affects them. A component behind a collapsed API is still drawn if it is
connected otherwise, but only with those links. The params `expand=`,
`collapse=` and `cc=` list only what deviates from that default. The server
decides which one applies to an API and says so in `data-toggle` on its port or
box, so the frontend needs no knowledge of the rule. The details view stays the
default, so links from before the tabs existed keep showing what they did.

## Conventions

- Never commit unless asked to. Finished work stays in the working tree until
  then, so it can still be reviewed and changed.
- Commit subjects are short, imperative and end with a period; the body says why.
- Tests needing `dot`, docker or the network go behind a build tag.
- **Lenient ref loading, strict authoring:** Loaders (`internal/config`,
  `internal/repo`, `internal/lint`) have one code path with no mode branching.
  Core catalog invariants (`catalog/*.yml` parsing, duplicate/dangling refs,
  `catalog.validation`, malformed `swcat.yml` YAML) are always hard errors;
  enrichment failures (custom-content template read/parse errors, generated-link
  compile and runtime errors, `lint.yml` read/parse errors, invalid
  `reportedGroups`, and CEL rule compile errors) are skipped locally and
  collected as warnings. `ServerOptions.Strict` (`-strict` / `SWCAT_STRICT`,
  defaulting to `true` for `-root-dir` and `false` for `-git-url`) turns those
  warnings into hard errors on ref load and entity edits; when lenient, warnings
  are logged and shown in the footer popover.
- **Backwards compatibility for historical refs:** Unknown YAML keys in
  `swcat.yml` and `lint.yml` are ignored on purpose so old configs (such as
  historical `lint.yml` files with scan keys) keep loading. Server-wide config
  files (`scans.yml`, read from the default ref only) stay strict. Keep
  `catalog_pb.Entity`, Starlark builtins, template helpers, and query attributes
  additive-only (do not rename or remove fields, functions, or attributes that
  older tags or branches may reference).
