"use strict";

// For pages whose list is loaded by a script: the browser restores the scroll position on Back and reload before the
// list is there. The position is kept with the page's history entry; the page calls restoreScroll once its list is in.
const restoreScroll = (() => {
    const wanted = history.state?.scroll;
    let timer;
    let moved = false;

    function save() {
        clearTimeout(timer);
        history.replaceState({ ...history.state, scroll: Math.round(window.scrollY) }, "");
    }
    window.addEventListener("scroll", () => {
        clearTimeout(timer);
        timer = setTimeout(save, 150);
    }, { passive: true });
    // Before a link is followed, in case the visitor scrolled just now.
    document.addEventListener("click", () => { if (timer) save(); }, true);
    // A visitor who has already moved on their own stays where they are.
    for (const type of ["wheel", "touchmove", "keydown"]) {
        window.addEventListener(type, () => { moved = true; }, { passive: true, once: true });
    }

    return () => {
        if (wanted > 0 && !moved) window.scrollTo(0, wanted);
    };
})();
