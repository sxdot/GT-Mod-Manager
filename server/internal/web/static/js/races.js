"use strict";

// The race calendar, and the page of one race: there the list holds only that race and there is no calendar.
(() => {

const $ = (id) => document.getElementById(id);
const tokenKey = "gtmods.raceSignups";
let races = [];
let user = null;
const onlyRace = $("race-list").dataset.race;
let month = new Date();
month.setDate(1);
// The address names the month shown (?month=2027-01), for Back, reload and links; without it, this month.
const askedMonth = /^(\d{4})-(0[1-9]|1[0-2])$/.exec(new URLSearchParams(location.search).get("month") || "");
if (askedMonth) month = new Date(Number(askedMonth[1]), Number(askedMonth[2]) - 1, 1);

function showMonth(date) {
    month = date;
    const now = new Date();
    const url = new URL(location.href);
    if (month.getFullYear() === now.getFullYear() && month.getMonth() === now.getMonth()) url.searchParams.delete("month");
    else url.searchParams.set("month", localKey(month).slice(0, 7));
    history.replaceState(history.state, "", url);
}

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

const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const zoneKey = "gtmods.timeZoneMode";
let zoneMode = localStorage.getItem(zoneKey) || "auto";

// zoneFor returns the IANA zone a race's times should be shown in.
function zoneFor(race) {
    if (zoneMode === "event") return race.timezone;
    if (zoneMode === "auto") return localZone;
    return zoneMode;
}

function formatIn(date, zone, options) {
    try {
        return date.toLocaleString(undefined, { ...options, timeZone: zone, timeZoneName: "short" });
    } catch {
        return date.toLocaleString(undefined, { ...options, timeZoneName: "short" });
    }
}

function dayKey(date, zone) {
    const parts = {};
    for (const p of new Intl.DateTimeFormat("en-CA", { timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(date)) {
        parts[p.type] = p.value;
    }
    return `${parts.year}-${parts.month}-${parts.day}`;
}

function localKey(day) {
    return `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}-${String(day.getDate()).padStart(2, "0")}`;
}

function zoneLabel(zone) {
    return zone.replaceAll("_", " ");
}

function gameName(game) {
    return { "gt3r": "GT3-Revisited", "gt4r-specii": "GT4 SpecII Revisited" }[game] || "GT4-Revisited";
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
        races = onlyRace ? [await request("/api/v1/races/" + onlyRace)] : (await request("/api/v1/races")).races;
        $("races-status").textContent = races.length ? "" : "No races scheduled yet.";
        $("races-status").hidden = races.length > 0;
    } catch (error) {
        $("races-status").textContent = "Could not load races: " + error.message;
        $("races-status").hidden = false;
        if (onlyRace) return; // keep what the server wrote
    }
    renderCalendar();
    renderList();
}

function sameDay(a, b) {
    return a.getFullYear() === b.getFullYear() && a.getMonth() === b.getMonth() && a.getDate() === b.getDate();
}

function renderCalendar() {
    if (onlyRace) return;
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
    const today = dayKey(new Date(), zoneMode === "event" ? localZone : zoneFor({}));
    for (let i = 0; i < 42; i++) {
        const day = new Date(start);
        day.setDate(start.getDate() + i);
        const cell = el("div", { className: "calendar-day" });
        if (day.getMonth() !== month.getMonth()) cell.classList.add("outside");
        if (localKey(day) === today) cell.classList.add("today");
        cell.append(el("span", { className: "calendar-date", textContent: day.getDate() }));
        for (const race of races) {
            const when = new Date(race.starts_at * 1000);
            const zone = zoneFor(race);
            if (dayKey(when, zone) !== localKey(day)) continue;
            const time = when.toLocaleTimeString(undefined, { hour: "numeric", minute: "2-digit", timeZone: zone });
            cell.append(el("a", {
                className: "calendar-race " + race.game,
                href: "/races/" + race.id,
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
    const finished = Date.now() - when > 6 * 3600 * 1000;
    const full = race.capacity > 0 && race.signups.length >= race.capacity;
    const tokens = savedTokens();
    const canManage = user && (user.id === race.organizer_id || user.role === "admin");

    const card = el("article", { className: "submission-card race-card", id: "race-" + race.id });
    card.append(
        el(onlyRace ? "h1" : "h3", {}, onlyRace ? race.title : el("a", { href: "/races/" + race.id, textContent: race.title }), " ", el("span", { className: "race-game " + race.game, textContent: gameName(race.game) })),
        el("p", { className: "race-when", textContent: formatIn(when, zoneFor(race), { weekday: "long", year: "numeric", month: "long", day: "numeric", hour: "numeric", minute: "2-digit" }) + (finished ? " · Finished" : started ? " · In progress" : "") }),
    );
    const full_ = { weekday: "short", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" };
    if (zoneFor(race) !== race.timezone) {
        card.append(el("p", { className: "race-zone", textContent: `Organizer's time (${zoneLabel(race.timezone)}): ${formatIn(when, race.timezone, full_)}` }));
    } else {
        card.append(el("p", { className: "race-zone", textContent: `Scheduled in ${zoneLabel(race.timezone)} time` }));
    }
    if (zoneFor(race) !== localZone) {
        card.append(el("p", { className: "race-zone", textContent: `Your time (${zoneLabel(localZone)}): ${formatIn(when, localZone, full_)}` }));
    }
    card.append(el("p", { className: "field-help", textContent: "Organized by " + race.organizer }));
    if (race.description) card.append(el("p", { className: "race-description", textContent: race.description }));

    const count = race.capacity > 0 ? `${race.signups.length} / ${race.capacity}` : `${race.signups.length}`;
    card.append(el("h4", { textContent: `Drivers signed up (${count})` }));
    const roster = el("ul", { className: "race-roster" });
    if (!race.signups.length) roster.append(el("li", { className: "field-help", textContent: started ? "No drivers signed up." : "No drivers yet. Be the first!" }));
    for (const signup of race.signups) {
        const item = el("li", { textContent: signup.nickname });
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
        const input = el("input", { name: "discord_name", placeholder: "Discord username", maxLength: 32, required: true, autocomplete: "username", autocapitalize: "none", spellcheck: false });
        input.value = localStorage.getItem("gtmods.discordName") || "";
        const nick = el("input", { name: "nickname", placeholder: "Nickname in the GT Revisited server", maxLength: 32, required: true, autocomplete: "nickname" });
        nick.value = localStorage.getItem("gtmods.discordNickname") || "";
        const error = el("p", { className: "form-error", role: "alert" });
        const hint = el("p", { className: "field-help", textContent: "Username is the unique name in your Discord profile (e.g. sxdot). The bot uses it to DM your reminder; only your nickname is shown here." });
        form.append(input, nick, el("button", { type: "submit", className: "primary", textContent: "Sign up" }), hint, error);
        form.addEventListener("submit", async (event) => {
            event.preventDefault();
            error.textContent = "";
            try {
                const result = await request(`/api/v1/races/${race.id}/signups`, jsonOptions("POST", { discord_name: input.value, nickname: nick.value }));
                saveToken(result.id, result.cancel_token);
                localStorage.setItem("gtmods.discordName", result.discord_name);
                localStorage.setItem("gtmods.discordNickname", result.nickname);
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
                if (onlyRace) location.assign("/races");
                else await loadRaces();
            } catch (err) {
                alert(err.message);
            }
        });
        card.append(del);
    }
    return card;
}

async function cancelSignup(race, signup, token) {
    if (!confirm(`Remove ${signup.nickname} from "${race.title}"?`)) return;
    try {
        const headers = token ? { "X-Cancel-Token": token } : {};
        await request(`/api/v1/races/${race.id}/signups/${signup.id}`, { method: "DELETE", headers });
        forgetToken(signup.id);
        await loadRaces();
    } catch (err) {
        alert(err.message);
    }
}

function showAccount() {
    const changed = (user?.id ?? 0) !== (account?.id ?? 0);
    user = account;
    if (!onlyRace) {
        $("new-race-button").hidden = !user;
        $("sign-in-hint").hidden = Boolean(user);
    }
    if (changed && races.length) renderList(); // organizers see more on their races
}

function setupZones() {
    const zones = typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : [localZone, "UTC"];
    if (!zones.includes(localZone)) zones.unshift(localZone);
    const display = $("display-tz");
    display.options[0].textContent = `My time zone (${zoneLabel(localZone)})`;
    const group = el("optgroup", { label: "A specific time zone" });
    for (const zone of zones) group.append(el("option", { value: zone, textContent: zoneLabel(zone) }));
    display.append(group);
    if (![...display.options].some((o) => o.value === zoneMode)) zoneMode = "auto";
    display.value = zoneMode;
    display.addEventListener("change", () => {
        zoneMode = display.value;
        localStorage.setItem(zoneKey, zoneMode);
        renderCalendar();
        renderList();
    });

    if (onlyRace) return;
    const raceZone = $("race-tz");
    for (const zone of zones) raceZone.append(el("option", { value: zone, textContent: zoneLabel(zone) }));
    raceZone.value = localZone;
}

setupZones();
if (!onlyRace) setupCalendar();

function setupCalendar() {
    $("prev-month").addEventListener("click", () => { showMonth(new Date(month.getFullYear(), month.getMonth() - 1, 1)); renderCalendar(); });
    $("next-month").addEventListener("click", () => { showMonth(new Date(month.getFullYear(), month.getMonth() + 1, 1)); renderCalendar(); });
    function syncJoinFields() {
        const join = $("race-join").checked;
        $("race-join-fields").hidden = !join;
        $("race-join-username").required = join;
    }
    $("race-join").addEventListener("change", syncJoinFields);
    $("new-race-button").addEventListener("click", () => {
        $("race-error").textContent = "";
        if (!$("race-join-username").value) $("race-join-username").value = localStorage.getItem("gtmods.discordName") || "";
        if (!$("race-join-nickname").value) $("race-join-nickname").value = localStorage.getItem("gtmods.discordNickname") || "";
        syncJoinFields();
        $("race-dialog").showModal();
    });
    $("race-cancel").addEventListener("click", () => $("race-dialog").close());
    $("race-form").addEventListener("submit", async (event) => {
        event.preventDefault();
        const form = new FormData(event.target);
        const local = String(form.get("starts_at") || "").slice(0, 16);
        if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/.test(local)) {
            $("race-error").textContent = "Choose a start time";
            return;
        }
        try {
            const body = {
                title: form.get("title"),
                game: form.get("game"),
                description: form.get("description"),
                starts_at: local,
                timezone: form.get("timezone"),
                capacity: Number(form.get("capacity") || 0),
            };
            body.nickname = form.get("nickname");
            if ($("race-join").checked) body.discord_name = form.get("discord_name");
            const result = await request("/api/v1/races", jsonOptions("POST", body));
            localStorage.setItem("gtmods.discordNickname", body.nickname.trim());
            if (result.signup) {
                saveToken(result.signup.id, result.signup.cancel_token);
                localStorage.setItem("gtmods.discordName", result.signup.discord_name);
                localStorage.setItem("gtmods.discordNickname", result.signup.nickname);
            }
            location.assign("/races/" + result.id);
        } catch (err) {
            $("race-error").textContent = err.message;
        }
    });

    $("sign-in-hint").querySelector("a").addEventListener("click", event => {
        event.preventDefault();
        loginButton.click();
    });
}

accountReady.then(() => {
    showAccount();
    document.addEventListener("accountchange", showAccount);
    return loadRaces();
}).then(() => {
    if (!openLinkedRace()) restoreScroll();
    window.addEventListener("hashchange", openLinkedRace);
});

// Discord messages from before races had pages link to /races#race-7.
function openLinkedRace() {
    const race = /^#race-(\d+)$/.exec(location.hash);
    if (!race || !races.some(r => r.id === Number(race[1]))) return false;
    location.replace("/races/" + race[1]);
    return true;
}
})();
