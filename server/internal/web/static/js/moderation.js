"use strict";

// The Moderation page. app.js, loaded first, has the helpers it shares with the other pages.
const moderationList = document.getElementById("moderation-list");
const moderationStatus = document.getElementById("moderation-status");
const moderationMore = document.getElementById("moderation-more");
const moderationRefresh = document.getElementById("moderation-refresh");
const moderationURL = "/api/v1/admin/submissions";
let moderationCursor = 0;

async function loadModeration(append = false, notice = "") {
    moderationRefresh.disabled = true;
    moderationMore.disabled = true;
    moderationStatus.textContent = "Loading submissions…";
    if (!append) {
        moderationCursor = 0;
        moderationList.replaceChildren();
        moderationMore.hidden = true;
    }
    try {
        const response = await fetch(moderationURL + "?after=" + moderationCursor);
        const result = await response.json();
        if (!response.ok) throw new Error(result.error || "Could not load submissions.");
        result.submissions.forEach(renderSubmission);
        moderationCursor = result.next;
        moderationMore.hidden = !moderationCursor;
        const empty = moderationList.childElementCount ? "" : "No pending submissions.";
        moderationStatus.textContent = [notice, empty].filter(Boolean).join(" ");
    } catch (error) {
        moderationStatus.textContent = error.message;
    } finally {
        moderationRefresh.disabled = false;
        moderationMore.disabled = false;
    }
}

const rejectDialog = document.getElementById("reject-dialog");
const rejectForm = document.getElementById("reject-form");
const rejectReason = document.getElementById("reject-reason");
const rejectError = document.getElementById("reject-error");

rejectForm.addEventListener("submit", event => {
    if (event.submitter?.value === "reject" && new TextEncoder().encode(rejectReason.value.trim()).length > 512) {
        event.preventDefault();
        rejectError.textContent = "Keep the feedback within 512 bytes.";
    }
});

function requestRejection() {
    rejectForm.reset();
    rejectDialog.returnValue = "";
    rejectError.textContent = "";
    return new Promise(resolve => {
        rejectDialog.addEventListener("close", () => {
            resolve(rejectDialog.returnValue === "reject" ? rejectReason.value.trim() : null);
        }, { once: true });
        rejectDialog.showModal();
    });
}

function renderSubmission(submission) {
    const card = document.createElement("article");
    card.className = "submission-card";
    appendText(card, "h3", submission.name + " " + submission.version);
    appendText(card, "p", "Submitted by " + submission.username + " · " +
        gameName(submission.game) + " · " + submission.category + " · " +
        formatBytes(submission.size_bytes));
    if (submission.description) {
        appendText(card, "h4", "Description");
        appendText(card, "p", submission.description);
    }
    if (submission.changelog) {
        appendText(card, "h4", "Changelog");
        appendText(card, "p", submission.changelog);
    }
    const details = document.createElement("details");
    appendText(details, "summary", "SHA-256 checksum");
    appendText(details, "code", submission.sha256);
    card.append(details);

    const actions = document.createElement("div");
    actions.className = "dialog-actions";
    const download = appendText(actions, "a", "Download for review");
    const url = moderationURL + "/" + submission.id;
    if (submission.pcsx2) appendText(card, "p", submission.includes_dumps ?
        "PCSX2 texture pack · Includes dumps" : "PCSX2 texture pack · No dumps included");
    if (submission.license) appendText(card, "p", "License: " + submission.license);
    if (submission.has_screenshot) {
        const image = document.createElement("img");
        image.className = "mod-screenshot";
        image.src = url + "/screenshot";
        image.alt = submission.name + " version " + submission.version + " screenshot";
        image.loading = "lazy";
        image.decoding = "async";
        card.append(image);
    }
    download.href = url + "/download";
    const reject = appendText(actions, "button", "Reject");
    const approve = appendText(actions, "button", "Approve");
    approve.className = "primary";
    card.append(actions);
    moderationList.append(card);

    async function decide(decision) {
        let reason = "";
        if (decision === "approved") {
            if (!window.confirm("Approve and publish this ZIP for public download?")) return;
        } else {
            reason = await requestRejection();
            if (reason === null) return;
        }
        approve.disabled = true;
        reject.disabled = true;
        try {
            const response = await fetch(url + "/decision", {
                method: "POST",
                headers: {
                    "Content-Type": "application/json",
                    "X-GTMods-Moderation": "1"
                },
                body: JSON.stringify({ decision, reason })
            });
            const result = await response.json();
            if (!response.ok) throw new Error(result.error || "Could not save the decision.");
            await loadModeration(false, submission.name + " was " + decision + ".");
        } catch (error) {
            moderationStatus.textContent = error.message;
            approve.disabled = false;
            reject.disabled = false;
        }
    }

    reject.addEventListener("click", () => decide("rejected"));
    approve.addEventListener("click", () => decide("approved"));
}

moderationMore.addEventListener("click", () => loadModeration(true));
moderationRefresh.addEventListener("click", () => loadModeration());

loadModeration();
