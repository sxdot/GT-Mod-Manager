"use strict";

// The stars on a mod's page: its average, and the visitor's own vote once they are signed in.
const rating = document.getElementById("rating");
const ratingStars = document.getElementById("rating-stars");
const ratingLogin = document.getElementById("rating-login");
const ratingRemove = document.getElementById("rating-remove");
const ratingStatus = document.getElementById("rating-status");
const ratingChoices = [...ratingStars.querySelectorAll("input")];
let savedStars = 0; // the vote the site has

function showVote(stars) {
    for (const choice of ratingChoices) {
        choice.checked = Number(choice.value) === stars;
        choice.parentElement.classList.toggle("on", Number(choice.value) <= stars);
    }
    ratingRemove.hidden = !stars;
}

function showRating(answer) {
    savedStars = answer.yours;
    showVote(savedStars);
    const average = document.getElementById("rating-average");
    average.replaceChildren();
    if (!answer.votes) {
        appendText(average, "span", "Not rated yet").className = "stars-count";
        return;
    }
    const stars = appendText(average, "span", "");
    stars.className = "stars";
    stars.setAttribute("role", "img");
    stars.setAttribute("aria-label", answer.rating + " out of 5 stars");
    appendText(stars, "span", "").style.width = answer.rating * 20 + "%";
    average.append(" ");
    appendText(average, "span", answer.rating + " · " + answer.votes + (answer.votes === 1 ? " vote" : " votes")).className = "stars-count";
}

async function loadVote() {
    ratingLogin.hidden = Boolean(account);
    ratingStars.hidden = !account;
    ratingStars.disabled = true;
    ratingStatus.textContent = "";
    if (!account) return;
    try {
        const response = await fetch(rating.dataset.url, { cache: "no-store" });
        if (!response.ok) throw new Error();
        const answer = await response.json();
        showRating(answer);
        ratingStars.disabled = answer.own;
        if (answer.own) ratingStatus.textContent = "You cannot rate your own mod.";
    } catch {
        ratingStatus.textContent = "Your rating could not be loaded.";
    }
}

async function vote(stars) {
    const focused = document.activeElement;
    showVote(stars);
    ratingStars.disabled = true;
    ratingStatus.textContent = "Saving…";
    try {
        const response = await fetch(rating.dataset.url, {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ stars })
        });
        const answer = await response.json();
        if (!response.ok) throw new Error(answer.error);
        showRating(answer);
        ratingStatus.textContent = stars ? "Saved. Thank you!" : "Your rating was removed.";
    } catch (error) {
        showVote(savedStars);
        ratingStatus.textContent = error instanceof TypeError || !error.message ? "Unable to contact the server." : error.message;
    }
    ratingStars.disabled = false;
    if (ratingStars.contains(focused)) (focused.hidden ? ratingChoices[0] : focused).focus({ preventScroll: true });
}

// The arrow keys go through the stars without voting for each on the way: a vote is a click, Space or Enter.
let byArrow = false;
ratingStars.addEventListener("keydown", event => {
    byArrow = event.key.startsWith("Arrow");
    if (event.key === "Enter" || event.key === " ") {
        event.preventDefault();
        const chosen = ratingChoices.find(choice => choice === document.activeElement);
        if (chosen) vote(Number(chosen.value));
    }
});
ratingStars.addEventListener("pointerdown", () => { byArrow = false; });
ratingStars.addEventListener("change", event => {
    const stars = Number(event.target.value);
    if (!byArrow) return vote(stars);
    showVote(stars);
    ratingStatus.textContent = "Press Enter to save.";
});
ratingStars.addEventListener("focusout", event => {
    if (!ratingStars.disabled && !ratingStars.contains(event.relatedTarget)) showVote(savedStars);
});
ratingRemove.addEventListener("click", () => vote(0));
ratingLogin.addEventListener("click", () => loginButton.click());
let accountKnown = false;
accountReady.then(() => { accountKnown = true; loadVote(); });
document.addEventListener("accountchange", () => { if (accountKnown) loadVote(); });
