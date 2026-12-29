// The race order of the website's live map (static/js/specii-watch-order.js):  node watch-order.mjs
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";

(0, eval)(readFileSync(new URL("../internal/web/static/js/specii-watch-order.js", import.meta.url), "utf8"));
const { makeLine, along, lapsAt, raced, order, gap } = globalThis.WatchOrder;

const radius = 1000 / (2 * Math.PI);
const place = d => [radius * Math.cos(d / radius), radius * Math.sin(d / radius)];
const oval = makeLine(Array.from({ length: 100 }, (_, i) => place(i * 10)));
const near = (got, want, off = 3) => assert(Math.abs(got - want) < off, `${got}, wanted ${want}`);

near(oval.length, 1000);
for (const d of [0, 3, 250, 777, 996]) near(along(oval, ...place(d)), d);
// A track that crosses itself: the answer near where the car was.
const eight = makeLine(Array.from({ length: 200 }, (_, i) => {
    const a = i / 200 * 2 * Math.PI;
    return [300 * Math.sin(a), 150 * Math.sin(2 * a)];
}));
near(along(eight, 0, 0, 20), 0, 8);
near(along(eight, 0, 0, eight.length / 2 - 20), eight.length / 2, 8);

const note = (laps, base = 0, more = {}) => ({ laps, counter: laps + 1, base, last: -1, best: -1, finish: -1, ...more });
// The grid stands behind the line.
near(raced(oval, 980, { ...note(0), counter: 0 }, 0), -20);
near(raced(oval, 5, note(0), 2000, -5), 5);
// The word of a crossing comes before the picture's, and after it.
near(raced(oval, 990, note(2), 50000, 1985), 1990);
near(raced(oval, 10, note(1), 50000, 1995), 2010);
// The same for one who has only just begun to watch, and when the place before was wrong.
for (const before of [undefined, 1010]) near(raced(oval, 10, note(1, 30000, { last: 30000 }), 60500, before), 2010);
near(raced(oval, 990, note(2, 60000, { last: 30000 }), 60200), 1990);
near(raced(oval, 10, note(2, 60000, { last: 30000 }), 60500), 2010);
near(raced(oval, 990, note(1, 30000, { last: 30000 }), 59800), 1990);
near(raced(oval, 500, note(3), 50000, 1400), 3500);

assert.equal(lapsAt(note(2, 60000, { last: 30000 }), 59000).laps, 1);
assert.equal(lapsAt(note(2, 60000, { last: 30000 }), 61000).laps, 2);
assert.equal(lapsAt(note(3, 60000, { finished: true, finish: 90000 }), 89000).finished, false);

const ids = cars => order(cars).map(c => c.id).join("");
assert.equal(ids([
    { id: "a", grid: 0, note: note(1), raced: 1200 }, { id: "b", grid: 1, note: note(1), raced: 1300 },
    { id: "c", grid: 2, note: note(1, 0, { retired: true }) }, { id: "d", grid: 3, note: note(3, 0, { finished: true, finish: 99000 }) },
    { id: "e", grid: 4, note: note(3, 0, { finished: true, finish: 98000 }) },
]), "edbac");
// No line yet: the grid, then the last crossing.
assert.equal(ids([{ id: "a", grid: 1, note: note(0) }, { id: "b", grid: 0, note: note(0) }]), "ba");
assert.equal(ids([{ id: "a", grid: 0, note: note(1, 61000) }, { id: "b", grid: 1, note: note(1, 60000) }]), "ba");

const leader = { note: note(1), raced: 1500, history: [[10000, 1000], [20000, 1500]] };
assert.deepEqual(gap(leader, { note: note(1), raced: 1250 }, 20000, 1000), { ms: 5000 });
assert.deepEqual(gap(leader, { note: note(0), raced: 400 }, 20000, 1000), { laps: 1 });
assert.equal(gap(leader, { note: note(0), raced: 900 }, 20000, 1000), null);
console.log("ok: the order of a race");
