package svg

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/repo"
)

// mockRunner captures the DOT source passed to Run.
type mockRunner struct {
	lastDotSource string
}

func (m *mockRunner) Run(ctx context.Context, dotSource string) ([]byte, error) {
	m.lastDotSource = dotSource
	// Return valid XML so PostprocessSVG doesn't fail
	return []byte("<svg></svg>"), nil
}

func (m *mockRunner) Close() error {
	return nil
}

func setupRepo(t *testing.T) *repo.Repository {
	r := repo.NewRepository()

	// Domain
	dom := &catalog.Domain{
		Metadata: &catalog.Metadata{Name: "dom-a"},
		Spec:     &catalog.DomainSpec{Owner: &catalog.Ref{Name: "owner"}},
	}

	// System A
	sysA := &catalog.System{
		Metadata: &catalog.Metadata{Name: "sys-a"},
		Spec:     &catalog.SystemSpec{Type: "app", Owner: &catalog.Ref{Name: "owner"}, Domain: dom.GetRef()},
	}
	compA := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "comp-a"},
		Spec: &catalog.ComponentSpec{
			Type:      "service",
			Lifecycle: "prod",
			Owner:     &catalog.Ref{Name: "owner"},
			System:    sysA.GetRef(),
			ConsumesAPIs: []*catalog.LabelRef{
				{Ref: &catalog.Ref{Kind: catalog.KindAPI, Name: "api-b"}},
			},
		},
	}

	// System B
	sysB := &catalog.System{
		Metadata: &catalog.Metadata{Name: "sys-b"},
		Spec:     &catalog.SystemSpec{Type: "app", Owner: &catalog.Ref{Name: "owner"}, Domain: dom.GetRef()},
	}
	apiB := &catalog.API{
		Metadata: &catalog.Metadata{Name: "api-b"},
		Spec: &catalog.APISpec{
			Type:      "openapi",
			Lifecycle: "prod",
			Owner:     &catalog.Ref{Name: "owner"},
			System:    sysB.GetRef(),
		},
	}

	// Add all
	entities := []catalog.Entity{dom, sysA, compA, sysB, apiB}
	// Also need the group for owner validation
	group := &catalog.Group{Metadata: &catalog.Metadata{Name: "owner"}, Spec: &catalog.GroupSpec{Type: "team"}}
	entities = append(entities, group)

	for _, e := range entities {
		if err := r.AddEntity(e); err != nil {
			t.Fatalf("AddEntity(%s): %v", e.GetRef(), err)
		}
	}

	if err := r.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
	return r
}

// externalView renders the external view of sys-a and returns what it shows:
// the entities as node ids, and the relationships as "from -> to".
func externalView(t *testing.T, opts *SystemViewOptions) (nodes map[string]bool, edges map[string]bool) {
	t.Helper()
	r := setupRepo(t)
	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())

	sysA := r.System(&catalog.Ref{Name: "sys-a"})
	if sysA == nil {
		t.Fatal("sys-a not found")
	}
	res, err := renderer.SystemExternalGraph(context.Background(), sysA, opts)
	if err != nil {
		t.Fatalf("SystemExternalGraph failed: %v", err)
	}

	nodes = map[string]bool{}
	for id := range res.Metadata.Nodes {
		nodes[id] = true
	}
	edges = map[string]bool{}
	for _, e := range res.Metadata.Edges {
		edges[e.From+" -> "+e.To] = true
	}
	return nodes, edges
}

func TestSystemExternalGraph_Topology(t *testing.T) {
	nodes, edges := externalView(t, NewSystemViewOptions(nil, DetailAll))

	if !nodes["component:comp-a"] {
		t.Errorf("missing node for comp-a; got %v", nodes)
	}
	// With everything selected, sys-b is shown with the API comp-a consumes.
	if !nodes["api:api-b"] {
		t.Errorf("missing node for api-b; got %v", nodes)
	}
	if !edges["component:comp-a -> api:api-b"] {
		t.Errorf("missing edge comp-a -> api-b; got %v", edges)
	}
}

// At the systems level nothing inside a system is drawn, so a neighbor is a
// single box again and the relationship is between the two systems.
func TestSystemExternalGraph_DetailSystems(t *testing.T) {
	nodes, edges := externalView(t, NewSystemViewOptions(nil, DetailSystems))

	if !nodes["system:sys-b"] {
		t.Errorf("missing node for sys-b; got %v", nodes)
	}
	if nodes["api:api-b"] || nodes["component:comp-a"] {
		t.Errorf("parts should not be drawn at the systems level; got %v", nodes)
	}
	if !edges["system:sys-a -> system:sys-b"] {
		t.Errorf("missing edge sys-a -> sys-b; got %v", edges)
	}
}

// A selection narrows the view to the systems in it; everything else drops out.
func TestSystemExternalGraph_UnselectedSystemsAreLeftOut(t *testing.T) {
	// Select a system that is not sys-a's neighbor, so sys-b falls outside.
	other := &catalog.Ref{Kind: catalog.KindSystem, Name: "sys-other"}
	nodes, edges := externalView(t, NewSystemViewOptions([]*catalog.Ref{other}, DetailAll))

	for id := range nodes {
		if strings.Contains(id, "sys-b") || strings.Contains(id, "api-b") {
			t.Errorf("unselected system should not appear; got %v", nodes)
		}
	}
	// comp-a's only external dependency is gone, so it has nothing to show either.
	if nodes["component:comp-a"] {
		t.Errorf("comp-a should not appear without its dependency; got %v", nodes)
	}
	if len(edges) != 0 {
		t.Errorf("expected no edges, got %v", edges)
	}
}

func TestSystemInternalGraph_Topology(t *testing.T) {
	r := setupRepo(t)
	runner := &mockRunner{}
	cfg := DefaultConfig()
	renderer := NewRenderer(r, runner, cfg)

	sysA := r.System(&catalog.Ref{Name: "sys-a"})

	// Generate internal graph for System A
	_, err := renderer.SystemInternalGraph(context.Background(), sysA, nil)
	if err != nil {
		t.Fatalf("SystemInternalGraph failed: %v", err)
	}

	dot := runner.lastDotSource

	// 1. Verify Nodes
	if !strings.Contains(dot, `"component:comp-a"[`) {
		t.Errorf("DOT missing node for comp-a")
	}

	// 2. Verify Edges
	// comp-a consumes api-b. But api-b is in System B.
	// Internal graph of System A should NOT show edges to System B entities.
	if strings.Contains(dot, "sys-b") {
		t.Errorf("Internal graph should not mention sys-b")
	}
	if strings.Contains(dot, "api-b") {
		t.Errorf("Internal graph should not mention api-b")
	}
	// The page already names the system, and everything shown is part of it.
	if strings.Contains(dot, "cluster") {
		t.Errorf("Internal graph should not draw the system as a cluster")
	}
}

// An API tooltip names the API's system where it is another than the one the
// diagram is of.
func TestSystemExternalGraph_APITooltipNamesOtherSystem(t *testing.T) {
	r := setupRepo(t)
	res, err := NewRenderer(r, &mockRunner{}, DefaultConfig()).SystemExternalGraph(
		context.Background(), r.System(&catalog.Ref{Name: "sys-a"}), NewSystemViewOptions(nil, DetailAPIs))
	if err != nil {
		t.Fatal(err)
	}
	info := res.Metadata.Nodes["api:api-b"]
	if info == nil {
		t.Fatal("api:api-b is not drawn")
	}
	if want := (dot.TooltipAttr{Key: "system", Value: "sys-b"}); !slices.Contains(info.TooltipAttrs, want) {
		t.Errorf("api:api-b tooltip attrs = %v, want them to contain %v", info.TooltipAttrs, want)
	}
}

// The internal view draws no other systems, so its parts name the ones they
// have outgoing or incoming relationships with in their tooltips.
func TestSystemInternalGraph_OtherSystems(t *testing.T) {
	r := setupRepo(t)
	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())
	for _, tc := range []struct {
		system, node string
		want         dot.TooltipAttr
	}{
		{"sys-a", "component:comp-a", dot.TooltipAttr{Key: "outgoing", Value: "sys-b"}},
		{"sys-b", "api:api-b", dot.TooltipAttr{Key: "incoming", Value: "sys-a"}},
	} {
		res, err := renderer.SystemInternalGraph(context.Background(), r.System(&catalog.Ref{Name: tc.system}), nil)
		if err != nil {
			t.Fatal(err)
		}
		sections := res.Metadata.Nodes[tc.node].Sections
		if len(sections) != 1 || sections[0].Title != "Other systems" || !slices.Equal(sections[0].Attrs, []dot.TooltipAttr{tc.want}) {
			t.Errorf("%s in %s: tooltip sections = %+v, want Other systems with %v", tc.node, tc.system, sections, tc.want)
		}
	}
}

func internalRepo(t *testing.T) (*repo.Repository, *catalog.System) {
	t.Helper()
	r := repo.NewRepository()
	owner := &catalog.Ref{Name: "owner"}
	dom := &catalog.Domain{Metadata: &catalog.Metadata{Name: "dom"}, Spec: &catalog.DomainSpec{Owner: owner}}
	sys := &catalog.System{Metadata: &catalog.Metadata{Name: "sys"}, Spec: &catalog.SystemSpec{Owner: owner, Domain: dom.GetRef()}}
	api := &catalog.API{Metadata: &catalog.Metadata{Name: "api"}, Spec: &catalog.APISpec{
		Type: "openapi", Lifecycle: "prod", Owner: owner, System: sys.GetRef(),
	}}
	comp := &catalog.Component{Metadata: &catalog.Metadata{Name: "comp"}, Spec: &catalog.ComponentSpec{
		Type: "service", Lifecycle: "prod", Owner: owner, System: sys.GetRef(),
		ConsumesAPIs: []*catalog.LabelRef{{
			Ref:   api.GetRef(),
			Label: "orders",
			Attrs: map[string]string{"via": "kafka"},
		}},
	}}
	group := &catalog.Group{Metadata: &catalog.Metadata{Name: "owner"}, Spec: &catalog.GroupSpec{Type: "team"}}
	for _, e := range []catalog.Entity{group, dom, sys, api, comp} {
		if err := r.AddEntity(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}

	return r, sys
}

func TestSystemInternalGraph_HideEdgeLabels(t *testing.T) {
	r, sys := internalRepo(t)
	runner := &mockRunner{}
	renderer := NewRenderer(r, runner, DefaultConfig())

	if _, err := renderer.SystemInternalGraph(context.Background(), sys, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runner.lastDotSource, "orders") {
		t.Errorf("labels shown: DOT source lacks the label:\n%s", runner.lastDotSource)
	}

	res, err := renderer.SystemInternalGraph(context.Background(), sys, &SystemInternalViewOptions{HideEdgeLabels: true})
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(runner.lastDotSource) {
		if strings.Contains(line, "->") && strings.Contains(line, "label=") {
			t.Errorf("labels hidden: edge still has a label: %s", line)
		}
	}
	if len(res.Metadata.Edges) != 1 {
		t.Fatalf("got %d edges, want 1", len(res.Metadata.Edges))
	}
	var tooltip []string
	for _, e := range res.Metadata.Edges {
		for _, a := range e.TooltipAttrs {
			tooltip = append(tooltip, a.Key+"="+a.Value)
		}
	}
	if want := []string{"label=orders", "via=kafka"}; !slices.Equal(tooltip, want) {
		t.Errorf("tooltip = %v, want %v", tooltip, want)
	}
}

// A hidden entity is left out with its edges; what it was connected to stays.
func TestSystemInternalGraph_Hidden(t *testing.T) {
	r, sys := internalRepo(t)
	runner := &mockRunner{}
	renderer := NewRenderer(r, runner, DefaultConfig())

	res, err := renderer.SystemInternalGraph(context.Background(), sys, &SystemInternalViewOptions{
		Hidden: []*catalog.Ref{catalog.MustParseRef("api:api")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Metadata.Nodes["api:api"]; ok {
		t.Error("hidden api:api is still drawn")
	}
	if _, ok := res.Metadata.Nodes["component:comp"]; !ok {
		t.Error("component:comp, which lost its only edge, is no longer drawn")
	}
	if len(res.Metadata.Edges) != 0 {
		t.Errorf("edges = %v, want none", res.Metadata.Edges)
	}
	if strings.Contains(runner.lastDotSource, "api:api") {
		t.Errorf("DOT source still mentions api:api:\n%s", runner.lastDotSource)
	}
}

// The swcat/internal-view annotation leaves an entity out (hidden) or draws it
// without any of its edges (no-edges).
func TestSystemInternalGraph_InternalViewAnnotation(t *testing.T) {
	r := repo.NewRepository()
	owner := &catalog.Ref{Name: "owner"}
	dom := &catalog.Domain{Metadata: &catalog.Metadata{Name: "dom"}, Spec: &catalog.DomainSpec{Owner: owner}}
	sys := &catalog.System{Metadata: &catalog.Metadata{Name: "sys"}, Spec: &catalog.SystemSpec{Owner: owner, Domain: dom.GetRef()}}
	annotated := func(mode string) map[string]string {
		return map[string]string{catalog.AnnotInternalView: mode}
	}
	db := &catalog.Resource{
		Metadata: &catalog.Metadata{Name: "db", Annotations: annotated(catalog.InternalViewHidden)},
		Spec:     &catalog.ResourceSpec{Type: "database", Owner: owner, System: sys.GetRef()},
	}
	api := &catalog.API{
		Metadata: &catalog.Metadata{Name: "api", Annotations: annotated(catalog.InternalViewNoEdges)},
		Spec:     &catalog.APISpec{Type: "openapi", Lifecycle: "prod", Owner: owner, System: sys.GetRef()},
	}
	component := func(name string, dependsOn ...*catalog.Ref) *catalog.Component {
		c := &catalog.Component{Metadata: &catalog.Metadata{Name: name}, Spec: &catalog.ComponentSpec{
			Type: "service", Lifecycle: "prod", Owner: owner, System: sys.GetRef(),
			ConsumesAPIs: []*catalog.LabelRef{{Ref: api.GetRef()}},
		}}
		for _, d := range dependsOn {
			c.Spec.DependsOn = append(c.Spec.DependsOn, &catalog.LabelRef{Ref: d})
		}
		return c
	}
	b := component("b")
	a := component("a", db.GetRef(), b.GetRef())
	group := &catalog.Group{Metadata: &catalog.Metadata{Name: "owner"}, Spec: &catalog.GroupSpec{Type: "team"}}
	for _, e := range []catalog.Entity{group, dom, sys, db, api, a, b} {
		if err := r.AddEntity(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}

	res, err := NewRenderer(r, &mockRunner{}, DefaultConfig()).SystemInternalGraph(context.Background(), sys, nil)
	if err != nil {
		t.Fatal(err)
	}
	nodes := slices.Sorted(maps.Keys(res.Metadata.Nodes))
	if want := []string{"api:api", "component:a", "component:b"}; !slices.Equal(nodes, want) {
		t.Errorf("nodes = %v, want %v", nodes, want)
	}
	var edges []string
	for _, e := range res.Metadata.Edges {
		edges = append(edges, e.From+" -> "+e.To)
	}
	if want := []string{"component:a -> component:b"}; !slices.Equal(edges, want) {
		t.Errorf("edges = %v, want %v", edges, want)
	}

	// The API drawn without its edges says which relationships are missing.
	// Those of the hidden db are not missing: it is left out altogether.
	badge := res.Metadata.Nodes["api:api"].Badge
	if badge == nil {
		t.Fatal("api:api has no badge")
	}
	if badge.Text != "2" || badge.Title != "2 relationships not drawn" {
		t.Errorf("badge = %q, %q", badge.Text, badge.Title)
	}
	want := []dot.TooltipSection{{Title: "Consumed by", Items: []dot.TooltipItem{
		{Ref: "component:a", Label: "a"}, {Ref: "component:b", Label: "b"},
	}}}
	if !slices.EqualFunc(badge.Sections, want, func(x, y dot.TooltipSection) bool {
		return x.Title == y.Title && slices.Equal(x.Items, y.Items)
	}) {
		t.Errorf("badge sections = %+v, want %+v", badge.Sections, want)
	}
	// The other ends get no badge, but their tooltips list what is missing,
	// and say what type they are.
	for _, ref := range []string{"component:a", "component:b"} {
		info := res.Metadata.Nodes[ref]
		if info.Badge != nil {
			t.Errorf("%s has a badge, but only entities drawn without edges get one", ref)
		}
		want := []dot.TooltipSection{{Title: "Not drawn", Attrs: []dot.TooltipAttr{{Key: "consumes", Value: "api"}}}}
		if !slices.EqualFunc(info.Sections, want, func(x, y dot.TooltipSection) bool {
			return x.Title == y.Title && slices.Equal(x.Items, y.Items) && slices.Equal(x.Attrs, y.Attrs)
		}) {
			t.Errorf("%s tooltip sections = %+v, want %+v", ref, info.Sections, want)
		}
		if info.Title != strings.TrimPrefix(ref, "component:") {
			t.Errorf("%s tooltip title = %q", ref, info.Title)
		}
		if info.Type != "service" {
			t.Errorf("%s tooltip type = %q, want service", ref, info.Type)
		}
	}
	if got := res.Metadata.Nodes["api:api"].Type; got != "openapi" {
		t.Errorf("api:api tooltip type = %q, want openapi", got)
	}
	// Every API in the internal view belongs to the system it is of.
	for _, a := range res.Metadata.Nodes["api:api"].TooltipAttrs {
		if a.Key == "system" {
			t.Errorf("api:api tooltip names its system, which the view is of: %v", a)
		}
	}
}

func TestComponentGraph_Topology(t *testing.T) {
	r := setupRepo(t)
	runner := &mockRunner{}
	cfg := DefaultConfig()
	renderer := NewRenderer(r, runner, cfg)

	compA := r.Component(&catalog.Ref{Name: "comp-a"})

	_, err := renderer.ComponentGraph(context.Background(), compA, nil)
	if err != nil {
		t.Fatalf("ComponentGraph failed: %v", err)
	}

	dot := runner.lastDotSource

	// Should show edge from comp-a to api-b (outgoing dependency)
	expectedEdge := `"component:comp-a" -> "api:api-b"`
	if !strings.Contains(dot, expectedEdge) {
		t.Errorf("DOT missing edge: %s", expectedEdge)
	}

	// Should show api-b node
	if !strings.Contains(dot, `"api:api-b"[`) {
		t.Errorf("DOT missing node for api-b")
	}
}

// setupRepoWithProviders extends setupRepo with:
//   - api-a in sys-a, provided by comp-a and consumed by comp-c (in sys-b)
//   - comp-b in sys-b, which provides api-b
func setupRepoWithProviders(t *testing.T) *repo.Repository {
	r := repo.NewRepository()

	group := &catalog.Group{Metadata: &catalog.Metadata{Name: "owner"}, Spec: &catalog.GroupSpec{Type: "team"}}
	dom := &catalog.Domain{
		Metadata: &catalog.Metadata{Name: "dom-a"},
		Spec:     &catalog.DomainSpec{Owner: &catalog.Ref{Name: "owner"}},
	}

	sysA := &catalog.System{
		Metadata: &catalog.Metadata{Name: "sys-a"},
		Spec:     &catalog.SystemSpec{Type: "app", Owner: &catalog.Ref{Name: "owner"}, Domain: dom.GetRef()},
	}
	apiA := &catalog.API{
		Metadata: &catalog.Metadata{Name: "api-a"},
		Spec:     &catalog.APISpec{Type: "openapi", Lifecycle: "prod", Owner: &catalog.Ref{Name: "owner"}, System: sysA.GetRef()},
	}
	compA := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "comp-a"},
		Spec: &catalog.ComponentSpec{
			Type: "service", Lifecycle: "prod", Owner: &catalog.Ref{Name: "owner"}, System: sysA.GetRef(),
			ProvidesAPIs: []*catalog.LabelRef{
				{Ref: &catalog.Ref{Kind: catalog.KindAPI, Name: "api-a"}},
			},
			ConsumesAPIs: []*catalog.LabelRef{
				{Ref: &catalog.Ref{Kind: catalog.KindAPI, Name: "api-b"}},
			},
		},
	}

	sysB := &catalog.System{
		Metadata: &catalog.Metadata{Name: "sys-b"},
		Spec:     &catalog.SystemSpec{Type: "app", Owner: &catalog.Ref{Name: "owner"}, Domain: dom.GetRef()},
	}
	apiB := &catalog.API{
		Metadata: &catalog.Metadata{Name: "api-b"},
		Spec:     &catalog.APISpec{Type: "openapi", Lifecycle: "prod", Owner: &catalog.Ref{Name: "owner"}, System: sysB.GetRef()},
	}
	// comp-b provides api-b (so it shows up when comp-a's consumption of api-b is expanded)
	compB := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "comp-b"},
		Spec: &catalog.ComponentSpec{
			Type: "service", Lifecycle: "prod", Owner: &catalog.Ref{Name: "owner"}, System: sysB.GetRef(),
			ProvidesAPIs: []*catalog.LabelRef{
				{Ref: &catalog.Ref{Kind: catalog.KindAPI, Name: "api-b"}},
			},
		},
	}
	// comp-c consumes api-a (so it shows up when comp-a's provision of api-a is expanded)
	compC := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "comp-c"},
		Spec: &catalog.ComponentSpec{
			Type: "service", Lifecycle: "prod", Owner: &catalog.Ref{Name: "owner"}, System: sysB.GetRef(),
			ConsumesAPIs: []*catalog.LabelRef{
				{Ref: &catalog.Ref{Kind: catalog.KindAPI, Name: "api-a"}},
			},
		},
	}

	for _, e := range []catalog.Entity{group, dom, sysA, apiA, compA, sysB, apiB, compB, compC} {
		if err := r.AddEntity(e); err != nil {
			t.Fatalf("AddEntity(%s): %v", e.GetRef(), err)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate(): %v", err)
	}
	return r
}

func TestComponentGraph_ExpandedAPIs(t *testing.T) {
	r := setupRepoWithProviders(t)
	runner := &mockRunner{}
	cfg := DefaultConfig()
	renderer := NewRenderer(r, runner, cfg)
	compA := r.Component(&catalog.Ref{Name: "comp-a"})

	t.Run("no expansion", func(t *testing.T) {
		_, err := renderer.ComponentGraph(context.Background(), compA, nil)
		if err != nil {
			t.Fatalf("ComponentGraph failed: %v", err)
		}
		dot := runner.lastDotSource
		if strings.Contains(dot, `"component:comp-b"`) {
			t.Error("DOT should not contain comp-b without expansion")
		}
		if strings.Contains(dot, `"component:comp-c"`) {
			t.Error("DOT should not contain comp-c without expansion")
		}
	})

	t.Run("expand consumed api", func(t *testing.T) {
		opts := &ComponentViewOptions{
			ExpandedAPIs: []*catalog.Ref{{Kind: catalog.KindAPI, Name: "api-b"}},
		}
		_, err := renderer.ComponentGraph(context.Background(), compA, opts)
		if err != nil {
			t.Fatalf("ComponentGraph failed: %v", err)
		}
		dot := runner.lastDotSource
		// comp-b (provider of api-b) must appear
		if !strings.Contains(dot, `"component:comp-b"`) {
			t.Error("DOT missing node for comp-b (provider of expanded api-b)")
		}
		// providedBy edge: api-b -> comp-b
		if !strings.Contains(dot, `"api:api-b" -> "component:comp-b"`) {
			t.Error(`DOT missing edge "api:api-b" -> "component:comp-b"`)
		}
		// comp-c must not appear (it relates to api-a, which is not expanded here)
		if strings.Contains(dot, `"component:comp-c"`) {
			t.Error("DOT should not contain comp-c when only api-b is expanded")
		}
	})

	t.Run("expand provided api", func(t *testing.T) {
		opts := &ComponentViewOptions{
			ExpandedAPIs: []*catalog.Ref{{Kind: catalog.KindAPI, Name: "api-a"}},
		}
		_, err := renderer.ComponentGraph(context.Background(), compA, opts)
		if err != nil {
			t.Fatalf("ComponentGraph failed: %v", err)
		}
		dot := runner.lastDotSource
		// comp-c (consumer of api-a) must appear
		if !strings.Contains(dot, `"component:comp-c"`) {
			t.Error("DOT missing node for comp-c (consumer of expanded api-a)")
		}
		// normal edge: comp-c -> api-a
		if !strings.Contains(dot, `"component:comp-c" -> "api:api-a"`) {
			t.Error(`DOT missing edge "component:comp-c" -> "api:api-a"`)
		}
		// comp-b must not appear (it relates to api-b, which is not expanded here)
		if strings.Contains(dot, `"component:comp-b"`) {
			t.Error("DOT should not contain comp-b when only api-a is expanded")
		}
	})
}

func TestGraph_Topology(t *testing.T) {
	r := setupRepo(t)
	runner := &mockRunner{}
	cfg := DefaultConfig()
	renderer := NewRenderer(r, runner, cfg)

	domA := r.Domain(&catalog.Ref{Kind: catalog.KindDomain, Name: "dom-a"})
	sysA := r.System(&catalog.Ref{Kind: catalog.KindSystem, Name: "sys-a"})
	compA := r.Component(&catalog.Ref{Kind: catalog.KindComponent, Name: "comp-a"})
	apiB := r.API(&catalog.Ref{Kind: catalog.KindAPI, Name: "api-b"})

	entities := []catalog.Entity{domA, sysA, compA, apiB}

	_, err := renderer.Graph(context.Background(), entities, GraphOptions{})
	if err != nil {
		t.Fatalf("Graph failed: %v", err)
	}

	dot := runner.lastDotSource

	// 1. Verify Nodes
	nodes := []string{
		`"domain:dom-a"[`,
		`"system:sys-a"[`,
		`"component:comp-a"[`,
		`"api:api-b"[`,
	}
	for _, n := range nodes {
		if !strings.Contains(dot, n) {
			t.Errorf("DOT missing node: %s", n)
		}
	}

	// 2. Verify Edges
	expectedEdges := []string{
		`"domain:dom-a" -> "system:sys-a"`,
		`"system:sys-a" -> "component:comp-a"`,
		`"component:comp-a" -> "api:api-b"`,
	}
	for _, e := range expectedEdges {
		if !strings.Contains(dot, e) {
			t.Errorf("DOT missing edge: %s", e)
		}
	}

	// 3. Verify something NOT present (e.g. sys-b was not included)
	if strings.Contains(dot, "sys-b") {
		t.Errorf("DOT should not contain sys-b")
	}
}

// The external view leads with the contracts between systems: the internal view
// already covers what a system is made of.
func TestDefaultDetailLevelIsAPIs(t *testing.T) {
	// Each view passes its own fallback; the system view leads with APIs.
	for _, s := range []string{"", "unknown"} {
		if got := ParseDetailLevel(s, DetailAPIs); got != DetailAPIs {
			t.Errorf("ParseDetailLevel(%q) = %v, want %v", s, got, DetailAPIs)
		}
		if got := ParseDetailLevel(s, DetailSystems); got != DetailSystems {
			t.Errorf("ParseDetailLevel(%q) = %v, want %v", s, got, DetailSystems)
		}
	}
	for s, want := range map[string]DetailLevel{
		"domains": DetailDomains, "systems": DetailSystems, "apis": DetailAPIs, "all": DetailAll,
	} {
		if got := ParseDetailLevel(s, DetailAll); got != want {
			t.Errorf("ParseDetailLevel(%q) = %v, want %v", s, got, want)
		}
	}
}

// clusterOrder returns the cluster labels in the order they are declared in the
// DOT source. dot lays out the same graph differently depending on that order,
// so it has to be stable across calls.
func clusterOrder(dotSource string) []string {
	var labels []string
	for _, line := range strings.Split(dotSource, "\n") {
		if rest, ok := strings.CutPrefix(line, `label="`); ok {
			labels = append(labels, strings.TrimSuffix(rest, `"`))
		}
	}
	return labels
}

func TestGraphClustersAreDeterministic(t *testing.T) {
	r := flightsRepo(t)
	runner := &mockRunner{}
	renderer := NewRenderer(r, runner, DefaultConfig())

	// Components spread over four systems, so there are four clusters to order.
	var entities []catalog.Entity
	for _, name := range []string{
		"purchase-forwarder", "cache-loader", "flights-frontend-service", "flights-routes",
		"availability-aggregator", "cache-server", "flights-search-backend",
	} {
		comp := r.Component(&catalog.Ref{Kind: catalog.KindComponent, Name: name})
		if comp == nil {
			t.Fatalf("component %q not found in the flights example", name)
		}
		entities = append(entities, comp)
	}

	want := []string{"flights-cache", "flights-frontend", "flights-search", "flights-tickets"}

	// Repeated to catch Go's randomized map iteration: a map-ordered emission
	// would shuffle the clusters on almost every call.
	for range 16 {
		if _, err := renderer.Graph(context.Background(), entities,
			GraphOptions{SystemsAsClusters: true}); err != nil {
			t.Fatalf("Graph failed: %v", err)
		}
		if got := clusterOrder(runner.lastDotSource); !slices.Equal(got, want) {
			t.Fatalf("clusters declared as %v, want %v", got, want)
		}
	}
}
