"use strict";

const $ = (id) => document.getElementById(id);
const tokenKey = "gtmods.raceSignups";
let races = [];
let user = null;
let month = new Date();
month.setDate(1);

function savedTokens() {
    try {
        return JSON.parse(localStorage.getItem(tokenKey)) || {};
    } catch {
        return {};
    }
}

function saveToken(signupID, token) {
    const tokens = savedTokens();
    tokens[signupID] = token;
    localStorage.setItem(tokenKey, JSON.stringify(tokens));
}

function forgetToken(signupID) {
    const tokens = savedTokens();
    delete tokens[signupID];
    localStorage.setItem(tokenKey, JSON.stringify(tokens));
}

function gameName(game) {
    return game === "gt3r" ? "GT3-Revisited" : "GT4-Revisited";
}

function el(tag, props = {}, ...children) {
    const node = document.createElement(tag);
    Object.assign(node, props);
    for (const child of children) {
        if (child != null) node.append(child);
    }
    return node;
}

async function request(url, options = {}) {
    const response = await fetch(url, options);
    const data = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(data.error || "Request failed");
    return data;
}

function jsonOptions(method, body, headers = {}) {
    return {
        method,
        headers: { "Content-Type": "application/json", ...headers },
        body: body === undefined ? undefined : JSON.stringify(body),
    };
}

async function loadRaces() {
    try {
        races = (await request("/api/v1/races")).races;
        $("races-status").textContent = races.length ? "" : "No races scheduled yet.";
        $("races-status").hidden = races.length > 0;
    } catch (error) {
        $("races-status").textContent = "Could not load races: " + error.message;
        $("races-status").hidden = false;
    }
    renderCalendar();
    renderList();
    if (location.hash) document.querySelector(location.hash)?.scrollIntoView();
}

function sameDay(a, b) {
    return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

function renderCalendar() {
    $("month-title").textContent = month.toLocaleDateString(undefined, { month: "long", year: "numeric" });
    const grid = $("calendar-grid");
    grid.replaceChildren();
    const first = new Date(month);
    for (let i = 0; i < 7; i++) {
        const day = new Date(2024, 0, 7 + i); // a Sunday-first week
        grid.append(el("div", { className: "calendar-weekday", textContent: day.toLocaleDateString(undefined, { weekday: "short" }) }));
    }
    const start = new Date(first);
    start.setDate(1 - first.getDay());
    const today = new Date();
    for (let i = 0; i < 42; i++) {
        const day = new Date(start);
        day.setDate(start.getDate() + i);
        const cell = el("div", { className: "calendar-day" });
        if (day.getMonth() !== month.getMonth()) cell.classList.add("outside");
        if (sameDay(day, today)) cell.classList.add("today");
        cell.append(el("span", { className: "calendar-date", textContent: day.getDate() }));
        for (const race of races) {
            const when = new Date(race.starts_at * 1000);
            if (!sameDay(when, day)) continue;
            const time = when.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit" });
            cell.append(el("a", {
                className: "calendar-race " + race.game,
                href: "#race-" + race.id,
                textContent: time + " " + race.title,
                title: `${race.title} · ${race.signups.length} signed up`,
            }));
        }
        grid.append(cell);
    }
}

function renderList() {
    const list = $("race-list");
    list.replaceChildren(...races.map(raceCard));
}

function raceCard(race) {
    const when = new Date(race.starts_at * 1000);
    const started = when <= new Date();
    const full = race.capacity > 0 && race.signups.length >= race.capacity;
    const tokens = savedTokens();
    const canManage = user && (user.id === race.organizer_id || user.role === "admin");

    const card = el("article", { className: "submission-card race-card", id: "race-" + race.id });
    card.append(
        el("h3", {}, race.title, " ", el("span", { className: "race-game " + race.game, textContent: gameName(race.game) })),
        el("p", { className: "race-when", textContent: when.toLocaleString(undefined, { dateStyle: "full", timeStyle: "short" }) + (started ? " · In progress" : "") }),
        el("p", { className: "field-help", textContent: "Organized by " + race.organizer }),
    );
    if (race.description) card.append(el("p", { className: "race-description", textContent: race.description }));

    const count = race.capacity > 0 ? `${race.signups.length} / ${race.capacity}` : `${race.signups.length}`;
    card.append(el("h4", { textContent: `Drivers signed up (${count})` }));
    const roster = el("ul", { className: "race-roster" });
    if (!race.signups.length) roster.append(el("li", { className: "field-help", textContent: "No drivers yet. Be the first!" }));
    for (const signup of race.signups) {
        const item = el("li", { textContent: signup.discord_name });
        if (tokens[signup.id] || canManage) {
            const remove = el("button", { className: "text-button", textContent: tokens[signup.id] ? "Cancel my spot" : "Remove" });
            remove.addEventListener("click", () => cancelSignup(race, signup, tokens[signup.id]));
            item.append(" ", remove);
        }
        roster.append(item);
    }
    card.append(roster);

    if (!started && !full) {
        const form = el("form", { className: "race-signup" });
        const input = el("input", { name: "discord_name", placeholder: "Your Discord name", maxLength: 32, required: true, autocomplete: "nickname" });
        input.value = localStorage.getItem("gtmods.discordName") || "";
        const error = el("p", { className: "form-error", role: "alert" });
        form.append(input, el("button", { type: "submit", className: "primary", textContent: "Sign up" }), error);
        form.addEventListener("submit", async (event) => {
            event.preventDefault();
            error.textContent = "";
            try {
                const result = await request(`/api/v1/races/${race.id}/signups`, jsonOptions("POST", { discord_name: input.value }));
                saveToken(result.id, result.cancel_token);
                localStorage.setItem("gtmods.discordName", result.discord_name);
                await loadRaces();
            } catch (err) {
                error.textContent = err.message;
            }
        });
        card.append(form);
    } else if (full && !started) {
        card.append(el("p", { className: "field-help", textContent: "This race is full." }));
    }

    if (canManage) {
        const del = el("button", { className: "text-button danger", textContent: "Delete race" });
        del.addEventListener("click", async () => {
            if (!confirm(`Delete "${race.title}" and all its signups?`)) return;
            try {
                await request(`/api/v1/races/${race.id}`, { method: "DELETE" });
                await loadRaces();
            } catch (err) {
                alert(err.message);
            }
        });
        card.append(del);
    }
    return card;
}

async function cancelSignup(race, signup, token) {
    if (!confirm(`Remove ${signup.discord_name} from "${race.title}"?`)) return;
    try {
        const headers = token ? { "X-Cancel-Token": token } : {};
        await request(`/api/v1/races/${race.id}/signups/${signup.id}`, { method: "DELETE", headers });
        forgetToken(signup.id);
        await loadRaces();
    } catch (err) {
        alert(err.message);
    }
}

async function loadUser() {
    try {
        user = await request("/api/v1/auth/me");
        $("account-name").textContent = user.username;
        $("new-race-button").hidden = false;
    } catch {
        user = null;
        $("sign-in-hint").hidden = false;
    }
}

$("timezone").textContent = Intl.DateTimeFormat().resolvedOptions().timeZone;
$("prev-month").addEventListener("click", () => { month.setMonth(month.getMonth() - 1); renderCalendar(); });
$("next-month").addEventListener("click", () => { month.setMonth(month.getMonth() + 1); renderCalendar(); });
$("new-race-button").addEventListener("click", () => { $("race-error").textContent = ""; $("race-dialog").showModal(); });
$("race-cancel").addEventListener("click", () => $("race-dialog").close());
$("race-form").addEventListener("submit", async (event) => {
    event.preventDefault();
    const form = new FormData(event.target);
    const start = new Date(form.get("starts_at"));
    if (isNaN(start)) {
        $("race-error").textContent = "Choose a start time";
        return;
    }
    try {
        const result = await request("/api/v1/races", jsonOptions("POST", {
            title: form.get("title"),
            game: form.get("game"),
            description: form.get("description"),
            starts_at: start.toISOString().replace(/\.\d{3}Z$/, "Z"),
            capacity: Number(form.get("capacity") || 0),
        }));
        $("race-dialog").close();
        event.target.reset();
        month = new Date(start.getFullYear(), start.getMonth(), 1);
        await loadRaces();
        location.hash = "race-" + result.id;
    } catch (err) {
        $("race-error").textContent = err.message;
    }
});

loadUser().then(loadRaces);
