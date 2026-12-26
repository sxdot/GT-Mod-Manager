(() => {
    "use strict";

    const form = document.getElementById("times-filters");
    const head = document.getElementById("times-head");
    const body = document.getElementById("times-rows");
    const count = document.getElementById("times-count");
    const classes = {gt300: "GT300", gt500: "GT500", rally: "Rally"};
    const columns = [
        {key: "rank", title: "#"},
        {key: "course_name", title: "Track"},
        {key: "time_ms", title: "Time"},
        {key: "player", title: "Driver"},
        {key: "car_name", title: "Car"},
        {key: "class", title: "Class"},
        {key: "drivetrain", title: "Drivetrain"},
        {key: "tune", title: "Tuning"},
        {key: "set_at", title: "Date"},
    ];
    let rows = [];
    let sort = {key: "", up: true};
    let admin = false;
    let asked = 0;

    function element(tag, className, value) {
        const node = document.createElement(tag);
        if (className) node.className = className;
        if (value !== undefined) node.textContent = value;
        return node;
    }

    function lapTime(ms) {
        const pad = (n, width) => String(n).padStart(width, "0");
        return `${Math.floor(ms / 60000)}'${pad(Math.floor(ms / 1000) % 60, 2)}.${pad(ms % 1000, 3)}`;
    }

    function cell(row, key) {
        switch (key) {
        case "time_ms": return lapTime(row.time_ms);
        case "class": return classes[row.class] || "–";
        case "tune": return row.tune ? "Tuned" : "Stock";
        case "set_at": return new Date(row.set_at * 1000).toLocaleDateString();
        default: return String(row[key]);
        }
    }

    // What a tuned car had changed (the game's bits: settings, parts, tires).
    function tuning(bits) {
        const what = [[1, "setup changed"], [2, "upgraded parts"], [4, "other tires"]].filter(([bit]) => bits & bit).map(([, text]) => text);
        return what.length ? what.join(", ") : "stock";
    }

    function laps(list) {
        return String(list || "").split(",").filter(Boolean).map(ms => lapTime(Number(ms))).join(", ");
    }

    function lasted(ms) {
        return ms ? `${Math.round(ms / 60000)} min` : "–";
    }

    async function loadHeld() {
        const section = document.getElementById("held-times");
        const list = document.getElementById("held-rows");
        const response = await fetch("/api/v1/admin/specii/held", {cache: "no-store"}).catch(() => null);
        if (!response || !response.ok) return;
        const held = (await response.json()).times;
        section.hidden = held.length === 0;
        list.replaceChildren(...held.map(row => {
            const tr = element("tr");
            for (const text of [row.course_name, lapTime(row.time_ms), row.player, row.car_name, tuning(row.tune), laps(row.laps), lasted(row.elapsed_ms), row.reason]) {
                tr.append(element("td", "", text));
            }
            const td = element("td", "times-admin");
            for (const [title, method, query, ask] of [
                ["Approve", "POST", "/approve", ""],
                ["Reject", "DELETE", "", `Reject ${row.player}'s time of ${lapTime(row.time_ms)}?`],
                ["Ban", "DELETE", "?ban=1", `Reject this time, remove every time sent by the game that set it (${row.player}) and refuse new ones from that game?`],
            ]) {
                const button = element("button", "", title);
                button.type = "button";
                button.addEventListener("click", async () => {
                    if (ask && !confirm(`${ask} This cannot be undone.`)) return;
                    const answer = await fetch(`/api/v1/admin/specii/held/${row.id}${query}`, {method});
                    if (!answer.ok) alert("The time could not be reviewed.");
                    loadHeld();
                    load();
                });
                td.append(button);
            }
            tr.append(td);
            return tr;
        }));
    }

    function shownColumns() {
        return columns.filter(c => !(form.elements.course.value && c.key === "course_name"));
    }

    function draw() {
        head.replaceChildren(...shownColumns().map(c => {
            const th = element("th");
            th.scope = "col";
            if (sort.key === c.key) th.setAttribute("aria-sort", sort.up ? "ascending" : "descending");
            const button = element("button", "", c.title + (sort.key === c.key ? (sort.up ? " ▲" : " ▼") : ""));
            button.type = "button";
            button.addEventListener("click", () => {
                sort = {key: c.key, up: sort.key === c.key ? !sort.up : true};
                writeAddress(filters());
                draw();
            });
            th.append(button);
            return th;
        }));
        if (admin) head.append(element("th", "", "Admin"));
        const shown = [...rows];
        if (sort.key) {
            shown.sort((a, b) => {
                const x = a[sort.key] ?? "", y = b[sort.key] ?? "";
                const order = typeof x === "number" ? x - y : String(x).localeCompare(String(y));
                return (sort.up ? order : -order) || a.time_ms - b.time_ms;
            });
        }
        body.replaceChildren(...shown.map(row => {
            const tr = element("tr");
            for (const c of shownColumns()) {
                const td = element("td", `times-${c.key}`, cell(row, c.key));
                if (c.key === "tune" && row.tune) td.title = tuning(row.tune);
                if (c.key === "time_ms" && row.laps) td.title = `Laps of the run: ${laps(row.laps)}\nRace lasted ${lasted(row.elapsed_ms)}`;
                tr.append(td);
            }
            if (admin) {
                const td = element("td", "times-admin");
                for (const [title, query, ask] of [
                    ["Remove", "", `Remove ${row.player}'s time of ${lapTime(row.time_ms)}?`],
                    ["Ban", "?ban=1", `Remove every time sent by the game that set this one (${row.player}) and refuse new ones from that game?`],
                ]) {
                    const button = element("button", "", title);
                    button.type = "button";
                    button.addEventListener("click", async () => {
                        if (!confirm(`${ask} This cannot be undone.`)) return;
                        const response = await fetch(`/api/v1/admin/specii/times/${row.id}${query}`, {method: "DELETE"});
                        if (!response.ok) alert("The time could not be removed.");
                        load();
                    });
                    td.append(button);
                }
                tr.append(td);
            }
            return tr;
        }));
    }

    // The address keeps the filters and the sorted column, for Back, reload and links.
    function writeAddress(filters) {
        const query = new URLSearchParams(filters);
        if (sort.key) query.set("sort", (sort.up ? "" : "-") + sort.key);
        history.replaceState(history.state, "", query.size ? `?${query}` : location.pathname);
    }

    function filters() {
        const query = new URLSearchParams();
        for (const name of ["course", "class", "drivetrain", "car", "tune"]) {
            if (form.elements[name].value) query.set(name, form.elements[name].value);
        }
        return query;
    }

    async function load() {
        const mine = ++asked;
        const query = filters();
        writeAddress(query);
        // With no track: every track's top 20, by track, each numbered on its track.
        if (!form.elements.course.value) query.set("per_track", "20");
        try {
            const response = await fetch(`/api/v1/specii/times?${query}`, {cache: "no-store"});
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            const answer = await response.json();
            if (mine !== asked) return;
            rows = answer.times;
            const one = rows.length === 1;
            count.textContent = !rows.length ? "No times yet" :
                form.elements.course.value ? `Top ${rows.length} ${one ? "time" : "times"}` :
                `${rows.length} ${one ? "time" : "times"} on ${new Set(rows.map(r => r.course)).size} ${new Set(rows.map(r => r.course)).size === 1 ? "track" : "tracks"}`;
        } catch (error) {
            if (mine !== asked) return;
            rows = [];
            count.textContent = "The times could not be loaded. Please try again later.";
        }
        draw();
    }

    async function start() {
        try {
            const catalog = await (await fetch("/api/v1/specii/times/catalog")).json();
            for (const [name, list] of [["course", catalog.courses], ["car", catalog.cars]]) {
                for (const item of list) form.elements[name].append(new Option(item.name, item.label));
            }
        } catch (error) {
            count.textContent = "The track list could not be loaded.";
        }
        const wanted = new URLSearchParams(location.search);
        for (const select of form.elements) {
            const value = wanted.get(select.name);
            if (value && [...select.options].some(o => o.value === value)) select.value = value;
        }
        const wantedSort = wanted.get("sort") || "";
        const sortKey = wantedSort.replace(/^-/, "");
        if (columns.some(c => c.key === sortKey)) sort = {key: sortKey, up: !wantedSort.startsWith("-")};
        form.addEventListener("change", () => {
            sort = {key: "", up: true};
            load();
        });
        form.addEventListener("submit", event => event.preventDefault());
        load().then(restoreScroll);
        const me = await fetch("/api/v1/auth/me", {cache: "no-store"}).catch(() => null);
        const user = me && me.ok ? await me.json() : null;
        if (user && (user.role === "admin" || user.moderator)) {
            admin = true;
            load();
            loadHeld();
        }
    }

    start();
})();
