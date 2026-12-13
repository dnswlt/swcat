package svg

import (
	"context"
	"slices"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/sysview"
)

// DomainViewOptions configures a domain's external view, mirroring
// SystemViewOptions one level up: which neighboring domains it covers, and
// whether their systems are drawn individually.
type DomainViewOptions struct {
	// SelectedDomains narrows the view to these neighbors. When empty, every
	// neighbor is covered.
	SelectedDomains []*catalog.Ref
	// Detail is DetailSystems to draw the neighbors' systems, DetailDomains to
	// represent each neighbor by its domain alone.
	Detail DetailLevel
}

func NewDomainViewOptions(selectedDomains []*catalog.Ref, detail DetailLevel) *DomainViewOptions {
	return &DomainViewOptions{
		SelectedDomains: selectedDomains,
		Detail:          detail,
	}
}

// systemNeighbor is a system another system exchanges data with, in one
// direction. Two systems that depend on each other are neighbors twice.
type systemNeighbor struct {
	system    *catalog.System
	direction DependencyDir
	// rels are the relationships between the parts of the two systems that
	// make them neighbors in this direction.
	rels []relationship
}

// systemNeighbors returns the systems that the given system exchanges data
// with. Relationships are recorded on parts, so this walks the system's
// components, APIs and resources and lifts what it finds to the level of
// systems. The result is sorted, so that a diagram comes out the same on every
// render. Two systems are also neighbors if a component of one provides an API
// of the other.
//
// The directions are kept apart: a single arrow for a pair that depends both
// ways would point one way while standing for relationships in the other.
func (r *render) systemNeighbors(s *catalog.System) []systemNeighbor {
	type key struct {
		system *catalog.System
		dir    DependencyDir
	}
	out := map[key]*systemNeighbor{}
	add := func(part catalog.Entity, ref *catalog.LabelRef, dir DependencyDir, kind relKind) {
		sp, ok := r.repo.Entity(ref.Ref).(catalog.SystemPart)
		if !ok {
			return
		}
		other := r.repo.System(sp.GetSystem())
		if other == nil || other.GetRef().Equal(s.GetRef()) {
			return
		}
		rel := newRelationship(part, sp, ref, dir, kind)
		k := key{other, dir}
		if n, seen := out[k]; seen {
			n.rels = append(n.rels, rel)
			return
		}
		out[k] = &systemNeighbor{system: other, direction: dir, rels: []relationship{rel}}
	}
	for _, cRef := range s.GetComponents() {
		c := r.repo.Component(cRef)
		for _, ref := range c.Spec.DependsOn {
			add(c, ref, DirOutgoing, relUses)
		}
		for _, ref := range c.Spec.ConsumesAPIs {
			add(c, ref, DirOutgoing, relUses)
		}
		for _, ref := range c.Spec.ProvidesAPIs {
			add(c, ref, DirOutgoing, relProvides)
		}
		for _, ref := range c.GetDependents() {
			add(c, ref, DirIncoming, relUses)
		}
	}
	for _, aRef := range s.GetAPIs() {
		a := r.repo.API(aRef)
		for _, ref := range a.GetConsumers() {
			add(a, ref, DirIncoming, relUses)
		}
		for _, ref := range a.GetProviders() {
			add(a, ref, DirIncoming, relProvides)
		}
	}
	for _, rRef := range s.GetResources() {
		res := r.repo.Resource(rRef)
		for _, ref := range res.Spec.DependsOn {
			add(res, ref, DirOutgoing, relUses)
		}
		for _, ref := range res.GetDependents() {
			add(res, ref, DirIncoming, relUses)
		}
	}

	neighbors := make([]systemNeighbor, 0, len(out))
	for _, n := range out {
		neighbors = append(neighbors, *n)
	}
	slices.SortFunc(neighbors, func(a, b systemNeighbor) int {
		if c := strings.Compare(a.system.GetQName(), b.system.GetQName()); c != 0 {
			return c
		}
		return int(a.direction) - int(b.direction)
	})
	return neighbors
}

// collectDomainExternal gathers how a domain relates to the rest of the
// catalog: its own systems that reach outside it, and the neighbors they reach.
// Relationships within the domain belong to its internal view and are left out.
func (r *render) collectDomainExternal(domain *catalog.Domain, opts *DomainViewOptions) *externalModel {
	selected := map[string]bool{}
	for _, sel := range opts.SelectedDomains {
		selected[sel.QName()] = true
	}
	allSelected := len(selected) == 0

	own := map[string]bool{}
	for _, sRef := range domain.GetSystems() {
		own[sRef.String()] = true
	}

	m := &externalModel{focal: domain}
	groups := map[string]*externalGroup{}
	arrows := map[string]*extSysPartDep{}

	for _, sRef := range domain.GetSystems() {
		s := r.repo.System(sRef)
		if s == nil {
			continue
		}
		hasEdges := false
		for _, n := range r.systemNeighbors(s) {
			other, dir := n.system, n.direction
			if own[other.GetRef().String()] {
				continue // internal to the domain
			}
			// Neighbors are grouped by their domain. Validation requires every
			// system to have one; the fallback only keeps this from panicking
			// on a repository that never went through it.
			container := catalog.Entity(other)
			if domRef := other.GetDomain(); domRef != nil {
				if d := r.repo.Domain(domRef); d != nil {
					container = d
				}
			}
			if !allSelected && !selected[container.GetRef().QName()] {
				continue
			}
			hasEdges = true

			// At the domains level the neighbor is represented by its domain.
			target := catalog.Entity(other)
			if !opts.Detail.draws(catalog.KindSystem) {
				target = container
			}
			dep := &extSysPartDep{source: s, target: target, direction: dir}
			if existing, ok := arrows[dep.key()]; ok {
				// Same two boxes: at the domains level every system of a
				// neighboring domain is behind one arrow.
				existing.rels = append(existing.rels, n.rels...)
				continue
			}
			dep.rels = slices.Clone(n.rels)
			arrows[dep.key()] = dep

			key := container.GetRef().String()
			g, ok := groups[key]
			if !ok {
				g = &externalGroup{container: container}
				groups[key] = g
				m.groups = append(m.groups, g)
			}
			g.deps = append(g.deps, dep)
		}
		if hasEdges {
			m.focalParts = append(m.focalParts, s)
		}
	}
	return m
}

// DomainExternalGraph generates an SVG showing how a domain relates to the
// domains around it. Like the system external view, it is laid out in process.
func (r *Renderer) DomainExternalGraph(_ context.Context, domain *catalog.Domain, opts *DomainViewOptions) (*Result, error) {
	rd := &render{Renderer: r, kind: DiagramDomain, focalEntity: domain}
	d, meta := rd.buildExternalDiagram(rd.collectDomainExternal(domain, opts))
	return &Result{
		SVG:      sysview.Render(d, sysview.DefaultStyle()),
		Metadata: meta,
	}, nil
}

// generateDomainInternalDotSource draws the domain's own systems and how they
// relate to each other. That is a general graph rather than two columns of
// neighbors, so it stays with graphviz.
func (r *render) generateDomainInternalDotSource(domain *catalog.Domain) *dot.DotSource {
	dw := dot.New(dot.WriterConfig{EdgeMinLen: r.config.CompactEdgeMinLen})
	dw.Start()

	own := map[string]bool{}
	dw.StartCluster(domain.GetQName())
	for _, sRef := range domain.GetSystems() {
		if s := r.repo.System(sRef); s != nil && internalViewMode(s) != catalog.InternalViewHidden {
			own[sRef.String()] = true
			dw.AddNode(r.entityNode(s))
		}
	}
	dw.EndCluster()

	seen := map[string]bool{}
	omitted := newOmittedRelationships("Outgoing", "Incoming")
	for _, sRef := range domain.GetSystems() {
		s := r.repo.System(sRef)
		if !own[sRef.String()] {
			continue
		}
		for _, n := range r.systemNeighbors(s) {
			other, dir := n.system, n.direction
			if !own[other.GetRef().String()] {
				continue // hidden, or belongs to the external view
			}
			src, dst := s, other
			if dir == DirIncoming {
				src, dst = other, s
			}
			srcOff := internalViewMode(src) == catalog.InternalViewNoEdges
			dstOff := internalViewMode(dst) == catalog.InternalViewNoEdges
			if srcOff || dstOff {
				omitted.add(src, "Outgoing", dst, srcOff)
				omitted.add(dst, "Incoming", src, dstOff)
				continue
			}
			key := src.GetRef().String() + " -> " + dst.GetRef().String()
			if seen[key] {
				continue
			}
			seen[key] = true
			dw.AddEdge(r.entityEdge(src, dst, dot.ESNormal))
		}
	}

	dw.End()
	res := dw.Result()
	omitted.apply(res.Metadata)
	return res
}

// DomainInternalGraph generates an SVG of the domain's systems and their
// relationships among each other.
func (r *Renderer) DomainInternalGraph(ctx context.Context, domain *catalog.Domain) (*Result, error) {
	rd := &render{Renderer: r, kind: DiagramDomain, focalEntity: domain}
	return runDot(ctx, r.runner, rd.generateDomainInternalDotSource(domain))
}
