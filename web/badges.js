// Badges: small markers the frontend draws on a diagram's nodes, for what the
// drawing itself does not show, such as relationships a view leaves out (see
// NodeBadge in internal/dot). Neither renderer knows about them, so the boxes
// are laid out as if they were not there. A badge sits on the upper right
// corner of its box, like a notification badge: labels are centered, so it
// covers none, and it reaches out of the box where there is room between boxes.
// Where it reaches past the diagram's edge, the SVG is grown to fit it.

const SVG_NS = 'http://www.w3.org/2000/svg';

/** Height of a badge, and its padding around the text, in SVG units (pt). */
export const BADGE_HEIGHT = 12;
const PAD_X = 4;
/** How far the badge's center lies inside the box's upper right corner. */
const INSET = 4;
/** Space kept between a badge and the edge of the diagram. */
const MARGIN = 2;

/**
 * Returns the rectangle of a badge on a box, given the box and the width of the
 * badge's text: centered on a point just inside the box's upper right corner.
 */
export function badgeRect(box, textWidth) {
    const width = textWidth + 2 * PAD_X;
    const cx = box.x + box.width - INSET;
    return { x: cx - width / 2, y: box.y - BADGE_HEIGHT / 2, width, height: BADGE_HEIGHT };
}

/**
 * Returns the viewBox that also covers content, both {x, y, width, height} in
 * the SVG's user units. It grows only on the sides content reaches past, and
 * there by MARGIN more. Content that ends right at the edge, as graphviz's
 * background does, leaves it as it is.
 */
export function grownViewBox(vb, content) {
    const right = vb.x + vb.width;
    const bottom = vb.y + vb.height;
    const cRight = content.x + content.width;
    const cBottom = content.y + content.height;
    const x0 = content.x < vb.x ? content.x - MARGIN : vb.x;
    const y0 = content.y < vb.y ? content.y - MARGIN : vb.y;
    const x1 = cRight > right ? cRight + MARGIN : right;
    const y1 = cBottom > bottom ? cBottom + MARGIN : bottom;
    return { x: x0, y: y0, width: x1 - x0, height: y1 - y0 };
}

// Grows svg to fit what was drawn past its edges. Its width and height keep
// their unit and their scale to the viewBox: graphviz sizes it in points, which
// the browser scales by 4/3.
function fitContent(svg) {
    const vb = svg.viewBox.baseVal;
    if (!vb || vb.width === 0) return;
    const next = grownViewBox(vb, svg.getBBox());
    if (next.width === vb.width && next.height === vb.height) return;
    const resize = (attr, from, to) => {
        const m = svg.getAttribute(attr)?.match(/^([\d.]+)(\D*)$/);
        if (m) {
            svg.setAttribute(attr, `${parseFloat(m[1]) * to / from}${m[2]}`);
        }
    };
    resize('width', vb.width, next.width);
    resize('height', vb.height, next.height);
    svg.setAttribute('viewBox', `${next.x} ${next.y} ${next.width} ${next.height}`);
}

/**
 * Draws the badge of every node in container that the metadata gives one.
 * Safe to call again: a node that has its badge already keeps it.
 */
export function drawBadges(container, nodes) {
    let drawn = false;
    for (const [id, info] of Object.entries(nodes)) {
        if (!info.badge) continue;
        const node = container.querySelector(`[id="${CSS.escape(id)}"]`);
        if (!node || node.querySelector(':scope > .node-badge')) continue;

        // The box before the badge is added, which would otherwise enlarge it.
        const box = node.getBBox();
        const g = document.createElementNS(SVG_NS, 'g');
        g.setAttribute('class', 'node-badge');
        g.id = `badge:${id}`;
        g.dataset.node = id;
        const rect = document.createElementNS(SVG_NS, 'rect');
        const text = document.createElementNS(SVG_NS, 'text');
        text.textContent = info.badge.text;
        g.append(rect, text);
        node.appendChild(g);

        const r = badgeRect(box, text.getComputedTextLength());
        rect.setAttribute('x', r.x);
        rect.setAttribute('y', r.y);
        rect.setAttribute('width', r.width);
        rect.setAttribute('height', r.height);
        rect.setAttribute('rx', r.height / 2);
        text.setAttribute('x', r.x + r.width / 2);
        text.setAttribute('y', r.y + r.height / 2);
        drawn = true;
    }
    const svg = container.querySelector('svg');
    if (drawn && svg) {
        fitContent(svg);
    }
}
