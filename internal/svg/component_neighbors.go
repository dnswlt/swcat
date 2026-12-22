package svg

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/repo"
	"github.com/dnswlt/swcat/internal/sysview"
)

// MaxProviders is the number of providers up to which the neighbors view draws
// the providers of a consumed API. An API with more is collapsed: a single box
// takes their place. Whoever consumes an API depends on the API rather
// than on which of its many providers answers.
//
// The consumers of a provided API are never collapsed by default, however many
// there are: they are who a change of the component affects.
const MaxProviders = 3

// The URL params that hold what a neighbors view shows other than by default.
// Each lists APIs. Which one applies depends on the default, so that listing an
// API always reverses it, and a link only holds what somebody chose.
const (
	ParamExpand            = "expand"   // draw the providers of a consumed API that has many
	ParamCollapse          = "collapse" // do not draw those of one that has few
	ParamCollapseConsumers = "cc"       // do not draw the consumers of a provided API
)

// NeighborsViewOptions configures the neighbors view of a component.
type NeighborsViewOptions struct {
	// CollapseProviders are the consumed APIs whose providers are drawn as one box.
	CollapseProviders []*catalog.Ref
	// CollapseConsumers are the provided APIs whose consumers are drawn as one box.
	CollapseConsumers []*catalog.Ref
}

// NewNeighborsViewOptions determines what the neighbors view of c collapses,
// given the APIs listed in the view's params. Refs that change nothing are
// ignored, so equal options mean equal diagrams.
func NewNeighborsViewOptions(r *repo.Repository, c *catalog.Component, expand, collapse, collapseConsumers []*catalog.Ref) *NeighborsViewOptions {
	contains := func(refs []*catalog.Ref, ref *catalog.Ref) bool {
		return slices.ContainsFunc(refs, ref.Equal)
	}
	opts := &NeighborsViewOptions{}
	for _, a := range c.Spec.ConsumesAPIs {
		api := r.API(a.Ref)
		if api == nil {
			continue
		}
		n := len(othersThan(c, api.GetProviders()))
		collapsed := contains(collapse, a.Ref)
		if n > MaxProviders {
			collapsed = !contains(expand, a.Ref)
		}
		if n > 0 && collapsed {
			opts.CollapseProviders = append(opts.CollapseProviders, a.Ref)
		}
	}
	for _, a := range c.Spec.ProvidesAPIs {
		api := r.API(a.Ref)
		if api != nil && contains(collapseConsumers, a.Ref) && len(othersThan(c, api.GetConsumers())) > 0 {
			opts.CollapseConsumers = append(opts.CollapseConsumers, a.Ref)
		}
	}
	return opts
}

// refsTo returns those of refs that are to the given entity.
func refsTo(refs []*catalog.LabelRef, to *catalog.Ref) []*catalog.LabelRef {
	var out []*catalog.LabelRef
	for _, r := range refs {
		if r.Ref.Equal(to) {
			out = append(out, r)
		}
	}
	return out
}

// othersThan returns refs without those to c and without duplicates.
func othersThan(c *catalog.Component, refs []*catalog.LabelRef) []*catalog.LabelRef {
	var out []*catalog.LabelRef
	for _, r := range refs {
		same := func(o *catalog.LabelRef) bool { return o.Ref.Equal(r.Ref) }
		if !r.Ref.Equal(c.GetRef()) && !slices.ContainsFunc(out, same) {
			out = append(out, r)
		}
	}
	return out
}

// providersToggle returns the param that expands or collapses the providers of
// an API consumed by c.
func providersToggle(c *catalog.Component, api *catalog.API) string {
	switch n := len(othersThan(c, api.GetProviders())); {
	case n == 0:
		return ""
	case n > MaxProviders:
		return ParamExpand
	default:
		return ParamCollapse
	}
}

// consumersToggle does the same for the consumers of an API provided by c.
func consumersToggle(c *catalog.Component, api *catalog.API) string {
	if len(othersThan(c, api.GetConsumers())) == 0 {
		return ""
	}
	return ParamCollapseConsumers
}

// apiPortLabel returns the label of the n-th API of a diagram, counting from 0.
func apiPortLabel(n int) string {
	return strconv.Itoa(n + 1)
}

// portColors returns the fill and border of an API's port, given those of its
// box in other diagrams. A port has the same hue, but is darker: the pastels
// that suit a box are too pale for something this small on top of one.
func portColors(boxFill, boxBorder string) (fill, border string) {
	fill, err := AdjustLightness(boxFill, 0.8)
	if err != nil {
		return boxFill, boxBorder // a color name, which cannot be adjusted
	}
	border, err = AdjustLightness(boxFill, 0.6)
	if err != nil {
		return boxFill, boxBorder
	}
	return fill, border
}

// neighborLink is one relationship between a component and a neighbor: through
// an API one of them provides and the other consumes, or a dependsOn.
type neighborLink struct {
	api *catalog.API // nil for a dependsOn
	// toFocal says that the neighbor uses the component, rather than the other
	// way round.
	toFocal bool
	// uses are the references of the end that uses the other, and provides, for
	// an API, those of the end that provides it. An API can have several, such as
	// one per version during a migration; a dependsOn has one. They are empty for
	// the end that is a collapsed box, which stands for many.
	uses, provides []*catalog.LabelRef
}

// componentNeighbor is an entity directly connected to a component, with all
// links between the two; or, if an API is collapsed, all its other providers or
// consumers, which are drawn as one box.
type componentNeighbor struct {
	// entity is nil for the providers or consumers of a collapsed API.
	entity catalog.Entity
	links  []neighborLink
	// collapsed are those providers or consumers. The only link is the API's.
	collapsed []*catalog.LabelRef
}

// usesFocal reports whether the neighbor belongs with those that use the
// component, rather than with those it uses. One that does both goes where more
// of its links are.
func (n *componentNeighbor) usesFocal() bool {
	incoming := 0
	for _, l := range n.links {
		if l.toFocal {
			incoming++
		}
	}
	return 2*incoming >= len(n.links)
}

// componentNeighbors is the content of a component's neighbors view.
type componentNeighbors struct {
	focal *catalog.Component
	// using are the neighbors that use the component, used those it uses, each
	// in the order they are drawn. used can contain APIs: those the component
	// consumes, but nothing in the catalog provides.
	using, used []*componentNeighbor
	// apis are the APIs drawn as ports, in the order they are numbered.
	apis []*catalog.API
	// loose are the provided ones among them that no other component consumes.
	loose []*catalog.API
}

// collectComponentNeighbors gathers the components and resources that are
// connected to c by a dependsOn in either direction, or by an API that one of
// the two provides and the other consumes. A collapsed API connects c to a single
// box: a provider or consumer of it has a box of its own only if it is connected
// to c in another way, and then only for that.
func (r *render) collectComponentNeighbors(c *catalog.Component, opts *NeighborsViewOptions) *componentNeighbors {
	m := &componentNeighbors{focal: c}
	collapsesProviders := refSet(opts.CollapseProviders)
	collapsesConsumers := refSet(opts.CollapseConsumers)

	number := map[string]int{} // API ref -> index in m.apis
	addAPI := func(api *catalog.API) {
		ref := api.GetRef().String()
		if _, ok := number[ref]; !ok {
			number[ref] = len(m.apis)
			m.apis = append(m.apis, api)
		}
	}

	byRef := map[string]*componentNeighbor{}
	var neighbors []*componentNeighbor
	add := func(e catalog.Entity, link neighborLink) {
		ref := e.GetRef().String()
		n := byRef[ref]
		if n == nil {
			n = &componentNeighbor{entity: e}
			byRef[ref] = n
			neighbors = append(neighbors, n)
		}
		n.links = append(n.links, link)
	}

	addCollapsed := func(link neighborLink, refs []*catalog.LabelRef) {
		neighbors = append(neighbors, &componentNeighbor{links: []neighborLink{link}, collapsed: refs})
	}

	seen := map[string]bool{}
	for _, a := range c.Spec.ProvidesAPIs {
		api := r.repo.API(a.Ref)
		if api == nil || seen[a.Ref.String()] {
			continue
		}
		seen[a.Ref.String()] = true
		// A component that consumes an API it provides itself is not its own
		// neighbor.
		consumers := othersThan(c, api.GetConsumers())
		if len(consumers) == 0 {
			m.loose = append(m.loose, api)
			continue
		}
		addAPI(api)
		provides := refsTo(c.Spec.ProvidesAPIs, a.Ref)
		if collapsesConsumers[a.Ref.String()] {
			addCollapsed(neighborLink{api: api, toFocal: true, provides: provides}, consumers)
			continue
		}
		for _, consumer := range consumers {
			add(r.repo.Entity(consumer.Ref), neighborLink{
				api: api, toFocal: true,
				uses: refsTo(api.GetConsumers(), consumer.Ref), provides: provides,
			})
		}
	}
	// The loose ones are drawn below the others, so they are numbered after them.
	for _, api := range m.loose {
		addAPI(api)
	}
	seen = map[string]bool{}
	for _, a := range c.Spec.ConsumesAPIs {
		api := r.repo.API(a.Ref)
		if api == nil || seen[a.Ref.String()] {
			continue
		}
		seen[a.Ref.String()] = true
		uses := refsTo(c.Spec.ConsumesAPIs, a.Ref)
		providers := othersThan(c, api.GetProviders())
		switch {
		case collapsesProviders[a.Ref.String()]:
			addAPI(api)
			addCollapsed(neighborLink{api: api, uses: uses}, providers)
		case len(providers) > 0:
			addAPI(api)
			for _, provider := range providers {
				add(r.repo.Entity(provider.Ref), neighborLink{
					api: api, uses: uses, provides: refsTo(api.GetProviders(), provider.Ref),
				})
			}
		case len(api.GetProviders()) == 0:
			// It takes the place of the component that provides it.
			add(api, neighborLink{api: api, uses: uses})
		}
	}
	for _, d := range othersThan(c, c.GetDependents()) {
		add(r.repo.Entity(d.Ref), neighborLink{toFocal: true, uses: []*catalog.LabelRef{d}})
	}
	for _, d := range othersThan(c, c.Spec.DependsOn) {
		add(r.repo.Entity(d.Ref), neighborLink{uses: []*catalog.LabelRef{d}})
	}

	// Links and neighbors are ordered by the number of their API, so that equal
	// ports are next to each other. What has no number comes last: first
	// entities connected by a dependsOn, then APIs without a provider.
	rank := func(l neighborLink) int {
		if l.api == nil {
			return len(m.apis)
		}
		if i, ok := number[l.api.GetRef().String()]; ok {
			return i
		}
		return len(m.apis) + 1
	}
	for _, n := range neighbors {
		slices.SortStableFunc(n.links, func(a, b neighborLink) int {
			return cmp.Compare(rank(a), rank(b))
		})
	}
	slices.SortStableFunc(neighbors, func(a, b *componentNeighbor) int {
		if c := cmp.Compare(rank(a.links[0]), rank(b.links[0])); c != 0 {
			return c
		}
		if a.entity == nil || b.entity == nil {
			// A collapsed API comes before other neighbors sorted by the same API.
			return cmp.Compare(len(b.collapsed), len(a.collapsed))
		}
		return a.entity.GetRef().Compare(b.entity.GetRef())
	})
	for _, n := range neighbors {
		if n.usesFocal() {
			m.using = append(m.using, n)
		} else {
			m.used = append(m.used, n)
		}
	}
	return m
}

func refSet(refs []*catalog.Ref) map[string]bool {
	set := map[string]bool{}
	for _, ref := range refs {
		set[ref.String()] = true
	}
	return set
}

// name returns what tooltips call the neighbor.
func (n *componentNeighbor) name() string {
	if n.entity == nil {
		return n.collapsedLabel()
	}
	return n.entity.GetQName()
}

// collapsedLabel says what the box of a collapsed API stands for, e.g.
// "4 providers". The focal component is not counted if it is one of them: the box
// is what it is connected to.
func (n *componentNeighbor) collapsedLabel() string {
	noun := "provider"
	if n.links[0].toFocal {
		noun = "consumer"
	}
	if len(n.collapsed) != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", len(n.collapsed), noun)
}

// collapsedSection is the tooltip section that lists them.
func (n *componentNeighbor) collapsedSection() dot.TooltipSection {
	title := "Provided by"
	if n.links[0].toFocal {
		title = "Consumed by"
	}
	return dot.TooltipSection{Title: title, Items: tooltipItems(n.collapsed)}
}

func tooltipItems(refs []*catalog.LabelRef) []dot.TooltipItem {
	var items []dot.TooltipItem
	for _, r := range refs {
		items = append(items, dot.TooltipItem{Ref: r.Ref.String(), Label: r.QName()})
	}
	slices.SortFunc(items, func(a, b dot.TooltipItem) int { return cmp.Compare(a.Label, b.Label) })
	return items
}

// apiSection is the tooltip section that names the API behind a link.
func apiSection(api *catalog.API) dot.TooltipSection {
	return dot.TooltipSection{
		Title: "API",
		Items: []dot.TooltipItem{{Ref: api.GetRef().String(), Label: api.GetQName()}},
	}
}

// buildNeighborDiagram translates collected neighbors into the input of the
// renderer, together with the sidecar metadata the frontend needs.
func (r *render) buildNeighborDiagram(m *componentNeighbors) (*sysview.NeighborDiagram, *dot.SVGGraphMetadata) {
	b := &diagramBuilder{
		render: r,
		meta: &dot.SVGGraphMetadata{
			Nodes:    map[string]*dot.NodeInfo{},
			Edges:    map[string]*dot.EdgeInfo{},
			Clusters: map[string]*dot.ClusterInfo{},
			Ports:    map[string]*dot.PortInfo{},

			Summaries: map[string]*dot.SummaryInfo{},
		},
	}
	number := map[string]int{}
	for i, api := range m.apis {
		number[api.GetRef().String()] = i
	}
	port := func(api *catalog.API, toggle string) *sysview.Port {
		ref := api.GetRef().String()
		layout := r.nodeLayout(api)
		fill, border := portColors(layout.FillColor, layout.BorderColor)
		p := &sysview.Port{
			ID:     fmt.Sprintf("svg-port-%d", len(b.meta.Ports)),
			Ref:    ref,
			Label:  apiPortLabel(number[ref]),
			Fill:   fill,
			Border: border,
			Toggle: toggle,
		}
		b.meta.Ports[p.ID] = &dot.PortInfo{
			Ref: ref,
			Tooltip: dot.Tooltip{
				Title: api.GetQName(),
				Type:  layout.Tooltip.Type,
				Attrs: layout.Tooltip.Attrs,
			},
		}
		return p
	}
	column := func(neighbors []*componentNeighbor) []*sysview.Neighbor {
		var out []*sysview.Neighbor
		for _, n := range neighbors {
			sn := &sysview.Neighbor{}
			api, isAPI := n.entity.(*catalog.API)
			switch {
			case n.entity == nil:
				sn.Node = b.collapsedNode(m.focal, n)
			case isAPI:
				sn.Node = b.apiNode(api)
			default:
				sn.Node = b.node(n.entity)
			}
			for _, l := range n.links {
				sl := &sysview.Link{
					ID:      fmt.Sprintf("svg-edge-%d", len(b.meta.Edges)),
					ToFocal: l.toFocal,
					// A port says which end provides the API. Without one, an
					// arrow says which end is used.
					Arrow:  l.api == nil || isAPI,
					Dashed: l.api == nil,
				}
				b.meta.Edges[sl.ID] = r.neighborLinkInfo(m.focal, n, sn.Node, l)
				if l.toFocal && l.api != nil {
					sl.Port = port(l.api, consumersToggle(m.focal, l.api))
				} else if l.api != nil && !isAPI {
					sl.Port = port(l.api, providersToggle(m.focal, l.api))
				}
				sn.Links = append(sn.Links, sl)
			}
			out = append(out, sn)
		}
		return out
	}

	d := &sysview.NeighborDiagram{
		Focal: b.node(m.focal),
		Left:  column(m.using),
		Right: column(m.used),
	}
	for _, api := range m.loose {
		d.Loose = append(d.Loose, port(api, ""))
	}
	return d, b.meta
}

// apiNode returns the box of an API that is drawn because it has no provider.
func (b *diagramBuilder) apiNode(api *catalog.API) *sysview.Node {
	n := b.node(api)
	// The view is about components. What a stereotype says about an API is left
	// out, as it is for the APIs drawn as ports.
	n.Labels = slices.DeleteFunc(n.Labels, func(l sysview.Label) bool { return l.Style&sysview.StyleEm != 0 })
	return n
}

// collapsedNode returns the box that stands for the providers or consumers of a
// collapsed API. It looks like a stack of components, which is what they are.
func (b *diagramBuilder) collapsedNode(focal *catalog.Component, n *componentNeighbor) *sysview.Node {
	link := n.links[0]
	toggle := providersToggle(focal, link.api)
	if link.toFocal {
		toggle = consumersToggle(focal, link.api)
	}
	id := fmt.Sprintf("svg-summary-%d", len(b.meta.Summaries))
	b.meta.Summaries[id] = &dot.SummaryInfo{Tooltip: dot.Tooltip{
		Title:    link.api.GetQName(),
		Sections: []dot.TooltipSection{n.collapsedSection()},
	}}
	// A stack has a darker outline than other boxes: it is what shows the layers.
	border, err := AdjustLightness(componentColor, 0.65)
	if err != nil {
		border = boxBorderColor(componentColor)
	}
	return &sysview.Node{
		ID: id,
		// The API goes below: a small line above the name is where the boxes of
		// components have their system.
		Labels: []sysview.Label{
			{Text: n.collapsedLabel()},
			{Text: link.api.GetQName(), Style: sysview.StyleSmall | sysview.StyleLight},
		},
		Fill:    componentColor,
		Border:  border,
		Summary: link.api.GetRef().String(),
		Toggle:  toggle,
	}
}

// refsAttr returns a tooltip attribute that lists the versions, labels and other
// attributes of refs, such as "v1, v2 · oauth", or none if they have no such thing.
func (r *render) refsAttr(key string, refs []*catalog.LabelRef) []dot.TooltipAttr {
	var values []string
	for _, ref := range refs {
		var parts []string
		if v, ok := ref.GetAttr(catalog.VersionAttrKey); ok {
			parts = append(parts, v)
		}
		_, attrs := r.edgeLabelTooltipAttrs(ref)
		for _, a := range attrs {
			switch a.Key {
			case catalog.VersionAttrKey: // comes first
			case "label":
				parts = append(parts, a.Value)
			default:
				parts = append(parts, a.Key+": "+a.Value)
			}
		}
		if len(parts) > 0 {
			values = append(values, strings.Join(parts, " · "))
		}
	}
	if len(values) == 0 {
		return nil
	}
	return []dot.TooltipAttr{{Key: key, Value: strings.Join(values, ", ")}}
}

// neighborLinkInfo describes a link in the direction of use, like the arrows of
// other views: from the consumer or dependent to what it uses. node is the box
// of the neighbor.
func (r *render) neighborLinkInfo(focal *catalog.Component, n *componentNeighbor, node *sysview.Node, l neighborLink) *dot.EdgeInfo {
	from, to := focal.GetRef().String(), node.ID
	fromName, toName := focal.GetQName(), n.name()
	if l.toFocal {
		from, to = to, from
		fromName, toName = toName, fromName
	}
	info := &dot.EdgeInfo{From: from, To: to, Tooltip: dot.Tooltip{Title: fromName + " → " + toName}}
	if l.api == nil {
		_, info.Attrs = r.edgeLabelTooltipAttrs(l.uses[0])
	} else {
		// Both ends say what they mean by the API. They can disagree, such as on
		// its version, so the tooltip says who says what.
		info.Attrs = append(info.Attrs, r.refsAttr("consumes", l.uses)...)
		info.Attrs = append(info.Attrs, r.refsAttr("provides", l.provides)...)
	}
	if l.api != nil && l.api.GetRef().String() != node.ID {
		info.Sections = append(info.Sections, apiSection(l.api))
	}
	if n.entity == nil {
		info.Sections = append(info.Sections, n.collapsedSection())
	}
	return info
}

// ComponentNeighborsGraph generates an SVG of the components and resources that
// are directly connected to a component, those that use it on the left and
// those it uses on the right. APIs are not boxes but numbered ports on the
// component that provides them. opts says which of them are collapsed.
//
// Like the external views, it is laid out in process (see internal/sysview).
func (r *Renderer) ComponentNeighborsGraph(_ context.Context, component *catalog.Component, opts *NeighborsViewOptions) (*Result, error) {
	rd := &render{Renderer: r, kind: DiagramComponent, focalEntity: component}
	d, meta := rd.buildNeighborDiagram(rd.collectComponentNeighbors(component, opts))
	return &Result{
		SVG:      sysview.RenderNeighbors(d, sysview.DefaultStyle()),
		Metadata: meta,
	}, nil
}
