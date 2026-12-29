"use strict";

const dialog = document.getElementById("login-dialog");
const loginButton = document.getElementById("login-button");
const logoutButton = document.getElementById("logout-button");
const accountName = document.getElementById("account-name");
const loginForm = document.getElementById("login-form");
const loginError = document.getElementById("login-error");
const submissionsLink = document.getElementById("submissions-link");

// A link here may ask for a dialog (?dialog=login) and name the page of this site to return to after signing in
// (&next=/races). Both leave the address at once, so a reload does not ask again.
const requested = new URL(location.href);
const requestedDialog = requested.searchParams.get("dialog");
let nextPage = requested.searchParams.get("next") || "";
if (requestedDialog || nextPage) {
    requested.searchParams.delete("dialog");
    requested.searchParams.delete("next");
    history.replaceState(history.state, "", requested);
}

// Returns whether the browser is leaving for the page the visitor came to sign in for.
function goToNextPage() {
    if (!nextPage || !URL.canParse(nextPage, location.origin)) return false;
    const next = new URL(nextPage, location.origin);
    if (next.origin !== location.origin) return false;
    location.replace(next);
    return true;
}

let account = null; // who is signed in; pages hear of a change by the "accountchange" event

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
            submissionsLink.hidden = true;
            account = null;
            document.dispatchEvent(new Event("accountchange"));
            return;
        }

        const user = account = await response.json();
        document.dispatchEvent(new Event("accountchange"));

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
        submissionsLink.hidden = false;
        await refreshUploadAvailability(user.role);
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
        nextPage = "";
        dialog.close();
    });
dialog.addEventListener("cancel", () => { nextPage = ""; });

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

        if (goToNextPage()) return;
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

        // These pages belong to an account; the others only change their buttons.
        if (["/mod-manager/submissions", "/admin/moderation"].includes(location.pathname)) location.assign("/mod-manager");
        else await refreshAccount();
    } catch {
        alert("Unable to sign out. Please try again.");
    }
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
let maxScreenshots = 0;
let archiveFile = null;
let activeUpload = null;
let uploadTarget = null;

window.addEventListener("beforeunload", event => { if (activeUpload) event.preventDefault(); });

async function refreshUploadAvailability(role) {
    uploadButton.hidden = true;
    maxArchiveBytes = 0;
    maxScreenshotBytes = 0;
    if (role !== "contributor" && role !== "admin") return;
    try {
        const response = await fetch(uploadURL);
        if (response.ok) {
            const { max_archive_bytes, max_screenshot_bytes, max_screenshots } = await response.json();
            maxArchiveBytes = max_archive_bytes;
            maxScreenshotBytes = max_screenshot_bytes;
            maxScreenshots = max_screenshots;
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

// The pictures chosen in a form: small copies in order, to add, remove or put first. An item has the address of its
// picture and either the new file or, in keep, its number among the pictures the mod has already.
function picturePicker(input, list, error, limits) {
    let items = [];
    const release = item => { if (item.file) URL.revokeObjectURL(item.url); };
    function show() {
        list.replaceChildren(...items.map((item, index) => {
            const entry = document.createElement("li");
            const picture = document.createElement("img");
            picture.src = item.url;
            picture.alt = "Picture " + (index + 1);
            entry.append(picture);
            const button = (text, label, run) => {
                const element = appendText(entry, "button", text);
                element.type = "button";
                element.className = "text-button";
                element.setAttribute("aria-label", label);
                element.addEventListener("click", () => { error.textContent = ""; run(); show(); });
                return element;
            };
            if (index) {
                button("Put first", "Put picture " + (index + 1) + " first", () => { items.unshift(...items.splice(index, 1)); });
            } else {
                appendText(entry, "span", "First");
            }
            button("Remove", "Remove picture " + (index + 1), () => { items.splice(index, 1).forEach(release); }).classList.add("danger");
            return entry;
        }));
    }
    input.addEventListener("change", () => {
        const { count, bytes } = limits();
        error.textContent = "";
        for (const file of input.files) {
            if (items.length >= count) {
                error.textContent = "A mod can have at most " + count + " pictures.";
                break;
            }
            if (file.size < 1 || file.size > bytes || !/\.(jpe?g|png)$/i.test(file.name)) {
                error.textContent = file.name + " was not added. Choose JPEG or PNG pictures up to " + formatBytes(bytes) + ".";
                continue;
            }
            items.push({ file, url: URL.createObjectURL(file) });
        }
        input.value = "";
        show();
    });
    return {
        set(next) {
            items.forEach(release);
            items = next;
            error.textContent = "";
            show();
        },
        items: () => items,
        files: () => items.filter(item => item.file).map(item => item.file)
    };
}

const uploadPictures = picturePicker(screenshotInput, document.getElementById("upload-pictures"),
    document.getElementById("upload-pictures-error"), () => ({ count: maxScreenshots, bytes: maxScreenshotBytes }));
uploadForm.addEventListener("reset", () => uploadPictures.set([]));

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
    showUploadGame();
    showArchive(null);
    uploadProgress.hidden = true;
    uploadStatus.textContent = "";
    uploadDialog.showModal();
}

uploadButton.addEventListener("click", () => openUpload());

// Tourist Trophy: R-Spec reads PCSX2 packs itself, so there is no other package format to choose.
function showUploadGame() {
    const game = uploadForm.elements.game.value;
    showGameCategories(uploadForm.elements.category, game);
    const pcsx2 = uploadFormat.querySelector("[value=pcsx2]");
    pcsx2.hidden = pcsx2.disabled = !uploadTarget && game === "tt-rspec";
    if (pcsx2.disabled) uploadFormat.value = "native";
    pcsx2UploadHelp.hidden = uploadFormat.value !== "pcsx2";
}
uploadForm.elements.game.addEventListener("change", showUploadGame);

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
    const screenshots = uploadPictures.files();
    const prefix = encoder.encode(JSON.stringify(metadata));
    const body = new Blob([prefix, ...screenshots, archiveFile],
        { type: "application/vnd.gtmods.upload" });
    const request = new XMLHttpRequest();
    activeUpload = request;
    const fields = uploadForm.querySelectorAll("input, select, textarea, .picture-list button");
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
            uploadForm.dispatchEvent(new Event("uploaded"));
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
    if (screenshots.length) request.setRequestHeader("X-GTMods-Screenshot-Length", screenshots.map(file => file.size).join(","));
    request.send(body);
});


const accountReady = refreshAccount().then(() => {
    if (!loginButton.hidden) {
        if (requestedDialog === "login") loginButton.click();
        if (requestedDialog === "register") registerButton.click();
    } else if (requestedDialog === "login") {
        goToNextPage();
    }
});
// A page the browser kept in memory for Back may be from before signing in or out.
window.addEventListener("pageshow", event => { if (event.persisted) refreshAccount(); });

function appendText(container, tag, text) {
    const element = document.createElement(tag);
    element.textContent = text;
    container.append(element);
    return element;
}

function gameName(game) {
    return { "gt3r": "GT3-Revisited", "tt-rspec": "Tourist Trophy: R-Spec" }[game] || "GT4-Revisited";
}

// Leaves a category list only the game's own categories.
function showGameCategories(select, game) {
    for (const option of select.options) {
        option.hidden = option.disabled = "games" in option.dataset && !option.dataset.games.split(" ").includes(game);
    }
    if (!select.selectedOptions[0] || select.selectedOptions[0].disabled) {
        select.value = [...select.options].find(option => !option.disabled)?.value ?? "";
    }
}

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
        if (!["gt3r", "gt4r", "tt-rspec"].every(game => Number.isSafeInteger(counts[game]) && counts[game] >= 0)) return;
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
