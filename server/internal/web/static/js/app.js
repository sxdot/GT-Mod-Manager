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
            logoutButton.hidden = true;
            return;
        }

        const user = await response.json();

        accountName.textContent =
            user.username +
            (user.role === "admin" ? " (Admin)" : "");

        loginButton.hidden = true;
        logoutButton.hidden = false;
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

refreshAccount();
