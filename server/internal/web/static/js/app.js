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
            return;
        }

        const user = await response.json();

        accountName.textContent =
            user.username +
            (user.role === "admin" ? " (Admin)" : "");

        loginButton.hidden = true;
        document.getElementById("register-button").hidden = true;
        logoutButton.hidden = false;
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
            gt4r: "GT4-Revisited modifications"
        };

        document.getElementById("catalog-title").textContent =
            titles[game];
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
const uploadDrop = document.getElementById("upload-drop");
const uploadInput = document.getElementById("mod-archive");
const uploadFileInfo = document.getElementById("upload-file-info");
const uploadProgress = document.getElementById("upload-progress");
const uploadStatus = document.getElementById("upload-status");
const uploadError = document.getElementById("upload-error");
const uploadClose = document.getElementById("upload-close");
const uploadSubmit = document.getElementById("upload-submit");

let maxArchiveBytes = 0;
let archiveFile = null;
let activeUpload = null;

async function refreshUploadAvailability(role) {
    uploadButton.hidden = true;
    if (role !== "contributor" && role !== "admin") return;
    try {
        const response = await fetch(uploadURL);
        if (response.ok) {
            const { max_archive_bytes } = await response.json();
            maxArchiveBytes = max_archive_bytes;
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

uploadButton.addEventListener("click", () => {
    uploadForm.reset();
    showArchive(null);
    uploadProgress.hidden = true;
    uploadStatus.textContent = "";
    uploadDialog.showModal();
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
    if (encoder.encode(metadata.description.trim()).length > 8000 ||
        encoder.encode(metadata.changelog.trim()).length > 4000 ||
        encoder.encode(metadata.name.trim()).length > 120) {
        uploadError.textContent = "Shorten the name, description, or changelog to fit the byte limit.";
        return;
    }
    const prefix = encoder.encode(JSON.stringify(metadata));
    const body = new Blob([prefix, archiveFile], { type: "application/vnd.gtmods.upload" });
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
            uploadStatus.textContent = "Submitted for administrator approval.";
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
    request.open("POST", uploadURL);
    request.responseType = "json";
    request.setRequestHeader("X-GTMods-Upload", "1");
    request.setRequestHeader("X-GTMods-Metadata-Length", String(prefix.length));
    request.send(body);
});

refreshAccount();
