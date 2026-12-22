package dot

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestEscLabel(t *testing.T) {
	tcs := []struct {
		in   string
		want string
	}{
		{"hello", "hello"},
		{`He said "hi"`, `He said \"hi\"`},
		// Preserve dot escapes after backslash
		{`line\ntwo`, `line\ntwo`},
		{`left\lright\r`, `left\lright\r`},
		// Literal newline -> \n
		{"a\nb", `a\nb`},
		// Literal CR dropped
		{"a\rb", "ab"},
		// Backslash not followed by n/l/r -> escape it
		{`path\foo`, `path\\foo`},
		// Tab becomes space
		{"a\tb", "a b"},
		// NBSP normalized to space
		{"a\u00A0b", "a b"},
		// Simple non-ASCII example
		{"emoji 😀", "emoji 😀"},
	}

	for _, tc := range tcs {
		got := escLabel(tc.in)
		if got != tc.want {
			t.Fatalf("escLabel(%q): got %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWriter_AddNode_DuplicateIgnored(t *testing.T) {
	dw := New(WriterConfig{EdgeMinLen: 3})
	dw.Start()
	dw.AddNode(Node{ID: "x", Layout: NodeLayout{Labels: []NodeLabel{{Text: "X"}}}})
	dw.AddNode(Node{ID: "x", Layout: NodeLayout{Labels: []NodeLabel{{Text: "X2"}}}}) // should be ignored
	dw.End()
	result := dw.Result()
	ds := result.DotSource
	if strings.Count(ds, `"x"[`) != 1 {
		t.Fatalf("expected one node definition for x, got:\n%s", ds)
	}
	if len(result.Metadata.Nodes) != 1 {
		t.Fatalf("expected one node definition for x in metadata, got %d", len(result.Metadata.Nodes))
	}
}

func TestWriter_Golden_Simple(t *testing.T) {
	dw := New(WriterConfig{EdgeMinLen: 3})
	dw.Start()

	// cluster sys1
	dw.StartCluster("sys1")
	dw.AddNode(Node{ID: "c1", Layout: NodeLayout{Shape: NSRoundedBox, Labels: []NodeLabel{{Text: "c1"}}, FillColor: "#D2E5EF"}})
	dw.AddNode(Node{ID: "api1", Layout: NodeLayout{Shape: NSRoundedBox, Labels: []NodeLabel{{Text: "api1"}}, FillColor: "#FCE0BA"}})
	dw.EndCluster()

	// outside node
	dw.AddNode(Node{ID: "s1", Layout: NodeLayout{Shape: NSBox, Labels: []NodeLabel{{Text: "s1"}}, FillColor: "#6BABD0"}})

	// edges (root-level)
	dw.AddEdge(Edge{From: "s1", To: "api1", Layout: EdgeLayout{Style: ESSystemLink}})
	dw.AddEdge(Edge{From: "c1", To: "api1", Layout: EdgeLayout{Style: ESDependsOn}})

	dw.End()

	got := dw.Result()

	wantDOT := strings.TrimSpace(`
digraph {
charset="UTF-8"
rankdir="LR"
fontname="Noto Sans,Liberation Sans,Arial"
splines="spline"
class="graphviz-svg"
node[shape="box",fontname="Noto Sans,Liberation Sans,Arial",fontsize="11",style="filled"]
edge[fontname="Noto Sans,Liberation Sans,Arial",fontsize="11",minlen="3"]
subgraph "cluster_svg-cluster-0" {
id="svg-cluster-0"
label="sys1"
fontsize="11"
style=filled
color="#C9CED7"
fillcolor="#F3F4F6"
"c1"[id="c1",label=<c1>,color="#000000",fillcolor="#D2E5EF",shape="box",style="filled,rounded",class="clickable-node"]
"api1"[id="api1",label=<api1>,color="#000000",fillcolor="#FCE0BA",shape="box",style="filled,rounded",class="clickable-node"]
}
"s1"[id="s1",label=<s1>,color="#000000",fillcolor="#6BABD0",shape="box",style="filled",class="clickable-node"]
"s1" -> "api1"[class="system-link-edge",color="#8493A5",id="svg-edge-0"]
"c1" -> "api1"[color="#8493A5",id="svg-edge-1",style="dashed"]
}
`)

	gotDOT := strings.TrimSpace(got.DotSource)
	if diff := cmp.Diff(wantDOT, gotDOT); diff != "" {
		t.Fatalf("DOT mismatch (-want +got):\n%s", diff)
	}

	// Sidecar metadata checks
	if got.Metadata == nil {
		t.Fatalf("metadata nil")
	}
	if got.Metadata.Nodes["c1"] == nil || got.Metadata.Nodes["api1"] == nil || got.Metadata.Nodes["s1"] == nil {
		t.Fatalf("missing node metadata: %+v", got.Metadata.Nodes)
	}

	e0 := got.Metadata.Edges["svg-edge-0"]
	if e0 == nil || e0.From != "s1" || e0.To != "api1" {
		t.Fatalf("edge svg-edge-0 metadata mismatch: %+v", e0)
	}
	e1 := got.Metadata.Edges["svg-edge-1"]
	if e1 == nil || e1.From != "c1" || e1.To != "api1" || e1.Label != "" {
		t.Fatalf("edge svg-edge-1 metadata mismatch: %+v", e1)
	}
}

func TestWriter_AddNode_EscapesColors(t *testing.T) {
	dw := New(WriterConfig{})
	dw.Start()
	dw.AddNode(Node{ID: "x", Layout: NodeLayout{FillColor: `red",URL="javascript:alert(1)`}})
	dw.End()
	if ds := dw.Result().DotSource; strings.Contains(ds, `",URL="`) {
		t.Errorf("color is not escaped:\n%s", ds)
	}
}
