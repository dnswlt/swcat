# JFrog Xray BOM Plugin

The `JFrogXrayPlugin` retrieves a Software Bill of Materials (SBOM) from JFrog
Xray for an entity's Docker image. It stores a simplified list of dependencies
(a "MiniBOM") as a status observation, and can report dependencies found in
the SBOM that the entity does not declare in `swcat`.

## Connecting to JFrog

The connection to JFrog is configured on the command line, not in
`plugins.yml`, and is shared with the [AsyncAPI Importer](asyncapi.md).
Without `-jfrog-url`, both plugins are disabled (the server logs this and
starts anyway).

| Flag | Environment variable | Description |
|---|---|---|
| `-jfrog-url` | `SWCAT_JFROG_URL` | Base URL of your JFrog instance (e.g., `https://artifactory.example.com`). |
| | `SWCAT_JFROG_USER` | Username for Basic Auth. |
| | `SWCAT_JFROG_PASSWORD` | Password or API key for Basic Auth. |
| | `SWCAT_JFROG_MAVEN_SETTINGS_PATH` | Path to a Maven `settings.xml` to read the credentials from instead. |
| | `SWCAT_JFROG_MAVEN_SERVER_ID` | The `<server>` id in that `settings.xml` whose credentials to use. |

If `SWCAT_JFROG_MAVEN_SETTINGS_PATH` is set, `SWCAT_JFROG_USER` and
`SWCAT_JFROG_PASSWORD` are ignored.

## Configuration

The plugin is configured in `plugins.yml` with `kind: JFrogXrayPlugin`.

### Specification Fields

| Field | Type | Description |
|---|---|---|
| `componentsFilter` | `object` | Filters which components from the SBOM to include in the MiniBOM (see below). |
| `lintMissingDependencies` | `bool` | If `true`, report SBOM components that are entities in the catalog but are not declared as dependencies of the entity. |

### Components Filter (`componentsFilter`)

| Field | Type | Description |
|---|---|---|
| `types` | `[]string` | CycloneDX component types to include (e.g., `library`, `framework`). If empty, all types are included. |
| `namePattern` | `string` | A regular expression that component names must match. |

### Entity annotations

The plugin finds the image to look up through annotations on the entity:

| Annotation | Description |
|---|---|
| `jfrog.com/docker-repository` | **Required**. The Artifactory Docker repository holding the image. Inherited from parent entities, so it is typically set once on a System or Domain. |
| `docker.com/image` | The image name. Defaults to the entity name. |
| `maven.apache.org/coords` | The entity's Maven coordinates (`groupId:artifactId`), used to match SBOM components to catalog entities. Defaults to the entity name as the `artifactId`. |
| `swcat-lint/ignore-jfrog-xray` | Set to `ignore` to never report this entity as a missing dependency of another one. |

## Example Configuration

```yaml
plugins:
  jfrog-sbom:
    kind: JFrogXrayPlugin
    trigger: "kind=component AND type=service"
    spec:
      lintMissingDependencies: true
      componentsFilter:
        types: ["library"]
        namePattern: "^(com\\.my-company|org\\.apache)"
```

## How it Works

1.  **Tag Discovery:** The plugin lists the image's tags in Artifactory.
2.  **Version Selection:** It takes the three most recent tags that are valid
    semantic versions.
3.  **SBOM Export:** It requests a CycloneDX SBOM from Xray for the newest of
    them, falling back to the next one if the export fails. If it reaches the
    version it stored last time, the stored SBOM is kept and nothing is
    downloaded.
4.  **Processing:** It filters the SBOM components with `componentsFilter` and
    builds the MiniBOM.
5.  **Dependency Matching:** If `lintMissingDependencies` is set and the entity
    is a Component, it compares the MiniBOM with the entity's `dependsOn`,
    `consumesApis` and `providesApis`. An SBOM component that is an entity in
    the catalog but is not among them becomes a lint finding. This runs on
    every execution, since the declared dependencies may have changed even
    when the SBOM has not.

### Status observations

| Key | Content |
|---|---|
| `swcat-plugins/jfrog-xray-sbom` | The MiniBOM. The observation's `version` is the image tag it was taken from. |
| `swcat-lint/finding-jfrog-xray` | A `LintFinding` listing the missing dependencies. Removed again once there are none. |

The finding appears among the entity's lint findings when `lint.yml` sets
`checkStatus: true`.

### MiniBOM Structure

```json
{
  "name": "image-name",
  "version": "1.4.2",
  "components": [
    "groupId:artifactId:version",
    "another-groupId:another-artifactId:version"
  ]
}
```

## Visualization

Use [Custom Content](../custom-content.md) to display the SBOM. Without a
template, the observation is shown as JSON:

```yaml
ui:
  statusBasedContent:
    swcat-plugins/jfrog-xray-sbom:
      heading: Software Bill of Materials
```

To show the components as a list instead:

```yaml
ui:
  statusBasedContent:
    swcat-plugins/jfrog-xray-sbom:
      heading: Software Bill of Materials
      template: |
        <p>{{ .name }} {{ .version }}</p>
        <ul>{{ range .components }}<li><code>{{ . }}</code></li>{{ end }}</ul>
```
