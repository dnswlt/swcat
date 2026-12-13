package svg

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
)

// omittedRelationships collects the relationships a view leaves out because
// one of their ends is drawn without its edges (see catalog.InternalViewNoEdges),
// so that both ends can say what is missing. Otherwise such a box looks like an
// entity nothing uses, and the boxes at the other end like entities that use
// nothing.
//
// The entity drawn without its edges gets a badge, which counts and lists
// them. The entities at the other end, of which there can be many, get them
// listed in their tooltip only: a badge on each of them would scatter badges
// all over the diagram, and take the meaning of the one that marks a hub.
type omittedRelationships struct {
	titles []string                                         // section titles, in the order they are shown
	byNode map[string]map[string]map[string]dot.TooltipItem // node ref -> section title -> other ref -> item
	names  map[string]string                                // node ref -> qualified name
	badged map[string]bool                                  // nodes drawn without their edges
}

func newOmittedRelationships(titles ...string) *omittedRelationships {
	return &omittedRelationships{
		titles: titles,
		byNode: map[string]map[string]map[string]dot.TooltipItem{},
		names:  map[string]string{},
		badged: map[string]bool{},
	}
}

// add records that the relationship of node to other, listed under section,
// is not drawn. badge says whether node is the end drawn without its edges.
func (o *omittedRelationships) add(node catalog.Entity, section string, other catalog.Entity, badge bool) {
	id := node.GetRef().String()
	o.names[id] = node.GetQName()
	if badge {
		o.badged[id] = true
	}
	sections := o.byNode[id]
	if sections == nil {
		sections = map[string]map[string]dot.TooltipItem{}
		o.byNode[id] = sections
	}
	items := sections[section]
	if items == nil {
		items = map[string]dot.TooltipItem{}
		sections[section] = items
	}
	ref := other.GetRef().String()
	items[ref] = dot.TooltipItem{Ref: ref, Label: other.GetQName()}
}

// apply adds what was recorded to the drawn nodes of meta: a badge to those
// drawn without their edges, and tooltip sections to the others.
func (o *omittedRelationships) apply(meta *dot.SVGGraphMetadata) {
	for ref, bySection := range o.byNode {
		info := meta.Nodes[ref]
		if info == nil {
			continue
		}
		var sections []dot.TooltipSection
		n := 0
		for _, title := range o.titles {
			items := sortedItems(bySection[title])
			if len(items) == 0 {
				continue
			}
			n += len(items)
			sections = append(sections, dot.TooltipSection{Title: title, Items: items})
		}
		if n == 0 {
			continue
		}
		if o.badged[ref] {
			title := fmt.Sprintf("%d relationships not drawn", n)
			if n == 1 {
				title = "1 relationship not drawn"
			}
			info.Badge = &dot.NodeBadge{
				Text:    fmt.Sprint(n),
				Tooltip: dot.Tooltip{Title: title, Sections: sections},
			}
			continue
		}
		// The other end lists them in one block, a row per kind of
		// relationship, which keeps the tooltip short: there are few of them.
		notDrawn := dot.TooltipSection{Title: "Not drawn"}
		for _, s := range sections {
			notDrawn.Rows = append(notDrawn.Rows, dot.TooltipRow{
				Key:   strings.ToLower(s.Title[:1]) + s.Title[1:],
				Items: s.Items,
			})
		}
		info.Sections = append(info.Sections, notDrawn)
		if info.Title == "" {
			info.Title = o.names[ref]
		}
	}
}

// sortedItems returns the items of m sorted by label.
func sortedItems(m map[string]dot.TooltipItem) []dot.TooltipItem {
	return slices.SortedFunc(maps.Values(m), func(a, b dot.TooltipItem) int {
		return cmp.Compare(a.Label, b.Label)
	})
}

// internalViewMode returns how the internal view that e is a part of draws it,
// as its own swcat/internal-view annotation says: catalog.InternalViewHidden,
// catalog.InternalViewNoEdges, or "" for as usual. It is not inherited: a
// system that is hidden in its domain's view still shows its own parts.
func internalViewMode(e catalog.Entity) string {
	if e == nil || e.GetMetadata() == nil {
		return ""
	}
	return e.GetMetadata().Annotations[catalog.AnnotInternalView]
}
