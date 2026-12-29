(() => {
    "use strict";

    const endpoint = "/specii/api/v1/lobbies";
    const list = document.getElementById("specii-lobbies");
    const count = document.getElementById("specii-online-count");
    const updated = document.getElementById("specii-online-updated");
    const refresh = document.getElementById("specii-refresh");
    let loading = false;
    // Each game's join links and its badge's colour class (the lobby feed's game_id; a lobby without one is SpecII's).
    const games = {
        "gt3r": {name: "GT3-Revisited", scheme: "gt3r://join/", badge: "is-gt3r"},
        "gt4r": {name: "GT4-Revisited", scheme: "gt4r://join/", badge: "is-gt4r"},
        "gt4r-specii": {name: "GT4 SpecII Revisited", scheme: "gt4specii://join/", badge: "is-specii"},
    };

    function element(tag, className, value) {
        const node = document.createElement(tag);
        if (className) node.className = className;
        if (value !== undefined) node.textContent = value;
        return node;
    }

    async function getAllLobbies() {
        const rows = [];
        let offset = 0;
        let total = 0;
        do {
            const query = new URLSearchParams({offset: String(offset), limit: "8"});
            const response = await fetch(`${endpoint}?${query}`, {cache: "no-store", headers: {Accept: "application/json"}});
            if (!response.ok) throw new Error(`Lobby feed returned HTTP ${response.status}`);
            const page = await response.json();
            if (!Array.isArray(page.lobbies) || !Number.isFinite(Number(page.lobby_count))) {
                throw new Error("The lobby feed returned an unexpected response");
            }
            total = Math.max(0, Number(page.lobby_count));
            rows.push(...page.lobbies);
            const received = page.lobbies.length;
            if (!received || rows.length >= total) break;
            offset += received;
        } while (offset < total && rows.length < 2000);
        return {rows, total};
    }

    function playerRow(player, racing) {
        const item = element("li", "specii-player");
        const place = Number(player.position);
        const lap = Number(player.lap);
        if (racing && Number.isFinite(place) && place > 0) {
            item.append(element("span", "specii-player-place", `P${place}`));
        } else {
            item.append(element("span", "specii-player-place specii-place-empty", racing ? "—" : "·"));
        }
        item.append(element("span", "specii-player-name", player.name || "Player"));
        if (racing && Number.isFinite(lap) && lap > 0) {
            item.append(element("span", "specii-player-lap", `Lap ${lap}`));
        }
        return item;
    }

    function linkButton(text, link, game, label) {
        const button = element("a", "specii-join-button", text);
        if (typeof link === "string" && link.startsWith(game.scheme)) {
            button.href = link;
            button.setAttribute("aria-label", label);
        } else {
            button.classList.add("is-disabled");
            button.setAttribute("aria-disabled", "true");
        }
        return button;
    }

    function lobbyCard(lobby) {
        const racing = Boolean(lobby.racing);
        const game = games[lobby.game_id] || games["gt4r-specii"];
        const card = element("article", "specii-lobby-card");
        const header = element("div", "specii-lobby-header");
        const identity = element("div", "specii-lobby-identity");
        identity.append(element("h2", "specii-lobby-name", lobby.name || "Online Lobby"));
        const tags = element("div", "specii-lobby-tags");
        tags.append(element("span", `specii-game-badge ${game.badge}`, game.name));
        tags.append(element("span", `specii-race-state${racing ? " is-racing" : ""}`, racing ? "Racing" : "In Lobby"));
        const spectators = Number(lobby.spectators) || 0;
        if (spectators > 0) {
            tags.append(element("span", "specii-watch-state", `${spectators} watching`));
        } else if (lobby.spectating_allowed === true) {
            tags.append(element("span", "specii-watch-state", "Spectators welcome"));
        }
        identity.append(tags);
        header.append(identity);

        const name = lobby.name || "Online Lobby";
        const actions = element("div", "specii-lobby-actions");
        // A race its host lets others watch (the feed's watchable; only games with spectating host such a lobby).
        if (lobby.watchable === true && typeof lobby.watch_link === "string" && lobby.watch_link.startsWith(game.scheme)) {
            // The website's own view, a live map: of races on the relay the website asks.
            if (lobby.game_id === "gt4r-specii" && lobby.relay === "relay.gtmods.site") {
                const live = element("a", "specii-join-button is-watch", "Watch Live");
                live.href = `/gt4-re-specii/watch/${encodeURIComponent(lobby.code)}`;
                live.title = "Shows the race on a live map, here in the browser.";
                live.setAttribute("aria-label", `Watch the race on a live map: ${name}`);
                actions.append(live);
            }
            const watch = linkButton("Watch in Game", lobby.watch_link, game, `Watch race in ${game.name}: ${name}`);
            watch.classList.add("is-watch");
            watch.title = "Opens the game as a spectator. Needs a version of the game with spectating.";
            actions.append(watch);
        }
        actions.append(linkButton(racing ? "Join Race" : "Join Lobby", lobby.join_link, game, `${racing ? "Join race" : "Join lobby"} in ${game.name}: ${name}`));
        header.append(actions);
        card.append(header);

        const track = element("div", "specii-track-line");
        track.append(element("span", "specii-card-label", racing ? "RACING AT" : "NEXT TRACK"));
        track.append(element("strong", "specii-track-name", lobby.track_name || lobby.track || "Track not selected"));
        if (lobby.track && lobby.track_name && lobby.track !== lobby.track_name) {
            track.append(element("span", "specii-track-code", lobby.track));
        }
        card.append(track);

        const players = Array.isArray(lobby.players) ? [...lobby.players] : [];
        if (racing) players.sort((a, b) => {
            const ap = Number(a.position), bp = Number(b.position);
            const aKnown = Number.isFinite(ap) && ap > 0, bKnown = Number.isFinite(bp) && bp > 0;
            if (aKnown && bKnown) return ap - bp;
            if (aKnown !== bKnown) return aKnown ? -1 : 1;
            return String(a.name || "").localeCompare(String(b.name || ""));
        });

        const roster = element("div", "specii-roster");
        const max = Number(lobby.player_limit) || 6;
        roster.append(element("h3", "specii-roster-title", `Players · ${players.length} / ${max}`));
        if (players.length) {
            const list = element("ol", "specii-player-list");
            for (const player of players) list.append(playerRow(player || {}, racing));
            roster.append(list);
        } else {
            roster.append(element("p", "specii-no-players", "Waiting for players to connect."));
        }
        if (racing && players.length) {
            roster.append(element("p", "specii-position-note", "Positions and laps refresh with the live race feed."));
        }
        card.append(roster);
        return card;
    }

    async function loadLobbies() {
        if (loading) return;
        loading = true;
        refresh.disabled = true;
        refresh.textContent = "Refreshing…";
        list.setAttribute("aria-busy", "true");
        try {
            const data = await getAllLobbies();
            list.replaceChildren();
            count.textContent = `${data.total} ${data.total === 1 ? "lobby" : "lobbies"} · ${data.rows.reduce((sum, lobby) => sum + (Array.isArray(lobby.players) ? lobby.players.length : 0), 0)} players online`;
            updated.textContent = `Updated ${new Date().toLocaleTimeString([], {hour: "numeric", minute: "2-digit"})}`;
            if (!data.rows.length) {
                list.append(element("div", "specii-feed-state", "No public lobbies are open right now. Start an online lobby in GT3-Revisited, GT4-Revisited or GT4 SpecII Revisited and it will appear here."));
            } else {
                for (const lobby of data.rows) list.append(lobbyCard(lobby));
            }
        } catch (error) {
            list.replaceChildren(element("div", "specii-feed-state specii-feed-error", "The live lobby feed is temporarily unavailable. Try refreshing in a moment."));
            count.textContent = "Unable to load online lobbies";
            updated.textContent = error instanceof Error ? error.message : "Connection error";
        } finally {
            loading = false;
            refresh.disabled = false;
            refresh.textContent = "Refresh";
            list.setAttribute("aria-busy", "false");
        }
    }

    refresh.addEventListener("click", loadLobbies);
    loadLobbies();
    window.setInterval(loadLobbies, 10000);
})();
