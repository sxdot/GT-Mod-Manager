"use strict";

// Each address downloads one mod at a time. The page asks first and says so here; the server has the last word, and
// answers with a page of its own when this script did not run.
(() => {
    const isDownload = /^\/api\/v1\/versions\/\d+\/download$/;
    let asking = false;

    function explain() {
        let dialog = document.getElementById("download-busy-dialog");
        if (!dialog) {
            dialog = document.createElement("dialog");
            dialog.id = "download-busy-dialog";
            dialog.setAttribute("aria-labelledby", "download-busy-title");
            const title = document.createElement("h2");
            title.id = "download-busy-title";
            title.textContent = "One download at a time";
            const text = document.createElement("p");
            text.textContent = "You already have a mod downloading. Wait for it to finish, then try again.";
            const shared = document.createElement("p");
            shared.textContent = "Not downloading anything? Someone who shares your internet connection may be, which is common on mobile networks. Try again in a few minutes.";
            const actions = document.createElement("div");
            actions.className = "dialog-actions";
            const close = document.createElement("button");
            close.type = "button";
            close.textContent = "OK";
            close.addEventListener("click", () => dialog.close());
            actions.append(close);
            dialog.append(title, text, shared, actions);
            document.body.append(dialog);
        }
        if (!dialog.open) dialog.showModal();
    }

    document.addEventListener("click", async event => {
        const link = event.target.closest?.("a[href]");
        if (!link || event.defaultPrevented || event.button || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
        if (link.origin !== location.origin || !isDownload.test(link.pathname)) return;
        event.preventDefault();
        if (asking) return;
        asking = true;
        let active = false;
        try {
            const response = await fetch("/api/v1/downloads/status", { cache: "no-store", signal: AbortSignal.timeout(5000) });
            active = response.ok && (await response.json()).active;
        } catch { /* the server decides */ }
        if (active) explain();
        else location.href = link.href;
        // (the next question comes after the server has seen this download)
        setTimeout(() => { asking = false; }, active ? 0 : 1000);
    });
})();
