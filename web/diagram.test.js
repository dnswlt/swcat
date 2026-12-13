import { test } from 'node:test';
import assert from 'node:assert/strict';
import { toggleListParam } from './diagram.js';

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
