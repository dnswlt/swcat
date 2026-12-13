package svg

// The internal view of a system: its parts and how they relate, drawn by
// graphviz, and what it leaves out, which the tooltips name.

import (
	"context"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/repo"
)

// SystemInternalViewOptions configures the internal view of a system.
type SystemInternalViewOptions struct {
	// HideEdgeLabels leaves the labels off the edges. Dot makes room for every
	// label, so a system with many labelled relationships gets far bigger than
	// its boxes need. The edge tooltips still show what the labels would say.
	HideEdgeLabels bool
	// Hidden are entities of the system to leave out, together with their
	// edges. Entities that lose all their edges that way are still drawn.
	Hidden []*catalog.Ref
}

// internalSectionsByStyle names, for an edge of the internal view, how the
// relationship reads from its source and from its target. They are the
// sections that list relationships the view leaves out.
var internalSectionsByStyle = map[dot.EdgeStyle][2]string{
	dot.ESProvidedBy: {"Provided by", "Provides"},
	dot.ESNormal:     {"Consumes", "Consumed by"},
	dot.ESDependsOn:  {"Depends on", "Incoming"},
}

// internalSectionTitles is the order in which they are listed.
var internalSectionTitles = []string{
	"Provides", "Provided by", "Consumes", "Consumed by", "Depends on", "Incoming",
}

func (r *render) generateSystemInternalDotSource(system *catalog.System, opts *SystemInternalViewOptions) *dot.DotSource {
	hideLabels := opts != nil && opts.HideEdgeLabels
	hidden := map[string]bool{}
	if opts != nil {
		for _, ref := range opts.Hidden {
			hidden[ref.String()] = true
		}
	}
	isHidden := func(e catalog.Entity) bool {
		return hidden[e.GetRef().String()] || internalViewMode(e) == catalog.InternalViewHidden
	}
	omitted := newOmittedRelationships(internalSectionTitles...)
	dw := dot.New(dot.WriterConfig{
		EdgeMinLen: r.config.CompactEdgeMinLen,
	})
	dw.Start()
	addNode := func(e catalog.Entity) {
		if !isHidden(e) {
			dw.AddNode(r.entityNode(e))
		}
	}

	// No cluster around the system: everything in the view is part of it, and
	// the page it is shown on already says which system that is.

	// Components
	for _, c := range system.GetComponents() {
		addNode(r.repo.Component(c))
	}

	// APIs
	for _, a := range system.GetAPIs() {
		addNode(r.repo.API(a))
	}

	// Resources
	for _, res := range system.GetResources() {
		addNode(r.repo.Resource(res))
	}

	// Convenience helper to add an internal dependency edge.
	addInternalDep := func(src, dst catalog.SystemPart, ref *catalog.LabelRef, style dot.EdgeStyle) {
		if !src.GetSystem().Equal(dst.GetSystem()) || isHidden(src) || isHidden(dst) {
			return
		}
		srcOff := internalViewMode(src) == catalog.InternalViewNoEdges
		dstOff := internalViewMode(dst) == catalog.InternalViewNoEdges
		if srcOff || dstOff {
			titles := internalSectionsByStyle[style]
			omitted.add(src, titles[0], dst, srcOff)
			omitted.add(dst, titles[1], src, dstOff)
			return
		}
		edge := r.entityEdgeLabel(src, dst, ref, style)
		if hideLabels {
			edge.Layout.Label = ""
		}
		dw.AddEdge(edge)
	}

	// Components
	for _, c := range system.GetComponents() {
		comp := r.repo.Component(c)
		// API links
		for _, ref := range comp.Spec.ConsumesAPIs {
			ap := r.repo.API(ref.Ref)
			addInternalDep(comp, ap, ref, dot.ESNormal)
		}
		for _, ref := range comp.Spec.ProvidesAPIs {
			ap := r.repo.API(ref.Ref)
			addInternalDep(ap, comp, ref, dot.ESProvidedBy)
		}
		// Dependency links
		for _, ref := range comp.Spec.DependsOn {
			entity := r.repo.Entity(ref.Ref)
			if sp, ok := entity.(catalog.SystemPart); ok {
				addInternalDep(comp, sp, ref, dot.ESDependsOn)
			}
		}
	}

	// APIs don't have outgoing references.

	// Resources
	for _, res := range system.GetResources() {
		resource := r.repo.Resource(res)
		// Dependency links
		for _, d := range resource.Spec.DependsOn {
			entity := r.repo.Entity(d.Ref)
			if sp, ok := entity.(catalog.SystemPart); ok {
				addInternalDep(resource, sp, d, dot.ESDependsOn)
			}
		}
	}

	dw.End()

	res := dw.Result()
	r.addOtherSystems(system, res.Metadata)
	omitted.apply(res.Metadata)
	return res
}

// addOtherSystems names, in the tooltip of each drawn part of system, the other
// systems it has outgoing or incoming relationships with, which the internal
// view does not draw. It names the systems rather than their parts: a widely
// used API can have dozens of consumers, too many for a tooltip, and the
// external view shows the parts.
func (r *render) addOtherSystems(system *catalog.System, meta *dot.SVGGraphMetadata) {
	type partInfo struct {
		part    catalog.Entity
		systems map[repo.Direction]map[string]dot.TooltipItem // direction -> system ref -> item
	}
	parts := map[string]*partInfo{}
	for _, nb := range r.systemNeighbors(system) {
		for _, rel := range nb.rels {
			// The relationship's end in system: its source if the neighbor is
			// depended on, its target if the neighbor depends on it.
			part := rel.from
			if nb.direction == repo.Incoming {
				part = rel.to
			}
			pi := parts[part.GetRef().String()]
			if pi == nil {
				pi = &partInfo{part: part, systems: map[repo.Direction]map[string]dot.TooltipItem{}}
				parts[part.GetRef().String()] = pi
			}
			if pi.systems[nb.direction] == nil {
				pi.systems[nb.direction] = map[string]dot.TooltipItem{}
			}
			ref := nb.system.GetRef().String()
			pi.systems[nb.direction][ref] = dot.TooltipItem{Ref: ref, Label: nb.system.GetQName()}
		}
	}
	keys := []struct {
		dir repo.Direction
		key string
	}{
		{repo.Outgoing, "outgoing"},
		{repo.Incoming, "incoming"},
	}
	for id, pi := range parts {
		info := meta.Nodes[id]
		if info == nil {
			continue // not drawn
		}
		section := dot.TooltipSection{Title: "Other systems"}
		for _, k := range keys {
			if systems := pi.systems[k.dir]; len(systems) > 0 {
				section.Rows = append(section.Rows, dot.TooltipRow{
					Key:   k.key,
					Items: sortedItems(systems),
				})
			}
		}
		info.Sections = append(info.Sections, section)
		if info.Title == "" {
			info.Title = pi.part.GetQName()
		}
	}
}

// SystemInternalGraph generates an SVG for an "internal" view of the given system.
// Only entities that are part of the system and their relationships are shown.
// opts may be nil, which shows the edge labels.
func (r *Renderer) SystemInternalGraph(ctx context.Context, system *catalog.System, opts *SystemInternalViewOptions) (*Result, error) {
	rd := &render{Renderer: r, kind: DiagramSystem, focalEntity: system}
	return runDot(ctx, r.runner, rd.generateSystemInternalDotSource(system, opts))
}
