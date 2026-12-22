// The SVG diagram embedded in entity pages and the graph page: its metadata
// sidecar, clickable nodes and API ports, hoverable and pinnable edges, and the
// badges drawn on nodes (badges.js), whose tooltips pin like an edge's.
//
// The SVG itself comes from the server, either from graphviz or from the
// built-in layout engine. Both label their elements the same way — nodes carry
// the entity ref as their id and a "clickable-node" class, edges are grouped in
// "svg-edge-N" — which is what lets this work against either of them.
import { drawBadges } from './badges.js';
import { claim } from './dom.js';
import {
    createTooltip, hidePinnedTooltip, hideTooltip, inPinnedTooltip, showPinnedTooltip, showTooltip,
    tooltipVisible, updateTooltipPosition,
} from './tooltip.js';

/** Metadata for the elements of the current diagram, keyed by element id. */
let meta = emptyMeta();

function emptyMeta() {
    return { nodes: {}, edges: {}, clusters: {}, ports: {}, summaries: {}, routes: { entities: {} } };
}

/**
 * Reads the JSON sidecar that ships with the SVG. Missing parts are filled in,
 * so callers can look entries up without guarding every level.
 */
export function parseMetadata(text) {
    const raw = JSON.parse(text || '{}');
    return {
        nodes: raw.nodes || {},
        edges: raw.edges || {},
        clusters: raw.clusters || {},
        ports: raw.ports || {},
        summaries: raw.summaries || {},
        routes: { entities: raw.routes?.entities || {} },
    };
}

function loadMetadata() {
    const el = document.getElementById('relationships-svg-meta');
    if (!el) {
        meta = emptyMeta();
        return;
    }
    try {
        meta = parseMetadata(el.textContent);
    } catch (e) {
        console.error('Failed to parse relationships metadata JSON:', e);
        meta = emptyMeta();
    }
}

// Searches for entities related to the given entity reference. Only works on
// the graph page, where the search input drives the diagram.
function searchRelatedEntities(entityRef) {
    if (document.body.dataset.page !== 'graph') return;

    const searchInput = document.querySelector('input[name="q"]');
    if (!searchInput) {
        console.error('Search input not found');
        return;
    }
    searchInput.value = `rel='${entityRef}'`;
    const form = searchInput.closest('form');
    if (form) {
        htmx.trigger(form, 'submit');
    }
}

/**
 * Returns the URL with entityRef added to its `key` list, or removed if it is
 * there already: the APIs a component page expands (e=) or collapses, or the
 * entities an internal view hides (hide=).
 */
export function toggleListParam(href, key, entityRef) {
    const url = new URL(href);
    const already = url.searchParams.getAll(key);
    url.searchParams.delete(key);
    const next = already.includes(entityRef)
        ? already.filter(e => e !== entityRef)
        : already.concat(entityRef);
    next.forEach(e => url.searchParams.append(key, e));
    url.hash = '';
    return url;
}

// Adds entityRef to, or removes it from, the `key` list of the URL. Only the
// diagram is replaced; the URL is pushed (hx-push-url on #svg-wrapper, which the
// request inherits through node), so it stays the single source of truth.
function toggleInDiagram(node, key, entityRef) {
    const url = toggleListParam(window.location.href, key, entityRef);
    if (!document.getElementById('svg-wrapper')) {
        window.location.href = url.toString();
        return;
    }
    htmx.ajax('GET', url.pathname + url.search, {
        source: node, target: '#svg-wrapper', swap: 'outerHTML',
    });
}

// Handles clicks on diagram nodes: a plain click navigates. Shift-click does
// what the diagram's data-shift-click names (hiding the entity in an internal
// view, or "none", which makes it a plain click), or else expands an API on a
// component page, or searches for related entities on the graph page.
function onClickNode(node, shiftKey) {
    const id = node.id;
    if (!id) return;

    const shiftAction = node.closest('[data-shift-click]')?.dataset.shiftClick;
    if (shiftKey && shiftAction !== 'none') {
        if (shiftAction === 'hide') {
            toggleInDiagram(node, 'hide', id);
            return;
        }
        if (document.body.dataset.page === 'component' && id.startsWith('api:')) {
            toggleInDiagram(node, 'e', id);
            return;
        }
        searchRelatedEntities(id);
        return;
    }

    openEntity(id);
}

function openEntity(ref) {
    const url = meta.routes.entities[ref];
    if (!url) {
        console.warn('No route defined for entity:', ref);
        return;
    }
    window.location.href = url;
}

/**
 * Highlights all ports of an API in the given diagram, and the lines attached
 * to them, or none if ref is null. An API has a port per line, so this is what
 * shows them as one.
 */
export function highlightAPI(svg, ref) {
    svg.querySelectorAll('[data-api]').forEach(el => {
        el.classList.toggle('api-highlight', el.dataset.api === ref);
    });
}

// Id of the edge or badge kept highlighted by a click, or null if none is
// pinned. The highlight itself is the .pinned CSS class; this only records which
// element carries it, so it can be taken off again. A pinned element also keeps
// its tooltip open, in full: the hover tooltip has to cut long lists short.
let pinnedId = null;

function clearPinned() {
    hidePinnedTooltip();
    if (!pinnedId) return;
    document.getElementById(pinnedId)?.classList.remove('pinned');
    pinnedId = null;
}

// Pins the given edge or badge, whose tooltip info is given, or unpins it if it
// was already pinned. Only one element is pinned at a time. event is the
// click, where the pinned tooltip opens.
function togglePinned(el, info, event) {
    const wasPinned = el.id === pinnedId;
    clearPinned();
    if (!wasPinned && el.id) {
        el.classList.add('pinned');
        pinnedId = el.id;
        hideTooltip();
        showPinnedTooltip(info, event, meta.routes.entities);
    }
}

// The tooltip info of a badge, which belongs to the node it sits on.
function badgeInfo(badge) {
    return meta.nodes[badge.dataset.node]?.badge;
}

// Registers the document-level ways of dropping a pinned edge: clicking outside
// the diagram, or pressing Escape. Clicks inside it are handled by the
// container's own listeners, which are replaced along with the diagram.
function initEdgePinning() {
    if (!claim(document.body, 'edgePinningInit')) return;
    document.addEventListener('click', (event) => {
        if (!event.target.closest('#relationships-svg') && !inPinnedTooltip(event.target)) {
            clearPinned();
        }
    });
    document.addEventListener('keydown', (event) => {
        if (event.key === 'Escape') {
            clearPinned();
        }
    });
}

// Adds the click and hover listeners to the diagram's container. Safe to call
// again after an htmx swap: a container that already carries them is skipped.
function addDiagramListeners() {
    const svg = document.querySelector('#relationships-svg');
    if (!svg || !claim(svg, 'svgListeners')) return;

    svg.addEventListener('click', e => {
        // Shift-clicking an API in a neighbors view expands or collapses it. The
        // server says which param that takes, and names the API unless the
        // element is the API itself.
        const toggle = e.shiftKey && e.target.closest('[data-toggle]');
        if (toggle) {
            toggleInDiagram(toggle, toggle.dataset.toggle, toggle.dataset.api || toggle.id);
            return;
        }
        // A badge sits on its node, but says something of its own: clicking it
        // pins its tooltip rather than opening the entity.
        const badge = e.target.closest('.node-badge');
        if (badge) {
            togglePinned(badge, badgeInfo(badge), e);
            return;
        }
        // A box that stands for several entities has none to open: its pinned
        // tooltip links to all of them.
        const summary = e.target.closest('.summary-node');
        if (summary) {
            togglePinned(summary, meta.summaries[summary.id], e);
            return;
        }
        const port = e.target.closest('.api-port');
        if (port) {
            openEntity(port.dataset.api);
            return;
        }
        const node = e.target.closest('.clickable-node');
        if (node) {
            onClickNode(node, e.shiftKey);
            return;
        }
        const edge = e.target.closest('g.edge');
        if (edge) {
            togglePinned(edge, meta.edges[edge.id], e);
            return;
        }
        // A click on the diagram background drops the pin.
        clearPinned();
    });

    svg.addEventListener('mouseover', (event) => {
        const badge = event.target.closest('.node-badge');
        if (badge) {
            if (badge.id !== pinnedId) {
                showTooltip(badgeInfo(badge), event);
            }
            return;
        }
        const summary = event.target.closest('.summary-node');
        if (summary) {
            if (summary.id !== pinnedId) {
                showTooltip(meta.summaries[summary.id], event);
            }
            return;
        }
        const port = event.target.closest('.api-port');
        if (port) {
            highlightAPI(svg, port.dataset.api);
            // As for nodes, a click opens the entity.
            showTooltip(meta.ports[port.id], event, { pinnable: false });
            return;
        }
        // Anywhere on the edge: an external view draws no edge labels, so
        // hovering the line is how an edge is read.
        const edge = event.target.closest('g.edge');
        if (edge) {
            // A pinned edge already shows its tooltip, in full.
            if (edge.id !== pinnedId) {
                showTooltip(meta.edges[edge.id], event);
            }
            return;
        }
        const node = event.target.closest('.clickable-node');
        if (node) {
            // Clicking a node opens the entity, so its list cannot be pinned.
            showTooltip(meta.nodes[node.id], event, { pinnable: false });
        }
    });

    svg.addEventListener('mouseout', (event) => {
        if (event.target.closest('.api-port')) {
            highlightAPI(svg, null);
            hideTooltip();
            return;
        }
        if (event.target.closest('g.edge, .clickable-node, .summary-node')) {
            hideTooltip();
        }
    });

    svg.addEventListener('mousemove', (event) => {
        if (tooltipVisible()) {
            updateTooltipPosition(event);
        }
    });
}

/**
 * Wires up the diagram on this page. Idempotent, and called again whenever an
 * htmx swap replaces the diagram — including the first one on the graph page,
 * which starts out without a diagram at all.
 */
export function initDiagram() {
    createTooltip();
    loadMetadata();
    const container = document.querySelector('#relationships-svg');
    if (container) {
        drawBadges(container, meta.nodes);
    }
    addDiagramListeners();
    initEdgePinning();
}

/**
 * Forgets what belonged to the replaced diagram: the pinned edge or badge, and
 * the tooltips of elements that are gone after a swap.
 */
export function resetPinnedEdge() {
    hideTooltip();
    hidePinnedTooltip();
    pinnedId = null;
}
