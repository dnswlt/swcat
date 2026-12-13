import { test } from 'node:test';
import assert from 'node:assert/strict';
import { BADGE_HEIGHT, badgeRect, grownViewBox } from './badges.js';

const box = { x: 100, y: 50, width: 120, height: 40 };

test('a badge is centered on the upper right corner of its box', () => {
    const r = badgeRect(box, 20);
    assert.equal(r.y + r.height / 2, box.y);
    assert.equal(r.height, BADGE_HEIGHT);
    const cx = r.x + r.width / 2;
    assert.ok(cx < box.x + box.width && cx > box.x + box.width - 10);
});

test('the viewBox stays as it is when the content fits', () => {
    const vb = { x: 0, y: 0, width: 300, height: 200 };
    assert.deepEqual(grownViewBox(vb, { x: 4, y: 4, width: 290, height: 190 }), vb);
    // Graphviz's background covers the viewBox exactly.
    assert.deepEqual(grownViewBox(vb, { ...vb }), vb);
});

test('the viewBox grows to fit content past its edges, with a margin', () => {
    const vb = { x: 0, y: 0, width: 300, height: 200 };
    // A badge reaching 3 units above the top and 5 past the right edge.
    assert.deepEqual(grownViewBox(vb, { x: 0, y: -3, width: 305, height: 203 }),
        { x: 0, y: -5, width: 307, height: 205 });
});
