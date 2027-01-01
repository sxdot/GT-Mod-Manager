"use strict";

// Search and filters on the Discover page. The server makes the list from the page's address, and every filter is a
// link, so the page works by loading a new one. This script swaps in only the filters and the list instead, and keeps
// the address and the browser's history the same as if the page had been loaded.
const catalogForm = document.getElementById("catalog-form");
const catalogSearch = document.getElementById("catalog-search");
const catalogMain = document.querySelector(".layout > main");
const catalogStatus = document.getElementById("catalog-status");
let shownQuery = location.search; // of the address whose list is on the page
let catalogRequest;
let searchTimer;
let typing = false; // one search typed letter by letter is one step for Back
let scrollTimer;

// Returns whether the address's list is now on the page.
async function showCatalog() {
    catalogRequest?.abort();
    const request = catalogRequest = new AbortController();
    const query = shownQuery = location.search;
    const params = new URLSearchParams(query);
    for (const name of ["game", "category", "collection", "make", "user", "sort"]) {
        catalogForm.elements[name].value = params.get(name) || "";
    }
    // The list of uploaders is alphabetical.
    document.getElementById("catalog-sort").hidden = params.get("by") === "user" && !params.get("user") && !params.get("q");
    try {
        const response = await fetch("/mod-manager/results" + query, { signal: request.signal });
        if (!response.ok) throw new Error();
        const page = new DOMParser().parseFromString(await response.text(), "text/html");
        if (request.signal.aborted) return false;
        const filters = [...document.querySelectorAll("#catalog-filters a")];
        const focused = filters.indexOf(document.activeElement);
        const label = filters[focused]?.firstChild.textContent.trim();
        const narrowed = catalogMain.classList.contains("narrowed");
        const place = catalogForm.getBoundingClientRect().top;
        for (const id of ["catalog-filters", "filters-chosen", "catalog-title", "catalog-count", "catalog-results", "catalog-more"]) {
            document.getElementById(id).replaceWith(page.getElementById(id));
        }
        // The banner is small while looking for something. The search box stays where it is on the screen if it can.
        catalogMain.classList.toggle("narrowed", "narrowed" in document.getElementById("catalog-filters").dataset);
        if (narrowed !== catalogMain.classList.contains("narrowed")) {
            window.scrollBy(0, catalogForm.getBoundingClientRect().top - place);
        }
        if (label) {
            [...document.querySelectorAll("#catalog-filters a")]
                .find(link => link.firstChild.textContent.trim() === label)?.focus({ preventScroll: true });
        }
        catalogStatus.textContent = page.getElementById("catalog-status").textContent;
        document.title = page.title;
        document.querySelectorAll(".game-card").forEach(card => {
            card.href = document.querySelector(`#catalog-filters [data-game="${card.dataset.game}"]`).href;
        });
        return true;
    } catch {
        if (request.signal.aborted) return false;
        document.getElementById("catalog-results").replaceChildren();
        document.getElementById("catalog-count").textContent = "";
        document.getElementById("catalog-more").hidden = true;
        catalogStatus.textContent = "Unable to load the catalog. Reload the page to try again.";
        return false;
    }
}

function saveScroll() {
    clearTimeout(scrollTimer);
    history.replaceState({ ...history.state, scroll: Math.round(window.scrollY) }, "");
}
window.addEventListener("scroll", () => {
    clearTimeout(scrollTimer);
    scrollTimer = setTimeout(saveScroll, 150);
}, { passive: true });

function visit(url, step) {
    if (step && new URL(url, location.href).search !== location.search) {
        saveScroll();
        history.pushState(null, "", url);
    } else {
        history.replaceState(history.state, "", url);
    }
    return showCatalog();
}

document.addEventListener("click", async event => {
    const link = event.target.closest("#catalog-filters a, .game-card, .uploader, #catalog-more");
    if (!link || event.button !== 0 || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
    event.preventDefault();
    clearTimeout(searchTimer);
    typing = false;
    if (link.id === "catalog-more") {
        const count = document.getElementById("catalog-results").childElementCount;
        const grows = new URL(link.href).searchParams.get("skip") === new URLSearchParams(location.search).get("skip");
        if (!await visit(link.href, !grows)) return;
        const results = document.getElementById("catalog-results");
        if (grows) results.children[count]?.querySelector("a").focus({ preventScroll: true });
        else document.getElementById("catalog-title").scrollIntoView();
        return;
    }
    if (!await visit(link.href, true)) return;
    // The list may be below the window; without this the click seems to do nothing.
    const title = document.getElementById("catalog-title");
    if (title.getBoundingClientRect().top > window.innerHeight * 0.6) title.scrollIntoView();
});

function search() {
    clearTimeout(searchTimer);
    const query = new URLSearchParams();
    for (const [name, value] of new FormData(catalogForm)) {
        if (value.trim()) query.set(name, value.trim());
    }
    query.sort();
    visit("/mod-manager" + (query.size ? "?" + query : ""), !typing);
}
catalogSearch.addEventListener("input", () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(() => {
        search();
        typing = true;
    }, 200);
});
catalogForm.elements.sort.addEventListener("change", () => {
    typing = false;
    search();
});
catalogSearch.addEventListener("blur", () => { typing = false; });
catalogForm.addEventListener("submit", event => {
    event.preventDefault();
    search();
    typing = false;
});

window.addEventListener("popstate", async event => {
    if (location.search === shownQuery) return; // only the #part changed
    clearTimeout(searchTimer);
    typing = false;
    catalogSearch.value = new URLSearchParams(location.search).get("q") || "";
    const scroll = event.state?.scroll || 0;
    if (await showCatalog()) window.scrollTo(0, scroll);
});
