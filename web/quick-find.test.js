import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isEditableTarget, nextIndex, initQuickFind } from './quick-find.js';

test('isEditableTarget detects inputs, textareas, selects, and contenteditable', () => {
    assert.equal(isEditableTarget(null), false);
    assert.equal(isEditableTarget({ tagName: 'BODY' }), false);
    assert.equal(isEditableTarget({ tagName: 'A' }), false);
    assert.equal(isEditableTarget({ tagName: 'INPUT' }), true);
    assert.equal(isEditableTarget({ tagName: 'TEXTAREA' }), true);
    assert.equal(isEditableTarget({ tagName: 'SELECT' }), true);
    assert.equal(isEditableTarget({ tagName: 'DIV', isContentEditable: true }), true);
    assert.equal(
        isEditableTarget({ tagName: 'SPAN', closest: (sel) => (sel.includes('contenteditable') ? {} : null) }),
        true,
    );
});

test('nextIndex wraps across results and handles empty lists', () => {
    assert.equal(nextIndex(-1, 1, 0), -1);
    assert.equal(nextIndex(-1, 1, 3), 0);
    assert.equal(nextIndex(-1, -1, 3), 2);
    assert.equal(nextIndex(0, 1, 3), 1);
    assert.equal(nextIndex(2, 1, 3), 0);
    assert.equal(nextIndex(0, -1, 3), 2);
});

function makeEmitter() {
    const listeners = {};
    return {
        addEventListener(type, fn) {
            (listeners[type] ||= []).push(fn);
        },
        dispatch(type, event = {}) {
            for (const fn of listeners[type] || []) fn(event);
        },
    };
}

function makeClassList() {
    const set = new Set();
    return {
        toggle(cls, force) {
            if (force) set.add(cls);
            else set.delete(cls);
        },
        contains: (cls) => set.has(cls),
    };
}

function setupQuickFindDOM(renderedItems = [], renderedQuery = '') {
    const docEmitter = makeEmitter();
    const dialogEmitter = makeEmitter();
    const inputEmitter = makeEmitter();
    const resultsEmitter = makeEmitter();

    let focused = false;
    let selected = false;
    let navigatedTo = null;
    let openedNewTab = null;
    const triggered = [];

    const itemEls = renderedItems.map((href, i) => {
        const attrs = { 'aria-selected': 'false' };
        return {
            id: `quick-find-option-${i}`,
            href,
            attrs,
            setAttribute(k, v) { attrs[k] = v; },
            scrollIntoView() { },
        };
    });

    const inputAttrs = { 'aria-expanded': 'false' };
    const resultsAttrs = {};
    const resultsClasses = makeClassList();

    const dialog = {
        ...dialogEmitter,
        dataset: {},
        open: false,
        showModal() { this.open = true; },
        close() { this.open = false; },
    };
    const input = {
        ...inputEmitter,
        value: renderedQuery,
        attrs: inputAttrs,
        focus() { focused = true; },
        select() { selected = true; },
        setAttribute(k, v) { inputAttrs[k] = v; },
        removeAttribute(k) { delete inputAttrs[k]; },
    };
    const contentEl = {
        inert: false,
        dataset: {
            get quickFindQuery() { return renderedQuery; },
        },
    };
    const results = {
        ...resultsEmitter,
        inert: false,
        children: [contentEl],
        attrs: resultsAttrs,
        classList: resultsClasses,
        setAttribute(k, v) { resultsAttrs[k] = v; },
        removeAttribute(k) { delete resultsAttrs[k]; },
        querySelectorAll: () => itemEls,
        querySelector: () => contentEl,
    };

    globalThis.document = {
        ...docEmitter,
        getElementById(id) {
            if (id === 'quick-find') return dialog;
            if (id === 'quick-find-input') return input;
            if (id === 'quick-find-results') return results;
            return null;
        },
    };
    globalThis.window = {
        location: {
            get href() { return navigatedTo; },
            set href(v) { navigatedTo = v; },
        },
        open(url) { openedNewTab = url; },
    };
    globalThis.htmx = {
        trigger(el, ev) { triggered.push({ el, ev }); },
    };

    initQuickFind();

    return {
        dialog, input, results, contentEl, itemEls,
        state: () => ({ focused, selected, navigatedTo, openedNewTab, triggered }),
        setRenderedQuery(q) { renderedQuery = q; },
    };
}

test('pressing / outside inputs opens quick-find and focuses input', () => {
    const env = setupQuickFindDOM();
    let prevented = false;
    globalThis.document.dispatch('keydown', {
        key: '/',
        target: { tagName: 'BODY' },
        preventDefault() { prevented = true; },
    });
    assert.equal(prevented, true);
    assert.equal(env.dialog.open, true);
    assert.equal(env.state().focused, true);
    assert.equal(env.state().selected, true);
});

test('pressing / inside an input does not hijack the keystroke', () => {
    const env = setupQuickFindDOM();
    let prevented = false;
    globalThis.document.dispatch('keydown', {
        key: '/',
        target: { tagName: 'INPUT' },
        preventDefault() { prevented = true; },
    });
    assert.equal(prevented, false);
    assert.equal(env.dialog.open, false);
});

test('afterSwap highlights first item, updates aria-activedescendant, and Enter navigates', () => {
    const env = setupQuickFindDOM(['/ui/domains/payments', '/ui/systems/pay'], 'pay');
    env.dialog.showModal();
    env.results.dispatch('htmx:afterSwap');
    assert.equal(env.itemEls[0].attrs['aria-selected'], 'true');
    assert.equal(env.itemEls[1].attrs['aria-selected'], 'false');
    assert.equal(env.input.attrs['aria-activedescendant'], 'quick-find-option-0');
    assert.equal(env.input.attrs['aria-expanded'], 'true');

    env.input.dispatch('keydown', { key: 'ArrowDown', preventDefault() { } });
    assert.equal(env.itemEls[0].attrs['aria-selected'], 'false');
    assert.equal(env.itemEls[1].attrs['aria-selected'], 'true');
    assert.equal(env.input.attrs['aria-activedescendant'], 'quick-find-option-1');

    env.input.dispatch('keydown', { key: 'Enter', preventDefault() { } });
    assert.equal(env.dialog.open, false);
    assert.equal(env.state().navigatedTo, '/ui/systems/pay');
});

test('Enter on dialog outside input (e.g. Tab-focused link) is not intercepted', () => {
    const env = setupQuickFindDOM(['/ui/domains/payments'], 'pay');
    env.dialog.showModal();
    env.results.dispatch('htmx:afterSwap');

    let prevented = false;
    env.dialog.dispatch('keydown', { key: 'Enter', preventDefault() { prevented = true; } });
    assert.equal(prevented, false);
    assert.equal(env.state().navigatedTo, null);
    assert.equal(env.dialog.open, true);
});

test('stale results inert inner content, keep container interactive, and Enter refetches', () => {
    const env = setupQuickFindDOM(['/ui/domains/payments'], 'pay');
    env.dialog.showModal();
    env.results.dispatch('htmx:afterSwap');

    env.input.value = 'paypal';
    env.input.dispatch('input');
    assert.equal(env.results.inert, false);
    assert.equal(env.contentEl.inert, true);
    assert.equal(env.results.attrs['aria-busy'], 'true');
    assert.equal(env.results.classList.contains('opacity-50'), true);
    assert.equal(env.results.classList.contains('pointer-events-none'), false);
    assert.equal(env.itemEls[0].attrs['aria-selected'], 'false');
    assert.equal(env.input.attrs['aria-activedescendant'], undefined);
    assert.equal(env.input.attrs['aria-expanded'], 'false');

    // In the browser, clicking an inert child lands on #quick-find-results,
    // which must not trigger the backdrop handler or dismiss the dialog.
    env.dialog.dispatch('click', { target: env.results });
    assert.equal(env.dialog.open, true);

    // Pressing Enter triggers immediate search instead of navigating.
    env.input.dispatch('keydown', { key: 'Enter', preventDefault() { } });
    assert.equal(env.state().navigatedTo, null);
    assert.equal(env.state().triggered.length, 1);
    assert.equal(env.state().triggered[0].ev, 'quickfind-now');

    // Once matching results swap in, stale state clears and item 0 is active again.
    env.setRenderedQuery('paypal');
    env.results.dispatch('htmx:afterSwap');
    assert.equal(env.contentEl.inert, false);
    assert.equal(env.results.attrs['aria-busy'], undefined);
    assert.equal(env.results.classList.contains('opacity-50'), false);
    assert.equal(env.input.attrs['aria-activedescendant'], 'quick-find-option-0');
    assert.equal(env.input.attrs['aria-expanded'], 'true');
});
