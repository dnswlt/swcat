package svg

import (
	"context"
	"reflect"
	"regexp"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/repo"
)

// providerRepo returns a catalog with two systems in different domains.
// comp-a (in sys-a) provides api-b and consumes api-c, both in sys-b.
func providerRepo(t *testing.T) *repo.Repository {
	t.Helper()
	r := repo.NewRepository()
	owner := &catalog.Ref{Name: "owner"}
	domA := &catalog.Domain{Metadata: &catalog.Metadata{Name: "dom-a"}, Spec: &catalog.DomainSpec{Owner: owner}}
	domB := &catalog.Domain{Metadata: &catalog.Metadata{Name: "dom-b"}, Spec: &catalog.DomainSpec{Owner: owner}}
	sysA := &catalog.System{Metadata: &catalog.Metadata{Name: "sys-a"}, Spec: &catalog.SystemSpec{Owner: owner, Domain: domA.GetRef()}}
	sysB := &catalog.System{Metadata: &catalog.Metadata{Name: "sys-b"}, Spec: &catalog.SystemSpec{Owner: owner, Domain: domB.GetRef()}}
	api := func(name string) *catalog.API {
		return &catalog.API{Metadata: &catalog.Metadata{Name: name}, Spec: &catalog.APISpec{
			Type: "openapi", Lifecycle: "prod", Owner: owner, System: sysB.GetRef(),
		}}
	}
	apiB, apiC := api("api-b"), api("api-c")
	compA := &catalog.Component{Metadata: &catalog.Metadata{Name: "comp-a"}, Spec: &catalog.ComponentSpec{
		Type: "service", Lifecycle: "prod", Owner: owner, System: sysA.GetRef(),
		ProvidesAPIs: []*catalog.LabelRef{{Ref: apiB.GetRef()}},
		ConsumesAPIs: []*catalog.LabelRef{{Ref: apiC.GetRef()}},
	}}
	group := &catalog.Group{Metadata: &catalog.Metadata{Name: "owner"}, Spec: &catalog.GroupSpec{Type: "team"}}
	for _, e := range []catalog.Entity{group, domA, domB, sysA, sysB, apiB, apiC, compA} {
		if err := r.AddEntity(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	return r
}

// edgeIDs maps "from -> to" to the id of the edge drawn between them.
func edgeIDs(meta *dot.SVGGraphMetadata) map[string]string {
	ids := map[string]string{}
	for id, e := range meta.Edges {
		ids[e.From+" -> "+e.To] = id
	}
	return ids
}

// arrowFill returns the fill of the arrowhead of the edge with the given id.
func arrowFill(t *testing.T, svg []byte, id string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<g id="` + id + `" class="edge[^"]*">.*?<polygon fill="([^"]*)"`).FindSubmatch(svg)
	if m == nil {
		t.Fatalf("no arrowhead for %s in:\n%s", id, svg)
	}
	return string(m[1])
}

// Both external views draw an arrow from comp-a to the API it provides, with
// a hollow head.
func TestSystemExternalGraph_CrossSystemProvider(t *testing.T) {
	r := providerRepo(t)
	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())
	for _, sys := range []string{"sys-a", "sys-b"} {
		res, err := renderer.SystemExternalGraph(context.Background(), r.System(&catalog.Ref{Name: sys}), NewSystemViewOptions(nil, DetailAll))
		if err != nil {
			t.Fatal(err)
		}
		ids := edgeIDs(res.Metadata)
		provides, ok := ids["component:comp-a -> api:api-b"]
		if !ok {
			t.Fatalf("%s: no arrow from comp-a to the API it provides; got %v", sys, ids)
		}
		if got := arrowFill(t, res.SVG, provides); got != "white" {
			t.Errorf("%s: provides arrowhead fill = %q, want white", sys, got)
		}
		if consumes, ok := ids["component:comp-a -> api:api-c"]; ok {
			if got := arrowFill(t, res.SVG, consumes); got == "white" {
				t.Errorf("%s: consumes arrowhead is hollow", sys)
			}
		} else if sys == "sys-a" {
			t.Errorf("%s: no arrow from comp-a to the API it consumes; got %v", sys, ids)
		}
	}
}

// At the systems level, provides and consumes share one arrow. It gets a
// normal head, and its tooltip lists the two APIs in separate sections.
func TestSystemExternalGraph_ProvidesAndUsesShareAnArrow(t *testing.T) {
	r := providerRepo(t)
	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())
	res, err := renderer.SystemExternalGraph(context.Background(), r.System(&catalog.Ref{Name: "sys-a"}), NewSystemViewOptions(nil, DetailSystems))
	if err != nil {
		t.Fatal(err)
	}
	id, ok := edgeIDs(res.Metadata)["system:sys-a -> system:sys-b"]
	if !ok {
		t.Fatalf("no arrow from sys-a to sys-b; got %v", edgeIDs(res.Metadata))
	}
	if got := arrowFill(t, res.SVG, id); got == "white" {
		t.Error("an arrow that also stands for a consumed API is hollow")
	}
	want := []dot.TooltipSection{
		{Title: "APIs", Items: []dot.TooltipItem{{Ref: "api:api-c", Label: "api-c"}}},
		{Title: "Provides", Items: []dot.TooltipItem{{Ref: "api:api-b", Label: "api-b"}}},
	}
	if got := res.Metadata.Edges[id].Sections; !reflect.DeepEqual(got, want) {
		t.Errorf("tooltip sections = %+v, want %+v", got, want)
	}
}

// At the APIs level, a System → API arrow names the hidden providers and
// consumers on the source side, with "Provided by" listed before "Consumed by".
func TestSystemExternalGraph_DetailAPIsProvidersBeforeConsumers(t *testing.T) {
	r := providerRepo(t)
	consumer := &catalog.Component{
		Metadata: &catalog.Metadata{Name: "comp-consumer"},
		Spec: &catalog.ComponentSpec{
			Type: "service", Lifecycle: "prod",
			Owner:        &catalog.Ref{Name: "owner"},
			System:       &catalog.Ref{Kind: catalog.KindSystem, Name: "sys-a"},
			ConsumesAPIs: []*catalog.LabelRef{{Ref: &catalog.Ref{Kind: catalog.KindAPI, Name: "api-b"}}},
		},
	}
	if err := r.AddEntity(consumer); err != nil {
		t.Fatal(err)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}

	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())
	for _, sys := range []string{"sys-a", "sys-b"} {
		res, err := renderer.SystemExternalGraph(context.Background(),
			r.System(&catalog.Ref{Name: sys}), NewSystemViewOptions(nil, DetailAPIs))
		if err != nil {
			t.Fatal(err)
		}
		id, ok := edgeIDs(res.Metadata)["system:sys-a -> api:api-b"]
		if !ok {
			t.Fatalf("%s: no arrow from sys-a to api-b; got %v", sys, edgeIDs(res.Metadata))
		}
		want := []dot.TooltipSection{
			{Title: "Provided by", Items: []dot.TooltipItem{{Ref: "component:comp-a", Label: "comp-a"}}},
			{Title: "Consumed by", Items: []dot.TooltipItem{{Ref: "component:comp-consumer", Label: "comp-consumer"}}},
		}
		if got := res.Metadata.Edges[id].Sections; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: tooltip sections = %+v, want %+v", sys, got, want)
		}
	}
}

// In the internal views, both ends name the other system in their tooltips.
func TestSystemInternalGraph_OtherSystemsIncludeProviders(t *testing.T) {
	r := providerRepo(t)
	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())
	for _, tc := range []struct {
		system, node string
		want         dot.TooltipRow
	}{
		{"sys-a", "component:comp-a", dot.TooltipRow{Key: "outgoing", Items: []dot.TooltipItem{{Ref: "system:sys-b", Label: "sys-b"}}}},
		{"sys-b", "api:api-b", dot.TooltipRow{Key: "incoming", Items: []dot.TooltipItem{{Ref: "system:sys-a", Label: "sys-a"}}}},
	} {
		res, err := renderer.SystemInternalGraph(context.Background(), r.System(&catalog.Ref{Name: tc.system}), nil)
		if err != nil {
			t.Fatal(err)
		}
		info := res.Metadata.Nodes[tc.node]
		if info == nil || len(info.Sections) != 1 || !reflect.DeepEqual(info.Sections[0].Rows, []dot.TooltipRow{tc.want}) {
			t.Errorf("%s in %s: tooltip = %+v, want Other systems with %v", tc.node, tc.system, info, tc.want)
		}
	}
}

// The domain external view draws an arrow between the two systems.
func TestDomainExternalGraph_CrossSystemProvider(t *testing.T) {
	r := providerRepo(t)
	renderer := NewRenderer(r, &mockRunner{}, DefaultConfig())
	res, err := renderer.DomainExternalGraph(context.Background(), r.Domain(&catalog.Ref{Name: "dom-b"}), NewDomainViewOptions(nil, DetailSystems))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := edgeIDs(res.Metadata)["system:sys-a -> system:sys-b"]; !ok {
		t.Errorf("no arrow from sys-a to sys-b; got %v", edgeIDs(res.Metadata))
	}
}

// A component with an arrow to another system still gets the arrows from that
// system's components that depend on it.
func TestSystemExternalGraph_DependentsOfConnectedComponent(t *testing.T) {
	r := providerRepo(t)
	owner := &catalog.Ref{Name: "owner"}
	compB := &catalog.Component{Metadata: &catalog.Metadata{Name: "comp-b"}, Spec: &catalog.ComponentSpec{
		Type: "service", Lifecycle: "prod", Owner: owner, System: &catalog.Ref{Kind: catalog.KindSystem, Name: "sys-b"},
		DependsOn: []*catalog.LabelRef{{Ref: &catalog.Ref{Kind: catalog.KindComponent, Name: "comp-a"}}},
	}}
	if err := r.AddEntity(compB); err != nil {
		t.Fatal(err)
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	res, err := NewRenderer(r, &mockRunner{}, DefaultConfig()).SystemExternalGraph(
		context.Background(), r.System(&catalog.Ref{Name: "sys-a"}), NewSystemViewOptions(nil, DetailAll))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := edgeIDs(res.Metadata)["component:comp-b -> component:comp-a"]; !ok {
		t.Errorf("no arrow from comp-b to comp-a; got %v", edgeIDs(res.Metadata))
	}
}

// On a component view, only APIs get a tooltip, with their type. Other boxes
// would only repeat their name in it.
func TestComponentGraph_TooltipsOnlyOnAPIs(t *testing.T) {
	r := providerRepo(t)
	res, err := NewRenderer(r, &mockRunner{}, DefaultConfig()).ComponentGraph(
		context.Background(), r.Component(&catalog.Ref{Name: "comp-a"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if info := res.Metadata.Nodes["component:comp-a"]; info == nil || info.Title != "" || info.Type != "" {
		t.Errorf("component:comp-a tooltip = %+v, want none", info)
	}
	if info := res.Metadata.Nodes["api:api-b"]; info == nil || info.Type != "openapi" {
		t.Errorf("api:api-b tooltip = %+v, want type openapi", info)
	}
}
