// A GT4 R-Spec online race live on a map (server/internal/watch sends it). The picture runs a second behind, so an uneven
// connection does not show.
(() => {
    "use strict";
    const {makeLine, along, lapsAt, raced, order, gap} = globalThis.WatchOrder;
    const $ = id => document.getElementById(id);
    const root = $("watch"), canvas = $("watch-canvas"), list = $("watch-list"), status = $("watch-status");
    const paint = canvas.getContext("2d");
    const delay = 1000, listEvery = 250, historyFor = 180000;

    let state = "connecting", card = null, cars = new Map(), line = null, places = [], bounds = null;
    let samples = [], chosen = null, listed = 0, turned = false, source = null, over = false;

    function clearRace() {
        card = null, cars = new Map(), line = null, places = [], bounds = null, samples = [], chosen = null;
        list.replaceChildren();
    }

    function grow(points) {
        for (const [x, y] of points) {
            if (!bounds) bounds = [x, y, x, y];
            bounds = [Math.min(bounds[0], x), Math.min(bounds[1], y), Math.max(bounds[2], x), Math.max(bounds[3], y)];
        }
    }

    function showStatus(text) {
        status.textContent = text;
        status.hidden = !text;
    }

    const on = {
        state(message) {
            state = message.state;
            const people = message.spectators;
            $("watch-people").textContent = people > 1 ? `${people} spectators in games and on this site` : "";
            if (state === "failed") {
                source.close();
                over = true;
                showStatus(message.message || "The race is not available.");
            } else if (state === "waiting") {
                over = Boolean(card);
                showStatus(card ? "The race is over. The next one will start here by itself."
                    : "No race is on yet. It will start here by itself.");
            } else if (state === "loading") {
                showStatus("Loading the race…");
            } else {
                showStatus("");
            }
        },
        card(message) {
            clearRace();
            over = false;
            card = message;
            card.cars.forEach((car, i) => cars.set(car.id, {
                ...car, grid: i, states: [], history: [], color: `hsl(${Math.round(i * 137.5) % 360} 85% 64%)`,
            }));
            $("watch-track").textContent = card.course;
            $("watch-lobby").textContent = card.lobby;
            document.title = `${card.course} · Watch Live · GT4 R-Spec`;
            $("watch-race").hidden = false;
            showStatus("");
        },
        line(points) {
            line = makeLine(points);
            for (const car of cars.values()) car.s = car.raced = undefined, car.history = [];
            bounds = null;
            grow(points);
            const wide = bounds[2] - bounds[0] >= bounds[3] - bounds[1];
            turned = wide !== (canvas.clientWidth >= canvas.clientHeight);
        },
        places(points) {
            if (line) return;
            places.push(...points);
            grow(points);
        },
        laps(notes) {
            for (const note of notes) {
                const car = cars.get(note.id);
                if (car) car.note = note;
            }
        },
        cars(states) {
            const now = performance.now();
            for (const [id, clock, x, y, heading, kmh] of states) {
                const car = cars.get(id);
                if (!car) continue;
                const last = car.states.at(-1);
                if (last && clock <= last.clock) continue;
                car.states.push({clock, x, y, heading, kmh});
                if (car.states.length > 60) car.states.shift();
                samples.push([now, now - clock]);
            }
            while (samples.length && now - samples[0][0] > 10000) samples.shift();
        },
    };

    // The race's clock shown now: by the state that came quickest of the last ten seconds.
    function raceClock() {
        if (!samples.length) return null;
        let zero = Infinity;
        for (const [, z] of samples) zero = Math.min(zero, z);
        return performance.now() - zero - delay;
    }

    function placeAt(car, clock) {
        const s = car.states;
        if (!s.length) return null;
        let i = s.length - 1;
        while (i > 0 && s[i].clock > clock) i--;
        const a = s[i], b = s[i + 1];
        if (!b || a.clock > clock || b.clock - a.clock > 3000) return a;
        const t = (clock - a.clock) / (b.clock - a.clock);
        const turn = Math.atan2(Math.sin(b.heading - a.heading), Math.cos(b.heading - a.heading));
        return {clock, x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t, heading: a.heading + turn * t, kmh: a.kmh + (b.kmh - a.kmh) * t};
    }

    function time(ms) {
        const m = Math.floor(ms / 60000);
        return `${m}:${((ms % 60000) / 1000).toFixed(3).padStart(6, "0")}`;
    }

    function standings(clock) {
        const field = [];
        for (const car of cars.values()) {
            car.now = car.note && lapsAt(car.note, clock);
            car.at = placeAt(car, clock);
            car.raced = undefined;
            if (line && car.at && !(car.now && (car.now.finished || car.now.retired))) {
                car.s = along(line, car.at.x, car.at.y, car.s);
                car.raced = raced(line, car.s, car.now || {laps: 0, counter: 0}, clock, car.history.at(-1)?.[1]);
                car.history.push([clock, car.raced]);
                while (clock - car.history[0][0] > historyFor) car.history.shift();
            }
            field.push({id: car.id, grid: car.grid, note: car.now, raced: car.raced, history: car.history, car});
        }
        return order(field);
    }

    function gapText(first, entry, clock) {
        const note = entry.note;
        if (note && note.retired) return "Retired";
        if (entry === first) return note && note.finished ? time(note.finish) : "Leader";
        const behind = gap(first, entry, clock, line ? line.length : 0);
        if (!behind) return note && note.finished ? "Finished" : "—";
        if (behind.laps) return `+${behind.laps} ${behind.laps === 1 ? "lap" : "laps"}`;
        return behind.ms >= 60000 ? `+${time(behind.ms)}` : `+${(behind.ms / 1000).toFixed(1)}`;
    }

    function row(car) {
        const item = document.createElement("li"), button = document.createElement("button");
        button.type = "button";
        const parts = {};
        for (const name of ["place", "dot", "driver", "model", "gap", "extra"]) {
            parts[name] = document.createElement("span");
            parts[name].className = `watch-${name}`;
            button.append(parts[name]);
        }
        parts.dot.style.background = car.color;
        parts.driver.textContent = car.name || "Player";
        if (car.cpu) parts.driver.append(Object.assign(document.createElement("small"), {textContent: "CPU"}));
        parts.model.textContent = car.car;
        button.addEventListener("click", () => {
            chosen = chosen === car.id ? null : car.id;
            listed = 0;
        });
        item.append(button);
        return {item, button, parts};
    }

    function showList(clock) {
        const field = standings(clock);
        if (!field.length) return;
        const first = field[0];
        const leaderLaps = first.note ? first.note.laps : 0;
        $("watch-lap").textContent = first.note && first.note.finished ? "Finished"
            : `Lap ${Math.min(leaderLaps + 1, card.laps)} of ${card.laps}`;
        field.forEach((entry, i) => {
            const car = entry.car;
            car.row ||= row(car);
            const {item, button, parts} = car.row, set = (part, text) => {
                if (part.textContent !== text) part.textContent = text;
            };
            car.place = i + 1;
            set(parts.place, String(i + 1));
            set(parts.gap, gapText(first, entry, clock));
            const best = car.now && car.now.best >= 0 ? `Best ${time(car.now.best)}` : "";
            const speed = car.at && !(car.now && car.now.retired) ? `${Math.round(car.at.kmh)} km/h` : "";
            set(parts.extra, best || speed);
            button.setAttribute("aria-pressed", String(chosen === car.id));
            // (moved only when the order changed, or the keyboard's place would be lost)
            if (list.children[i] !== item) list.insertBefore(item, list.children[i] || null);
        });
        $("watch-map-note").textContent = line ? ""
            : "This track has no map yet: it draws itself as the cars drive. Until then positions change only at the start line.";
    }

    function draw() {
        const w = canvas.clientWidth, h = canvas.clientHeight, dpr = Math.min(window.devicePixelRatio || 1, 2);
        if (!w || !h) return;
        if (canvas.width !== Math.round(w * dpr) || canvas.height !== Math.round(h * dpr)) {
            canvas.width = Math.round(w * dpr), canvas.height = Math.round(h * dpr);
        }
        paint.setTransform(dpr, 0, 0, dpr, 0, 0);
        paint.clearRect(0, 0, w, h);
        if (!bounds) return;
        // (the game's ground: y to the left of x, so up on the page; a quarter turn where the track fits better so)
        const quarter = line && turned;
        const flat = (x, y) => quarter ? [y, x] : [x, -y];
        const [ax, ay] = flat(bounds[0], bounds[1]), [bx, by] = flat(bounds[2], bounds[3]);
        const left = Math.min(ax, bx), top = Math.min(ay, by), across = Math.abs(bx - ax), down = Math.abs(by - ay);
        const pad = 34, scale = Math.min((w - 2 * pad) / Math.max(across, 200), (h - 2 * pad) / Math.max(down, 200));
        const ox = (w - across * scale) / 2, oy = (h - down * scale) / 2;
        const at = (x, y) => {
            const [u, v] = flat(x, y);
            return [ox + (u - left) * scale, oy + (v - top) * scale];
        };

        paint.lineJoin = paint.lineCap = "round";
        if (line) {
            const road = new Path2D();
            line.points.forEach(([x, y], i) => i ? road.lineTo(...at(x, y)) : road.moveTo(...at(x, y)));
            road.closePath();
            for (const [color, width] of [["#46536e", 11], ["#1f2635", 7]]) {
                paint.strokeStyle = color, paint.lineWidth = width;
                paint.stroke(road);
            }
            // The start line, across the road.
            const [x0, y0] = at(...line.points[0]), [x1, y1] = at(...line.points[1]);
            const n = Math.hypot(x1 - x0, y1 - y0) || 1, nx = -(y1 - y0) / n * 9, ny = (x1 - x0) / n * 9;
            paint.strokeStyle = "#edf0f7", paint.lineWidth = 3;
            paint.beginPath(), paint.moveTo(x0 - nx, y0 - ny), paint.lineTo(x0 + nx, y0 + ny), paint.stroke();
        } else {
            paint.fillStyle = "#3a465e";
            const size = Math.max(3, 9 * scale);
            for (const [x, y] of places) {
                const [px, py] = at(x, y);
                paint.beginPath(), paint.arc(px, py, size / 2 + 1, 0, 7), paint.fill();
            }
        }

        // The leader's last, the chosen car's over it.
        const field = [...cars.values()].filter(car => car.at && !(car.now && car.now.retired))
            .sort((a, b) => (a.id === chosen) - (b.id === chosen) || (b.place || 99) - (a.place || 99));
        paint.textAlign = "center", paint.textBaseline = "middle";
        for (const car of field) {
            const [x, y] = at(car.at.x, car.at.y), big = car.id === chosen, r = big ? 12 : 9;
            const [tx, ty] = at(car.at.x + Math.cos(car.at.heading), car.at.y + Math.sin(car.at.heading));
            const angle = Math.atan2(ty - y, tx - x);
            paint.fillStyle = car.color;
            paint.strokeStyle = big ? "#fff" : "#0c0f16", paint.lineWidth = 2;
            paint.beginPath();
            paint.arc(x, y, r, angle + 0.6, angle - 0.6 + 2 * Math.PI);
            paint.lineTo(x + Math.cos(angle) * r * 1.6, y + Math.sin(angle) * r * 1.6);
            paint.closePath(), paint.fill(), paint.stroke();
            paint.fillStyle = "#0c0f16";
            paint.font = `800 ${big ? 12 : 10}px system-ui, sans-serif`;
            paint.fillText(String(car.place || ""), x, y + 0.5);
            if (big) {
                paint.font = "700 13px system-ui, sans-serif";
                const half = paint.measureText(car.name).width / 2 + 7;
                const mid = Math.min(Math.max(x, half + 2), w - half - 2), above = y > 40 ? y - 27 : y + 27;
                paint.fillStyle = "rgba(12,15,22,.88)";
                paint.fillRect(mid - half, above - 11, half * 2, 22);
                paint.fillStyle = "#fff";
                paint.fillText(car.name, mid, above + 0.5);
            }
        }
    }

    function frame() {
        requestAnimationFrame(frame);
        const clock = card && raceClock();
        if (clock === null || !card) return;
        const now = performance.now();
        if (!over) {
            for (const car of cars.values()) car.at = placeAt(car, clock);
            if (now - listed >= listEvery) listed = now, showList(clock);
        }
        draw();
    }

    source = new EventSource(`/api/v1/watch/${root.dataset.code}`);
    for (const name of Object.keys(on)) source.addEventListener(name, e => on[name](JSON.parse(e.data)));
    source.onerror = () => {
        if (state === "failed") return;
        showStatus(source.readyState === EventSource.CLOSED
            ? "This race cannot be watched right now. Too many people may be watching; try again in a moment."
            : "Connection lost. Connecting again…");
    };
    requestAnimationFrame(frame);
})();
