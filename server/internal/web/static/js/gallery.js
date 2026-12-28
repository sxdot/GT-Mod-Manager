"use strict";

// Several pictures of one mod, one at a time, with buttons for the previous and the next. The mod page has the
// pictures in its HTML; the moderation page makes them with createGallery.
function setUpGallery(gallery) {
    const pictures = [...gallery.querySelectorAll("img")];
    const count = gallery.querySelector(".gallery-count");
    let shown = 0;
    const show = index => {
        shown = (index + pictures.length) % pictures.length;
        pictures.forEach((picture, i) => { picture.hidden = i !== shown; });
        count.textContent = (shown + 1) + " / " + pictures.length;
    };
    gallery.querySelector(".gallery-previous").addEventListener("click", () => show(shown - 1));
    gallery.querySelector(".gallery-next").addEventListener("click", () => show(shown + 1));
    gallery.addEventListener("keydown", event => {
        if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return;
        event.preventDefault();
        show(shown + (event.key === "ArrowLeft" ? -1 : 1));
    });
    show(0);
}

function createGallery(urls, alt) {
    const pictures = urls.map((url, i) => {
        const picture = document.createElement("img");
        picture.className = "mod-screenshot";
        picture.loading = "lazy";
        picture.decoding = "async";
        picture.hidden = i > 0;
        picture.alt = alt + (urls.length > 1 ? " " + (i + 1) : "");
        picture.src = url;
        return picture;
    });
    if (pictures.length === 1) return pictures[0];
    const gallery = document.createElement("div");
    gallery.className = "gallery";
    const button = (className, label, text) => {
        const element = document.createElement("button");
        element.type = "button";
        element.className = "gallery-button " + className;
        element.setAttribute("aria-label", label);
        element.textContent = text;
        return element;
    };
    const count = document.createElement("span");
    count.className = "gallery-count";
    count.setAttribute("role", "status");
    gallery.append(...pictures, button("gallery-previous", "Previous picture", "\u2039"),
        button("gallery-next", "Next picture", "\u203a"), count);
    setUpGallery(gallery);
    return gallery;
}

document.querySelectorAll(".gallery").forEach(setUpGallery);
