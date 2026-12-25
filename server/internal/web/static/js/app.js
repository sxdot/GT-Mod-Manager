"use strict";

const dialog = document.getElementById("login-dialog");
const loginButton = document.getElementById("login-button");
const logoutButton = document.getElementById("logout-button");
const accountName = document.getElementById("account-name");
const loginForm = document.getElementById("login-form");
const loginError = document.getElementById("login-error");

async function refreshAccount() {
    try {
        const response = await fetch("/api/v1/auth/me");

        if (!response.ok) {
            accountName.textContent = "";
            loginButton.hidden = false;
            document.getElementById("register-button").hidden = false;
            logoutButton.hidden = true;
            uploadButton.hidden = true;
            document.getElementById("cms-link").hidden = true;
            submissionsButton.hidden = true;
            submissionsDialog.close();
            submissionsRequest?.abort();
            submissionsList.replaceChildren();
            return;
        }

        const user = await response.json();

        accountName.textContent =
            user.username +
            (user.role === "admin" ? " (Admin)" : user.moderator ? " (Moderator)" : "");

        loginButton.hidden = true;
        document.getElementById("register-button").hidden = true;
        logoutButton.hidden = false;
        const moderates = user.role === "admin" || user.moderator;
        const cmsLink = document.getElementById("cms-link");
        // A moderator's link goes to the submission queue: the catalog editor is the administrator's.
        cmsLink.hidden = !moderates;
        cmsLink.href = user.role === "admin" ? "/admin/catalog" : "/admin/moderation";
        cmsLink.textContent = user.role === "admin" ? "CMS" : "Moderation";
        submissionsButton.hidden = false;
        await refreshUploadAvailability(user.role);
        if (moderates && location.pathname === "/admin/moderation" && !moderationDialog.open) {
            moderationDialog.showModal();
            loadModeration();
        }
    } catch {
        accountName.textContent = "Connection unavailable";
    }
}

loginButton.addEventListener("click", () => {
    loginError.textContent = "";
    dialog.showModal();
});

document.getElementById("cancel-login")
    .addEventListener("click", () => {
        loginForm.reset();
        dialog.close();
    });

loginForm.addEventListener("submit", async event => {
    event.preventDefault();

    loginError.textContent = "";

    const submitButton = loginForm.querySelector(
        'button[type="submit"]'
    );

    submitButton.disabled = true;

    try {
        const response = await fetch("/api/v1/auth/login", {
            method: "POST",
            headers: {
                "Content-Type": "application/json"
            },
            body: JSON.stringify({
                identifier: document.getElementById("identifier").value,
                password: document.getElementById("password").value
            })
        });

        const result = await response.json();

        if (!response.ok) {
            loginError.textContent =
                result.error || "Login failed";
            return;
        }

        loginForm.reset();
        dialog.close();

        await refreshAccount();

    } catch {
        loginError.textContent = "Unable to contact the server.";
    } finally {
        submitButton.disabled = false;
    }
});

logoutButton.addEventListener("click", async () => {
    try {
        const response = await fetch("/api/v1/auth/logout", {
            method: "POST"
        });

        if (!response.ok) {
            throw new Error("Logout failed");
        }

        await refreshAccount();
    } catch {
        alert("Unable to sign out. Please try again.");
    }
});

document.querySelectorAll("[data-game]").forEach(button => {
    button.addEventListener("click", () => {
        const game = button.dataset.game;

        document.querySelectorAll(".filter").forEach(filter => {
            filter.classList.toggle(
                "selected",
                filter.dataset.game === game
            );
        });

        const titles = {
            all: "Latest modifications",
            gt3r: "GT3-Revisited modifications",
            gt4r: "GT4-Revisited/GT4 SpecII Revisited modifications"
        };

        document.getElementById("catalog-title").textContent =
            titles[game];
        catalogGame = game === "all" ? "" : game;
        refreshCatalog();
    });
});


const registerDialog = document.getElementById("register-dialog");
const registerForm = document.getElementById("register-form");
const registerError = document.getElementById("register-error");
const registerButton = document.getElementById("register-button");

registerButton.addEventListener("click", () => {
    registerError.textContent = "";
    registerForm.reset();
    registerDialog.showModal();
});

const requestedDialog = new URLSearchParams(location.search).get("dialog");

document.getElementById("cancel-register")
    .addEventListener("click", () => {
        registerForm.reset();
        registerDialog.close();
    });

document.getElementById("switch-to-login")
    .addEventListener("click", () => {
        registerForm.reset();
        registerDialog.close();
        loginError.textContent = "";
        dialog.showModal();
    });

registerDialog.addEventListener("close", () => {
    registerForm.reset();
    registerError.textContent = "";
});

registerForm.addEventListener("submit", async event => {
    event.preventDefault();

    registerError.textContent = "";

    const username = document.getElementById(
        "register-username"
    ).value.trim();

    const email = document.getElementById(
        "register-email"
    ).value.trim();

    const password = document.getElementById(
        "register-password"
    ).value;

    const confirmation = document.getElementById(
        "register-confirm"
    ).value;

    if (password !== confirmation) {
        registerError.textContent = "Passwords do not match.";
        return;
    }

    const passwordBytes = new TextEncoder().encode(password).length;

    if (passwordBytes < 12 || passwordBytes > 128) {
        registerError.textContent =
            "Password must be between 12 and 128 bytes.";
        return;
    }

    const submitButton = registerForm.querySelector(
        'button[type="submit"]'
    );

    submitButton.disabled = true;
    submitButton.textContent = "Creating account...";

    try {
        const response = await fetch("/api/v1/auth/register", {
            method: "POST",
            headers: {
                "Content-Type": "application/json"
            },
            body: JSON.stringify({
                username,
                email,
                password
            })
        });

        const result = await response.json();

        if (!response.ok) {
            registerError.textContent =
                result.error || "Registration failed.";
            return;
        }

        registerForm.reset();
        registerDialog.close();

        loginForm.reset();
        loginError.textContent = "";
        document.getElementById("identifier").value = username;

        dialog.showModal();

        alert("Your account has been created. You may now sign in.");

    } catch {
        registerError.textContent =
            "Unable to contact the server. Please try again.";
    } finally {
        submitButton.disabled = false;
        submitButton.textContent = "Create account";
    }
});

const uploadURL = "/api/v1/mods/upload";
const uploadDialog = document.getElementById("upload-dialog");
const uploadButton = document.getElementById("upload-button");
const uploadForm = document.getElementById("upload-form");
const uploadTitle = document.getElementById("upload-title");
const uploadNewModFields = document.getElementById("upload-new-mod-fields");
const uploadFormat = document.getElementById("mod-package-format");
const pcsx2UploadHelp = document.getElementById("pcsx2-upload-help");
const uploadDrop = document.getElementById("upload-drop");
const uploadInput = document.getElementById("mod-archive");
const screenshotInput = document.getElementById("mod-screenshot");
const uploadFileInfo = document.getElementById("upload-file-info");
const uploadProgress = document.getElementById("upload-progress");
const uploadStatus = document.getElementById("upload-status");
const uploadError = document.getElementById("upload-error");
const uploadClose = document.getElementById("upload-close");
const uploadSubmit = document.getElementById("upload-submit");

let maxArchiveBytes = 0;
let maxScreenshotBytes = 0;
let archiveFile = null;
let activeUpload = null;
let uploadTarget = null;

async function refreshUploadAvailability(role) {
    uploadButton.hidden = true;
    maxArchiveBytes = 0;
    maxScreenshotBytes = 0;
    if (role !== "contributor" && role !== "admin") return;
    try {
        const response = await fetch(uploadURL);
        if (response.ok) {
            const { max_archive_bytes, max_screenshot_bytes } = await response.json();
            maxArchiveBytes = max_archive_bytes;
            maxScreenshotBytes = max_screenshot_bytes;
            uploadButton.hidden = !(maxArchiveBytes > 0);
        }
    } catch {
        uploadButton.hidden = true;
    }
}

function formatBytes(bytes) {
    const units = ["B", "KiB", "MiB", "GiB"];
    let unit = 0;
    while (bytes >= 1024 && unit < units.length - 1) {
        bytes /= 1024;
        unit++;
    }
    return bytes.toFixed(unit === 0 ? 0 : 1) + " " + units[unit];
}

function showArchive(file) {
    archiveFile = null;
    uploadError.textContent = "";
    uploadFileInfo.textContent = "Maximum ZIP size " + formatBytes(maxArchiveBytes);
    if (!file) return;
    if (!file.name.toLowerCase().endsWith(".zip") || file.size === 0) {
        uploadError.textContent = "Choose a nonempty ZIP archive.";
    } else if (file.size > maxArchiveBytes) {
        uploadError.textContent = "The ZIP exceeds the upload size limit.";
    } else {
        archiveFile = file;
        uploadFileInfo.textContent = file.name + " · " + formatBytes(file.size);
    }
}

function openUpload(target = null) {
    uploadTarget = target;
    uploadForm.reset();
    pcsx2UploadHelp.hidden = true;
    uploadNewModFields.hidden = Boolean(target);
    uploadNewModFields.disabled = Boolean(target);
    uploadTitle.textContent = target ? "Upload a new version of " + target.name : "Upload a mod";
    showArchive(null);
    uploadProgress.hidden = true;
    uploadStatus.textContent = "";
    uploadDialog.showModal();
}

uploadButton.addEventListener("click", () => openUpload());

uploadFormat.addEventListener("change", () => {
    pcsx2UploadHelp.hidden = uploadFormat.value !== "pcsx2";
});

uploadInput.addEventListener("change", () => showArchive(uploadInput.files[0]));
uploadDrop.addEventListener("dragover", event => {
    event.preventDefault();
    if (!activeUpload) uploadDrop.classList.add("dragging");
});
uploadDrop.addEventListener("dragleave", () => uploadDrop.classList.remove("dragging"));
uploadDrop.addEventListener("drop", event => {
    event.preventDefault();
    uploadDrop.classList.remove("dragging");
    if (activeUpload) return;
    uploadInput.value = "";
    if (event.dataTransfer.files.length !== 1) {
        showArchive(null);
        uploadError.textContent = "Drop one ZIP archive at a time.";
        return;
    }
    showArchive(event.dataTransfer.files[0]);
});

uploadClose.addEventListener("click", () => {
    if (activeUpload) activeUpload.abort();
    else uploadDialog.close();
});
uploadDialog.addEventListener("cancel", event => {
    if (activeUpload) {
        event.preventDefault();
        activeUpload.abort();
    }
});

uploadForm.addEventListener("submit", event => {
    event.preventDefault();
    if (activeUpload) return;
    uploadError.textContent = "";
    uploadStatus.textContent = "";
    if (!archiveFile) {
        uploadError.textContent = "Choose a ZIP archive.";
        return;
    }

    const metadata = Object.fromEntries(new FormData(uploadForm));
    const encoder = new TextEncoder();
    if (encoder.encode((metadata.description || "").trim()).length > 8000 ||
        encoder.encode(metadata.changelog.trim()).length > 4000 ||
        encoder.encode((metadata.name || "").trim()).length > 120 ||
        encoder.encode(metadata.license.trim()).length > 160) {
        uploadError.textContent = "Shorten the name, description, changelog, or license to fit the byte limit.";
        return;
    }
    const screenshot = screenshotInput.files[0];
    if (screenshot && (screenshot.size < 1 || screenshot.size > maxScreenshotBytes ||
        !/\.(jpe?g|png)$/i.test(screenshot.name))) {
        uploadError.textContent = "Choose a JPEG or PNG screenshot up to " + formatBytes(maxScreenshotBytes) + ".";
        return;
    }
    const prefix = encoder.encode(JSON.stringify(metadata));
    const body = new Blob(screenshot ? [prefix, screenshot, archiveFile] : [prefix, archiveFile],
        { type: "application/vnd.gtmods.upload" });
    const request = new XMLHttpRequest();
    activeUpload = request;
    const fields = uploadForm.querySelectorAll("input, select, textarea");
    fields.forEach(field => { field.disabled = true; });
    uploadSubmit.disabled = true;
    uploadClose.textContent = "Cancel upload";
    uploadProgress.value = 0;
    uploadProgress.hidden = false;
    uploadStatus.textContent = "Starting upload…";

    const started = performance.now();
    request.upload.addEventListener("progress", event => {
        const fraction = Math.min(1, event.loaded / body.size);
        uploadProgress.value = fraction * 100;
        const speed = event.loaded / Math.max(0.1, (performance.now() - started) / 1000);
        const remaining = Math.ceil((body.size - event.loaded) / speed);
        const eta = Number.isFinite(remaining) ? " · " + remaining + " s remaining" : "";
        uploadStatus.textContent = Math.floor(fraction * 100) + "% · " + formatBytes(speed) + "/s" + eta;
    });
    request.upload.addEventListener("load", () => {
        uploadProgress.value = 100;
        uploadStatus.textContent = "Transfer complete. Verifying archive…";
    });
    request.addEventListener("load", () => {
        if (request.status === 201) {
            uploadForm.reset();
            showArchive(null);
            uploadStatus.textContent = request.response?.status === "approved" ?
                "Published. Your mod is now on the website." :
                "Submitted for administrator approval.";
        } else {
            uploadStatus.textContent = "";
            uploadError.textContent = request.response?.error || "The server could not accept the upload.";
        }
    });
    request.addEventListener("abort", () => {
        uploadStatus.textContent = "Upload canceled before server confirmation.";
    });
    request.addEventListener("error", () => {
        uploadStatus.textContent = "";
        uploadError.textContent = "The connection ended before the server confirmed submission.";
    });
    request.addEventListener("loadend", () => {
        activeUpload = null;
        fields.forEach(field => { field.disabled = false; });
        uploadSubmit.disabled = false;
        uploadClose.textContent = "Close";
        uploadProgress.hidden = true;
    });
    const endpoint = uploadTarget ?
        "/api/v1/mods/" + uploadTarget.mod_id + "/versions" : uploadURL;
    request.open("POST", endpoint);
    request.responseType = "json";
    request.setRequestHeader("X-GTMods-Upload", "1");
    request.setRequestHeader("X-GTMods-Metadata-Length", String(prefix.length));
    if (screenshot) request.setRequestHeader("X-GTMods-Screenshot-Length", String(screenshot.size));
    request.send(body);
});


const moderationDialog = document.getElementById("moderation-dialog");
const moderationList = document.getElementById("moderation-list");
const moderationStatus = document.getElementById("moderation-status");
const moderationMore = document.getElementById("moderation-more");
const moderationRefresh = document.getElementById("moderation-refresh");
const moderationURL = "/api/v1/admin/submissions";
let moderationCursor = 0;

function appendText(container, tag, text) {
    const element = document.createElement(tag);
    element.textContent = text;
    container.append(element);
    return element;
}

function gameName(game) {
    return game === "gt3r" ? "GT3-Revisited" : "GT4-Revisited";
}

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
            await Promise.all([
                loadModeration(false, submission.name + " was " + decision + "."),
                refreshCatalog()
            ]);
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

const catalogSearch = document.getElementById("catalog-search");
const catalogResults = document.getElementById("catalog-results");
const catalogStatus = document.getElementById("catalog-status");
const catalogMore = document.getElementById("catalog-more");
let catalogGame = "";
let catalogCategory = "";
let catalogMake = "";
let catalogCollection = "";
let catalogRequest;
let searchTimer;

async function refreshCatalog(append = false) {
    catalogRequest?.abort();
    const request = new AbortController();
    catalogRequest = request;
    const query = new URLSearchParams({
        game: catalogGame,
        category: catalogCategory,
        make: catalogMake,
        collection: catalogCollection,
        q: catalogSearch.value.trim()
    });
    if (append) query.set("before", catalogMore.dataset.next);
    catalogMore.hidden = true;
    try {
        const response = await fetch("/api/v1/mods?" + query, { signal: request.signal });
        if (!response.ok) throw new Error();
        const versions = await response.json();
        if (request.signal.aborted) return;
        if (!append) catalogResults.replaceChildren();
        const next = response.headers.get("X-GTMods-Next-Cursor");
        catalogMore.dataset.next = next || "";
        if (next) catalogMore.href = "/?before=" + next + "#catalog-results";
        catalogMore.hidden = !next;
        catalogStatus.textContent = catalogResults.childElementCount || versions.length ?
            "" : "No approved mods match these filters.";
        versions.forEach(version => {
            const card = document.createElement("article");
            card.className = "submission-card";
            const title = appendText(card, "h3", "");
            const details = appendText(title, "a", version.name);
            details.href = "/mods/" + encodeURIComponent(version.game) + "/" + encodeURIComponent(version.slug);
            title.append(" " + version.version);
            appendText(card, "p", gameName(version.game) + " · " + (version.category_label || version.category) + (version.make_label ? " · " + version.make_label : "") + (version.pcsx2 ? " · PCSX2 texture pack" : ""));
            if (version.description) appendText(card, "p", version.description);
            const download = appendText(card, "a", "Download ZIP");
            download.href = "/api/v1/versions/" + version.id + "/download";
            catalogResults.append(card);
        });
    } catch {
        if (request.signal.aborted) return;
        if (!append) catalogResults.replaceChildren();
        catalogMore.hidden = !append;
        catalogStatus.textContent = "Unable to load the catalog.";
    }
}

catalogMore.addEventListener("click", event => {
    event.preventDefault();
    refreshCatalog(true);
});

// One category or collection at a time; Cars and collections expand into their makes.
function showSidebarSelection() {
    const parent = catalogCollection || catalogCategory;
    document.querySelectorAll("[data-category]").forEach(option => {
        option.classList.toggle("selected", !catalogCollection && option.dataset.category === catalogCategory);
    });
    document.querySelectorAll("[data-collection]").forEach(option => {
        option.classList.toggle("selected", option.dataset.collection === catalogCollection);
    });
    document.querySelectorAll(".submenu").forEach(menu => {
        menu.hidden = menu.dataset.parent !== parent;
        menu.querySelectorAll("[data-make]").forEach(option => {
            option.classList.toggle("selected", !menu.hidden && option.dataset.make === catalogMake);
        });
    });
}
document.querySelectorAll("[data-category]").forEach(button => {
    button.addEventListener("click", () => {
        catalogCategory = button.dataset.category;
        catalogCollection = catalogMake = "";
        showSidebarSelection();
        refreshCatalog();
    });
});
document.querySelectorAll("[data-collection]").forEach(button => {
    button.addEventListener("click", () => {
        catalogCollection = button.dataset.collection;
        catalogCategory = catalogMake = "";
        showSidebarSelection();
        refreshCatalog();
    });
});
document.querySelectorAll("[data-make]").forEach(button => {
    button.addEventListener("click", () => {
        catalogMake = catalogMake === button.dataset.make ? "" : button.dataset.make;
        showSidebarSelection();
        refreshCatalog();
    });
});
catalogSearch.addEventListener("input", () => {
    clearTimeout(searchTimer);
    searchTimer = setTimeout(refreshCatalog, 200);
});

const submissionsButton = document.getElementById("submissions-button");
const submissionsDialog = document.getElementById("submissions-dialog");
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
                    submissionsDialog.close();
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

// Reload after a change, back to the same number of cards and place in the list.
async function reloadSubmissions(notice) {
    const count = submissionsList.childElementCount;
    const top = submissionsDialog.scrollTop;
    await loadSubmissions();
    while (submissionsCursor && submissionsList.childElementCount < count) {
        const before = submissionsList.childElementCount;
        await loadSubmissions(true);
        if (submissionsList.childElementCount === before) break;
    }
    submissionsDialog.scrollTop = top;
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
        if (!submissionsDialog.open) return;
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
        refreshCatalog();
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
        refreshCatalog();
        refreshModCounts();
    } catch (error) {
        deleteError.textContent = error.message;
    } finally {
        setOwnBusy(false);
    }
});

submissionsButton.addEventListener("click", () => {
    submissionsDialog.showModal();
    loadSubmissions();
});
submissionsMore.addEventListener("click", () => loadSubmissions(true));
submissionsRefresh.addEventListener("click", () => loadSubmissions());

// A link may ask for the sign-in or register dialog; skip it when already signed in.
refreshAccount().then(() => {
    if (!loginButton.hidden) {
        if (requestedDialog === "login") loginButton.click();
        if (requestedDialog === "register") registerButton.click();
    }
    if (requestedDialog === "login" || requestedDialog === "register") {
        const url = new URL(location.href);
        url.searchParams.delete("dialog");
        history.replaceState(null, "", url);
    }
});

// Keep the server-rendered totals current without a catalog reload.
let modCountsLoading = false;
async function refreshModCounts() {
    if (modCountsLoading || !document.querySelector("[data-mod-count]")) return;
    modCountsLoading = true;
    try {
        const response = await fetch("/api/v1/mod-counts", {
            cache: "no-store", signal: AbortSignal.timeout(10000)
        });
        if (!response.ok) return;
        const counts = await response.json();
        if (!["gt3r", "gt4r"].every(game => Number.isSafeInteger(counts[game]) && counts[game] >= 0)) return;
        document.querySelectorAll("[data-mod-count]").forEach(element => {
            const count = counts[element.dataset.modCount];
            element.textContent = `${count} ${count === 1 ? "Mod" : "Mods"}`;
        });
    } catch {
        // Retain the last successful totals and retry on the next interval.
    } finally {
        modCountsLoading = false;
    }
}
refreshModCounts();
setInterval(refreshModCounts, 30000);
window.addEventListener("pageshow", refreshModCounts);
document.addEventListener("visibilitychange", () => {
    if (!document.hidden) refreshModCounts();
});
