# gRPC Plugins

The `GRPCPlugin` kind allows you to integrate external tools or services that implement a gRPC interface. This is useful for long-running services, or when you want to implement plugins in languages other than Go while maintaining a high-performance communication channel.

## Configuration

gRPC plugins are configured in `plugins.yml`.

| Field | Type | Description |
|---|---|---|
| `address` | `string` | **Required**. The `host:port` of the gRPC plugin server. |
| `config` | `map` | Arbitrary key-value pairs passed to the plugin in the `ExecuteRequest`. |

Example:

```yaml
plugins:
  my-grpc-plugin:
    kind: GRPCPlugin
    spec:
      address: "localhost:50051"
      config:
        threshold: 0.8
        mode: "analyze"
```

## Protocol

The gRPC service must implement the `PluginService` defined in
[plugin.proto](https://github.com/dnswlt/swcat/blob/main/proto/swcat/plugin/v1/plugin.proto).

### Service Definition

```protobuf
service PluginService {
  // Execute runs a plugin for a specific entity.
  rpc Execute(ExecuteRequest) returns (ExecuteResponse) {}
}
```

See the proto file for the full message definitions of `ExecuteRequest` and `ExecuteResponse`.

### Returning results

A plugin reports what it found as [status observations](../json-api.md#status-observations)
in `ExecuteResponse.observations`, keyed by observation key (e.g.
`my-plugin/result`):

* `value` is required and can be any JSON value.
* `producer` defaults to the plugin's name in `plugins.yml`, and `updated_at`
  to the time `swcat` received the response.
* An observation replaces the entity's existing one with the same key; other
  observations are left alone. To remove one, e.g. a lint finding that no longer
  applies, list its key in `removed_observations`.

If any key is invalid, an observation has no value, or its `updated_at` is out
of range, the whole response is rejected and the run reported as failed. The
same happens if a plugin returns or removes observations for a Group, since
Groups cannot hold any.

Observations are stored in the database, so `swcat` needs `-database-dsn`. To
report [lint findings](../linting/index.md#6-findings-from-plugins-and-other-tools),
use keys starting with `swcat-lint/finding-`.

The `annotations` field is deprecated. It writes to
[sidecar files](../sidecar-extensions.md), which are being phased out.

## Implementation Example

A reference implementation in Java is available in
[extensions/grpc/](https://github.com/dnswlt/swcat/tree/main/extensions/grpc/).
This example demonstrates how to set up a gRPC server that implements the `PluginService`.

---

!!! tip "Build Your Own"
    The gRPC interface makes it easy to write custom plugins in any language. By implementing your own plugin, you can integrate internal tools, proprietary APIs, or specialized data sources directly into your software catalog.

---

!!! tip
    To show the observations a plugin produces on entity pages, use
    `ui.statusBasedContent` (see [Custom Content](../custom-content.md#status-based-content)).
