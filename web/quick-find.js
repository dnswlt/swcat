// Quick-find dialog ("/" shortcut): opens a modal jump-to-entity palette whose
// results are rendered by the server via htmx, and wires up keyboard navigation
// (ArrowUp / ArrowDown / Enter) from the search input across swapped results.
import { claim } from './dom.js';

/**
 * Reports whether a key event target is an editable control where "/" should
 * insert a character rather than open quick-find (including CodeMirror's
 * contenteditable editor).
 */
export function isEditableTarget(target) {
    if (!target) return false;
    if (target.isContentEditable) return true;
    const tag = target.tagName;
    if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
    return typeof target.closest === 'function'
        && Boolean(target.closest('[contenteditable="true"], [contenteditable=""]'));
}

/**
 * Advances the active result index by delta (+1 or -1) within [0, count),
 * wrapping at both ends, or returns -1 when there are no items.
 */
export function nextIndex(current, delta, count) {
    if (count <= 0) return -1;
    if (current < 0) return delta > 0 ? 0 : count - 1;
    return ((current + delta) % count + count) % count;
}

export function initQuickFind() {
    const dialog = document.getElementById('quick-find');
    const input = document.getElementById('quick-find-input');
    const results = document.getElementById('quick-find-results');
    if (!dialog || !input || !results || !claim(dialog, 'quickFindInit')) return;

    let activeIndex = -1;

    const items = () => Array.from(results.querySelectorAll('[data-quick-find-item]'));

    const renderedQuery = () =>
        results.querySelector('[data-quick-find-query]')?.dataset.quickFindQuery ?? '';

    const isStale = () => input.value.trim() !== renderedQuery();

    const setActive = (idx) => {
        const list = items();
        activeIndex = idx >= 0 && idx < list.length ? idx : -1;
        list.forEach((el, i) => {
            const selected = i === activeIndex;
            el.setAttribute('aria-selected', selected ? 'true' : 'false');
            if (selected) el.scrollIntoView?.({ block: 'nearest' });
        });
        const active = activeIndex >= 0 ? list[activeIndex] : null;
        if (active?.id) {
            input.setAttribute('aria-activedescendant', active.id);
        } else {
            input.removeAttribute('aria-activedescendant');
        }
    };

    const setStale = (stale) => {
        // Keep #quick-find-results itself interactive so clicks on inert stale
        // rows land on the results container rather than falling through to the
        // dialog backdrop and closing it.
        for (const child of results.children || []) {
            child.inert = stale;
        }
        results.classList?.toggle('opacity-50', stale);
        if (stale) {
            results.setAttribute('aria-busy', 'true');
            input.setAttribute('aria-expanded', 'false');
            setActive(-1);
        } else {
            results.removeAttribute('aria-busy');
            const list = items();
            input.setAttribute('aria-expanded', list.length > 0 ? 'true' : 'false');
            setActive(list.length > 0 ? 0 : -1);
        }
    };

    const open = () => {
        if (!dialog.open) dialog.showModal();
        input.focus();
        input.select();
    };

    document.addEventListener('keydown', (e) => {
        if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey) return;
        if (dialog.open || isEditableTarget(e.target)) return;
        e.preventDefault();
        open();
    });

    document.addEventListener('click', (e) => {
        if (e.target.closest?.('[data-quick-find-open]')) {
            open();
        }
    });

    dialog.addEventListener('click', (e) => {
        if (e.target === dialog) {
            dialog.close();
            return;
        }
        if (e.target.closest?.('[data-quick-find-item]')) {
            if (isStale()) {
                e.preventDefault();
                return;
            }
            dialog.close();
        }
    });

    input.addEventListener('input', () => {
        setStale(isStale());
    });

    results.addEventListener('htmx:afterSwap', () => {
        setStale(isStale());
    });

    // Scoped to the search input so Tab-focused links (e.g. "Full search" or
    // individual result anchors) keep their native Enter behavior.
    input.addEventListener('keydown', (e) => {
        if (e.key === 'ArrowDown') {
            if (isStale()) return;
            e.preventDefault();
            setActive(nextIndex(activeIndex, 1, items().length));
            return;
        }
        if (e.key === 'ArrowUp') {
            if (isStale()) return;
            e.preventDefault();
            setActive(nextIndex(activeIndex, -1, items().length));
            return;
        }
        if (e.key === 'Enter') {
            const query = input.value.trim();
            if (query === '') {
                e.preventDefault();
                return;
            }
            if (isStale()) {
                // Results are stale during the debounce window: fetch now
                // instead of jumping to an outdated match.
                e.preventDefault();
                if (typeof htmx !== 'undefined') {
                    htmx.trigger(input, 'quickfind-now');
                }
                return;
            }
            const target = items()[activeIndex];
            if (!target?.href) return;
            e.preventDefault();
            dialog.close();
            if (e.metaKey || e.ctrlKey) {
                window.open(target.href, '_blank', 'noopener');
            } else {
                window.location.href = target.href;
            }
        }
    });
}
