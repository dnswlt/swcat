// The rich tooltips of a diagram. Graphviz renders native <title> tooltips,
// which we strip server-side, so these are the only tooltips in play.
//
// There are two of them. The hover tooltip follows the cursor and cannot be
// entered, so it has to stay short: lists in it are cut off. The pinned tooltip
// belongs to a pinned edge; it stays where it was opened, can be scrolled, and
// shows everything, with links.

/** How many list entries the hover tooltip shows before it refers to pinning. */
export const HOVER_ITEMS = 10;

let tooltip = null;
let pinned = null;

function escapeHTML(s) {
    return String(s).replace(/[&<>"']/g, c => ({
        '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
    }[c]));
}

/** Creates the tooltip elements. Does nothing if they already exist. */
export function createTooltip() {
    if (tooltip) return;
    tooltip = document.createElement('div');
    tooltip.id = 'rich-tooltip';
    tooltip.className = 'rich-tooltip';
    document.body.appendChild(tooltip);

    pinned = document.createElement('div');
    pinned.id = 'pinned-tooltip';
    pinned.className = 'rich-tooltip';
    document.body.appendChild(pinned);
}

// Renders key/value pairs as rows of the two-column grid.
function attrRows(attrs) {
    return attrs.map(a => `<dt>${escapeHTML(a.Key)}</dt><dd>${escapeHTML(a.Value)}</dd>`).join('');
}

// Renders an entity as a link if routes has a URL for it, else as text.
function itemHTML(item, routes) {
    const label = escapeHTML(item.label);
    const url = routes?.[item.ref];
    return url ? `<a href="${escapeHTML(url)}">${label}</a>` : label;
}

/**
 * Renders the content of a tooltip for a node, edge or badge, given its
 * metadata entry, or returns '' if the entry has nothing to say. It shows at
 * most limit entities in all, then says how many it left out; routes maps
 * entity refs to URLs, which turns entities into links. pinnable says whether
 * a click shows them all, which is the case for edges and badges, but not for
 * nodes: clicking one opens the entity.
 *
 * Sections of rows share one grid with the attributes, each under a small
 * heading, and list a row's entities on one line: that keeps the keys aligned
 * and the tooltip compact. Sections of entities are lists.
 *
 * Everything below the title goes into .tooltip-body, which is what scrolls in
 * the pinned tooltip: the title stays in place above it without being made
 * sticky, and the scrollbar does not run past it.
 */
export function tooltipContent(info, { limit = Infinity, routes = null, pinnable = true } = {}) {
    const title = info?.title || '';
    const type = info?.type || '';
    const attrs = info?.tooltipAttrs || [];
    const sections = info?.sections || [];
    if (!title && attrs.length === 0 && sections.length === 0) return '';

    const groups = sections.filter(s => s.rows?.length);
    const lists = sections.filter(s => !s.rows?.length);

    let left = limit;
    let hidden = 0;
    // Takes the entities of items that still fit, and counts the others.
    const take = items => {
        const shown = items.slice(0, Math.max(0, left));
        left -= shown.length;
        hidden += items.length - shown.length;
        return shown;
    };

    let header = '';
    if (title) {
        const typeHTML = type ? `<span class="tooltip-type">${escapeHTML(type)}</span>` : '';
        header = `<div class="tooltip-title"><span>${escapeHTML(title)}</span>${typeHTML}</div>`;
    }
    let content = '';
    let grid = attrRows(attrs);
    for (const g of groups) {
        let rows = '';
        for (const row of g.rows) {
            const items = row.items || [];
            const shown = take(items);
            if (shown.length === 0) continue;
            const more = shown.length < items.length ? ', …' : '';
            rows += `<dt>${escapeHTML(row.key)}</dt><dd>${shown.map(it => itemHTML(it, routes)).join(', ')}${more}</dd>`;
        }
        if (rows) grid += `<div class="tooltip-group">${escapeHTML(g.title)}</div>` + rows;
    }
    if (grid) content += `<dl class="tooltip-attrs">${grid}</dl>`;

    for (const section of lists) {
        const items = section.items || [];
        const shown = take(items);
        if (shown.length === 0) continue;

        content += '<div class="tooltip-section">';
        content += `<div class="tooltip-section-title">${escapeHTML(section.title)}` +
            ` <span class="tooltip-count">${items.length}</span></div><ul>`;
        for (const item of shown) {
            content += `<li>${itemHTML(item, routes)}</li>`;
        }
        content += '</ul></div>';
    }
    if (hidden > 0) {
        const hint = pinnable ? ' · click to show all' : '';
        content += `<div class="tooltip-more">+${hidden} more${hint}</div>`;
    }
    return content ? `${header}<div class="tooltip-body">${content}</div>` : header;
}

/**
 * Shows the hover tooltip for a node, edge or badge, given its metadata entry.
 * An entry with nothing to say shows nothing. pinnable is as for
 * tooltipContent.
 */
export function showTooltip(info, event, { pinnable = true } = {}) {
    const content = tooltipContent(info, { limit: HOVER_ITEMS, pinnable });
    if (!content) return;
    tooltip.innerHTML = content;
    tooltip.style.display = 'flex';
    updateTooltipPosition(event);
}

export function hideTooltip() {
    if (tooltip) tooltip.style.display = 'none';
}

export function tooltipVisible() {
    return tooltip?.style.display === 'flex';
}

/**
 * Opens the pinned tooltip at the position of event, with the complete content
 * of info and links resolved through routes. Returns whether there was
 * anything to show. It closes along with the pin: a click anywhere outside it,
 * or Escape (see diagram.js).
 */
export function showPinnedTooltip(info, event, routes) {
    const content = tooltipContent(info, { routes });
    if (!content) {
        hidePinnedTooltip();
        return false;
    }
    pinned.innerHTML = content; // a new body, scrolled to the top
    pinned.style.display = 'flex';
    placeNextToCursor(pinned, event);
    return true;
}

export function hidePinnedTooltip() {
    if (pinned) pinned.style.display = 'none';
}

/** Reports whether target is inside the pinned tooltip. */
export function inPinnedTooltip(target) {
    return !!pinned?.contains(target);
}

/** Keeps the hover tooltip next to the cursor. */
export function updateTooltipPosition(event) {
    placeNextToCursor(tooltip, event);
}

/**
 * Places el next to the cursor, flipping it to the other side when it would
 * otherwise run past the edge of the viewport.
 */
function placeNextToCursor(el, event) {
    const offset = 15;
    const margin = 8; // keep this much gap from the viewport edge
    const rect = el.getBoundingClientRect();

    // Horizontal: place to the right of the cursor, but flip to the left if it
    // would overflow the visible right edge of the viewport.
    let left = event.pageX + offset;
    if (event.clientX + offset + rect.width > window.innerWidth - margin) {
        left = event.pageX - offset - rect.width;
    }
    // Clamp so we never push past the left edge either.
    left = Math.max(window.scrollX + margin, left);

    // Vertical: same flip logic against the bottom edge.
    let top = event.pageY + offset;
    if (event.clientY + offset + rect.height > window.innerHeight - margin) {
        top = event.pageY - offset - rect.height;
    }
    top = Math.max(window.scrollY + margin, top);

    el.style.left = left + 'px';
    el.style.top = top + 'px';
}
