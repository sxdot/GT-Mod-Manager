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
            return;
        }

        const user = await response.json();

        accountName.textContent =
            user.username +
            (user.role === "admin" ? " (Admin)" : "");

        loginButton.hidden = true;
        document.getElementById("register-button").hidden = true;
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
