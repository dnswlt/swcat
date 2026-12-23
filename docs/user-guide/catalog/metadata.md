# Metadata

Every entity definition follows the Kubernetes Resource Model (KRM) structure
and therefore consists of four fields:

```yaml
apiVersion: swcat/v1
kind: Component  # Or System, Resource, API, etc.
metadata: ... # See this section
spec: ...  # Specific to each entity kind
```

The `metadata` section contains the following fields.

The valid `metadata` fields are the following:

* `name` - *required* - The name of the entity. Must be unique within the catalog
    for any given namespace + kind pair.

* `namespace` - *optional* - The namespace that the entity belongs to.
    If empty, the entity is assume to live in the default namespace.

* `title` - *optional* - A display name of the entity, used in certain places in the UI.

* `description` - *optional* - A description of the entity, shown on its
    detail page. For in-depth documentation of a component, API, etc., use the
    `links` field to reference it.

    The description is rendered as
    [GitHub Flavored Markdown](https://github.github.com/gfm/): besides the
    usual emphasis, lists, links and code, it supports tables, task lists,
    strikethrough, and bare URLs, which become links. Raw HTML is not
    rendered. Links to other sites open in a new tab.

    Entity references such as `system:payments` or `component:my-ns/checkout`
    become links to that entity's page, provided the entity exists in the
    catalog.

* `labels` - *optional* - User-specified key/value pairs
    that are displayed as small chips in the swcat UI entity detail view and
    that can be used for filtering entities.
    See the k8s documentation for the intended semantics of
    [labels](https://kubernetes.io/docs/concepts/overview/working-with-objects/labels/).

* `annotations` - *optional* - User-specified key/value pairs for information
    the schema has no field for. Values are strings, often holding JSON, which
    [custom content](../custom-content.md), [links](../starlark-links.md) and
    plugins can interpret. They are not shown on entity pages by themselves.
    See [Structured annotations](annotations.md), and the k8s documentation for
    [annotations](https://kubernetes.io/docs/concepts/overview/working-with-objects/annotations/).

<a id="display-annotations"></a>

!!! tip
    There are a few well-known annotations that can be used to control the display
    of entities in the UI:

    * `swcat/stereotype` - A `<<stereotype>>` label that should be shown for the node
        in SVG diagrams.
    * `swcat/fillcolor` - An SVG color name or 6-digit hex color code
        (e.g., `#7f7f7f`) that should be used to color the entity node in SVG diagrams.
    * `swcat/internal-view` - How the internal view of the entity's system (for a
        system: of its domain) draws the entity. `hidden` leaves it out, together with
        its edges. `no-edges` draws it, but none of its edges, and puts a badge on
        its box that counts them; hovering or clicking the badge lists them. The
        entities at the other end list them in their tooltip. Use it
        for entities that would clutter that view, such as a database every
        component uses.
        Other diagrams draw the entity as usual, and the value is not inherited.

* `tags` - *optional* - A list of single-valued strings that can used to, well,
    tag entities.

* `links` - *optional* - A list of external hyperlinks related to the entity
    (e.g., documentation).

    * `url` - *required* - The URL that the link points to.
    * `title` - *optional* - The title of the link (shown instead of the raw URL, if given).
    * `type` - *optional* - The type of link, e.g., "documentation".
    * `icon` - *optional* - The name of an icon to display along with the link.
        `code` shows a code icon; any other value shows the default link icon.

Example:

```yaml
metadata:
  name: my-component
  namespace: my-namespace
  title: My Component
  description: |
    Brief description of the entity. **Can** use _simple_ Markdown,
    including [links](https://example.com).
  labels:
    foobar.dev/language: java17
  annotations:
    swcat/stereotype: new
  tags:
    - needs-update
  links:
    - url: https://example.com/my-component
      title: Source code
```
