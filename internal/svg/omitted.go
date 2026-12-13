package svg

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
)

// omittedRelationships collects the relationships a view leaves out for the
// entities it draws without their edges (see catalog.InternalViewNoEdges), so
// that a badge on each of them can say what is missing. Otherwise such a box
// looks like an entity nothing uses.
type omittedRelationships struct {
	titles []string                                         // section titles, in the order they are shown
	byNode map[string]map[string]map[string]dot.TooltipItem // node ref -> section title -> other ref -> item
}

func newOmittedRelationships(titles ...string) *omittedRelationships {
	return &omittedRelationships{titles: titles, byNode: map[string]map[string]map[string]dot.TooltipItem{}}
}

// add records that the relationship of node to other, listed under section,
// is not drawn.
func (o *omittedRelationships) add(node catalog.Entity, section string, other catalog.Entity) {
	sections := o.byNode[node.GetRef().String()]
	if sections == nil {
		sections = map[string]map[string]dot.TooltipItem{}
		o.byNode[node.GetRef().String()] = sections
	}
	items := sections[section]
	if items == nil {
		items = map[string]dot.TooltipItem{}
		sections[section] = items
	}
	ref := other.GetRef().String()
	items[ref] = dot.TooltipItem{Ref: ref, Label: other.GetQName()}
}

// addBadges gives each drawn node with omitted relationships a badge that
// counts and lists them.
func (o *omittedRelationships) addBadges(meta *dot.SVGGraphMetadata) {
	for ref, sections := range o.byNode {
		info := meta.Nodes[ref]
		if info == nil {
			continue
		}
		badge := &dot.NodeBadge{}
		n := 0
		for _, title := range o.titles {
			items := slices.SortedFunc(maps.Values(sections[title]), func(a, b dot.TooltipItem) int {
				return cmp.Compare(a.Label, b.Label)
			})
			if len(items) == 0 {
				continue
			}
			n += len(items)
			badge.Sections = append(badge.Sections, dot.TooltipSection{Title: title, Items: items})
		}
		if n == 0 {
			continue
		}
		badge.Text = fmt.Sprint(n)
		badge.Title = fmt.Sprintf("%d relationships not drawn", n)
		if n == 1 {
			badge.Title = "1 relationship not drawn"
		}
		info.Badge = badge
	}
}
