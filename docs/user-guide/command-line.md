# Command-line flags

Every flag can also be set through an environment variable: `SWCAT_` followed
by the flag name in upper case, with dashes replaced by underscores. For
example, `-root-dir` becomes `SWCAT_ROOT_DIR`. A flag given on the command
line takes precedence over its environment variable.

Credentials are only read from environment variables. They are listed on the
pages of the features that use them.

## Catalog source

| Flag | Default | Description |
|---|---|---|
| `-root-dir` | `.` | The data root directory on local disk (see [Configuration](configuration.md)). |
| `-git-url` | | Read the catalog from this git repository instead of `-root-dir`. See [Remote catalogs](remote-catalog.md). |
| `-git-ref` | | The branch or tag to show initially. Defaults to the repository's default branch. |
| `-git-root-dir` | `.` | The data root directory inside the git repository. |
| `-git-user-name` | | The author name for commits in remote edit sessions. |
| `-git-user-email` | | The author email for commits in remote edit sessions. |

## Server

| Flag | Default | Description |
|---|---|---|
| `-addr` | `localhost:8080` | The address to listen on. Use `0.0.0.0:8080` to accept connections from other hosts. |
| `-read-only` | `false` | Disable entity editing (including remote edit sessions), plugins, and writing or deleting status observations. |
| `-strict` | `true` for `-root-dir`, `false` for `-git-url` | Fail catalog loads and entity edits when custom-content templates or generated links produce warnings. When `false`, broken enrichments are skipped and surfaced as warnings in the footer. Override explicitly via `-strict=true`/`-strict=false` or `SWCAT_STRICT`. |
| `-database-dsn` | | SQLite database for [status observations](json-api.md#status-observations), e.g. `data/swcat.db`. Relative paths are relative to the working directory; a missing directory is created. Without a database, status observations are not kept. |
| `-documents-dir` | | A directory of HTML documents to show under "Embedded documents" (see below). |
| `-base-dir` | | Serve `static/` and `templates/` from this directory instead of the copies built into the binary. Only useful when developing `swcat` itself. |

## Plugins

| Flag | Default | Description |
|---|---|---|
| `-disable-plugins` | `false` | Ignore `plugins.yml`. |
| `-disable-scheduler` | `false` | Do not run plugins periodically, even if `plugins.yml` enables the [scheduler](plugins/index.md#scheduled-execution). |
| `-jfrog-url` | | Base URL of the JFrog instance used by the [AsyncAPI Importer](plugins/asyncapi.md) and [JFrog Xray](plugins/jfrog-xray.md) plugins. See [Connecting to JFrog](plugins/jfrog-xray.md#connecting-to-jfrog). |

## Linting scans

| Flag | Default | Description |
|---|---|---|
| `-prometheus-url` | | Base URL of a Prometheus or Thanos API for the [Prometheus scan](linting/prometheus.md). |
| `-prometheus-timeout` | `30s` | Maximum time to wait for Prometheus queries. |
| `-bitbucket-url` | | Base URL of a Bitbucket Data Center instance for the [Bitbucket scan](linting/bitbucket.md). |
| `-kube-kubeconfig` | | Path to a kubeconfig file for the [Kubernetes scan](linting/kubernetes.md) (experimental; needs a build with `-tags kube`). |
| `-kube-context` | | The kubeconfig context to use. Defaults to the file's current context. |
| `-kube-in-cluster` | `false` | Use the service account of the pod `swcat` runs in, instead of a kubeconfig. |

## Diagrams

| Flag | Default | Description |
|---|---|---|
| `-dot-timeout` | `10s` | Maximum time to wait for graphviz `dot` to render a diagram. |
| `-dot-streaming` | `true` on Windows, else `false` | Keep one `dot` process running instead of starting one per diagram. Use it where starting processes is slow. |
| `-svg-cache-size` | `1024` | Number of diagrams rendered by graphviz to keep in memory. |

## Embedded documents

`-documents-dir` points to a directory with an `index.yml` that lists the
documents to show:

```yaml
documents:
  - id: architecture-overview
    title: Architecture Overview
    description: A high level overview of the system architecture
    path: html/architecture.html
```

`path` is relative to the directory. The documents are read from there
directly, not from the catalog, so they can be updated, e.g. by a sidecar
process, without a catalog change. An "Embedded documents" icon appears in the
navigation bar once `index.yml` exists and is not empty.
