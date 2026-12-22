package sysview

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"

	"github.com/dnswlt/swcat/internal/testutil"
)

// neighborDiagram builds a diagram whose neighbors have the given numbers of
// links. Every third link leads to the other side, and every fifth has an
// arrowhead instead of a port.
func neighborDiagram(left, right []int, loose int) *NeighborDiagram {
	d := &NeighborDiagram{Focal: &Node{ID: "component:focal", Labels: []Label{{Text: "focal"}}}}
	links, ports := 0, 0
	port := func() *Port {
		ports++
		return &Port{ID: fmt.Sprintf("svg-port-%d", ports), Ref: "api:x", Label: fmt.Sprint(ports), Fill: "#FCE0BA", Border: "#F7B55E"}
	}
	column := func(name string, counts []int, toFocal bool) []*Neighbor {
		var out []*Neighbor
		for i, count := range counts {
			id := fmt.Sprintf("component:%s-%d", name, i)
			n := &Neighbor{Node: &Node{ID: id, Labels: []Label{{Text: strings.Repeat("n", 5+i%9)}}}}
			for range count {
				l := &Link{ID: fmt.Sprintf("svg-edge-%d", links), ToFocal: toFocal != (links%3 == 2)}
				if links%5 == 4 {
					l.Arrow = true
				} else {
					l.Port = port()
				}
				links++
				if links%7 == 0 {
					n.Node.Summary = "api:x"
				}
				n.Links = append(n.Links, l)
			}
			out = append(out, n)
		}
		return out
	}
	d.Left = column("left", left, true)
	d.Right = column("right", right, false)
	for range loose {
		d.Loose = append(d.Loose, port())
	}
	return d
}

// checkNeighborLayout checks what the layout promises for any input.
func checkNeighborLayout(t *testing.T, d *NeighborDiagram, st Style) {
	t.Helper()
	const eps = 1e-6
	f := d.Focal
	inside := func(what string, g geom) {
		if g.left() < 0 || g.y < 0 || g.right() > d.width || g.bottom() > d.height {
			t.Errorf("%s %+v is outside of the %vx%v drawing", what, g, d.width, d.height)
		}
	}
	inside("focal box", f.geom)

	for name, column := range map[string][]*Neighbor{"left": d.Left, "right": d.Right} {
		bottom := math.Inf(-1)
		var focalYs, neighborYs []float64
		for _, n := range column {
			depth := st.stackDepth(n.Node)
			x := n.Node.x
			if name == "left" {
				x -= depth
			}
			if n.Node.stackRight != (name == "right") {
				t.Errorf("%s column: the stack of %s is on the side of its links", name, n.Node.ID)
			}
			inside(n.Node.ID, geom{x: x, y: n.Node.y, w: n.Node.w + depth, h: n.Node.h + depth})
			if n.Node.y < bottom+st.NeighborVGap-eps {
				t.Errorf("%s column: %s overlaps the box above it", name, n.Node.ID)
			}
			bottom = n.Node.bottom() + depth
			for _, l := range n.Links {
				focalYs = append(focalYs, l.focalY)
				neighborYs = append(neighborYs, l.neighborY)
				if y := l.neighborY; y < n.Node.y+st.PortSize/2 || y > n.Node.bottom()-st.PortSize/2 {
					t.Errorf("%s: link end at y=%v is off its box %+v", l.ID, y, n.Node.geom)
				}
			}
		}
		if name == "left" {
			for _, p := range d.Loose {
				focalYs = append(focalYs, p.y)
			}
		}
		for i, y := range focalYs {
			if y < f.y+st.PortSize/2 || y > f.bottom()-st.PortSize/2 {
				t.Errorf("%s side: port %d at y=%v is off the focal box %+v", name, i, y, f.geom)
			}
		}
		// Both ends in the same order, a pitch apart: that is what rules out
		// crossings, given that all curves have the same shape.
		for _, ys := range [][]float64{focalYs, neighborYs} {
			for i := 1; i < len(ys); i++ {
				if ys[i]-ys[i-1] < st.PortPitch-eps {
					t.Errorf("%s side: ends %d and %d are only %v apart", name, i-1, i, ys[i]-ys[i-1])
				}
			}
		}
	}
	for _, p := range d.ports() {
		inside(p.ID, geom{x: p.x - p.w/2, y: p.y - st.PortSize/2, w: p.w, h: st.PortSize})
	}
}

func TestNeighborLayout(t *testing.T) {
	st := DefaultStyle()
	tests := []struct {
		name        string
		left, right []int
		loose       int
	}{
		{name: "alone"},
		{name: "only loose ports", loose: 12},
		{name: "left only", left: []int{1, 2}},
		{name: "right only", right: []int{1}},
		{name: "sketch", left: []int{1, 2, 1}, right: []int{1, 2, 1}},
		{name: "loose below connected", left: []int{3}, right: []int{1}, loose: 5},
		{name: "many links to one neighbor", left: []int{10}, right: []int{1, 1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := neighborDiagram(tc.left, tc.right, tc.loose)
			LayoutNeighbors(d, st)
			checkNeighborLayout(t, d, st)
		})
	}

	rnd := rand.New(rand.NewSource(1))
	counts := func() []int {
		out := make([]int, rnd.Intn(40))
		for i := range out {
			out[i] = 1 + rnd.Intn(4)
		}
		return out
	}
	for i := range 200 {
		left, right, loose := counts(), counts(), rnd.Intn(6)
		t.Run(fmt.Sprintf("random %d", i), func(t *testing.T) {
			d := neighborDiagram(left, right, loose)
			LayoutNeighbors(d, st)
			checkNeighborLayout(t, d, st)
		})
	}
}

func TestNeighborLayout_SingleLinkIsLevel(t *testing.T) {
	d := neighborDiagram([]int{1}, []int{1}, 0)
	LayoutNeighbors(d, DefaultStyle())
	for _, n := range append(d.Left, d.Right...) {
		if l := n.Links[0]; l.focalY != l.neighborY {
			t.Errorf("%s runs from y=%v to y=%v, want a level line", l.ID, l.neighborY, l.focalY)
		}
	}
}

// A long column makes the focal box grow, so that lines do not get steep.
func TestNeighborLayout_LimitsClimb(t *testing.T) {
	st := DefaultStyle()
	counts := make([]int, 40)
	for i := range counts {
		counts[i] = 1
	}
	d := neighborDiagram(counts, nil, 0)
	LayoutNeighbors(d, st)
	for _, n := range d.Left {
		l := n.Links[0]
		if climb := math.Abs(l.focalY - l.neighborY); climb > st.LinkMaxClimb {
			t.Errorf("%s climbs %v, want at most %v", l.ID, climb, st.LinkMaxClimb)
		}
	}
}

// The port is at the end the link leads to.
func TestNeighborLayout_PortIsAtProvider(t *testing.T) {
	node := func(id string) *Node { return &Node{ID: id, Labels: []Label{{Text: id}}} }
	link := func(toFocal bool) *Link { return &Link{ToFocal: toFocal, Port: &Port{Label: "1"}} }
	in, out := link(true), link(false)
	in2, out2 := link(true), link(false)
	d := &NeighborDiagram{
		Focal: node("focal"),
		Left:  []*Neighbor{{Node: node("left"), Links: []*Link{in, out}}},
		Right: []*Neighbor{{Node: node("right"), Links: []*Link{in2, out2}}},
	}
	LayoutNeighbors(d, DefaultStyle())
	for _, tc := range []struct {
		name string
		link *Link
		x, y float64
	}{
		{"left to focal", in, d.Focal.left(), in.focalY},
		{"focal to left", out, d.Left[0].Node.right(), out.neighborY},
		{"right to focal", in2, d.Focal.right(), in2.focalY},
		{"focal to right", out2, d.Right[0].Node.left(), out2.neighborY},
	} {
		if p := tc.link.Port; p.x != tc.x || p.y != tc.y {
			t.Errorf("%s: port at (%v, %v), want (%v, %v)", tc.name, p.x, p.y, tc.x, tc.y)
		}
	}
}

// The frontend finds elements by id, so ids are unique even though ports of the
// same API repeat.
func TestRenderNeighbors_UniqueIDs(t *testing.T) {
	svg := RenderNeighbors(neighborDiagram([]int{1, 2, 1}, []int{3, 1}, 2), DefaultStyle())
	ids, err := testutil.ExtractSVGIDs(svg)
	if err != nil {
		t.Fatalf("ExtractSVGIDs: %v", err)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Errorf("id %q is used twice", id)
		}
		seen[id] = true
	}
	for _, want := range []string{"component:focal", "component:left-0", "svg-edge-0", "svg-port-1"} {
		if !seen[want] {
			t.Errorf("no element with id %q", want)
		}
	}
}

// Colors can come from the catalog, so they are escaped like any other text.
func TestRender_EscapesColors(t *testing.T) {
	const bad = `red"/><script>`
	d := neighborDiagram([]int{1}, []int{1}, 1)
	d.Focal.Fill, d.Focal.Border = bad, bad
	for _, n := range d.Left {
		n.Node.Fill = bad
		for _, l := range n.Links {
			l.Port.Fill, l.Port.Border = bad, bad
		}
	}
	if svg := string(RenderNeighbors(d, DefaultStyle())); strings.Contains(svg, "<script>") {
		t.Errorf("color is not escaped:\n%s", svg)
	}
	g := diagram([]string{"a"}, []string{"x"}, []string{"a>x"})
	g.Focal.Fill, g.Focal.Border = bad, bad
	if svg := string(Render(g, DefaultStyle())); strings.Contains(svg, "<script>") {
		t.Errorf("color of a group is not escaped:\n%s", svg)
	}
}
