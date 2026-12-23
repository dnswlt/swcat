package web

// The views of an entity's relationships that a page shows: the params each
// view reads, the cache key it is stored under, how it is rendered, and the
// controls relationships_svg.html shows for it.

import (
	"context"
	"fmt"
	"html/template"
	"log"
	"maps"
	"net/http"
	"slices"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/repo"
	"github.com/dnswlt/swcat/internal/svg"
)

// externalChip is one selectable neighbor in a relationship view: a system on a
// system page, a domain on a domain page.
type externalChip struct {
	Name     string
	Ref      string // entity reference for the data-entity-ref attribute
	Selected bool   // whether it is shown; all of them are when nothing is selected
	Sole     bool   // whether it is the only selected one, so clicking it shows all again
}

// detailOption is one step of the detail control.
type detailOption struct {
	Value  string
	Name   string
	Active bool
}

// linkOption is one choice of a view control whose choices are links, such as
// the APIs a component page expands or whether edges have labels.
type linkOption struct {
	Name   string
	Href   string
	Active bool
}

// hiddenChip is an entity hidden from an internal view, whose chip brings it
// back. It names only its own entity: the request is built from the URL, which
// holds the rest (see web/relationships.js).
type hiddenChip struct {
	Name string
	Ref  string
}

// svgTab is one of the tabs above a relationship view.
type svgTab struct {
	Active bool
	Name   string
	Href   string
}

// diagramView is one of the views a page can show of an entity's
// relationships: what it is cached under, if it is, how it is rendered, and the
// controls the page shows for it. Each view is built from only the params it
// uses, and keyed by them, so that a param the view ignores cannot cache the
// same diagram twice.
type diagramView struct {
	name string // the view= param that selects it, one of tabs
	tabs []viewTab
	// cacheKey is empty for a view that is not cached. Only those that need
	// graphviz are: sysview takes about a millisecond at most, so its diagrams
	// would only evict the expensive ones.
	cacheKey string
	render   func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error)
	params   map[string]any // the view's controls, for relationships_svg.html
	// linkViews names the view that the diagram's links to entities of a kind
	// open. Kinds it leaves out open in their default view.
	linkViews map[catalog.Kind]string
}

// viewTab names one of the views an entity's page offers.
type viewTab struct {
	name  string // the view= param that selects it
	title string
}

var (
	// containerTabs are the views of systems and domains.
	containerTabs = []viewTab{{"external", "External"}, {"internal", "Internal"}}
	// componentTabs are the views of components.
	componentTabs = []viewTab{{"details", "Details"}, {"neighbors", "Neighbors"}}
)

// addDiagramView renders view, or takes it from the cache, and adds it to
// params, together with its controls and the tabs that switch between the
// views. It returns the diagram, or nil if it failed and has written the error
// response.
func (s *Server) addDiagramView(w http.ResponseWriter, r *http.Request, data *storeData, view diagramView, params map[string]any) *svg.Result {
	var svgResult *svg.Result
	if view.cacheKey != "" {
		svgResult, _ = data.lookupSVG(view.cacheKey)
	}
	if svgResult == nil {
		ctx, cancel := s.withDotTimeout(r.Context())
		defer cancel()
		var err error
		svgResult, err = view.render(ctx, s.svgRenderer(data))
		if err != nil {
			http.Error(w, "Failed to render SVG", http.StatusInternalServerError)
			log.Printf("Failed to render SVG: %v", err)
			return nil
		}
		if view.cacheKey != "" {
			data.storeSVG(view.cacheKey, svgResult)
		}
	}
	maps.Copy(params, view.params)
	var tabs []svgTab
	for _, t := range view.tabs {
		tabs = append(tabs, svgTab{
			Active: t.name == view.name,
			Name:   t.title,
			Href:   setQueryParam(r, "view", t.name).RequestURI(),
		})
	}
	params["SVGTabs"] = tabs
	params["SVG"] = template.HTML(svgResult.SVG)
	sidecarJSON, err := s.svgSidecarJSON(r, svgResult.Metadata, view.linkViews)
	if err != nil {
		http.Error(w, "Failed to create diagram sidecar", http.StatusInternalServerError)
		log.Printf("Failed to create diagram sidecar: %v", err)
		return nil
	}
	params["SVGSidecarJSON"] = sidecarJSON
	return svgResult
}

// parseSelection returns the s= values of r that are refs of kind.
func parseSelection(r *http.Request, kind catalog.Kind) []*catalog.Ref {
	return parseRefs(r, "s", kind)
}

// parseRefs returns the values of a param of r that are refs of kind.
func parseRefs(r *http.Request, param string, kind catalog.Kind) []*catalog.Ref {
	var refs []*catalog.Ref
	for _, v := range r.URL.Query()[param] {
		if ref, err := catalog.ParseRefAs(kind, v); err == nil {
			refs = append(refs, ref)
		}
	}
	return refs
}

// externalChips returns a chip per neighbor of an external view. Selecting
// nothing selects everything.
func externalChips[E catalog.Entity](neighbors []E, selection []*catalog.Ref) []externalChip {
	selectedIDs := map[string]bool{}
	for _, ref := range selection {
		selectedIDs[ref.String()] = true
	}
	narrowed := len(selectedIDs) > 0
	var chips []externalChip
	for _, n := range neighbors {
		selected := selectedIDs[n.GetRef().String()]
		chips = append(chips, externalChip{
			Name:     n.GetQName(),
			Ref:      n.GetRef().String(),
			Selected: !narrowed || selected,
			Sole:     selected && len(selectedIDs) == 1,
		})
	}
	return chips
}

// systemExternalView is the systems around system and how they relate to it.
// Its params:
// - s= (select): narrow the view to these systems, shown with their parts
// - detail= (systems|apis|all): how far into a system the view goes
func systemExternalView(r *http.Request, rp *repo.Repository, system *catalog.System) diagramView {
	detail := svg.ParseDetailLevel(r.URL.Query().Get("detail"), svg.DetailAPIs)
	opts := svg.NewSystemViewOptions(parseSelection(r, catalog.KindSystem), detail)
	return diagramView{
		name: "external",
		tabs: containerTabs,
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.SystemExternalGraph(ctx, system, opts)
		},
		params: map[string]any{
			"ExternalChips": externalChips(rp.SurroundingSystems(system), opts.SelectedSystems),
			"DetailOptions": []detailOption{
				{Value: "systems", Name: "Systems", Active: detail == svg.DetailSystems},
				{Value: "apis", Name: "APIs", Active: detail == svg.DetailAPIs},
				{Value: "all", Name: "All", Active: detail == svg.DetailAll},
			},
		},
	}
}

// systemInternalView is the parts of system and how they relate. Its params:
// - labels= (on|off): whether edges are labelled
// - hide= (select): parts of the system to leave out
func systemInternalView(r *http.Request, rp *repo.Repository, system *catalog.System) diagramView {
	q := r.URL.Query()
	hidden := hiddenSystemParts(rp, system, q["hide"])
	opts := &svg.SystemInternalViewOptions{HideEdgeLabels: q.Get("labels") == "off"}
	var chips []hiddenChip
	for _, e := range hidden {
		opts.Hidden = append(opts.Hidden, e.GetRef())
		chips = append(chips, hiddenChip{Name: e.GetQName(), Ref: e.GetRef().String()})
	}
	return diagramView{
		name:     "internal",
		tabs:     containerTabs,
		cacheKey: fmt.Sprintf("%s?i=true&l=%t&h=%s", system.GetRef(), opts.HideEdgeLabels, refsKey(opts.Hidden)),
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.SystemInternalGraph(ctx, system, opts)
		},
		params: map[string]any{
			// Always explicit, as for detail=: a shared link keeps showing what
			// its author saw, whatever the default becomes.
			"LabelOptions": []linkOption{
				{Name: "On", Href: setQueryParam(r, "labels", "on").RequestURI(), Active: !opts.HideEdgeLabels},
				{Name: "Off", Href: setQueryParam(r, "labels", "off").RequestURI(), Active: opts.HideEdgeLabels},
			},
			// Shift-clicking an entity hides it, and its chip brings it back.
			"ShiftClickAction": "hide",
			"HiddenChips":      chips,
		},
	}
}

// hiddenSystemParts resolves the hide= values of a system's internal view to
// the entities they name, sorted by ref and without duplicates. Values that name
// none of the components, APIs and resources the view draws, or one the catalog
// hides already (see catalog.AnnotInternalView), are dropped, so they get no
// chip and cannot make the cache hold the same diagram twice.
func hiddenSystemParts(rp *repo.Repository, system *catalog.System, values []string) []catalog.Entity {
	parts := map[string]bool{}
	for _, refs := range [][]*catalog.Ref{system.GetComponents(), system.GetAPIs(), system.GetResources()} {
		for _, ref := range refs {
			parts[ref.String()] = true
		}
	}
	byRef := map[string]catalog.Entity{}
	for _, v := range values {
		ref, err := catalog.ParseRef(v)
		if err != nil || !parts[ref.String()] {
			continue
		}
		e := rp.Entity(ref)
		if e != nil && e.GetMetadata().Annotations[catalog.AnnotInternalView] != catalog.InternalViewHidden {
			byRef[ref.String()] = e
		}
	}
	var result []catalog.Entity
	for _, k := range slices.Sorted(maps.Keys(byRef)) {
		result = append(result, byRef[k])
	}
	return result
}

// domainExternalView is the domains around domain and how they relate to it:
// the system view's controls, one level up. Its params:
// - s= (select): narrow the view to these domains
// - detail= (domains|systems): whether their systems are drawn
func domainExternalView(r *http.Request, rp *repo.Repository, domain *catalog.Domain) diagramView {
	detail := svg.ParseDetailLevel(r.URL.Query().Get("detail"), svg.DetailSystems)
	opts := svg.NewDomainViewOptions(parseSelection(r, catalog.KindDomain), detail)
	return diagramView{
		name: "external",
		tabs: containerTabs,
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.DomainExternalGraph(ctx, domain, opts)
		},
		params: map[string]any{
			"ExternalChips": externalChips(rp.SurroundingDomains(domain), opts.SelectedDomains),
			"DetailOptions": []detailOption{
				{Value: "domains", Name: "Domains", Active: detail == svg.DetailDomains},
				{Value: "systems", Name: "Systems", Active: detail == svg.DetailSystems},
			},
		},
	}
}

// domainInternalView is the systems of domain and how they relate. It has no
// params.
func domainInternalView(domain *catalog.Domain) diagramView {
	return diagramView{
		name:     "internal",
		tabs:     containerTabs,
		cacheKey: domain.GetRef().String() + "?i=true",
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.DomainInternalGraph(ctx, domain)
		},
	}
}

// componentDetailsView is a component with everything it refers to: its owner,
// system and subcomponents, its APIs as boxes, and its dependencies. Its params:
// - e= (expand): APIs to show with their consumers and providers
func componentDetailsView(r *http.Request, component *catalog.Component) diagramView {
	expanded := parseRefs(r, "e", catalog.KindAPI)
	apiRefs := func(refs []*catalog.LabelRef) []*catalog.Ref {
		out := make([]*catalog.Ref, len(refs))
		for i, r := range refs {
			out[i] = r.Ref
		}
		return out
	}
	return diagramView{
		name:     "details",
		tabs:     componentTabs,
		cacheKey: fmt.Sprintf("%s?e=%s", component.GetRef(), refsKey(expanded)),
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.ComponentGraph(ctx, component, &svg.ComponentViewOptions{ExpandedAPIs: expanded})
		},
		params: map[string]any{
			"ExpandOptions": expandOptions(r,
				apiRefs(component.Spec.ProvidesAPIs), apiRefs(component.Spec.ConsumesAPIs), expanded),
		},
	}
}

// componentNeighborsView is the components and resources around component,
// with the APIs that connect them as ports. Its params list APIs whose providers
// or consumers are drawn, or collapsed into one box, other than by default:
// - expand=: consumed APIs with many providers, which are collapsed by default
// - collapse=: consumed APIs with few providers
// - ec=: provided APIs with many consumers, which are collapsed by default
// - cc=: provided APIs with few consumers
func componentNeighborsView(r *http.Request, component *catalog.Component) diagramView {
	opts := &svg.NeighborsViewOptions{
		Expand:            parseRefs(r, svg.ParamExpand, catalog.KindAPI),
		Collapse:          parseRefs(r, svg.ParamCollapse, catalog.KindAPI),
		ExpandConsumers:   parseRefs(r, svg.ParamExpandConsumers, catalog.KindAPI),
		CollapseConsumers: parseRefs(r, svg.ParamCollapseConsumers, catalog.KindAPI),
	}
	params := map[string]any{
		// Shift-clicking an API is handled by its data-toggle, and shift-clicking
		// anything else does nothing special.
		"ShiftClickAction": "none",
	}
	if len(component.Spec.ProvidesAPIs)+len(component.Spec.ConsumesAPIs) > 0 {
		params["DiagramHint"] = "Shift-click an API to collapse or expand its components."
	}
	return diagramView{
		name: "neighbors",
		tabs: componentTabs,
		render: func(ctx context.Context, rd *svg.Renderer) (*svg.Result, error) {
			return rd.ComponentNeighborsGraph(ctx, component, opts)
		},
		params: params,
		// Going from component to component stays in this view.
		linkViews: map[catalog.Kind]string{catalog.KindComponent: "neighbors"},
	}
}

// expandOptions offers the sets of APIs a component page can expand at once:
// none, the provided ones, the consumed ones, or all of them. Each option
// replaces the e= list, so shift-clicking a single API still adjusts it from
// there, and keeps all other params, which hold the state of the other views.
// "Provided" and "Consumed" are left out for a component that has no API
// on that side, where they would do what "None" does; "All" is always offered.
// An option is active if exactly its APIs are expanded, which can make two of
// them active at once: "Consumed" and "All" for a component that provides no
// API, or that consumes every API it provides.
func expandOptions(r *http.Request, provided, consumed, expanded []*catalog.Ref) []linkOption {
	if len(provided) == 0 && len(consumed) == 0 {
		return nil
	}
	set := func(refs ...[]*catalog.Ref) map[string]bool {
		m := map[string]bool{}
		for _, rs := range refs {
			for _, ref := range rs {
				m[ref.String()] = true
			}
		}
		return m
	}
	all := set(provided, consumed)
	// Expanded refs that are not APIs of this component change nothing.
	current := map[string]bool{}
	for ref := range set(expanded) {
		if all[ref] {
			current[ref] = true
		}
	}
	option := func(name string, apis map[string]bool) linkOption {
		href := setQueryValues(r, "e", slices.Sorted(maps.Keys(apis))).RequestURI()
		return linkOption{Name: name, Href: href, Active: maps.Equal(apis, current)}
	}

	opts := []linkOption{option("None", nil)}
	if len(provided) > 0 {
		opts = append(opts, option("Provided", set(provided)))
	}
	if len(consumed) > 0 {
		opts = append(opts, option("Consumed", set(consumed)))
	}
	return append(opts, option("All", all))
}
