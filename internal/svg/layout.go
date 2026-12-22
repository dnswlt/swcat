package svg

import (
	"slices"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
)

type NodeOptions struct {
	IncludeSystemPart bool
}

// DiagramKind identifies the kind of diagram being rendered. Layout methods
// consult it to tailor labels and tooltips (e.g. surface the API provider only
// on system views, where many APIs from various systems appear side by side).
type DiagramKind int

const (
	DiagramAdHoc DiagramKind = iota
	DiagramDomain
	DiagramSystem
	DiagramComponent
	DiagramAPI
	DiagramResource
)

// componentColor is the default fill color of components.
const componentColor = "#D2E5EF"

func (r *render) fillColor(e catalog.Entity) string {
	if c, ok := e.GetMetadata().Annotations[catalog.AnnotFillColor]; ok && colorStringRegex.MatchString(c) {
		// An explicit annotation overrides everything. Anything but a color is
		// ignored: it would break the diagram, or inject markup into it.
		return c
	}

	// Next priority: check colors per label.
	if len(r.config.NodeColors.Labels) > 0 {
		for k, v := range e.GetMetadata().Labels {
			if m, ok := r.config.NodeColors.Labels[k]; ok && m != nil {
				if val, ok := m[v]; ok {
					return string(val)
				}
			}
		}
	}

	// Check colors per type.
	if len(r.config.NodeColors.Types) > 0 {
		typ := e.GetType()
		if col, ok := r.config.NodeColors.Types[typ]; ok {
			return string(col)
		}
	}

	// Default colors
	switch e.GetKind() {
	case catalog.KindComponent:
		return componentColor
	case catalog.KindSystem:
		return "#A8CCDF"
	case catalog.KindAPI:
		return "#FCE0BA"
	case catalog.KindResource:
		return "#D5E8D4"
	case catalog.KindGroup:
		return "#F5EEDC"
	}
	return "#F5EEDC" // neutral beige
}

func (r *render) shape(e catalog.Entity) dot.NodeShape {
	switch e.GetKind() {
	case catalog.KindSystem:
		return dot.NSBox
	case catalog.KindGroup:
		return dot.NSEllipse
	}
	return dot.NSRoundedBox
}

func (r *render) stereotype(e catalog.Entity) (string, bool) {
	meta := e.GetMetadata()

	if st, ok := meta.Annotations[catalog.AnnotSterotype]; ok {
		// Explicit stereotype annotation overrides everything
		return st, true
	}

	if len(r.config.StereotypeLabels) == 0 {
		return "", false
	}

	var values []string
	for _, lbl := range r.config.StereotypeLabels {
		if val := meta.Labels[lbl.Label]; val != "" {
			values = append(values, lbl.Prefix+val)
		}
	}
	if len(values) == 0 {
		return "", false
	}
	return strings.Join(values, ", "), true
}

func sameSystem(e1, e2 catalog.Entity) bool {
	sp1, ok1 := e1.(catalog.SystemPart)
	if !ok1 {
		return false
	}
	sp2, ok2 := e2.(catalog.SystemPart)
	if !ok2 {
		return false
	}
	return sp1.GetSystem().Equal(sp2.GetSystem())
}

func (r *render) labels(e catalog.Entity) []dot.NodeLabel {
	var labels []dot.NodeLabel

	// <<Stereotypes>>
	if st, ok := r.stereotype(e); ok {
		labels = append(labels, dot.NodeLabel{
			Text:  "«" + st + "»",
			Style: dot.LSEm | dot.LSSmall | dot.LSLight,
		})
	}

	// Domain name for system entities. A domain diagram groups its systems in
	// frames named after their domain, so repeating it on every box is noise.
	if s, ok := e.(*catalog.System); ok && r.kind != DiagramDomain {
		if d := s.GetDomain(); d != nil && d.QName() != "" {
			labels = append(labels, dot.NodeLabel{
				Text:  d.QName(),
				Style: dot.LSSmall | dot.LSLight,
			})
		}
	}

	// Parent system, if applicable (e is not a system itself, and the focal entity is from another system).
	systemName := func() (string, bool) {
		sp, isSystemPart := e.(catalog.SystemPart)
		if !isSystemPart {
			return "", false
		}
		if !r.config.ShowParentSystem || e.GetKind() == catalog.KindSystem || r.kind == DiagramSystem {
			return "", false
		}
		if r.focalEntity == nil || sameSystem(e, r.focalEntity) {
			return "", false
		}
		return sp.GetSystem().QName(), true
	}
	if sysName, ok := systemName(); ok {
		labels = append(labels, dot.NodeLabel{
			Text:  sysName,
			Style: dot.LSSmall | dot.LSLight,
		})
	}

	// Qualified entity name (optionally split across two lines if too long).
	meta := e.GetMetadata()
	if meta.Namespace != "" && meta.Namespace != catalog.DefaultNamespace {
		nsPrefix := meta.Namespace + "/"
		if len(nsPrefix+meta.Name) > 30 {
			labels = append(labels, dot.NodeLabel{Text: nsPrefix})
			labels = append(labels, dot.NodeLabel{Text: meta.Name})
		} else {
			labels = append(labels, dot.NodeLabel{Text: nsPrefix + meta.Name})
		}
	} else {
		labels = append(labels, dot.NodeLabel{Text: meta.Name})
	}

	return labels
}

// nodeTooltipType returns the type a node's tooltip shows next to its title,
// since the box does not show it. On system views, components, APIs and
// resources show their type. On component views, only APIs do: they have a
// tooltip anyway (see nodeTooltipAttrs), and a tooltip on every other box
// would only repeat its name.
func (r *render) nodeTooltipType(e catalog.Entity) string {
	switch e.(type) {
	case *catalog.API:
		if r.kind == DiagramSystem || r.kind == DiagramComponent {
			return e.GetType()
		}
	case *catalog.Component, *catalog.Resource:
		if r.kind == DiagramSystem {
			return e.GetType()
		}
	}
	return ""
}

// nodeTooltipAttrs builds the tooltip attributes for a node. On system and
// component views, API nodes get the system they belong to and who provides
// them, since seeing the implementing component is useful when many APIs from
// different systems appear together. The system is left out where it is the
// one the diagram is of, as for every API in a system's internal view.
func (r *render) nodeTooltipAttrs(e catalog.Entity) []dot.TooltipAttr {
	if r.kind != DiagramSystem && r.kind != DiagramComponent {
		return nil
	}
	var attrs []dot.TooltipAttr
	if a, ok := e.(*catalog.API); ok {
		providers := a.GetProviders()
		names := make([]string, len(providers))
		for i, p := range providers {
			names[i] = p.QName()
		}
		if r.focalEntity == nil || !a.GetSystem().Equal(r.focalEntity.GetRef()) {
			attrs = append(attrs, dot.TooltipAttr{Key: "system", Value: a.GetSystem().QName()})
		}
		if len(names) > 0 {
			attrs = append(attrs, dot.TooltipAttr{Key: "provided by", Value: strings.Join(names, ", ")})
		}
	}
	return attrs
}

// boxBorderColor returns the border color of a box with the given fill: a
// slightly darkened version of it, or black if it is a color name.
func boxBorderColor(fill string) string {
	if strings.HasPrefix(fill, "#") {
		if c, err := AdjustLightness(fill, 0.85); err == nil {
			return c
		}
	}
	return "#000000"
}

func (r *render) nodeLayout(e catalog.Entity) dot.NodeLayout {
	fillColor := r.fillColor(e)
	borderColor := boxBorderColor(fillColor)
	tooltipType := r.nodeTooltipType(e)
	tooltipAttrs := r.nodeTooltipAttrs(e)
	// Only attach a tooltip title when there is something else to show; this
	// keeps node hover gated on the presence of a type or attrs.
	tooltipTitle := ""
	if tooltipType != "" || len(tooltipAttrs) > 0 {
		tooltipTitle = e.GetQName()
	}
	return dot.NodeLayout{
		Labels:      r.labels(e),
		FillColor:   fillColor,
		BorderColor: borderColor,
		Shape:       r.shape(e),
		Tooltip:     dot.Tooltip{Title: tooltipTitle, Type: tooltipType, Attrs: tooltipAttrs},
	}
}

// edgeLabelTooltipAttrs builds the list of tooltip attributes for a labelled edge.
// It also returns the list of attr keys (all except "version"), sorted alphabetically.
func (r *render) edgeLabelTooltipAttrs(ref *catalog.LabelRef) (otherKeys []string, tooltipAttrs []dot.TooltipAttr) {
	otherKeys = make([]string, 0, len(ref.Attrs))
	for k := range ref.Attrs {
		if k == catalog.VersionAttrKey {
			continue
		}
		otherKeys = append(otherKeys, k)
	}
	slices.Sort(otherKeys)
	if ref.Label != "" {
		tooltipAttrs = append(tooltipAttrs, dot.TooltipAttr{Key: "label", Value: ref.Label})
	}
	if val, ok := ref.Attrs[catalog.VersionAttrKey]; ok {
		tooltipAttrs = append(tooltipAttrs, dot.TooltipAttr{
			Key: "version", Value: val,
		})
	}
	for _, k := range otherKeys {
		tooltipAttrs = append(tooltipAttrs, dot.TooltipAttr{
			Key: k, Value: ref.Attrs[k],
		})
	}
	return otherKeys, tooltipAttrs
}

// edgeLabelLayout builds a dot.EdgeLayout for a labelled edge. The label and
// tooltip are built from the ref's label and attributes.
func (r *render) edgeLabelLayout(src, dst catalog.Entity, ref *catalog.LabelRef, style dot.EdgeStyle) dot.EdgeLayout {
	var labelParts []string
	// Version
	if version, ok := ref.GetAttr(catalog.VersionAttrKey); ok && r.config.ShowVersionAsLabel {
		labelParts = append(labelParts, version)
	}
	// Label
	if ref.Label != "" {
		labelParts = append(labelParts, ref.Label)
	}
	// Attrs keys
	otherKeys, tooltipAttrs := r.edgeLabelTooltipAttrs(ref)
	if len(otherKeys) > 0 {
		labelParts = append(labelParts, strings.Join(otherKeys, "/"))
	}
	return dot.EdgeLayout{
		Label: joinWrap(labelParts, " · ", 20),
		Style: style,
		Tooltip: dot.Tooltip{
			Title: src.GetQName() + " → " + dst.GetQName(),
			Attrs: tooltipAttrs,
		},
	}
}
