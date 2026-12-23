# Changelog

All notable changes to swcat are documented in this file. The format is based
on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Releases before
0.17.0 are described on the [GitHub releases page](https://github.com/dnswlt/swcat/releases).

## [Unreleased]

## [0.22.0] - 2026-12-23

### Added

- Quick find (`/` or the navbar "Jump to…" button) opens a keyboard-navigable
  dialog to jump directly to any entity by name.
- Component pages have a "Neighbors" tab: a diagram of the components and
  resources directly connected to the component, with APIs as numbered ports on
  the component that provides them. Where a consumed API has more than three
  providers, or a provided one more than ten consumers, a single box stands for
  them. Shift-clicking an API collapses or expands them. The limits can be set in
  `swcat.yml` (`svg.neighborsMaxProviders` and `svg.neighborsMaxConsumers`).

### Changed

- The link that opens a diagram in the graph builder is above the diagram, next
  to the tabs, instead of on top of its lower right corner.
- Tag and label chips on entity pages link to a search filtered by that tag or
  label, and owner names in entity list tables link to their group page.

### Fixed

- A `swcat/fillcolor` annotation that is not a color name or a 6-digit hex code
  is ignored. It could break diagrams, or inject scripts and links into them.
- "Expand APIs" on component pages keeps the other parameters of the URL.
- The default edge lengths of diagrams also apply to catalogs without a
  `swcat.yml`. Without them, graphviz could fail on diagrams in which a component
  refers to the same API twice, once with a label.

## [0.21.2] - 2026-12-22

### Added

- Entity descriptions support GitHub Flavored Markdown: tables, task lists,
  strikethrough, and bare URLs turned into links.

### Changed

- Entity descriptions are rendered more compactly: headings stay smaller than
  the entity title, and lists, paragraphs and code blocks are spaced more
  tightly.
- Links in descriptions that point outside swcat open in a new tab.

## [0.21.1] - 2026-12-22

### Changed

- In the external system view at `detail=apis`, the tooltip of an arrow ending
  at a drawn API lists the hidden providers and consumers ("Provided by",
  "Consumed by", and "Used by" for resources) instead of only its title.
- Diagram tooltips are restyled: a header band for the title, the app's gray
  palette, and the same shadow as other popovers.

### Fixed

- Pinned (clicked) diagram tooltips no longer show content above their title
  when scrolled; only the body below the title scrolls.

## [0.21.0] - 2026-12-19

### Added

- Per-revision `lint.yml`: when serving a git repository, `lint.yml` (`celRules`,
  `checkStatus`, `checkDependencyCandidates`, `reportedGroups`) is now loaded per
  ref and reloaded on catalog refresh, so each branch, tag, or edit session is
  linted by its own rules.
- `scans.yml` for server-wide live-system scan settings (`kube`, `prometheus`,
  `bitbucket`), read once at startup from the default ref.
- `-strict` (`SWCAT_STRICT`) flag defaulting to `true` for `-root-dir` and
  `false` for `-git-url`. In lenient mode, non-fatal enrichment failures
  (custom-content templates, generated links, and `lint.yml` parse/compile
  errors) are skipped locally and shown in a warning popover in the footer.
- CEL lint rules can parse JSON annotations with `json.valid` and `json.decode`,
  alongside `cel.bind` and optional field access (`e.?field`).
- `svg.stereotypeLabels` entries can now be mappings with a `prefix` (such as
  `since ` or `until `) to distinguish labels with similar values in diagram
  stereotypes.

### Changed

- Link checks (`SCAN_LINK_CHECK` / Link Check card on `/lint`) no longer require
  a `lint.yml`; configuring a link fetcher (such as `-bitbucket-url`) is enough.
- CEL checks that fail with an evaluation error now report at the rule's own
  severity and include its message, rather than always reporting as `error` with
  only the error text.

### Deprecated

- Placing `kube`, `prometheus`, or `bitbucket` scan settings in `lint.yml` is
  deprecated. When `scans.yml` is absent, `swcat` still falls back to reading
  them from the default ref's `lint.yml` with a deprecation warning; move them
  to `scans.yml`.

### Fixed

- Entity create, update, and delete handlers now validate under the write lock
  and persist to the store before updating the in-memory cache, so a write
  failure cannot leave unpersisted edits visible in the UI.
- Empty or comment-only `swcat.yml`, `lint.yml`, and `scans.yml` files now load
  cleanly instead of failing with `EOF`.

## [0.20.1] - 2026-12-13

### Security

- Builds with Go 1.26.12 and updated dependencies (among them gRPC, go-git,
  golang.org/x/net and x/crypto, cel-go and modernc.org/sqlite) to fix known
  vulnerabilities. go-jose v4.1.4 (GO-2026-6810) is excluded.
- The Docker image upgrades its Alpine packages when it is built, which picks
  up patched OpenSSL, zlib, musl and busybox.

## [0.20.0] - 2026-12-13

### Added

- The internal view of a system can hide its edge labels (`labels=off`), which
  can make a large diagram much smaller. Edge tooltips still show the labels.
- Shift-clicking an entity in the internal view of a system hides it, and its
  chip above the diagram brings it back.
- The `swcat/internal-view` annotation hides an entity in the internal view of
  its system (or, for a system, of its domain) with `hidden`, or draws it
  without its edges with `no-edges`. A badge on such an entity counts the
  relationships that are not drawn, and lists them on hover or click; the
  entities at the other end list them in their tooltip. See
  [Metadata](https://dnswlt.github.io/swcat/user-guide/catalog/metadata/).
- Components and resources in system diagrams show their type in a tooltip,
  and so do APIs in system and component diagrams. In the internal view of a
  system, the tooltip also names the other systems an entity has outgoing or
  incoming relationships with.

### Changed

- The internal view of a system no longer draws the system as a frame around
  its parts.
- A component that provides an API of another system now connects the two
  systems in the external views of systems and domains, with a hollow arrow
  pointing at the API, as in the other diagrams, and in the filters above them.
  The internal view of a system names that system in the tooltips at both ends.

### Fixed

- The external view of a system dropped the arrows from other systems'
  components that depend on one of its components, if that component already
  had another arrow to or from another system.

## [0.19.0] - 2026-12-12

### Upgrade notes

- **Sidecar files (`*.ext.json`) are no longer read or written.** Plugins
  report their results as status observations, which `swcat` keeps in its
  database. Annotations that exist only in sidecar files are no longer loaded:
  move any you still need into the catalog YAML.
- **gRPC plugins that set the `annotations` field (4) of `ExecuteResponse` must
  be updated** to return `observations` instead. `swcat` ignores the field, so
  their annotations are dropped without an error.
- **The annotation endpoint is gone.** Tools that used
  `POST /catalog/entities/{entityRef}/annotations/{annotationKey}` should write
  [status observations](https://dnswlt.github.io/swcat/user-guide/json-api/#status-observations)
  instead.

### Added

- gRPC plugins can report status observations, and remove them, in the new
  `observations` and `removed_observations` fields of `ExecuteResponse`.
- A [Structured annotations](https://dnswlt.github.io/swcat/user-guide/catalog/annotations/)
  page describes how to write JSON in annotations and what can read it.

### Removed

- Sidecar files, the annotation endpoint, and the `annotations` field of the
  gRPC `ExecuteResponse` (see the upgrade notes).
- The `target` setting of `TimestampPlugin`. It always writes a status
  observation; the setting is ignored in existing configs.

### Fixed

- Groups without a `profile` failed to load, although the field is optional.

## [0.18.3] - 2026-11-15

### Added

- Component pages have an "Expand APIs" control (None, Provided, Consumed,
  All) that shows the consumers or providers of several APIs at once.
  Shift-clicking an API still expands or collapses just that one. Both update
  the diagram without reloading the page.

### Changed

- A component diagram with expanded APIs uses `compactEdgeMinLen` instead of
  `normalEdgeMinLen`, which keeps it considerably narrower.

### Fixed

- Clicking diagram controls in quick succession could leave the URL showing a
  different view than the diagram.
- Going Back or Forward after a diagram update left a diagram that no longer
  responded to hovering and clicks.

## [0.18.2] - 2026-11-14

### Changed

- In the external views of systems and domains, the tooltip of an arrow that
  stands for several relationships lists the APIs, components and resources
  they use, instead of only counting them. Hovering shows the first ten;
  clicking the arrow pins a scrollable tooltip with all of them, linked.

### Fixed

- Domain views draw an arrow in each direction between systems that depend on
  each other, instead of a single arrow pointing one way.

## [0.18.1] - 2026-11-09

### Added

- `DELETE /catalog/observations?key=...` or `?prefix=...` removes observations
  from all entities at once, with `dryRun=true` to preview. For example,
  `prefix=swcat-deps/` removes the observed dependencies left over from
  versions before 0.18.0.

## [0.18.0] - 2026-11-08

### Upgrade notes

- **Observed dependencies are replaced by observed endpoints.** External tools
  now report how a Component communicates, its endpoints (e.g. topics) and the
  counterparts each connects to, with `POST /catalog/observed-endpoints` and an
  `ObservedEndpoints` message. `POST` and `DELETE
  /catalog/observed-dependencies`, the `ObservedDependencies` message and the
  `DependencyRelation` enum are removed. Reporting tools must be updated.
  Observations stored under the old `swcat-deps/*` keys are ignored: delete them
  with `DELETE /catalog/observed-dependencies/{detectedBy}` before upgrading,
  or leave them, as they are no longer read.

### Added

- Component detail pages show an "Observed endpoints" table per reporting tool:
  each endpoint with its direction, address and counterparts, sorted by
  address, with counterparts the catalog declares no relationship with marked
  as such.

### Changed

- The `dependency-candidate` lint check derives observed dependencies from
  observed endpoints: a Component depends on the counterparts of its inbound
  event endpoints and of its outbound request endpoints. Its evidence is the
  addresses of the endpoints that link the two Components.

## [0.17.0] - 2026-10-04

### Upgrade notes

- **Square brackets are now query syntax.** Quote attribute values that contain
  `[` or `]`, including regular-expression character classes: write
  `name~'^[a-z]+$'` instead of `name~^[a-z]+$`. This applies to saved searches
  and to every query in configuration: plugin `trigger` and `inhibit`
  predicates, `catalog.starlarkLinks` filters, and legacy
  `catalog.automaticLinks` filters. An unquoted bracket in configuration
  prevents it from loading. Earlier versions accept quoted values too, so you
  can update your configuration before upgrading.
- **Queries in configuration are validated when it loads.** A plugin predicate
  or link filter with an unknown attribute or a malformed regular expression
  now prevents the configuration from loading; previously it silently never
  matched. This includes the `lint` attribute in plugin predicates, which was
  never supported there.
- **The HTTP API rejects invalid queries.** `GET /catalog/entities` returns
  400 for an invalid `q` parameter instead of an empty list. `POST
  /catalog/findings` returns 400 for an invalid `lint.query` that parses but
  cannot be evaluated, such as one with a malformed regular expression,
  instead of a lint section without findings.

### Added

- Relationship predicates in queries: `relationship[query]` matches entities
  with at least one related entity that matches the inner query. For example,
  `!domain=payments consumesApis[domain=payments]` finds entities that consume
  APIs from the payments domain without belonging to it, and
  `systems[components[consumesApis=checkout-api]]` finds domains with a
  system whose components consume `checkout-api`. Supported relationships are
  `owner`, `system`, `domain`, `consumesApis`, `providesApis`, `providedBy`,
  `consumedBy`, `dependsOn`, `dependents`, `subcomponentOf`, `subcomponents`,
  `components`, `apis`, `resources`, `systems`, and `rel`. They work in
  searches, link filters, and plugin predicates. See
  [Related-entity predicates](https://dnswlt.github.io/swcat/user-guide/query-syntax/#related-entity-predicates).
- `subcomponentOf`, `subcomponents`, `components`, `apis`, `resources`, and
  `systems` are also available as plain attributes, as in
  `subcomponentOf=my-service`.

### Changed

- Search pages and the graph builder show an error for an invalid query instead
  of an empty result list. Whether a query is valid no longer depends on the
  catalog's contents.
- The AsyncAPI importer distinguishes request/reply operations from one-way
  ones, and shows AsyncAPI 2.x specs by channel and 3.x specs by operation.
  AsyncAPI observations stored by earlier versions are discarded and fetched
  again on the next plugin run.

### Fixed

- AsyncAPI 3.x references such as `#/channels/...` resolve; previously only
  `#/components/...` references were followed. The `reply` object of 3.x
  operations is parsed.
- AsyncAPI specs with null channels, messages, or references no longer abort
  the importer.
- Diagrams with system boundaries lay out the same way on every render.

[Unreleased]: https://github.com/dnswlt/swcat/compare/v0.22.0...HEAD
[0.22.0]: https://github.com/dnswlt/swcat/compare/v0.21.2...v0.22.0
[0.21.2]: https://github.com/dnswlt/swcat/compare/v0.21.1...v0.21.2
[0.21.1]: https://github.com/dnswlt/swcat/compare/v0.21.0...v0.21.1
[0.21.0]: https://github.com/dnswlt/swcat/compare/v0.20.1...v0.21.0
[0.20.1]: https://github.com/dnswlt/swcat/compare/v0.20.0...v0.20.1
[0.20.0]: https://github.com/dnswlt/swcat/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/dnswlt/swcat/compare/v0.18.3...v0.19.0
[0.18.3]: https://github.com/dnswlt/swcat/compare/v0.18.2...v0.18.3
[0.18.2]: https://github.com/dnswlt/swcat/compare/v0.18.1...v0.18.2
[0.18.1]: https://github.com/dnswlt/swcat/compare/v0.18.0...v0.18.1
[0.18.0]: https://github.com/dnswlt/swcat/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/dnswlt/swcat/compare/v0.16.0...v0.17.0
