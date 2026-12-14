# Structured annotations

Annotations are how you attach information to an entity that the catalog
schema has no field for: deployment environments, build coordinates, the
topics an API publishes. As in Kubernetes, an annotation value is a string.
When the information has structure, write it as JSON inside that string.
swcat's extension points (custom content, links, plugins) parse it.

```yaml
apiVersion: swcat/v1
kind: System
metadata:
  name: payments
  annotations:
    deployments.example.com/environments: |
      [
        { "name": "test", "host": "test.example.com" },
        { "name": "prod", "host": "example.com" }
      ]
spec:
  owner: team-payments
  domain: finance
```

## Keys

Keys follow the
[Kubernetes rules](https://kubernetes.io/docs/concepts/overview/working-with-objects/annotations/#syntax-and-character-set):
an optional prefix, which is a DNS subdomain, and a name, separated by a slash.
Use a prefix you own, such as `deployments.example.com/environments`, so that
your keys cannot clash with anyone else's. swcat's own keys use the `swcat/`
prefix.

## Values

A value is a YAML string. A block scalar (`|`) keeps multi-line JSON readable
and spares you from escaping quotes. swcat does not check that a value is valid
JSON when it loads the catalog. What happens to a value that does not parse is
up to the consumer: custom content, for example, passes the raw string to its
template, and `json.decode` in a Starlark script fails. To catch such values
early, write a [CEL lint rule](../linting/cel.md#annotations-holding-json)
that checks them.

Each annotation should hold one JSON document of a fixed shape, such as a list
of objects that all have the same fields. Whatever reads the annotation can then
rely on that shape, and a lint rule can enforce it.

## Inheritance

An entity inherits the annotations of the entities that contain it. A component
inherits from its system, and a system inherits from its domain. Where the same
key appears more than once, the value closest to the entity wins. In the example
above, every component of `payments` can use the system's
`deployments.example.com/environments` without repeating it.

Inheritance is resolved by the consumers that ask for it: `iannotation` in
[Starlark links](../starlark-links.md#iannotation), `{{ .IAnnotation "key" }}`
in [annotation link templates](../configuration.md), and the built-in plugins
that look up coordinates. The entity's own `metadata.annotations` holds only
what its YAML declares.

## Using annotations

| Consumer | What it does with the value |
| --- | --- |
| [Custom content](../custom-content.md) | Parses the value as JSON and renders it on the entity page, as a JSON viewer or through your own template. |
| [Starlark links](../starlark-links.md) | `json.decode` turns the value into lists and dicts, for example to generate a link per environment. |
| [Annotation link templates](../configuration.md) | Uses the value as a string in a URL or title. |
| [Search](../query-syntax.md) | `annotation~'...'` matches the raw `key=value` text, including the JSON. |
| [CEL lint rules](../linting/cel.md) | `json.valid` and `json.decode` check that the value parses and has the expected shape. |

swcat does not display annotations on entity pages unless custom content is
configured for them. A few well-known `swcat/` annotations change how an entity
is drawn: see [Metadata](metadata.md).

## Annotations or status observations

Annotations are part of the catalog. People write them, they are reviewed and
versioned with the YAML, and they change when someone edits the file.

Information that a tool discovers, such as the latest build, a scan result or a
health check, belongs in a
[status observation](../json-api.md#status-observations). swcat stores
observations in its database, and [plugins](../plugins/index.md) and the JSON
API write them without touching the catalog. Observations are JSON values
rather than strings, and custom content renders them in the same way through
`ui.statusBasedContent`.
