// Checks in a real browser that Back, Forward, reload and shared links keep the visitor's place.
//
//   node navigation.mjs <gtmodrepo>          a throwaway site with test mods and test accounts
//   SITE=http://host node navigation.mjs     a running site, signed out and without changing anything
//
// Needs playwright-core (npm install --no-save playwright-core) and Chrome (or CHROME=/path/to/chromium).
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync, truncateSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { crc32 } from "node:zlib";
import { chromium } from "playwright-core";

const password = "browser-test-password";
let site = process.env.SITE;
let server;
let dir;

async function startSite(binary) {
    dir = mkdtempSync(join(tmpdir(), "gtmodrepo-"));
    const port = 18090;
    site = `http://localhost:${port}`;
    const database = join(dir, "repository.db");
    server = spawn(binary, [], {
        stdio: ["ignore", "ignore", "inherit"],
        env: {
            PATH: process.env.PATH, LISTEN_ADDR: `127.0.0.1:${port}`, PUBLIC_URL: site, DATA_DIR: dir, DATABASE_PATH: database,
            ENABLE_UPLOADS: "true", MIN_FREE_BYTES: "1", ALLOW_REGISTRATION: "true", ANALYTICS_GEOIP: "off", AUTO_APPROVE_USERS: "boss",
        },
    });
    for (let attempt = 0; ; attempt++) {
        if (await fetch(site + "/api/v1/health").then(r => r.ok, () => false)) break;
        assert(attempt < 100, "the server did not start");
        await new Promise(resolve => setTimeout(resolve, 100));
    }
    for (const username of ["driver", "boss"]) {
        const response = await fetch(site + "/api/v1/auth/register", {
            method: "POST",
            headers: { "Content-Type": "application/json", Origin: site },
            body: JSON.stringify({ username, email: username + "@example.com", password }),
        });
        assert(response.ok, `register ${username}: ${await response.text()}`);
    }
    const db = new DatabaseSync(database, { timeout: 5000 });
    db.exec("UPDATE users SET role = 'admin' WHERE username = 'boss'; BEGIN");
    const mod = db.prepare("INSERT INTO mods(id,user_id,name,slug,description,game,category,status) VALUES(?,?,?,?,?,?,?,'approved')");
    const version = db.prepare("INSERT INTO mod_versions(mod_id,version,filename,storage_path,size_bytes,sha256,status) VALUES(?,'1.0','a.zip',?,1,'',?)");
    const driver = db.prepare("SELECT id FROM users WHERE username = 'driver'").get().id;
    for (let i = 1; i <= 160; i++) {
        const skyline = i % 2;
        mod.run(i, driver, skyline ? `Nissan Skyline ${i}` : `Ferrari F40 ${i}`, `mod-${i}`, "A test car.\nWith two lines.", i % 4 < 2 ? "gt4r" : "gt3r", "cars");
        version.run(i, `mods/${i}.zip`, "approved");
    }
    db.exec("INSERT INTO mods(id,user_id,name,slug,game,category) SELECT 500, id, 'Waiting mod', 'waiting-mod', 'gt3r', 'cars' FROM users WHERE username = 'driver'");
    version.run(500, "mods/500.zip", "pending");
    const race = db.prepare("INSERT INTO race_events(id,user_id,title,game,description,starts_at,timezone,capacity) SELECT ?, id, ?, 'gt4r', 'Laps', ?, 'UTC', 0 FROM users WHERE username = 'boss'");
    for (let i = 1; i <= 12; i++) race.run(i, `Test race ${i}`, Math.floor(Date.now() / 1000) + i * 86400);
    db.exec("COMMIT");
    db.close();
}

// A ZIP archive with one uncompressed file.
function zip(name, text) {
    const data = Buffer.from(text), path = Buffer.from(name);
    const fields = Buffer.alloc(26); // version, flags, method, time, date, checksum, sizes, lengths
    fields.writeUInt16LE(20, 0);
    fields.writeUInt16LE(0x5c21, 8);
    fields.writeUInt32LE(crc32(data), 10);
    fields.writeUInt32LE(data.length, 14);
    fields.writeUInt32LE(data.length, 18);
    fields.writeUInt16LE(path.length, 22);
    const local = Buffer.concat([Buffer.from("PK\x03\x04"), fields, path, data]);
    const central = Buffer.concat([Buffer.from("PK\x01\x02"), Buffer.from([20, 0]), fields, Buffer.alloc(14), path]);
    const end = Buffer.alloc(18);
    end.writeUInt16LE(1, 4);
    end.writeUInt16LE(1, 6);
    end.writeUInt32LE(central.length, 8);
    end.writeUInt32LE(local.length, 12);
    return Buffer.concat([local, central, Buffer.from("PK\x05\x06"), end]);
}

const executablePath = process.env.CHROME;
let browser;
const errors = [];
const results = page => page.locator("#catalog-results article").count();
const first = page => page.locator("#catalog-results h3").first(page).textContent();
const scroll = page => page.evaluate(() => Math.round(scrollY));
const settle = page => page.waitForTimeout(500);
const near = (got, want, what) => assert(Math.abs(got - want) <= 40, `${what}: at ${got}, wanted ${want}`);

async function newPage(options = {}) {
    // (a browser that calls itself headless counts as a bot, whose downloads are not counted)
    const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36";
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, userAgent, ...options });
    const page = await context.newPage();
    page.setDefaultTimeout(15000);
    page.on("pageerror", error => errors.push(`${page.url()}: ${error}`));
    return page;
}

async function search(page, text) {
    await page.locator("#catalog-search").pressSequentially(text, { delay: 30 });
    await page.waitForFunction(q => new URLSearchParams(location.search).get("q") === q && document.title.startsWith(q), text);
}

async function signIn(page, username) {
    await page.locator("#identifier").fill(username);
    await page.locator("#password").fill(password);
    await page.locator("#login-form button[type=submit]").click();
}

const tests = {
    async "search, result, Back, Forward, reload"(page) {
        await page.goto(site + "/mod-manager");
        await search(page, "skyline");
        const [count, title, url] = [await results(page), await first(page), page.url()];
        assert(count > 5 && /skyline/i.test(title));
        const link = page.locator("#catalog-results h3 a").nth(5);
        await link.scrollIntoViewIfNeeded();
        await page.mouse.wheel(0, 300);
        await settle(page);
        const at = await scroll(page);
        assert(at > 100);
        await link.click();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await settle(page);
        assert.equal(page.url(), url);
        assert.equal(await page.locator("#catalog-search").inputValue(), "skyline");
        assert.deepEqual([await results(page), await first(page)], [count, title]);
        near(await scroll(page), at, "scroll after Back");
        await page.goForward();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await page.reload();
        await settle(page);
        assert.deepEqual([await results(page), await first(page)], [count, title]);
        near(await scroll(page), at, "scroll after reload");
        await page.evaluate(() => scrollTo(0, 0));
        await page.goBack(); // the whole word was one step
        await page.waitForFunction(() => !location.search && document.querySelectorAll("#catalog-results article").length === 50);
        assert.equal(await page.locator("#catalog-search").inputValue(), "");
        await page.goForward();
        await page.waitForFunction(n => document.querySelectorAll("#catalog-results article").length === n, count);
        assert.equal(await page.locator("#catalog-search").inputValue(), "skyline");
        const shared = await page.context().newPage();
        await shared.goto(url);
        assert.equal(await shared.locator("#catalog-results h3").first(page).textContent(), title);
        await shared.close();
    },
    async "stars: sign in, vote, change, sort, remove"(page) {
        const filled = () => page.locator("#rating .rating-choices label.on").count();
        const said = text => page.waitForFunction(t => document.getElementById("rating-status").textContent.startsWith(t), text);
        await page.setExtraHTTPHeaders({ "X-Forwarded-For": "203.0.113.9" }); // (another visitor: sign-ins are limited)
        await page.goto(site + "/mods/gt4r/mod-8");
        await page.locator("#rating-login").click();
        await signIn(page, "boss");
        await page.waitForFunction(() => !document.getElementById("rating-stars").disabled);
        assert.match(await page.locator("#rating-average").textContent(), /Not rated yet/);
        await page.locator("#rating-stars label").nth(3).click();
        await said("Saved");
        assert.match(await page.locator("#rating-average").textContent(), /4 · 1 vote$/);
        assert.equal(await filled(), 4);
        // The arrows only choose; Enter saves.
        await page.keyboard.press("ArrowRight");
        await said("Press Enter");
        assert.equal(await filled(), 5);
        assert.match(await page.locator("#rating-average").textContent(), /4 · 1 vote$/);
        await page.keyboard.press("Enter");
        await said("Saved");
        assert.match(await page.locator("#rating-average").textContent(), /5 · 1 vote$/);
        await page.reload();
        await page.waitForFunction(() => !document.getElementById("rating-stars").disabled);
        assert.equal(await filled(), 5);
        assert.match(await page.locator("#rating-average").textContent(), /5 · 1 vote$/);
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-sort select").selectOption("rated");
        await page.waitForURL("**/mod-manager?sort=rated");
        await page.waitForFunction(() => document.querySelector("#catalog-results h3 a").textContent === "Ferrari F40 8");
        assert.equal(await page.locator("#catalog-results article").first().locator(".stars").getAttribute("aria-label"), "5 out of 5 stars");
        assert.match(await page.locator("#catalog-results article").nth(1).textContent(), /Not rated yet/);
        await page.goto(site + "/mods/gt4r/mod-8");
        await page.locator("#rating-remove").click();
        await said("Your rating was removed");
        assert.equal(await filled(), 0);
        await page.locator("#logout-button").click();
        await page.locator("#rating-login").waitFor();
        assert(!await page.locator("#rating-stars").isVisible());
        // Nobody rates their own mod.
        await page.locator("#rating-login").click();
        await signIn(page, "driver");
        await said("You cannot rate your own mod");
        assert(await page.locator("#rating-stars input").first().isDisabled());
        await page.locator("#logout-button").click();
    },
    async "filters are steps and links"(page) {
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-filters a", { hasText: "Cars" }).click();
        await page.waitForURL("**/mod-manager?category=cars");
        await page.locator("#catalog-filters a.make", { hasText: "Nissan" }).click();
        await page.waitForFunction(() => document.querySelector(".make.selected") && !/Ferrari/.test(document.querySelector("#catalog-results").textContent));
        await page.locator(".game-card.gt3").click();
        await page.waitForURL("**/mod-manager?category=cars&game=gt3r&make=nissan");
        await page.waitForFunction(() => document.getElementById("catalog-title").textContent === "GT3 Race Edition modifications");
        await page.goBack();
        await page.waitForFunction(() => document.getElementById("catalog-title").textContent === "Latest modifications");
        assert.equal(await page.locator(".make.selected").count(), 1);
        await page.goBack();
        await page.waitForFunction(() => !document.querySelector(".make.selected"));
        assert.match(await page.locator("#catalog-filters .category.selected").textContent(), /Cars/);
        const [tab] = await Promise.all([
            page.context().waitForEvent("page"),
            page.locator(".game-card.gt4").click({ modifiers: ["ControlOrMeta"] }),
        ]);
        await tab.waitForURL("**/mod-manager?category=cars&game=gt4r");
        await tab.close();
        assert(!page.url().includes("game="));
    },
    async "By User"(page) {
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-filters a", { hasText: "By User" }).click();
        await page.waitForURL("**/mod-manager?by=user");
        const uploader = page.locator("#catalog-results .uploader").first();
        await uploader.waitFor();
        const name = (await uploader.evaluate(link => link.firstChild.textContent)).trim();
        await uploader.click();
        await page.waitForURL("**/mod-manager?user=" + name);
        await page.locator("#catalog-results .mod-row").first().waitFor();
        assert.equal(await page.locator("#catalog-title").textContent(), "Mods by " + name);
        assert.equal(await page.locator("#catalog-results").getByText("Download ZIP").count(), 0);
        await page.locator("#catalog-results h3 a").first().click();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await page.locator("#catalog-results .mod-row").first().waitFor();
        await page.goBack();
        await uploader.waitFor();
        await page.locator("#catalog-filters a", { hasText: "All modifications" }).click();
        await page.waitForFunction(() => !location.search && document.querySelector("#catalog-results .submission-card"));
    },
    async "Load more survives Back"(page) {
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-more").click();
        await page.waitForFunction(() => document.querySelectorAll("#catalog-results article").length === 100);
        const link = page.locator("#catalog-results h3 a").nth(90);
        const name = await link.textContent();
        await link.scrollIntoViewIfNeeded();
        await settle(page);
        const at = await scroll(page);
        await link.click();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await settle(page);
        assert.equal(await results(page), 100);
        assert.equal(await page.locator("#catalog-results h3 a").nth(90).textContent(), name);
        near(await scroll(page), at, "scroll after Load more and Back");
        await page.goBack(); // more of the same list is not a step
        assert(!page.url().includes("/mod-manager"));
    },
    async "sorting"(page) {
        await page.goto(site + "/mod-manager?category=cars");
        await page.locator("#catalog-sort select").selectOption("name");
        await page.waitForURL("**/mod-manager?category=cars&sort=name");
        await page.waitForFunction(() => /^Showing 50 of \d+ mods$/.test(document.getElementById("catalog-count").textContent)
            && document.getElementById("catalog-title").textContent === "All modifications");
        const name = await first(page);
        await page.locator("#catalog-more").click();
        await page.waitForFunction(() => document.querySelectorAll("#catalog-results article").length === 100);
        assert.equal(await first(page), name);
        await page.goBack();
        await page.waitForFunction(() => document.getElementById("catalog-title").textContent === "Latest modifications");
        assert.equal(await page.locator("#catalog-sort select").inputValue(), "");
        await page.goForward();
        await page.waitForFunction(() => document.getElementById("catalog-title").textContent === "All modifications");
        assert.equal(await page.locator("#catalog-sort select").inputValue(), "name");
        assert.equal(await results(page), 100);
    },
    async "phone"() {
        const page = await newPage({ viewport: { width: 375, height: 812 }, isMobile: true, hasTouch: true });
        await page.goto(site + "/mod-manager");
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "the page is wider than the phone");
        await page.locator(".filters-button").tap();
        await page.locator("#catalog-filters a", { hasText: "Cars" }).tap();
        await page.locator("#catalog-filters a.make", { hasText: "Nissan" }).tap();
        await page.waitForURL("**/mod-manager?category=cars&make=nissan"); // the next link keeps the make
        await page.locator("#catalog-filters a.make.selected", { hasText: "Nissan" }).waitFor();
        await page.locator("#catalog-filters a", { hasText: "GT3 Race Edition" }).tap();
        await page.waitForURL("**/mod-manager?category=cars&game=gt3r&make=nissan");
        await page.locator(".filters-done").tap();
        await page.locator("#filters").waitFor({ state: "hidden" });
        assert.equal(await page.locator(".filters-button").textContent(), "Filters: Nissan · Cars · GT3 Race Edition");
        await search(page, "skyline");
        const link = page.locator("#catalog-results h3 a").nth(Math.min(4, await results(page) - 1));
        await link.scrollIntoViewIfNeeded();
        await settle(page);
        const at = await scroll(page);
        await link.tap();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await settle(page);
        assert.equal(await page.locator("#catalog-search").inputValue(), "skyline");
        near(await scroll(page), at, "scroll on a phone");
    },
    async "without scripts"() {
        const page = await newPage({ javaScriptEnabled: false });
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-search").fill("skyline");
        await page.locator("#catalog-search").press("Enter");
        await page.waitForURL("**q=skyline**");
        assert.match(await first(page), /skyline/i);
    },
    async "small banner while searching"(page) {
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-search").click();
        await search(page, "skyline");
        await page.locator("main.narrowed").waitFor();
        const top = await page.locator("#catalog-results").evaluate(list => list.getBoundingClientRect().top + scrollY);
        assert(top < 400, `the list starts at ${top}`);
        assert(await page.locator("#catalog-search").evaluate(box => box === document.activeElement
            && box.getBoundingClientRect().top >= 0 && box.getBoundingClientRect().bottom <= innerHeight), "the search box left the screen");
        await page.locator("#catalog-search").fill("");
        await page.locator("main:not(.narrowed)").waitFor();
        await settle(page);
        assert(await page.locator("#catalog-search").evaluate(box => box.getBoundingClientRect().top >= 0
            && box.getBoundingClientRect().bottom <= innerHeight), "the search box left the screen again");
    },
    async "top bars fit"(page) {
        for (const width of [1010, 1210, 1280, 1510, 375]) {
            await page.setViewportSize({ width, height: 800 });
            for (const path of ["/mod-manager", "/races", "/", "/gt4-re-specii/online-races", "/gt4-re-specii/leaderboards"]) {
                await page.goto(site + path);
                const [bar, over, covered] = await page.locator(".topbar").evaluate(e => [e.clientHeight, document.documentElement.scrollWidth - innerWidth,
                    [...e.querySelectorAll("nav > *")].some(item => {
                        const a = item.getBoundingClientRect(), b = e.querySelector(".brand").getBoundingClientRect();
                        return a.width && a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
                    })]);
                assert(!covered, `${path} at ${width}: the logo covers a button`);
                assert(over <= 0 && (width < 1200 || bar < 90), `${path} at ${width}: bar ${bar}px high, page ${over}px too wide`);
            }
        }
    },
    async "calendar month and leaderboard sort"(page) {
        await page.goto(site + "/races");
        await page.locator("#next-month").click();
        await page.locator("#next-month").click();
        const month = await page.locator("#month-title").textContent();
        assert.match(page.url(), /month=/);
        await page.reload();
        await page.locator("#month-title", { hasText: month }).waitFor();
        await page.goto(site + "/gt4-re-specii/leaderboards?class=gt500");
        await page.locator("#times-head button", { hasText: "Driver" }).click();
        await page.reload();
        await page.locator("#times-head [aria-sort=ascending]", { hasText: "Driver" }).waitFor();
        assert.match(page.url(), /class=gt500&sort=player$/);
    },
};

const accountTests = {
    async "calendar returns to its place"(page) {
        await page.goto(site + "/races");
        await page.locator("#race-9").scrollIntoViewIfNeeded();
        await settle(page);
        const at = await scroll(page);
        assert(at > 500);
        await page.reload();
        await page.locator("#race-9").waitFor();
        await settle(page);
        near(await scroll(page), at, "scroll in the calendar");
        await page.locator("#race-9 h3 a").click();
        await page.waitForURL("**/races/9");
        await page.locator("#race-9 h1", { hasText: "Test race 9" }).waitFor();
        await page.goBack();
        await page.locator("#race-9").waitFor();
        await settle(page);
        near(await scroll(page), at, "scroll after a race's page");
        await page.goto(site + "/races#race-12"); // in older Discord messages
        await page.waitForURL("**/races/12");
    },
    async "a race's page"(page) {
        await page.goto(site + "/races/3");
        await page.locator("[name=discord_name]").fill("tester");
        await page.locator(".race-signup [name=nickname]").fill("Tester");
        await page.locator(".race-signup button").click();
        await page.locator(".race-roster", { hasText: "Tester" }).waitFor();
        assert.equal(await page.locator(".race-card").count(), 1);
        assert.equal(await page.getByText("Delete race").count(), 0);
        await page.locator("#login-button").click(); // sign in without leaving the race
        await signIn(page, "boss");
        await page.getByText("Delete race").waitFor();
        assert.equal(page.url(), site + "/races/3");
        page.once("dialog", dialog => dialog.accept());
        await page.getByText("Delete race").click();
        await page.waitForURL("**/races");
        assert.equal((await page.goto(site + "/races/3")).status(), 404);
        await page.locator("#logout-button").click();
        await page.locator("#login-button").waitFor();
    },
    async "sign in returns to the page that asked"(page) {
        await page.goto(site + "/mod-manager/submissions");
        await page.locator("#login-dialog[open]").waitFor();
        assert.equal(page.url(), site + "/mod-manager");
        await signIn(page, "driver");
        await page.waitForURL("**/mod-manager/submissions");
        await page.goto(site + "/mod-manager?dialog=login&next=//example.com/");
        await page.locator("#submissions-link").waitFor();
        assert.equal(page.url(), site + "/mod-manager");
    },
    async "several pictures"(page) {
        await page.goto(site + "/mod-manager/submissions");
        const card = page.locator("#submissions-list article", { hasText: "Ferrari F40 160" });
        const picture = { name: "a.png", mimeType: "image/png", buffer: await page.screenshot() };
        const edit = async () => {
            await card.getByRole("button", { name: "Edit" }).click();
            await page.locator("#edit-dialog[open]").waitFor();
        };
        const save = async () => {
            await page.locator("#edit-save").click();
            await page.locator("#edit-dialog").waitFor({ state: "hidden" });
            await card.waitFor();
        };
        const tiles = page.locator("#edit-pictures li");
        await edit();
        await page.locator("#edit-screenshot").setInputFiles([picture, picture]);
        await page.locator("#edit-screenshot").setInputFiles([picture, picture, picture, picture]);
        assert.equal(await tiles.count(), 5);
        await page.getByText("at most 5 pictures").waitFor();
        await save();
        await edit();
        assert.equal(await tiles.count(), 5);
        await tiles.nth(4).getByRole("button", { name: "Put" }).click();
        await tiles.nth(4).getByRole("button", { name: "Remove" }).click();
        await tiles.nth(3).getByRole("button", { name: "Remove" }).click();
        await save();
        await page.goto(site + "/mods/gt4r/mod-160");
        const gallery = page.locator(".gallery");
        const shown = async number => {
            await gallery.getByText(number + " / 3").waitFor();
            assert.equal(await gallery.locator("img:visible").count(), 1);
            await page.waitForFunction(() => document.querySelector(".gallery img:not([hidden])").naturalWidth > 0);
        };
        await shown(1);
        await gallery.getByRole("button", { name: "Next picture" }).click();
        await shown(2);
        await gallery.getByRole("button", { name: "Previous picture" }).click();
        await gallery.getByRole("button", { name: "Previous picture" }).click();
        await shown(3);
        await page.goto(site + "/mod-manager");
    },
    async "My submissions"(page) {
        await page.locator("#submissions-link").click();
        await page.waitForURL("**/mod-manager/submissions");
        const cards = page.locator("#submissions-list article");
        await page.waitForFunction(() => document.querySelectorAll("#submissions-list article").length === 25);
        assert.match(await cards.first(page).textContent(), /Waiting mod.*Pending review/s);
        await page.locator("#submissions-more").click();
        await page.waitForFunction(() => document.querySelectorAll("#submissions-list article").length === 50);
        await page.waitForURL("**?show=50");
        await cards.nth(40).scrollIntoViewIfNeeded();
        await settle(page);
        const at = await scroll(page);
        await page.goto(site + "/races");
        await page.goBack();
        await page.waitForFunction(() => document.querySelectorAll("#submissions-list article").length === 50);
        await settle(page);
        near(await scroll(page), at, "scroll in My submissions");
        await cards.first(page).getByRole("button", { name: "Edit" }).click();
        await page.locator("#edit-name").fill("Waiting mod renamed");
        await page.locator("#edit-save").click();
        await cards.first(page).getByText("Waiting mod renamed").waitFor();
        assert.equal(await cards.first(page).getByRole("button", { name: "Upload new version" }).count(), 1);
        await page.locator("#logout-button").click();
        await page.waitForURL("**/mod-manager");
        await page.locator("#login-button").waitFor();
    },
    async "moderation and CMS"(page) {
        await page.locator("#login-button").click();
        await signIn(page, "boss");
        await page.locator("#cms-link").click();
        await page.waitForURL("**/admin/catalog");
        await page.locator("#cms-search").fill("Skyline 15");
        await page.locator("#cms-search").press("Enter");
        await page.waitForFunction(() => document.querySelectorAll("#cms-list a").length < 10);
        const listed = await page.locator("#cms-list a").count();
        await page.locator("#cms-list a").first(page).click();
        await page.locator("#mod-form").waitFor();
        const title = await page.locator("#editor-title").textContent();
        await page.reload();
        await page.locator("#mod-form").waitFor();
        assert.equal(await page.locator("#editor-title").textContent(), title);
        assert.equal(await page.locator("#cms-list a").count(), listed);
        assert.equal(await page.locator("#cms-list a[aria-current=true]").count(), 1);
        await page.locator("#tab-events").click();
        await page.locator("#event-list a").first(page).click();
        await page.locator("#event-form").waitFor();
        await page.goBack();
        await page.locator("#event-form").waitFor({ state: "hidden" });
        await page.goBack();
        await page.locator("#mod-form").waitFor();
        await page.locator("#mod-form [name=name]").fill("Unsaved");
        page.once("dialog", dialog => dialog.dismiss());
        const kept = page.url();
        await page.goBack();
        await settle(page);
        assert.equal(page.url(), kept);
        assert.equal(await page.locator("#mod-form [name=name]").inputValue(), "Unsaved");
        page.on("dialog", dialog => dialog.accept());
        await page.goto(site + "/admin/moderation");
        await page.getByText("Waiting mod renamed").waitFor();
        const topbar = await page.locator(".topbar").evaluate(bar => [bar.scrollWidth - bar.clientWidth, bar.clientHeight]);
        assert(topbar[0] <= 0 && topbar[1] < 80, `the top bar does not fit: ${topbar}`);
        await page.getByRole("button", { name: "Reject" }).click();
        await page.locator("#reject-form button[value=reject]").click();
        await page.getByText("was rejected").waitFor();
        await page.goto(site + "/admin/analytics");
        await page.locator(".range [data-days='7']").click();
        await page.reload();
        await page.locator(".range [data-days='7'][aria-pressed=true]").waitFor();
    },
    async "one mod download at a time"(page) {
        // The test itself holds a download open: it has the same address as the browser.
        const file = "upload-1.zip";
        const size = 64 * 1024 * 1024;
        writeFileSync(join(dir, "mods", file), "");
        truncateSync(join(dir, "mods", file), size);
        const db = new DatabaseSync(join(dir, "repository.db"), { timeout: 5000 });
        const { id } = db.prepare("SELECT id FROM mod_versions WHERE mod_id = 1").get();
        db.prepare("UPDATE mod_versions SET storage_path = ?, size_bytes = ? WHERE id = ?").run("mods/" + file, size, id);
        db.close();
        const stop = new AbortController();
        const held = await fetch(`${site}/api/v1/versions/${id}/download`, { signal: stop.signal });
        assert.equal(held.status, 200);
        for (const path of ["/mods/gt4r/mod-1", "/mod-manager"]) {
            await page.goto(site + path);
            const url = page.url();
            await page.locator('a[href^="/api/v1/versions/"][href$="/download"]').first().click();
            const message = page.locator("#download-busy-dialog");
            await message.getByText("One download at a time").waitFor();
            await message.getByRole("button", { name: "OK" }).click();
            await message.waitFor({ state: "hidden" });
            assert.equal(page.url(), url);
        }
        const refused = await page.goto(`${site}/api/v1/versions/${id}/download`);
        assert.equal(refused.status(), 429);
        await page.getByRole("heading", { name: "One download at a time" }).waitFor();
        stop.abort();
        await page.goto(site + "/mods/gt4r/mod-1");
        const download = page.waitForEvent("download");
        await page.locator(`a[href="/api/v1/versions/${id}/download"]`).click();
        assert.equal(await (await download).failure(), null);
        await settle(page);
        await page.reload();
        await page.getByText("Downloads since 12/26/2026: 1", { exact: true }).waitFor();
        await page.goto(site + "/admin/analytics");
        await page.locator("#download-recent").getByText("Finished").first().waitFor();
        await page.locator("#download-recent").getByText("Refused").first().waitFor();
    },
    async "what happens after an upload"() {
        // (another visitor: each address may sign in only a few times a minute)
        const page = await newPage({ extraHTTPHeaders: { "X-Forwarded-For": "192.0.2.7" } });
        const upload = async version => {
            await page.locator("#mod-version").fill(version);
            await page.locator("#mod-archive").setInputFiles({ name: "a.zip", mimeType: "application/zip", buffer: zip("car/readme.txt", "hello " + version) });
            await page.locator("#upload-submit").click();
            await page.locator("#upload-done-dialog[open]").waitFor();
            assert(!await page.locator("#upload-dialog").isVisible());
        };
        const done = page.locator("#upload-done-dialog");
        for (const [username, title] of [["boss", "Your mod is live"], ["driver", "Waiting for approval of your mod"]]) {
            await page.goto(site + "/mod-manager");
            if (username === "driver") await page.locator("#logout-button").click();
            await page.locator("#login-button").click();
            await signIn(page, username); // (boss is a trusted uploader)
            await page.locator("#upload-button").click();
            await page.locator("#mod-name").fill("Upload by " + username);
            await page.locator("#mod-slug").fill("upload-by-" + username);
            await upload("1.0");
            assert.equal(await page.locator("#upload-done-title").textContent(), title);
            await done.getByText("Do NOT make another upload for the same car on the same game.").waitFor();
            await done.getByRole("button", { name: "OK" }).click();
            await done.waitFor({ state: "hidden" });
        }
        await page.goto(site + "/mod-manager/submissions");
        await page.locator("#submissions-list article").first().getByRole("button", { name: "Upload new version" }).click();
        await upload("1.1");
        assert(!await page.locator("#upload-done-updates").isVisible());
    },
};

// The checks run at the same time, each in a browser window of its own; the ones in order share one sign-in.
let failed = 0;
async function run(group) {
    const page = await newPage();
    for (const [name, test] of group) {
        try {
            await test(page);
            console.log("ok    " + name);
        } catch (error) {
            failed++;
            console.log(`FAIL  ${name} (${page.url()})\n${error.stack}`);
        }
    }
}
try {
    if (!site) await startSite(process.argv[2]);
    browser = await chromium.launch(executablePath ? { executablePath } : { channel: "chrome" });
    const groups = Object.entries(tests).map(test => [test]);
    if (server) groups.push(Object.entries(accountTests));
    await Promise.all(groups.map(run));
    if (errors.length) {
        failed++;
        console.log("Script errors:\n" + errors.join("\n"));
    }
} finally {
    await browser?.close();
    server?.kill();
    if (dir) rmSync(dir, { recursive: true, force: true });
}
process.exitCode = failed ? 1 : 0;
