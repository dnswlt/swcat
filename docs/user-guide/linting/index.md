# Linting Overview

As a software catalog grows, it becomes increasingly important to maintain a high level of data quality. Missing descriptions, missing owners, or incorrect relationships can make the catalog less useful and even misleading.

The `swcat` linter helps you maintain a clean and consistent catalog by automatically checking your entities and identifying gaps between your catalog and reality.

Entity rules and dashboard grouping (`celRules`, `checkStatus`, `checkDependencyCandidates`, `reportedGroups`) live in `lint.yml` and are read **per revision** when serving a git repository, so each branch or tag is linted by its own rules. Live-system scan settings (`kube`, `prometheus`, `bitbucket`) live in `scans.yml` and are read once at startup from the default ref.

## Available Linting Features

`swcat` provides these ways to lint your catalog:

### 1. CEL Rules (Entity Validation)

The core linter uses [Common Expression Language (CEL)](cel.md) to validate the
metadata and specifications of your entities against a set of predefined rules.
This is ideal for enforcing naming conventions, mandatory fields, and
architectural standards.

### 2. Observed Dependencies (Runtime Reconciliation)

The [observed dependency check](observed-dependencies.md) compares the
dependencies implied by endpoints that external runtime or messaging tools
report with the relationships modeled in the catalog. It warns about observed Component connections that are not
represented by `dependsOn` or API usage. Enable it with
`checkDependencyCandidates: true` in `lint.yml`.

### 3. Prometheus Scan (Workload Matching)

The [Prometheus scanner](prometheus.md) identifies running workloads (e.g., in
Kubernetes) that are not yet registered in your catalog. This helps you ensure
that everything running in production has a corresponding entity and owner in
the catalog.

### 4. Kubernetes Scan (Workload Matching, experimental)

The [Kubernetes scanner](kubernetes.md) lists the workloads in a cluster's
namespaces and reports those that no Component in the catalog describes. It
needs no Prometheus, only access to the cluster's API server. It is
experimental and only available in builds made with `-tags kube`.

### 5. Bitbucket Scan (Repository Matching)

The [Bitbucket scanner](bitbucket.md) looks for specific files (like `pom.xml`,
`package.json`, or API definitions) in your source code repositories that should
have a corresponding entity in the catalog. This ensures that your catalog
remains in sync with your codebase.

### 6. Findings from plugins and other tools

Plugins and external tools can report findings for an entity by writing a
[status observation](../json-api.md#status-observations) whose key starts with
`swcat-lint/finding-`, such as the [JFrog Xray](../plugins/jfrog-xray.md) and
[AsyncAPI](../plugins/asyncapi.md) plugins do. To show them as findings, set
`checkStatus: true` in `lint.yml`.

The observation's value is a JSON object with a `message` and, optionally, a
`severity` (`error`, `warn` or `info`; default `info`). Any other value is shown
as the message as it is. The observation key is the finding's rule name.

```json
{"message": "Dependencies found in BOM, but missing in entity: ...", "severity": "warn"}
```

## Viewing Findings

When an entity violates a rule or a missing entity is identified, `swcat` displays the findings in several ways:

1.  **Global Lint Findings Page:** Click the "Bug" icon in the top navigation bar to see a report of all findings in the catalog, grouped by Owner and System. Note that external scans (Kubernetes, Prometheus, Bitbucket) are run on-demand when you click the "Run Scan" button on this page.
2.  **Entity Detail Page:** For entity-specific findings, including CEL and observed-dependency warnings, a small indicator icon (yellow exclamation mark) appears in the top toolbar next to the entity's kind. Detailed findings are shown at the bottom of the page.
3.  **Search:** You can find entities with lint findings using the `lint` search property (e.g., `lint:error` or `lint:dependency-candidate`).
