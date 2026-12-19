# Kubernetes Scan

!!! warning "Experimental"
    The Kubernetes scan is experimental and may change. It is not included in
    the released binaries or the Docker image: build `swcat` from source as
    described in [Getting started](../../getting-started.md#getting-started-wout-docker),
    adding `-tags kube` to the `go` command, e.g.
    `go run -tags kube ./cmd/swcat ...`. Other builds ignore the `-kube-*`
    flags, apart from logging "kubernetes support is disabled in this build"
    at startup.

The Kubernetes scanner lists the workloads running in a cluster and reports
those that no Component in the catalog describes. Unlike the
[Prometheus scan](prometheus.md), it asks the cluster's API server directly.

## How it works

The scanner runs on demand when you trigger it from the Lint Findings page. It
lists the Deployments, StatefulSets, DaemonSets and CronJobs in the configured
namespaces and matches each one to Components in the catalog:

1.  **By Name:** A Component in the default namespace whose name equals the
    workload name.
2.  **By Annotation:** Any Component whose `app.kubernetes.io/name` annotation
    equals the workload name.

Workloads without a match are untracked. If several Components match a
workload, all of them are shown.

## Setup

### 1. Connect to the cluster

| Flag | Environment Variable | Description |
| :--- | :--- | :--- |
| `-kube-kubeconfig` | `SWCAT_KUBE_KUBECONFIG` | Path to a kubeconfig file. |
| `-kube-context` | `SWCAT_KUBE_CONTEXT` | The kubeconfig context to use. Defaults to the file's current context. |
| `-kube-in-cluster` | `SWCAT_KUBE_IN_CLUSTER` | Use the service account of the pod `swcat` runs in, instead of a kubeconfig. |

The credentials need permission to list the workload kinds above in the
configured namespaces.

### 2. Choose the namespaces in `kube.yml`

The namespaces to scan are listed in `kube.yml` in the data root directory,
next to `swcat.yml`. If a cluster connection is configured but `kube.yml` is
missing, `swcat` logs an error and starts without the scan.

```yaml
namespaces:
  - default
  - payments
```

### 3. Enable the scan in `scans.yml`

Configure the scan in `scans.yml` in the data root directory (read once at
startup from the default ref only).

| Field | Type | Description |
| :--- | :--- | :--- |
| `enabled` | `boolean` | Whether the scan is active. **Default: `false`**. |
| `excludedWorkloads` | `list` | Regular expressions for workload names to ignore. Each must match the whole name. |

```yaml
kube:
  enabled: true
  excludedWorkloads:
    - "kube-state-metrics"
    - "debug-.*"
```

!!! note "Legacy fallback"
    If `scans.yml` is absent, `swcat` falls back to reading `kube:` from the
    default ref's `lint.yml` and logs a deprecation warning. Move scan settings
    to `scans.yml` so `lint.yml` only holds per-revision rules.
