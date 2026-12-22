import { test } from 'node:test';
import assert from 'node:assert/strict';
import { highlightAPI, parseMetadata, toggleListParam } from './diagram.js';

const page = 'http://localhost/ui/components/c';

test('shift-clicking an API expands it, keeping the others', () => {
    const url = toggleListParam(`${page}?e=api:a`, 'e', 'api:b');
    assert.deepEqual(url.searchParams.getAll('e'), ['api:a', 'api:b']);
});

test('shift-clicking an expanded API collapses it', () => {
    const url = toggleListParam(`${page}?e=api:a&e=api:b`, 'e', 'api:a');
    assert.deepEqual(url.searchParams.getAll('e'), ['api:b']);
});

test('the fragment is dropped: the diagram is replaced in place', () => {
    assert.equal(toggleListParam(`${page}#relationships-svg`, 'e', 'api:a').hash, '');
});

test('shift-clicking an entity in an internal view hides it, keeping other params', () => {
    const system = 'http://localhost/ui/systems/s?view=internal&labels=off';
    const url = toggleListParam(system, 'hide', 'resource:db');
    assert.deepEqual(url.searchParams.getAll('hide'), ['resource:db']);
    assert.equal(url.searchParams.get('labels'), 'off');
    assert.deepEqual(toggleListParam(url.href, 'hide', 'resource:db').searchParams.getAll('hide'), []);
});

test('the providers and the consumers of an API are toggled on their own', () => {
    const url = toggleListParam(`${page}?view=neighbors&expand=api:a`, 'cc', 'api:a');
    assert.deepEqual(url.searchParams.getAll('expand'), ['api:a']);
    assert.deepEqual(url.searchParams.getAll('cc'), ['api:a']);
    assert.deepEqual(toggleListParam(url.href, 'expand', 'api:a').searchParams.getAll('expand'), []);
});

test('a sidecar without ports still has an entry for them', () => {
    assert.deepEqual(parseMetadata('{"nodes":{}}').ports, {});
    assert.equal(parseMetadata('{"ports":{"svg-port-0":{"ref":"api:a"}}}').ports['svg-port-0'].ref, 'api:a');
});

test('hovering a port highlights everything of its API, and only that', () => {
    const element = api => {
        const classes = new Set();
        return {
            dataset: { api },
            classes,
            classList: { toggle: (c, on) => (on ? classes.add(c) : classes.delete(c)) },
        };
    };
    const els = [element('api:a'), element('api:b'), element('api:a')];
    const svg = { querySelectorAll: () => els };
    const highlighted = () => els.map(e => e.classes.has('api-highlight'));

    highlightAPI(svg, 'api:a');
    assert.deepEqual(highlighted(), [true, false, true]);
    highlightAPI(svg, null);
    assert.deepEqual(highlighted(), [false, false, false]);
});
