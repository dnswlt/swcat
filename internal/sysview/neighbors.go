package sysview

import (
	"math"

	"github.com/dnswlt/swcat/internal/font"
)

// NeighborDiagram is a single entity in the middle and the entities directly
// connected to it in a column on either side: a component's neighbors.
//
// Its shape rules out crossings. The links of a neighbor are drawn next to each
// other, the ports of the focal box follow the order of the neighbors, and all
// curves of a gutter have the same shape. So the caller's order is the drawn
// order, and there is nothing to route.
type NeighborDiagram struct {
	Focal *Node
	// Left and Right are the columns, from top to bottom.
	Left, Right []*Neighbor
	// Loose are ports of the focal box that nothing connects to. They sit below
	// the others on its left side.
	Loose []*Port

	width, height float64
}

// Neighbor is a box next to the focal one, with the links between the two from
// top to bottom.
type Neighbor struct {
	Node  *Node
	Links []*Link
}

// Link is a line between the focal box and a neighbor.
type Link struct {
	// ID becomes the SVG element id and the key of the link's metadata entry.
	ID string
	// ToFocal says that the link leads to the focal box: that is the end which
	// carries the port or the arrowhead. Otherwise it leads to the neighbor.
	ToFocal bool
	// Port is what the link attaches to at the end it leads to. A link without
	// one ends at the box itself.
	Port *Port
	// Arrow draws an arrowhead at the end the link leads to.
	Arrow bool
	// Dashed draws a dashed line, as graphviz views do for a dependsOn.
	Dashed bool

	focalY, neighborY float64
	// x1 is the end at the left box, x2 the one at the right box.
	x1, y1, x2, y2 float64
}

// Port is a small square on the border of a box, standing for an API. The same
// API can have any number of ports in a diagram, one per link, which share
// everything but their ID.
type Port struct {
	// ID becomes the SVG element id and the key of the port's metadata entry.
	ID string
	// Ref is the entity ref of the API.
	Ref    string
	Label  string
	Fill   string
	Border string
	// Toggle is as for Node.
	Toggle string

	x, y float64 // the center
	w    float64
}

// neighborSide is one column and the gutter between it and the focal box.
type neighborSide struct {
	neighbors []*Neighbor
	loose     []*Port
}

// links returns the links of the side from top to bottom.
func (s neighborSide) links() []*Link {
	var out []*Link
	for _, n := range s.neighbors {
		out = append(out, n.Links...)
	}
	return out
}

// LayoutNeighbors computes positions and sizes for everything in d.
func LayoutNeighbors(d *NeighborDiagram, st Style) {
	left := neighborSide{neighbors: d.Left, loose: d.Loose}
	right := neighborSide{neighbors: d.Right}

	portW := measurePorts(d, st)
	leftW, rightW := measureNeighborBoxes(d, portW, st)

	// Both columns are centered on y = 0, and the focal box with them.
	extent := max(stackColumn(d.Left, st), stackColumn(d.Right, st))

	// The focal box is as tall as its label and its ports need. It grows beyond
	// that only where a line would otherwise have to climb too far: a bundle of
	// steep lines cannot be followed.
	h := max(d.Focal.h, portsHeight(len(left.links())+len(left.loose), st),
		portsHeight(len(right.links()), st), extent-2*st.LinkMaxClimb)
	d.Focal.h = h
	d.Focal.y = -h / 2
	placeFocalPorts(d.Focal, left, st)
	placeFocalPorts(d.Focal, right, st)

	// Left to right. A column without neighbors takes no space. The outermost
	// ports reach out of their box by half their width, and stacks by their depth.
	x := st.Margin + portW/2
	for _, n := range d.Left {
		x = max(x, st.Margin+st.stackDepth(n.Node))
	}
	place := func(column []*Neighbor, dx float64) {
		for _, n := range column {
			n.Node.x = dx
		}
	}
	if len(d.Left) > 0 {
		place(d.Left, x)
		x += leftW + st.LinkGutter
	}
	d.Focal.x = x
	x += d.Focal.w
	if len(d.Right) > 0 {
		x += st.LinkGutter
		place(d.Right, x)
		x += rightW
	}
	rightReach := portW / 2
	for _, n := range d.Right {
		n.Node.stackRight = true // away from the links, which are on the left
		rightReach = max(rightReach, st.stackDepth(n.Node))
	}
	d.width = x + rightReach + st.Margin

	// Shift everything down so that the drawing starts at the margin.
	top := math.Max(extent, h) / 2
	d.height = 2*top + 2*st.Margin
	d.translateY(top + st.Margin)
	d.placeEnds()
}

// measurePorts sets the width of all ports to that of the widest one, which it
// returns: ports are easier to scan when they are the same size.
func measurePorts(d *NeighborDiagram, st Style) float64 {
	ports := d.ports()
	w := st.PortSize
	for _, p := range ports {
		w = max(w, font.TextWidth(p.Label, st.PortFontSize)+st.PortPadX*2)
	}
	for _, p := range ports {
		p.w = w
	}
	return w
}

// measureNeighborBoxes sets the size of all boxes, and returns the widths of the
// two columns. The boxes of a column are equally wide, but the columns are not:
// one long name should not widen the diagram twice.
func measureNeighborBoxes(d *NeighborDiagram, portW float64, st Style) (leftW, rightW float64) {
	size := func(n *Node) {
		n.w, n.h = 0, 0
		for _, l := range n.Labels {
			n.w = max(n.w, font.TextWidth(l.Text, st.fontSize(l)))
			n.h += st.lineHeight(l)
		}
		// Ports cover half their width of the box, on either side.
		n.w = max(n.w+2*st.NodePadX+portW, st.NodeMinWidth)
		n.h = max(n.h+2*st.NodePadY, st.NodeMinHeight)
	}
	size(d.Focal)
	column := func(neighbors []*Neighbor) float64 {
		w := 0.0
		for _, n := range neighbors {
			size(n.Node)
			n.Node.h = max(n.Node.h, portsHeight(len(n.Links), st))
			w = max(w, n.Node.w)
		}
		for _, n := range neighbors {
			n.Node.w = w
		}
		return w
	}
	return column(d.Left), column(d.Right)
}

// portsHeight is the height of a box that has room for n ports on one side.
func portsHeight(n int, st Style) float64 {
	if n == 0 {
		return 0
	}
	return float64(n-1)*st.PortPitch + st.PortSize + 2*st.PortMargin
}

// stackColumn places the boxes of a column below each other, centered on y = 0,
// and spreads each box's links evenly around its middle. It returns the height
// of the column.
func stackColumn(column []*Neighbor, st Style) float64 {
	height := 0.0
	for i, n := range column {
		if i > 0 {
			height += st.NeighborVGap
		}
		height += n.Node.h + st.stackDepth(n.Node)
	}
	y := -height / 2
	for _, n := range column {
		n.Node.y = y
		first := n.Node.centerY() - float64(len(n.Links)-1)*st.PortPitch/2
		for i, l := range n.Links {
			l.neighborY = first + float64(i)*st.PortPitch
		}
		y += n.Node.h + st.stackDepth(n.Node) + st.NeighborVGap
	}
	return height
}

// placeFocalPorts puts the focal end of every link of a side level with its
// other end, as far as the box reaches and the ports stay a pitch apart.
func placeFocalPorts(focal *Node, side neighborSide, st Style) {
	links := side.links()
	var want, weight []float64
	for _, l := range links {
		want = append(want, l.neighborY)
		weight = append(weight, 1)
	}
	for range side.loose {
		// Loose ports go last, and give way to those that are connected.
		y := focal.centerY()
		if len(want) > 0 {
			y = want[len(want)-1] + st.PortPitch
		}
		want = append(want, y)
		weight = append(weight, 0)
	}
	inset := st.PortSize/2 + st.PortMargin
	ys := separate(want, weight, evenGaps(len(want), st.PortPitch), focal.y+inset, focal.bottom()-inset)
	for i, l := range links {
		l.focalY = ys[i]
	}
	for i, p := range side.loose {
		p.y = ys[len(links)+i]
	}
}

func (d *NeighborDiagram) translateY(dy float64) {
	d.Focal.y += dy
	for _, p := range d.Loose {
		p.y += dy
	}
	for _, column := range [][]*Neighbor{d.Left, d.Right} {
		for _, n := range column {
			n.Node.y += dy
			for _, l := range n.Links {
				l.focalY += dy
				l.neighborY += dy
			}
		}
	}
}

// placeEnds derives the end points of links and the centers of ports from the
// placed boxes.
func (d *NeighborDiagram) placeEnds() {
	for _, p := range d.Loose {
		p.x = d.Focal.left()
	}
	for _, n := range d.Left {
		for _, l := range n.Links {
			l.x1, l.y1 = n.Node.right(), l.neighborY
			l.x2, l.y2 = d.Focal.left(), l.focalY
			l.placePort(l.ToFocal)
		}
	}
	for _, n := range d.Right {
		for _, l := range n.Links {
			l.x1, l.y1 = d.Focal.right(), l.focalY
			l.x2, l.y2 = n.Node.left(), l.neighborY
			l.placePort(!l.ToFocal)
		}
	}
}

// placePort puts the link's port on its right or left end.
func (l *Link) placePort(atRight bool) {
	if l.Port == nil {
		return
	}
	l.Port.x, l.Port.y = l.x1, l.y1
	if atRight {
		l.Port.x, l.Port.y = l.x2, l.y2
	}
}

// ports returns all ports of the diagram.
func (d *NeighborDiagram) ports() []*Port {
	var out []*Port
	for _, column := range [][]*Neighbor{d.Left, d.Right} {
		for _, n := range column {
			for _, l := range n.Links {
				if l.Port != nil {
					out = append(out, l.Port)
				}
			}
		}
	}
	return append(out, d.Loose...)
}
