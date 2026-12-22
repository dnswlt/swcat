package svg

import (
	"testing"

	"github.com/dnswlt/swcat/internal/catalog"
	"github.com/dnswlt/swcat/internal/dot"
	"github.com/google/go-cmp/cmp"
)

// Test helpers to create entities
func newComponent(name, systemName string) *catalog.Component {
	return &catalog.Component{
		Metadata: &catalog.Metadata{Name: name},
		Spec: &catalog.ComponentSpec{
			System: &catalog.Ref{Kind: catalog.KindSystem, Name: systemName},
		},
	}
}

func TestRenderer_nodeLayout(t *testing.T) {
	cfg := Config{ShowParentSystem: true}

	testCases := []struct {
		name           string
		entity         catalog.Entity
		contextEntity  catalog.Entity
		expectedLayout dot.NodeLayout
	}{
		{
			name:          "simple component with no context",
			entity:        newComponent("my-comp", "my-sys"),
			contextEntity: nil,
			expectedLayout: dot.NodeLayout{
				Labels:    []dot.NodeLabel{{Text: "my-comp"}},
				FillColor: "#D2E5EF",
				Shape:     dot.NSRoundedBox,
			},
		},
		{
			name:          "component in same system context",
			entity:        newComponent("comp-a", "system-a"),
			contextEntity: newComponent("comp-b", "system-a"),
			expectedLayout: dot.NodeLayout{
				Labels:    []dot.NodeLabel{{Text: "comp-a"}},
				FillColor: "#D2E5EF",
				Shape:     dot.NSRoundedBox,
			},
		},
		{
			name:          "component in different system context",
			entity:        newComponent("comp-a", "system-a"),
			contextEntity: newComponent("comp-b", "system-b"),
			expectedLayout: dot.NodeLayout{
				Labels: []dot.NodeLabel{
					{Text: "system-a", Style: dot.LSSmall | dot.LSLight},
					{Text: "comp-a"},
				},
				FillColor: "#D2E5EF",
				Shape:     dot.NSRoundedBox,
			},
		},
		{
			name: "component with stereotype annotation",
			entity: &catalog.Component{
				Metadata: &catalog.Metadata{
					Name:        "comp-with-stereotype",
					Annotations: map[string]string{catalog.AnnotSterotype: "custom-stereotype"},
				},
				Spec: &catalog.ComponentSpec{System: &catalog.Ref{Name: "my-sys"}},
			},
			contextEntity: nil,
			expectedLayout: dot.NodeLayout{
				Labels: []dot.NodeLabel{
					{Text: "«custom-stereotype»", Style: dot.LSEm | dot.LSSmall | dot.LSLight},
					{Text: "comp-with-stereotype"},
				},
				FillColor: "#D2E5EF",
				Shape:     dot.NSRoundedBox,
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := &render{Renderer: &Renderer{config: cfg}, focalEntity: tc.contextEntity}
			layout := r.nodeLayout(tc.entity)

			if diff := cmp.Diff(tc.expectedLayout.Labels, layout.Labels); diff != "" {
				t.Errorf("unexpected labels (-want +got):\n%s", diff)
			}
			if layout.FillColor != tc.expectedLayout.FillColor {
				t.Errorf("unexpected fill color: got %q, want %q", layout.FillColor, tc.expectedLayout.FillColor)
			}
			if layout.Shape != tc.expectedLayout.Shape {
				t.Errorf("unexpected shape: got %q, want %q", layout.Shape, tc.expectedLayout.Shape)
			}
		})
	}
}

func TestRenderer_stereotypeLabels(t *testing.T) {
	cfg := Config{StereotypeLabels: []StereotypeLabel{
		{Label: "language"},
		{Label: "launched-with", Prefix: "since "},
		{Label: "retired-with", Prefix: "until "},
	}}
	testCases := []struct {
		name   string
		labels map[string]string
		want   string
		wantOK bool
	}{
		{"no labels", nil, "", false},
		{"plain label", map[string]string{"language": "java"}, "java", true},
		{"prefixes tell values apart",
			map[string]string{"launched-with": "1.2.3", "retired-with": "2.0.0"},
			"since 1.2.3, until 2.0.0", true},
		{"config order, not map order",
			map[string]string{"retired-with": "2.0.0", "language": "go"},
			"go, until 2.0.0", true},
		{"empty value is left out",
			map[string]string{"language": "go", "launched-with": ""},
			"go", true},
		{"only empty values", map[string]string{"retired-with": ""}, "", false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			r := &render{Renderer: &Renderer{config: cfg}}
			e := &catalog.Component{
				Metadata: &catalog.Metadata{Name: "c", Labels: tc.labels},
				Spec:     &catalog.ComponentSpec{System: &catalog.Ref{Name: "s"}},
			}
			got, ok := r.stereotype(e)
			if got != tc.want || ok != tc.wantOK {
				t.Errorf("stereotype() = (%q, %v), want (%q, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// The color of an annotation ends up in SVG and dot source, so nothing but a
// color may get there.
func TestRenderer_fillColorAnnotation(t *testing.T) {
	r := &render{Renderer: &Renderer{}}
	for value, want := range map[string]string{
		"red":                             "red",
		"#A1b2C3":                         "#A1b2C3",
		"":                                componentColor,
		"#12345":                          componentColor,
		"red\n":                           componentColor,
		`red"/><script>alert(1)</script>`: componentColor,
		`red",URL="javascript:alert(1)`:   componentColor,
	} {
		c := newComponent("c", "s")
		c.Metadata.Annotations = map[string]string{catalog.AnnotFillColor: value}
		if got := r.fillColor(c); got != want {
			t.Errorf("fillColor with annotation %q = %q, want %q", value, got, want)
		}
	}
}
