"use strict";

// The My submissions page. app.js, loaded first, has the account, the upload dialog and shared helpers.
const submissionsList = document.getElementById("submissions-list");
const submissionsStatus = document.getElementById("submissions-status");
const submissionsMore = document.getElementById("submissions-more");
const submissionsRefresh = document.getElementById("submissions-refresh");
const submissionLabels = {
    pending: "Pending review",
    approved: "Approved",
    rejected: "Rejected"
};
let submissionsCursor = 0;
let submissionsRequest;

async function loadSubmissions(append = false) {
    submissionsRequest?.abort();
    const request = new AbortController();
    submissionsRequest = request;
    submissionsRefresh.disabled = true;
    submissionsMore.disabled = true;
    submissionsStatus.textContent = "Loading submissions…";
    const url = "/api/v1/me/submissions" +
        (append ? "?before=" + submissionsCursor : "");

    try {
        const response = await fetch(url, { signal: request.signal });
        const result = await response.json();
        if (request.signal.aborted) return;
        if (!response.ok) throw new Error(result.error || "Could not load submissions.");
        if (!append) submissionsList.replaceChildren();
        for (const submission of result.submissions) {
            const card = document.createElement("article");
            card.className = "submission-card";
            appendText(card, "h3", submission.name + " " + submission.version);
            appendText(card, "p", submissionLabels[submission.status] +
                " · " + gameName(submission.game) + " · " + submission.category +
                " · " + formatBytes(submission.size_bytes) +
                (submission.private ? " · Private" : ""));
            if (submission.rejection_reason) {
                appendText(card, "h4", "Moderator feedback");
                appendText(card, "p", submission.rejection_reason);
            }
            if (submission.download_available) {
                const link = appendText(card, "a", "Download ZIP");
                link.href = "/api/v1/versions/" + submission.id + "/download";
            }
            const actions = document.createElement("div");
            actions.className = "dialog-actions";
            const action = (label, className, run) => {
                const button = appendText(actions, "button", label);
                button.type = "button";
                button.className = className;
                button.addEventListener("click", () => run(button));
            };
            action("Delete", "danger-button", button => openOwnMod(submission, button, showDelete));
            action("Edit", "", button => openOwnMod(submission, button, showEdit));
            if (!uploadButton.hidden) {
                action("Upload new version", "", () => {
                    openUpload(submission);
                });
            }
            card.append(actions);
            submissionsList.append(card);
        }
        submissionsCursor = result.next;
        submissionsMore.hidden = !submissionsCursor;
        submissionsStatus.textContent = submissionsList.childElementCount ?
            "" : "You haven’t submitted any mods yet.";
    } catch (error) {
        if (!request.signal.aborted) submissionsStatus.textContent = error.message;
    } finally {
        if (!request.signal.aborted) {
            submissionsRefresh.disabled = false;
            submissionsMore.disabled = false;
        }
    }
}

// Load the list with at least this many cards.
async function loadSubmissionsUpTo(count) {
    await loadSubmissions();
    while (submissionsCursor && submissionsList.childElementCount < count) {
        const before = submissionsList.childElementCount;
        await loadSubmissions(true);
        if (submissionsList.childElementCount === before) break;
    }
}

// Reload after a change, back to the same number of cards and place in the list.
async function reloadSubmissions(notice) {
    const top = window.scrollY;
    await loadSubmissionsUpTo(submissionsList.childElementCount);
    window.scrollTo(0, top);
    if (submissionsList.childElementCount) submissionsStatus.textContent = notice;
}

const editDialog = document.getElementById("edit-dialog");
const editForm = document.getElementById("edit-form");
const editError = document.getElementById("edit-error");
const editSave = document.getElementById("edit-save");
const editCancel = document.getElementById("edit-cancel");
const editPreview = document.getElementById("edit-preview");
const editScreenshot = document.getElementById("edit-screenshot");
const editRemovePicture = document.getElementById("edit-remove-picture");
const deleteDialog = document.getElementById("delete-dialog");
const deleteError = document.getElementById("delete-error");
const deleteConfirm = document.getElementById("delete-confirm");
const deleteCancel = document.getElementById("delete-cancel");
let ownMod = null;
let ownBusy = false;
let removePicture = false;
let previewURL = "";

// The list may be old, so both dialogs start from the mod as it is now.
async function openOwnMod(submission, button, show) {
    button.disabled = true;
    try {
        const response = await fetch("/api/v1/me/submissions/" + submission.id, { cache: "no-store" });
        const result = await response.json();
        if (!response.ok) throw new Error(result.error || "Could not load the mod.");
        ownMod = result;
        show();
    } catch (error) {
        alert(error.message);
    } finally {
        button.disabled = false;
    }
}

function setOwnBusy(busy) {
    ownBusy = busy;
    [editSave, editCancel, deleteConfirm, deleteCancel].forEach(button => { button.disabled = busy; });
    editSave.textContent = busy ? "Saving…" : "Save changes";
    deleteConfirm.textContent = busy ? "Deleting…" : "Delete permanently";
}
[editDialog, deleteDialog].forEach(box => box.addEventListener("cancel", event => {
    if (ownBusy) event.preventDefault();
}));
editCancel.addEventListener("click", () => editDialog.close());
deleteCancel.addEventListener("click", () => deleteDialog.close());

function showPicture() {
    URL.revokeObjectURL(previewURL);
    previewURL = "";
    const file = editScreenshot.files[0];
    const saved = ownMod.has_screenshot && !removePicture;
    if (file) {
        previewURL = URL.createObjectURL(file);
        editPreview.src = previewURL;
    } else if (saved) {
        editPreview.src = "/api/v1/me/submissions/" + ownMod.id + "/screenshot?r=" + ownMod.revision;
    } else {
        editPreview.removeAttribute("src");
    }
    editPreview.hidden = !file && !saved;
    editRemovePicture.hidden = editPreview.hidden;
}
editScreenshot.addEventListener("change", showPicture);
editRemovePicture.addEventListener("click", () => {
    editScreenshot.value = "";
    removePicture = true;
    showPicture();
});
editDialog.addEventListener("close", () => {
    URL.revokeObjectURL(previewURL);
    previewURL = "";
});

function showEdit() {
    editForm.reset();
    editError.textContent = "";
    removePicture = false;
    const category = editForm.elements.category;
    category.querySelectorAll("[data-retired]").forEach(option => option.remove());
    if (![...category.options].some(option => option.value === ownMod.category)) {
        const option = new Option(ownMod.category, ownMod.category);
        option.dataset.retired = "";
        category.append(option);
    }
    for (const field of ["name", "category", "description", "version", "changelog", "license"]) {
        editForm.elements[field].value = ownMod[field];
    }
    document.getElementById("edit-title").textContent = "Edit " + ownMod.name;
    document.getElementById("edit-info").textContent = gameName(ownMod.game) + " · version " + ownMod.version + ". " +
        (ownMod.versions > 1 ? "Name, category and description apply to all " + ownMod.versions + " versions of this mod. " : "") +
        (ownMod.status === "approved" ? "Changes show on the website as soon as you save." : "");
    showPicture();
    editDialog.showModal();
    editDialog.scrollTop = 0;
}

editForm.addEventListener("submit", async event => {
    event.preventDefault();
    if (ownBusy) return;
    editError.textContent = "";
    const value = field => editForm.elements[field].value.trim();
    const metadata = { revision: ownMod.revision, remove_screenshot: removePicture };
    const encoder = new TextEncoder();
    for (const [field, limit] of [["name", 120], ["description", 8000], ["changelog", 4000], ["license", 160], ["version", 40], ["category", 80]]) {
        metadata[field] = value(field);
        if (encoder.encode(metadata[field]).length > limit) {
            editError.textContent = "Shorten the " + field + " to " + limit + " bytes.";
            return;
        }
    }
    const picture = editScreenshot.files[0];
    if (picture && (picture.size < 1 || picture.size > ownMod.max_screenshot_bytes || !/\.(jpe?g|png)$/i.test(picture.name))) {
        editError.textContent = "Choose a JPEG or PNG picture up to " + formatBytes(ownMod.max_screenshot_bytes) + ".";
        return;
    }
    const prefix = encoder.encode(JSON.stringify(metadata));
    setOwnBusy(true);
    try {
        const response = await fetch("/api/v1/me/submissions/" + ownMod.id, {
            method: "PUT",
            headers: {
                "Content-Type": "application/vnd.gtmods.upload",
                "X-GTMods-Edit": "1",
                "X-GTMods-Metadata-Length": String(prefix.length)
            },
            body: new Blob(picture ? [prefix, picture] : [prefix])
        });
        const result = await response.json();
        if (!response.ok) throw new Error(result.error || "Could not save the changes.");
        editDialog.close();
        reloadSubmissions(result.name + " was saved.");
    } catch (error) {
        editError.textContent = error.message;
    } finally {
        setOwnBusy(false);
    }
});

function showDelete() {
    deleteError.textContent = "";
    document.getElementById("delete-title").textContent = "Delete " + ownMod.name + "?";
    document.getElementById("delete-info").textContent = "This removes the " + gameName(ownMod.game) + " mod, " +
        (ownMod.versions > 1 ? "all " + ownMod.versions + " of its versions" : "its download") +
        " and its page from the website. It cannot be undone.";
    deleteDialog.showModal();
}

deleteConfirm.addEventListener("click", async () => {
    if (ownBusy) return;
    deleteError.textContent = "";
    setOwnBusy(true);
    try {
        const response = await fetch("/api/v1/me/mods/" + ownMod.mod_id, {
            method: "DELETE",
            headers: { "Content-Type": "application/json", "X-GTMods-Edit": "1" },
            body: JSON.stringify({ name: ownMod.name, revision: ownMod.revision, versions: ownMod.versions })
        });
        const result = await response.json();
        if (!response.ok) throw new Error(result.error || "Could not delete the mod.");
        deleteDialog.close();
        reloadSubmissions(ownMod.name + " was deleted.");
    } catch (error) {
        deleteError.textContent = error.message;
    } finally {
        setOwnBusy(false);
    }
});

// The address keeps how many cards are listed, for Back and reload.
submissionsMore.addEventListener("click", async () => {
    await loadSubmissions(true);
    const url = new URL(location.href);
    url.searchParams.set("show", submissionsList.childElementCount);
    history.replaceState(history.state, "", url);
});
submissionsRefresh.addEventListener("click", () => loadSubmissions());
uploadForm.addEventListener("uploaded", () => reloadSubmissions(""));

// The account decides which buttons a card has.
accountReady
    .then(() => loadSubmissionsUpTo(Number(new URLSearchParams(location.search).get("show")) || 0))
    .then(restoreScroll);
