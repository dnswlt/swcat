# User guide

New to `swcat`? Follow [Getting started](../getting-started.md) to run it with
the example catalog, then read [Catalog](catalog/index.md) to see how entities
are defined.

## Exploring a catalog

* [Diagrams](diagrams.md): read relationship diagrams on entity pages, switch
    views, and build custom diagrams with the graph builder.
* [Query syntax](query-syntax.md): search and filter entities by attributes and
    relationships.

## Writing and checking a catalog

* [Catalog](catalog/index.md): define domains, systems, components, APIs,
    resources, and groups in YAML, along with their metadata, annotations, and
    references.
* [Editor setup](catalog/editor-setup.md): enable YAML schema validation and
    completion in VS Code and IntelliJ IDEA.
* [Linting](linting/index.md): check entities with CEL rules, find undocumented
    runtime dependencies, and scan Kubernetes, Prometheus, or Bitbucket for
    missing entities.

## Running and configuring swcat

* [Configuration](configuration.md): set up the data directory layout and
    configure `swcat.yml`.
* [Command-line flags](command-line.md): configure the server with CLI flags and
    environment variables.
* [Remote catalogs](remote-catalog.md): serve a catalog from a Git repository,
    switch between branches and tags, and edit entities in the browser.

## Extending and integrating

* [Starlark links](starlark-links.md): generate links on entity pages from
    entity metadata and relationships.
* [Custom content](custom-content.md): render annotations and plugin data as
    collapsible sections on entity pages.
* [Plugins](plugins/index.md): fetch data such as AsyncAPI specs or JFrog Xray
    SBOMs from external tools and attach it as status observations.
* [JSON API](json-api.md): query entities and lint findings, or write status
    observations, from scripts, CI jobs, and AI agents.
