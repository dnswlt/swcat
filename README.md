# swcat

`swcat` is a lightweight, file-based software catalog designed to help you
maintain a clear and concise overview of the applications, services, and APIs
within your team or organization.

Instead of relying purely on auto-discovery, teams describe their intended
architecture in plain YAML files (domains, systems, components, APIs, resources,
and groups). `swcat` serves the catalog from a local directory or directly from
a Git repository, generates interactive SVG diagrams, exposes a query language
and JSON API, and provides linting and drift checks to surface where the catalog
and running systems diverge.

<!-- Hero image: animated tour of the domain view, a system's external and
     internal views, and a component page (examples/flights). -->

## Features

### Catalog as code

Entities are defined in YAML files using a Kubernetes-style schema
(`apiVersion`, `kind`, `metadata`, `spec`), modeled after the
[Backstage Software Catalog](https://backstage.io/docs/features/software-catalog/descriptor-format)
with minor adjustments. Keeping the catalog in Git lets teams review
architectural changes through normal pull requests.

When connected to a [remote Git repository](https://dnswlt.github.io/swcat/user-guide/remote-catalog/),
`swcat` lets you switch between branches and tags in the UI (for example, to
preview a pull request or inspect an older release) and make quick metadata
edits in the browser that can be pushed as a branch for review.

### Interactive architecture diagrams

Every domain, system, component, API, and resource gets an automatically
generated SVG diagram showing its relationships, and an ad-hoc graph view lets
you visualize arbitrary sets of entities. Systems and domains provide both an
external view (neighboring systems or domains and the APIs connecting them) and
an internal view (the parts they are composed of).

Diagrams are built to stay readable in larger landscapes: external views let you
adjust the level of detail (from domains down to individual APIs and components)
and filter which neighbors are shown, while internal views let you hide edge
labels or individual entities interactively or via annotations. Clicking a node
navigates to that entity, and hovering or clicking an edge lists all
relationships it represents.

<!-- Animation: navigating from a domain to a system to a component. -->

### Query language and JSON API

A structured [query language](https://dnswlt.github.io/swcat/user-guide/query-syntax/)
supports attribute filters, regular expressions, boolean logic, and multi-hop
relationship predicates. For example:

```text
kind=component consumesApis[providedBy[owner=payments-owner]]
```

finds all components consuming an API whose provider is owned by
`payments-owner`. The same query syntax works in the web UI, the
[JSON API](https://dnswlt.github.io/swcat/user-guide/json-api/), plugin
triggers, and Starlark link filters.

### Linting and drift detection

`swcat` validates catalog files on load and includes a
[linting framework](https://dnswlt.github.io/swcat/user-guide/linting/) to help
keep the catalog accurate over time:

- **[CEL rules](https://dnswlt.github.io/swcat/user-guide/linting/cel/):**
  Check entities against organizational conventions such as required
  descriptions, owners, links, naming patterns, or expected relationships.
- **[Observed dependencies](https://dnswlt.github.io/swcat/user-guide/linting/observed-dependencies/):**
  External runtime or messaging tools can report observed endpoints through the
  HTTP API, and `swcat` warns when an observed component dependency is missing
  from the catalog.
- **External scans and link checks:** On-demand scans compare the catalog
  against workloads in [Prometheus](https://dnswlt.github.io/swcat/user-guide/linting/prometheus/)
  or [Kubernetes](https://dnswlt.github.io/swcat/user-guide/linting/kubernetes/)
  (experimental) and repositories in
  [Bitbucket](https://dnswlt.github.io/swcat/user-guide/linting/bitbucket/) to
  find untracked services, and a link check reports broken entity links.

### Plugins and extensibility

- **[Plugins](https://dnswlt.github.io/swcat/user-guide/plugins/):** Built-in
  and gRPC plugins fetch dynamic data from external systems on demand or on a
  schedule and attach it as [status observations](https://dnswlt.github.io/swcat/user-guide/json-api/#status-observations),
  which external tools can also push through the JSON API.
- **[Starlark links](https://dnswlt.github.io/swcat/user-guide/starlark-links/):**
  Generate links to dashboards, deployment systems, or repositories dynamically
  with Starlark scripts.
- **[Custom content](https://dnswlt.github.io/swcat/user-guide/custom-content/):**
  Display annotations and status observations as collapsible sections on entity
  pages, either as formatted JSON or using custom Go HTML templates.

## Working with AI agents

The [JSON API](https://dnswlt.github.io/swcat/user-guide/json-api/) gives AI
coding agents a structured source of truth for cross-service questions (such as
which services depend on an API, or which team owns a component) instead of
having to guess from individual codebases. The repository includes a
ready-to-use agent skill at [skills/swcat-api/SKILL.md](skills/swcat-api/SKILL.md)
covering the data model, query syntax, and common pitfalls, which teams can
extend with their own catalog conventions.

## Quick start

To try `swcat` locally with Docker using the bundled
[example catalog](examples/flights):

```bash
git clone https://github.com/dnswlt/swcat.git && cd swcat
echo "UID=$(id -u)" > .env && echo "GID=$(id -g)" >> .env
make docker-build docker-up
```

Then open <http://localhost:9191>.

See [Getting started](https://dnswlt.github.io/swcat/getting-started/) for
running without Docker, running on Windows, or serving your own catalog
directory, and [Remote catalogs](https://dnswlt.github.io/swcat/user-guide/remote-catalog/)
for connecting `swcat` to a Git repository.

## Documentation and links

- [Documentation](https://dnswlt.github.io/swcat/)
- [Changelog](CHANGELOG.md)
- [Developer guide](DEVELOPER.md)
- [License](LICENSE) (MIT)
