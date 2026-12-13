---
name: swcat-api
description: Query a running swcat software catalog over its HTTP API — find components, systems, domains, APIs, resources and owning teams, and how they relate (who provides or consumes an API, what depends on what) — and attach status observations to entities. Use when a question about services, APIs, ownership or dependencies can be answered from a swcat server.
---

# Using a swcat catalog

This covers what every swcat installation has in common. What a particular
catalog contains (namespaces, naming, annotations, observation keys) belongs in
a team's own skill.

The examples use `$SWCAT_URL` for the server's base URL; if you don't know it,
ask. `curl "$SWCAT_URL/health"` answers `OK` when the server is reachable.

## Data model

- **Domain** — a business area; groups Systems. Can be a `subdomainOf` another.
- **System** — an application; groups Components, APIs and Resources.
- **Component** — something deployable. `providesApis`, `consumesApis`,
  `dependsOn` (Components, Resources), `subcomponentOf`.
- **API** — an interface (REST, gRPC, topics, …).
- **Resource** — infrastructure: databases, caches, brokers. `dependsOn`.
- **Group** — a team; the `owner` of every other entity.

Components, APIs and Resources belong to a `system` and get their `domain` from
it. Components mostly depend on each other through APIs: A consumes an API that
B provides. `dependsOn` lists only direct dependencies, so a path between two
components usually runs component → API → component.

An entity reference is `kind:namespace/name`, with the namespace omitted when it
is `default`: `component:flights-routes`, `api:external/vendor-alpha-api`.

Field docs: <https://dnswlt.github.io/swcat/user-guide/catalog/>.

## Querying

`GET /catalog/entities?q=<query>`. Use this as the template for every query,
changing `q` and the jq filter:

```bash
curl -sS --fail-with-body -G "$SWCAT_URL/catalog/entities" \
  --data-urlencode "q=kind=api providedBy=flights-search-backend" \
  | jq -r '.entities[]?.ref'
```

`--data-urlencode` because queries contain spaces, quotes, `=` and `[`. No match
prints nothing; a bad query fails with `400`, and rerunning without `jq` shows
the message. Always pass `q` (without it you get the whole catalog), and project
with `jq`: entities can carry large annotations.

Query syntax (full docs: <https://dnswlt.github.io/swcat/user-guide/query-syntax/>):

- `attr:value` contains (case-insensitive), `attr=value` equals, `attr~regex`.
  A bare term searches the qualified name.
- `AND` (implicit), `OR`, `!`, parentheses.
- Attributes: `kind`, `name`, `namespace`, `title`, `description`, `tag`,
  `label`, `annotation`, `type`, `lifecycle`, `owner`, `system`, `domain`,
  `status`, `*` (full text), and the relationships `providesApis`,
  `consumesApis`, `providedBy`, `consumedBy`, `dependsOn`, `dependents`,
  `subcomponentOf`, `subcomponents`, `components`, `apis`, `resources`,
  `systems`, `rel` (any direct relationship).
- `relationship[query]` matches if a related entity satisfies `query`:
  `kind=component consumesApis[domain=payments]`.

Each entity in the response has its `ref` (the string form above), `kind`,
`metadata`, and its spec in a per-kind field (`componentSpec`, `apiSpec`, …).
Inside specs, references are objects `{"kind", "namespace", "name"}`, wrapped in
`{"ref": {...}, "label": ...}` in relationship lists. Specs include the inverse
relationships too: an API's `providers` and `consumers`, `dependents`,
`subcomponents`, a System's `components`, `apis` and `resources`, a Domain's
`systems`.

### Pitfalls

- **Use `=` for identity.** `:` is a substring match: `owner:team-a` also
  matches `team-ab`.
- **Value forms differ, and a wrong one matches nothing rather than failing.**
  `name=` takes the bare name. Relationship attributes take the qualified name
  without kind: `flights-routes`, `external/vendor-alpha-api`, never
  `default/...`. `rel=` takes a full reference in quotes:
  `rel='component:flights-routes'`.
- **`R=X` tests the entity's own `R`.** `providedBy=X` finds the APIs X
  provides; `dependsOn=X` finds what depends on X; `dependents=X` finds what X
  depends on.
- **Quote values** containing spaces or any of `( ) [ ] ! : ' " ~ =`, regex
  classes included: `name~'^[a-z]+-prod$'`. No escaping: quote with `"` a value
  containing `'`, and vice versa.
- **One hop per bracket**, and no transitive search. Nest brackets for a known
  sequence: components reaching `X` through an API are
  `kind=component consumesApis[providedBy[dependsOn=X]]`. To discover a path,
  fetch each entity and follow its spec.
- Only the catalog's default branch is served.

### Recipes

| Question | Query |
| --- | --- |
| One entity and all its relationships | `kind=component name=flights-routes` |
| Who consumes an API | `consumesApis=flights-search-api` |
| What a team owns | `owner=flights-owner` |
| A system's parts | `system=flights-search !kind=system` |
| A domain's APIs used from outside it | `kind=api domain=payments consumedBy[!domain=payments]` |
| Consumers of a team's APIs | `kind=component consumesApis[owner=payments-owner]` |

To link the user to an entity: `$SWCAT_URL/ui/<kinds>/<qualified-name>`, e.g.
`/ui/apis/external/vendor-alpha-api`; to a diagram:
`/ui/graph?e=component:flights-routes&e=resource:routes-database`.

## Lint findings

```bash
curl -sS --fail-with-body -X POST "$SWCAT_URL/catalog/findings" \
  -H 'Content-Type: application/json' -d '{"lint": {"query": "kind=api"}}' \
  | jq -c '.lint.findings[]? | select(.severity == "error")'
```

An empty body returns the findings of all entities. Each has `entity`,
`ruleName`, `severity` (`error`, `warn`, `info`) and `message`. An empty result
means "no findings" only if `.lint.status.state` is `STATE_OK`.

The same request can run scans comparing the catalog with Kubernetes,
Prometheus, Bitbucket or entities' links: untracked workloads or files, broken
links. They contact those systems, so run one only when asked; see
<https://dnswlt.github.io/swcat/user-guide/json-api/#lint-findings-and-scans>.

## Writing status observations

Entities live in YAML, usually in git, and are not edited through the API. What
it writes are **status observations**: machine-produced facts (a build result, a
health state) stored on the server under a key and returned in the entity's
`status`. Writes change a shared server: confirm with the user first, and only
write keys your tool owns.

The entity reference and the key are one path segment each, so `/` must be sent
as `%2F`:

```bash
curl -sS -X POST \
  "$SWCAT_URL/catalog/entities/api:external%2Fvendor-alpha-api/observations/team-x%2Fhealth" \
  -H 'Content-Type: application/json' \
  -d '{"value": {"state": "green"}, "producer": "team-x-probe"}'
```

`value` and `producer` are required. Posting the key again overwrites it;
`DELETE` on the URL removes it. A read-only server, or one without a database,
answers `412`. More, including bulk deletes:
<https://dnswlt.github.io/swcat/user-guide/json-api/#status-observations>.
