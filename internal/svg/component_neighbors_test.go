package svg

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/dnswlt/swcat/internal/testutil"
	"github.com/google/go-cmp/cmp"
)

// describe renders neighbors as "name: link, link", with "->" for a link that
// leads to the neighbor and "<-" for one that leads to the focal component.
func describe(neighbors []*componentNeighbor) []string {
	var out []string
	for _, n := range neighbors {
		var links []string
		for _, l := range n.links {
			s := "->"
			if l.toFocal {
				s = "<-"
			}
			if l.api != nil {
				s += " " + l.api.GetQName()
			}
			links = append(links, s)
		}
		out = append(out, n.name()+": "+strings.Join(links, ", "))
	}
	return out
}

func TestCollectComponentNeighbors(t *testing.T) {
	renderer, r := externalRenderer(t, "../../testdata/neighbors")
	focal := r.Component(&catalog.Ref{Name: "focal"})
	if focal == nil {
		t.Fatal("focal not found")
	}
	rd := &render{Renderer: renderer, kind: DiagramComponent, focalEntity: focal}
	m := rd.collectComponentNeighbors(focal, &NeighborsViewOptions{})

	check := func(what string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", what, got, want)
		}
	}
	names := func(apis []*catalog.API) []string {
		var out []string
		for _, a := range apis {
			out = append(out, a.GetQName())
		}
		return out
	}
	check("using", describe(m.using), []string{
		"consumer: <- own-api",
		"peer: <- shared-api, -> shared-api",
		"dependent: <-",
	})
	check("used", describe(m.used), []string{
		"mixed: <- own-api, -> other-api, ->",
		"provider: -> other-api",
		"db: ->",
		"orphan-api: -> orphan-api",
	})
	// orphan-api is a box of its own, so it needs no number.
	check("apis", names(m.apis), []string{"own-api", "shared-api", "unused-api", "other-api"})
	check("loose", names(m.loose), []string{"unused-api"})
}

// checkContract checks that the SVG has the elements its metadata describes,
// and only ids that are unique.
func checkContract(t *testing.T, res *Result) {
	t.Helper()
	ids, err := testutil.ExtractSVGIDs(res.SVG)
	if err != nil {
		t.Fatalf("ExtractSVGIDs: %v", err)
	}
	idSet := map[string]bool{}
	for _, id := range ids {
		if idSet[id] {
			t.Errorf("id %q is used twice", id)
		}
		idSet[id] = true
	}
	want := func(id string) {
		if !idSet[id] {
			t.Errorf("metadata has %q, but the SVG does not", id)
		}
	}
	for id := range res.Metadata.Nodes {
		want(id)
	}
	for id := range res.Metadata.Edges {
		want(id)
	}
	for id := range res.Metadata.Ports {
		want(id)
	}
	for id := range res.Metadata.Summaries {
		want(id)
	}
}

func TestComponentNeighborsGraph(t *testing.T) {
	renderer, r := externalRenderer(t, "../../testdata/neighbors")
	focal := r.Component(&catalog.Ref{Name: "focal"})
	res, err := renderer.ComponentNeighborsGraph(context.Background(), focal, &NeighborsViewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	checkContract(t, res)

	ports := map[string]int{}
	for _, p := range res.Metadata.Ports {
		ports[p.Ref]++
		if p.Title == "" {
			t.Errorf("port of %s has no tooltip", p.Ref)
		}
	}
	// One port per link through an API, and one for the API nobody consumes.
	want := map[string]int{"api:own-api": 2, "api:shared-api": 2, "api:other-api": 2, "api:unused-api": 1}
	if fmt.Sprint(ports) != fmt.Sprint(want) {
		t.Errorf("ports = %v, want %v", ports, want)
	}

	// Links read in the direction of use, and name the API they go through.
	var apiLink, dependsOn *dot.EdgeInfo
	for _, e := range res.Metadata.Edges {
		if e.From == "component:consumer" {
			apiLink = e
		}
		if e.To == "resource:db" {
			dependsOn = e
		}
	}
	if apiLink == nil || apiLink.To != "component:focal" || len(apiLink.Sections) != 1 ||
		apiLink.Sections[0].Items[0].Ref != "api:own-api" {
		t.Errorf("link of consumer = %+v, want one to focal through own-api", apiLink)
	}
	if dependsOn == nil || dependsOn.From != "component:focal" || len(dependsOn.Sections) != 0 {
		t.Errorf("link of db = %+v, want one from focal without an API", dependsOn)
	}
	// The two dependsOn of focal and the one of dependent are dashed arrows. The
	// link to orphan-api, which has no port, is a solid one.
	for mark, want := range map[string]int{"<polygon": 4, "stroke-dasharray": 3} {
		if n := strings.Count(string(res.SVG), mark); n != want {
			t.Errorf("%d times %s, want %d", n, mark, want)
		}
	}
}

// Renders every component of a catalog: the example one, or the one
// SWCAT_CATALOG_DIR points at.
func TestComponentNeighborsGraph_WholeCatalog(t *testing.T) {
	dir := os.Getenv("SWCAT_CATALOG_DIR")
	if dir == "" {
		dir = "../../examples/flights"
	}
	renderer, r := externalRenderer(t, dir)
	n := 0
	for _, e := range r.AllEntities() {
		c, ok := e.(*catalog.Component)
		if !ok {
			continue
		}
		n++
		t.Run(c.GetQName(), func(t *testing.T) {
			var consumed, provided []*catalog.Ref
			for _, a := range c.Spec.ConsumesAPIs {
				consumed = append(consumed, a.Ref)
			}
			for _, a := range c.Spec.ProvidesAPIs {
				provided = append(provided, a.Ref)
			}
			for name, opts := range map[string]*NeighborsViewOptions{
				"default":   {},
				"expanded":  {Expand: consumed, ExpandConsumers: provided},
				"collapsed": {Collapse: consumed, CollapseConsumers: provided},
			} {
				res, err := renderer.ComponentNeighborsGraph(context.Background(), c, opts)
				if err != nil {
					t.Fatal(err)
				}
				checkContract(t, res)
				// Every component related to c in the catalog is drawn, or, where
				// an API is collapsed, listed by the line to its box.
				listed := map[string]bool{}
				for _, e := range res.Metadata.Edges {
					for _, sec := range e.Sections {
						for _, item := range sec.Items {
							listed[item.Ref] = true
						}
					}
				}
				for ref := range catalog.DeclaredNeighbors(c, r) {
					if res.Metadata.Nodes[ref] == nil && (name == "expanded" || !listed[ref]) {
						t.Errorf("%s: neighbor %s is missing", name, ref)
					}
				}
			}
		})
	}
	if n == 0 {
		t.Fatalf("no components in %s", dir)
	}
}

func TestPortColors(t *testing.T) {
	if fill, border := portColors("#FCE0BA", "#F0F0F0"); fill == "#FCE0BA" || border == "#F0F0F0" || fill == border {
		t.Errorf("hex color: got %s, %s, want two darker shades", fill, border)
	}
	if fill, border := portColors("red", "#000000"); fill != "red" || border != "#000000" {
		t.Errorf("color name: got %s, %s, want it unchanged", fill, border)
	}
}

func TestNeighborsCollapse(t *testing.T) {
	_, r := externalRenderer(t, "../../testdata/neighbors")
	wide := []*catalog.Ref{{Kind: catalog.KindAPI, Name: "wide-api", Namespace: catalog.DefaultNamespace}}
	hub := []*catalog.Ref{{Kind: catalog.KindAPI, Name: "hub-api", Namespace: catalog.DefaultNamespace}}

	tests := []struct {
		name         string
		maxConsumers int // the default if 0
		opts         NeighborsViewOptions
		using, used  []string
	}{
		{
			// wide-1 keeps a box, but only for the dependsOn.
			name:  "many providers are collapsed by default",
			using: []string{"wide-1: <- hub-api, ->", "wide-2: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api"},
		},
		{
			name: "expand", opts: NeighborsViewOptions{Expand: wide},
			using: []string{"wide-2: <- hub-api, -> wide-api"},
			used: []string{"wide-1: <- hub-api, -> wide-api, ->", "wide-3: -> hub-api, -> wide-api",
				"wide-4: -> wide-api"},
		},
		{
			// hub provides and consumes hub-api, whose sides collapse on their own.
			name: "collapse few providers", opts: NeighborsViewOptions{Collapse: hub},
			using: []string{"wide-1: <- hub-api, ->", "wide-2: <- hub-api"},
			used:  []string{"1 provider: -> hub-api", "4 providers: -> wide-api"},
		},
		{
			name: "collapse few consumers", opts: NeighborsViewOptions{CollapseConsumers: hub},
			using: []string{"2 consumers: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api", "wide-1: ->"},
		},
		{
			name:  "refs that change nothing",
			opts:  NeighborsViewOptions{Expand: hub, Collapse: wide, ExpandConsumers: hub, CollapseConsumers: wide},
			using: []string{"wide-1: <- hub-api, ->", "wide-2: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api"},
		},
		{
			name: "many consumers are collapsed by default", maxConsumers: 1,
			using: []string{"2 consumers: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api", "wide-1: ->"},
		},
		{
			name: "as many consumers as allowed", maxConsumers: 2,
			using: []string{"wide-1: <- hub-api, ->", "wide-2: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api"},
		},
		{
			// A link that collapsed few consumers does not expand them once
			// they are many, and the providers have a param of their own.
			name: "refs that change nothing about many consumers", maxConsumers: 1,
			opts:  NeighborsViewOptions{Expand: hub, CollapseConsumers: hub},
			using: []string{"2 consumers: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api", "wide-1: ->"},
		},
		{
			name: "expand consumers", maxConsumers: 1, opts: NeighborsViewOptions{ExpandConsumers: hub},
			using: []string{"wide-1: <- hub-api, ->", "wide-2: <- hub-api"},
			used:  []string{"wide-3: -> hub-api", "4 providers: -> wide-api"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := r.Component(&catalog.Ref{Name: "hub"})
			renderer := NewRenderer(r, nil, Config{NeighborsMaxConsumers: tc.maxConsumers})
			rd := &render{Renderer: renderer, kind: DiagramComponent, focalEntity: c}
			m := rd.collectComponentNeighbors(c, &tc.opts)
			if got := describe(m.using); !slices.Equal(got, tc.using) {
				t.Errorf("using:\n got %q\nwant %q", got, tc.using)
			}
			if got := describe(m.used); !slices.Equal(got, tc.used) {
				t.Errorf("used:\n got %q\nwant %q", got, tc.used)
			}
		})
	}
}

// wide-1 is one of the four providers of the API it consumes. The three others
// are not too many.
func TestNeighborsCollapse_ComponentItselfDoesNotCount(t *testing.T) {
	renderer, r := externalRenderer(t, "../../testdata/neighbors")
	c := r.Component(&catalog.Ref{Name: "wide-1"})
	rd := &render{Renderer: renderer, kind: DiagramComponent, focalEntity: c}
	m := rd.collectComponentNeighbors(c, &NeighborsViewOptions{})
	for _, n := range slices.Concat(m.using, m.used) {
		if n.entity == nil {
			t.Errorf("%s: collapsed, want no collapsed API", n.name())
		}
	}
}

// Components have their stereotype, APIs drawn as boxes do not.
func TestComponentNeighborsGraph_NoStereotypeOnAPIs(t *testing.T) {
	_, r := externalRenderer(t, "../../testdata/neighbors")
	config := Config{StereotypeLabels: []StereotypeLabel{{Label: "since"}}}
	focal := r.Component(&catalog.Ref{Name: "focal"})
	res, err := NewRenderer(r, nil, config).ComponentNeighborsGraph(context.Background(), focal,
		&NeighborsViewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	svg := string(res.SVG)
	if !strings.Contains(svg, "«1.0»") {
		t.Error("provider lacks its stereotype")
	}
	if strings.Contains(svg, "«2.0»") {
		t.Error("orphan-api has a stereotype")
	}
}

// The count comes first. The other way round, the API would be where the boxes
// of components have their system.
func TestComponentNeighborsGraph_CollapsedLabels(t *testing.T) {
	renderer, r := externalRenderer(t, "../../testdata/neighbors")
	hub := r.Component(&catalog.Ref{Name: "hub"})
	res, err := renderer.ComponentNeighborsGraph(context.Background(), hub, &NeighborsViewOptions{})
	if err != nil {
		t.Fatal(err)
	}
	svg := string(res.SVG)
	count, api := strings.Index(svg, ">4 providers<"), strings.Index(svg, ">wide-api<")
	if count < 0 || api < count {
		t.Errorf("count at %d, API name at %d, want both, in this order", count, api)
	}
}

// A line stands for all references of both ends, and its tooltip tells them
// apart: they can be several, and disagree on the version.
func TestComponentNeighborsGraph_References(t *testing.T) {
	renderer, r := externalRenderer(t, "../../testdata/references")
	api := []*catalog.Ref{{Kind: catalog.KindAPI, Name: "versioned-api", Namespace: catalog.DefaultNamespace}}

	tests := []struct {
		name, focal                 string
		collapse, collapseConsumers []*catalog.Ref
		want                        map[string]string // tooltip title -> attributes
	}{
		{
			name: "used", focal: "consumer-both",
			want: map[string]string{
				"consumer-both → provider-v1":   "|consumes=v1, v2 · oauth provides=v1",
				"consumer-both → provider-both": "consumes=v1, v2 · oauth provides=v1, v2",
			},
		},
		{
			name: "versions differ", focal: "consumer-v2",
			want: map[string]string{
				"consumer-v2 → provider-v1":   "consumes=v2 provides=v1",
				"consumer-v2 → provider-both": "consumes=v2 provides=v1, v2",
			},
		},
		{
			name: "using", focal: "provider-both",
			want: map[string]string{
				"consumer-both → provider-both": "consumes=v1, v2 · oauth provides=v1, v2",
				"consumer-v2 → provider-both":   "consumes=v2 provides=v1, v2",
			},
		},
		{
			// The end that stands for many says nothing about versions.
			name: "collapsed providers", focal: "consumer-both", collapse: api,
			want: map[string]string{
				"consumer-both → 2 providers": "consumes=v1, v2 · oauth",
				"consumer-both → provider-v1": "",
			},
		},
		{
			name: "collapsed consumers", focal: "provider-both", collapseConsumers: api,
			want: map[string]string{
				"2 consumers → provider-both": "provides=v1, v2",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			focal := r.Component(&catalog.Ref{Name: tc.focal})
			res, err := renderer.ComponentNeighborsGraph(context.Background(), focal,
				&NeighborsViewOptions{Collapse: tc.collapse, CollapseConsumers: tc.collapseConsumers})
			if err != nil {
				t.Fatal(err)
			}
			checkContract(t, res)
			// Several lines between two components, here one per API, are
			// separated by "|", in the order of the APIs.
			lines := map[string][]string{}
			for i := range len(res.Metadata.Edges) {
				e := res.Metadata.Edges[fmt.Sprintf("svg-edge-%d", i)]
				var attrs []string
				for _, a := range e.Attrs {
					attrs = append(attrs, a.Key+"="+a.Value)
				}
				lines[e.Title] = append(lines[e.Title], strings.Join(attrs, " "))
			}
			got := map[string]string{}
			for title, l := range lines {
				got[title] = strings.Join(l, "|")
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("tooltips (-want +got):\n%s", diff)
			}
		})
	}
}
