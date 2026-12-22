package sysview

import (
	"bytes"
	"fmt"
	"html"
	"math"
)

// RenderNeighbors lays out the diagram and returns its SVG. It follows the same
// conventions as Render. In addition, ports are groups with class "api-port",
// and they and the links attached to them name their API in data-api, which is
// how the frontend finds everything that belongs to one API.
func RenderNeighbors(d *NeighborDiagram, st Style) []byte {
	LayoutNeighbors(d, st)

	var b bytes.Buffer
	writeSVGStart(&b, d.width, d.height, st)
	r := &renderer{b: &b, st: st}
	// A second outline around the focal box, which tells it apart from the boxes
	// around it whatever colors the catalog gives them.
	f := d.Focal
	fmt.Fprintf(&b, `<rect class="focal-outline" fill="none" stroke="%s" stroke-width="3" x="%s" y="%s" width="%s" height="%s" rx="%s" ry="%s"/>`+"\n",
		st.FocalOutline, num(f.x), num(f.y), num(f.w), num(f.h), num(st.NodeRadius), num(st.NodeRadius))
	r.node(f)
	columns := [][]*Neighbor{d.Left, d.Right}
	for _, column := range columns {
		for _, n := range column {
			r.node(n.Node)
		}
	}
	for i, column := range columns {
		for _, n := range column {
			for _, l := range n.Links {
				// The right column's links lead right, unless they lead back to
				// the focal box.
				r.link(l, (i == 1) != l.ToFocal)
			}
		}
	}
	// Ports go on top of the boxes and lines they sit on.
	for _, p := range d.ports() {
		r.port(p)
	}
	b.WriteString("</g>\n</svg>\n")
	return b.Bytes()
}

// link draws a line between its two ends. rightward says which of them it leads
// to.
func (r *renderer) link(l *Link, rightward bool) {
	attr := ""
	if l.Port != nil {
		attr = fmt.Sprintf(` data-api="%s"`, html.EscapeString(l.Port.Ref))
	}
	fmt.Fprintf(r.b, `<g id="%s" class="edge"%s>`+"\n", html.EscapeString(l.ID), attr)

	// The line stops where an arrowhead begins.
	x1, x2 := l.x1, l.x2
	if l.Arrow && rightward {
		x2 -= r.st.ArrowLength
	} else if l.Arrow {
		x1 += r.st.ArrowLength
	}
	path := r.linkPath(l, x1, x2)
	fmt.Fprintf(r.b, `<path class="edge-hit" fill="none" stroke="none" stroke-width="%s" pointer-events="stroke" d="%s"/>`+"\n",
		num(r.st.LinkHitWidth), path)
	dash := ""
	if l.Dashed {
		dash = ` stroke-dasharray="5,2"` // as graphviz draws style=dashed
	}
	fmt.Fprintf(r.b, `<path fill="none" stroke="%s"%s d="%s"/>`+"\n", r.st.EdgeColor, dash, path)
	if l.Arrow {
		tipX, tipY, dir := l.x1, l.y1, -1.0
		if rightward {
			tipX, tipY, dir = l.x2, l.y2, 1.0
		}
		fmt.Fprintf(r.b, `<polygon fill="%s" stroke="%s" points="%s"/>`+"\n",
			r.st.EdgeColor, r.st.EdgeColor, r.arrow(tipX, tipY, dir))
	}
	r.b.WriteString("</g>\n")
}

// linkPath returns the line from x1 to x2: an S-curve with a level run at either
// end, long enough for a port or an arrowhead. The curve itself spans the same
// stretch of the gutter for every link, whatever is at its ends. That is what
// keeps links from crossing: at any x, all of them have come the same fraction
// of their way.
func (r *renderer) linkPath(l *Link, x1, x2 float64) string {
	if math.Abs(l.y1-l.y2) < 0.5 {
		return fmt.Sprintf("M%s,%s L%s,%s", num(x1), num(l.y1), num(x2), num(l.y1))
	}
	c1, c2 := l.x1+r.st.LinkRun, l.x2-r.st.LinkRun
	mid := (c1 + c2) / 2
	return fmt.Sprintf("M%s,%s L%s,%s C%s,%s %s,%s %s,%s L%s,%s",
		num(x1), num(l.y1), num(c1), num(l.y1),
		num(mid), num(l.y1), num(mid), num(l.y2), num(c2), num(l.y2),
		num(x2), num(l.y2))
}

func (r *renderer) port(p *Port) {
	h := r.st.PortSize
	fmt.Fprintf(r.b, `<g id="%s" class="api-port" data-api="%s"%s>`+"\n",
		html.EscapeString(p.ID), html.EscapeString(p.Ref), toggleAttr(p.Toggle))
	fmt.Fprintf(r.b, `<rect fill="%s" stroke="%s" x="%s" y="%s" width="%s" height="%s" rx="2" ry="2"/>`+"\n",
		html.EscapeString(p.Fill), html.EscapeString(p.Border), num(p.x-p.w/2), num(p.y-h/2), num(p.w), num(h))
	fmt.Fprintf(r.b, `<text text-anchor="middle" x="%s" y="%s" font-size="%s">%s</text>`+"\n",
		num(p.x), num(p.y+r.st.PortFontSize*0.36), num(r.st.PortFontSize), html.EscapeString(p.Label))
	r.b.WriteString("</g>\n")
}
