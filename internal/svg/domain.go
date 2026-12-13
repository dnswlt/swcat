package svg

import (
	"context"
	"slices"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/repo"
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
	direction repo.Direction
	// rels are the relationships between the parts of the two systems that
	// make them neighbors in this direction.
	rels []relationship
}

// systemNeighbors returns the systems that the given system has relationships
// with, and those relationships. They come from repo.ExternalRelationships,
// grouped by system. The result is sorted, so that a diagram comes out the same
// on every render.
//
// The directions are kept apart: a single arrow for a pair that depends both
// ways would point one way while standing for relationships in the other.
func (r *render) systemNeighbors(s *catalog.System) []systemNeighbor {
	type key struct {
		system *catalog.System
		dir    repo.Direction
	}
	out := map[key]*systemNeighbor{}
	for _, er := range r.repo.ExternalRelationships(s) {
		other := r.repo.System(er.Other.GetSystem())
		rel := newRelationship(er.Part, er.Other, er.Ref, er.Dir, er.Kind)
		k := key{other, er.Dir}
		if n, seen := out[k]; seen {
			n.rels = append(n.rels, rel)
			continue
		}
		out[k] = &systemNeighbor{system: other, direction: er.Dir, rels: []relationship{rel}}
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
			if dir == repo.Incoming {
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
