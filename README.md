# swcat

`swcat` is a lightweight software catalog designed to help you maintain a clear
and concise overview of the applications, services, and APIs within your team or
organization.

Hand-maintained architecture docs tend to go stale, while pure auto-discovery
usually produces noisy inventories without much structure. `swcat` takes a
middle ground: teams maintain a curated, Git-versioned model of their
architecture, and `swcat` checks that model against what is actually running
through CEL lint rules, workload and repository scans, and observed runtime
dependencies. On top of that model, it generates interactive SVG diagrams and
exposes a query language and JSON API for both engineers and AI agents.

![swcat tour showing domain, system, and component diagrams and relationship search](https://github.com/user-attachments/assets/76a904ab-3c7f-4e27-9859-55bdcf599e1b)

## Features

### Interactive architecture diagrams

Every domain, system, component, API, and resource gets an automatically
generated SVG diagram showing its relationships, and an ad-hoc graph view lets
you visualize arbitrary sets of entities. Systems and domains provide both an
external view (neighboring systems or domains and the APIs connecting them) and
an internal view (the parts they are composed of). Components have a neighbors
view, which shows the components and resources they are directly connected to.

Diagrams are built to stay readable in larger landscapes: external views let you
adjust the level of detail (from domains down to individual APIs and components)
and filter which neighbors are shown, while internal views let you hide edge
labels or individual entities interactively or via annotations. Clicking a node
navigates to that entity, and hovering or clicking an edge lists all
relationships it represents. See
[Diagrams](https://dnswlt.github.io/swcat/user-guide/diagrams/) in the user guide.

### Linting and drift detection

A curated catalog is only useful if it stays accurate as systems change.
`swcat` validates entities on load and provides a
[linting framework](https://dnswlt.github.io/swcat/user-guide/linting/) to catch
gaps between the catalog and reality:

- **[CEL rules](https://dnswlt.github.io/swcat/user-guide/linting/cel/):**
  Enforce team or organizational conventions such as required descriptions,
  owners, links, naming patterns, or expected relationships.
- **[Observed dependencies](https://dnswlt.github.io/swcat/user-guide/linting/observed-dependencies/):**
  External runtime or messaging tools report observed endpoints through the HTTP
  API, and `swcat` warns when an observed component dependency is missing from
  the catalog.
- **External scans and link checks:** On-demand scans compare the catalog
  against workloads in [Prometheus](https://dnswlt.github.io/swcat/user-guide/linting/prometheus/)
  or [Kubernetes](https://dnswlt.github.io/swcat/user-guide/linting/kubernetes/)
  (experimental) and repositories in
  [Bitbucket](https://dnswlt.github.io/swcat/user-guide/linting/bitbucket/) to
  find untracked services, while a link check reports broken entity links.
- **Plugin and tool findings:** Plugins and external checks (such as SBOM
  dependency checks) can report findings through status observations so they
  appear alongside built-in lint results.

### Plugins, live data, and extensibility

Fast-changing operational details do not belong in hand-edited YAML. `swcat`
keeps the curated architecture separate from live data:

- **[Plugins](https://dnswlt.github.io/swcat/user-guide/plugins/):** Built-in
  and gRPC plugins fetch dynamic data from external systems on demand or on a
  schedule and attach it as [status observations](https://dnswlt.github.io/swcat/user-guide/json-api/#status-observations)
  stored in a database, which CI/CD jobs and other tools can also push through
  the JSON API.
- **[Starlark links](https://dnswlt.github.io/swcat/user-guide/starlark-links/):**
  Generate links to dashboards, deployment systems, or repositories dynamically
  with Starlark scripts.
- **[Custom content](https://dnswlt.github.io/swcat/user-guide/custom-content/):**
  Display annotations and status observations as collapsible sections on entity
  pages, either as formatted JSON or using custom Go HTML templates.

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

### Git-backed catalog as code

Entities use a Kubernetes-style YAML schema (`apiVersion`, `kind`, `metadata`,
`spec`) modeled after the
[Backstage Software Catalog](https://backstage.io/docs/features/software-catalog/descriptor-format)
with minor adjustments. Keeping the catalog in Git lets teams review
architectural changes through normal pull requests; when served from a
[remote Git repository](https://dnswlt.github.io/swcat/user-guide/remote-catalog/),
`swcat` also lets you switch between branches and tags in the UI and push quick
metadata edits as a branch for review.

## Working with AI agents

The [JSON API](https://dnswlt.github.io/swcat/user-guide/json-api/) gives AI
coding agents a structured source of truth for cross-service questions (such as
which services depend on an API, or which team owns a component) instead of
having to guess from individual codebases. Agents can also query lint findings
and push status observations through the API, or edit the catalog YAML in Git
to keep definitions up to date as services evolve. The repository includes a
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
