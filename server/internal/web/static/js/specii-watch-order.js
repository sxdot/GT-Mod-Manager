// Who is ahead in a race watched on the website, and by how much. No page here: specii-watch.js draws it, and
// server/browsertest/watch-order.mjs checks it.
(() => {
    "use strict";

    // A track's line (its points in driving order, from the start line) with the distance to each point.
    function makeLine(points) {
        const at = [0];
        for (let i = 1; i < points.length; i++) {
            at.push(at[i - 1] + Math.hypot(points[i][0] - points[i - 1][0], points[i][1] - points[i - 1][1]));
        }
        const last = points.length - 1;
        const closing = Math.hypot(points[0][0] - points[last][0], points[0][1] - points[last][1]);
        return {points, at, length: at[last] + closing};
    }

    // How far along the line a place is (meters). `near`: where the car was just before; tracks that cross or run beside
    // themselves have two answers.
    function along(line, x, y, near) {
        const search = reach => {
            let best = null, bestOff = Infinity;
            for (let i = 0; i < line.points.length; i++) {
                if (reach) {
                    let away = Math.abs(line.at[i] - near);
                    away = Math.min(away, line.length - away);
                    if (away > reach) continue;
                }
                const a = line.points[i], b = line.points[(i + 1) % line.points.length];
                const dx = b[0] - a[0], dy = b[1] - a[1], size = dx * dx + dy * dy;
                const t = size ? Math.min(1, Math.max(0, ((x - a[0]) * dx + (y - a[1]) * dy) / size)) : 0;
                const off = Math.hypot(a[0] + t * dx - x, a[1] + t * dy - y);
                if (off < bestOff) bestOff = off, best = (line.at[i] + t * Math.sqrt(size)) % line.length;
            }
            return {best, bestOff};
        };
        if (near !== undefined) {
            const found = search(250);
            if (found.bestOff < 60) return found.best;
        }
        return search(0).best;
    }

    // The host's word of a car runs ahead of the picture: what of it holds at the picture's moment.
    function lapsAt(note, clock) {
        const now = {...note};
        if (now.finished && now.finish > clock) {
            now.finished = false;
            now.finish = -1;
            now.laps = Math.max(0, now.laps - 1);
        } else if (!now.finished && now.laps > 0 && now.base > clock) {
            now.laps--;
            now.base = now.last >= 0 ? Math.max(0, now.base - now.last) : 0;
        }
        return now;
    }

    // The distance a car has raced; below 0 on the grid, which stands short of the line. `before`: the same a moment ago.
    function raced(line, s, note, clock, before) {
        const total = note.laps * line.length + s;
        const nearLine = s < line.length * 0.15 || s > line.length * 0.85;
        if (nearLine && note.last > 0) {
            // The word of a crossing and the place on the map do not change at the same moment: a car at a lap's start that
            // has been on it for long is on the next, one at its end that has only begun it on the one before.
            const long = clock - note.base > note.last / 2, start = s < line.length / 2;
            return start && long ? total + line.length : !start && !long ? total - line.length : total;
        }
        if (before !== undefined && nearLine) {
            // (no lap time yet to tell by: where it was a moment ago)
            return [total - line.length, total, total + line.length]
                .reduce((a, b) => Math.abs(b - before) < Math.abs(a - before) ? b : a);
        }
        if (note.laps === 0 && s > line.length / 2 && (note.counter === 0 || clock < 30000)) return total - line.length;
        return total;
    }

    // cars: [{id, grid, note (lapsAt's), raced (undefined: no line known)}]. The same cars, first to last.
    function order(cars) {
        const group = c => c.note && c.note.finished ? 0 : c.note && c.note.retired ? 2 : 1;
        return [...cars].sort((a, b) => {
            if (group(a) !== group(b)) return group(a) - group(b);
            if (group(a) === 0) return b.note.laps - a.note.laps || a.note.finish - b.note.finish || a.grid - b.grid;
            if (a.raced !== undefined && b.raced !== undefined && a.raced !== b.raced) return b.raced - a.raced;
            const laps = c => c.note ? c.note.laps : 0, base = c => c.note ? c.note.base : 0;
            return laps(b) - laps(a) || base(a) - base(b) || a.grid - b.grid;
        });
    }

    // When a car had raced a distance, by its history [[clock, raced], ...]; null: before the history begins.
    function whenAt(history, distance) {
        for (let i = history.length - 1; i > 0; i--) {
            const [t0, d0] = history[i - 1], [t1, d1] = history[i];
            if (d0 <= distance && distance <= d1) return d1 > d0 ? t0 + (t1 - t0) * (distance - d0) / (d1 - d0) : t0;
        }
        return null;
    }

    // A car's gap to the leader: {laps} a lap or more down, {ms}, or null when it is not known.
    function gap(leader, car, clock, lapLength) {
        const a = leader.note, b = car.note;
        if (a && b && a.finished && b.finished) {
            return a.laps > b.laps ? {laps: a.laps - b.laps} : {ms: Math.max(0, b.finish - a.finish)};
        }
        if (a && a.finished) return null;
        if (leader.raced !== undefined && car.raced !== undefined) {
            const down = Math.floor((leader.raced - car.raced) / lapLength);
            if (down >= 1) return {laps: down};
            const when = whenAt(leader.history || [], car.raced);
            return when === null ? null : {ms: Math.max(0, clock - when)};
        }
        // No line yet: as they last crossed the start line.
        if (a && b && a.laps > 0 && a.laps === b.laps) return {ms: Math.max(0, b.base - a.base)};
        return null;
    }

    globalThis.WatchOrder = {makeLine, along, lapsAt, raced, order, whenAt, gap};
})();
