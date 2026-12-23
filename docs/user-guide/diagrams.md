# Diagrams

The pages of domains, systems, components, APIs and resources contain a diagram of
the entity's relationships. `swcat` generates it from the catalog, so you don't have
to draw diagrams by hand and keep them up to date.

## Reading and navigating

In every diagram, you can:

* **Click a box** to open the page of that entity.
* **Hover over a line** to see the relationships it represents.
* **Click a line** to keep its tooltip open, so that you can follow the links in it.
    Press `Esc` or click elsewhere to close it.

The state of a diagram, such as the selected tab and expanded APIs, is part of the
page's URL. Share the URL to show others the same diagram.

By default, components are blue, APIs orange and resources green. To change the
color of a single entity, give it a
[`swcat/fillcolor`](catalog/metadata.md#display-annotations) annotation. To change
the color of all entities with a certain type or label, set `nodeColors` in the
[configuration](configuration.md#svg-configuration).

## Systems and domains

### External

This tab shows how a system is connected to other systems, or a domain to other
domains. Systems that consume its APIs or depend on its components and resources are
on the left. Systems whose APIs it consumes, or on whose components and resources it
depends, are on the right.

![External view of a system, with two systems that consume its API on the left
and two systems whose APIs it consumes on the
right](../images/system-external-view.png)

The names of all connected systems are listed above the diagram. Click a name to show
only that system, and click it again to show all of them. Use `Cmd`-click or
`Ctrl`-click to select several.

*Detail* controls what is drawn inside the systems:

* *Systems*: nothing, only the systems themselves.
* *APIs*: the APIs that connect them.
* *All*: also the components and resources involved.

For domains, the choice is between *Domains* and *Systems*. Relationships of entities
that are not drawn are listed in the tooltips of the lines.

### Internal

This tab shows the components, APIs and resources of a system and the relationships
between them, or the systems of a domain and the relationships between those.

In the diagram of a system, shift-click a box to hide it. Hidden entities are listed
above the diagram; click one to show it again. If the labels of the lines take up too
much space, turn them off with *Labels*.

To hide an entity permanently and for all users, give it a
[`swcat/internal-view`](catalog/metadata.md#display-annotations) annotation.

## Components

### Details

This tab shows all relationships of a component: its owner, its system, its
subcomponents, the APIs it provides and consumes, and its dependencies.

![Details view of a component with its owner, its system and the API it provides
on the left, and the API it consumes and its dependencies on the
right](../images/component-details.png)

A hollow arrowhead points to an API the component provides, a filled one to an API
it consumes. Dashed arrows are `dependsOn` relationships.

*Expand APIs* also shows the consumers of the provided APIs, the providers of the
consumed APIs, or both. Shift-click an API to expand or collapse only that API.

### Neighbors

This tab shows the components and resources a component is directly connected to,
through an API or a `dependsOn` relationship. Click a component to see its neighbors.

![Neighbors view of a component with three consumers on the left, and one
provider and three dependencies on the right](../images/neighbors-view.png)

Neighbors that consume an API of the component or depend on it are on the left.
Neighbors that provide an API it consumes, or that it depends on, are on the right. A
neighbor with relationships of both kinds is on the side where more of them belong.

* **Numbered squares** are APIs. They are attached to the component that provides the
    API, and the same number always means the same API. In the example,
    `pricing-engine` provides API 1 to three consumers, and consumes API 2. Hover
    over a square to see the name of the API, or click it to open its page. A square
    without a line is an API that has no consumers in the catalog.
* **Dashed arrows** are `dependsOn` relationships.
* **Orange boxes** are APIs without a provider in the catalog.
* **Stacked boxes** represent all providers or all consumers of an API. Click the
    stack to see which components these are.

By default, `swcat` draws a stack if an API has more than 3 providers or more than 10
consumers. You can change these limits in the
[configuration](configuration.md#svg-configuration). Shift-click a stack to show its
components as separate boxes. Shift-click a numbered square to do the same, or to
replace the separate boxes with a stack.

If the catalog specifies API versions, the tooltip of a line shows which versions the
consumer uses and which the provider offers.

## Graph builder

The graph builder draws a diagram of any entities you select. There are two ways to
open it:

* Click ![the graph builder icon](../images/graph-builder-icon.svg) in the navigation
    bar to start with an empty diagram.
* Click the same icon above the diagram of a component, API or resource to start with
    the entities of that diagram.

To add entities, search for them with a [query](query-syntax.md) and click *Add*.
Shift-click a box in the diagram to search for its related entities.

*System boundaries* draws a frame around the entities of each system.
![the "Fully connect" icon](../images/fully-connect-icon.svg) *Fully connect* adds
all entities that lie on a path between two selected ones. You can limit the length
of these paths.
