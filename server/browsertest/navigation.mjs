// Checks in a real browser that Back, Forward, reload and shared links keep the visitor's place.
//
//   node navigation.mjs <gtmodrepo>          a throwaway site with test mods and test accounts
//   SITE=http://host node navigation.mjs     a running site, signed out and without changing anything
//
// Needs playwright-core (npm install --no-save playwright-core) and Chrome (or CHROME=/path/to/chromium).
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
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
            ENABLE_UPLOADS: "true", MIN_FREE_BYTES: "1", ALLOW_REGISTRATION: "true", ANALYTICS_GEOIP: "off",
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

const executablePath = process.env.CHROME;
let browser;
let page;
const errors = [];
const results = () => page.locator("#catalog-results article").count();
const first = () => page.locator("#catalog-results h3").first().textContent();
const scroll = () => page.evaluate(() => Math.round(scrollY));
const settle = () => page.waitForTimeout(500);
const near = (got, want, what) => assert(Math.abs(got - want) <= 40, `${what}: at ${got}, wanted ${want}`);

async function newPage(options = {}) {
    await page?.context().close();
    const context = await browser.newContext({ viewport: { width: 1280, height: 800 }, ...options });
    page = await context.newPage();
    page.on("pageerror", error => errors.push(`${page.url()}: ${error}`));
}

async function search(text) {
    await page.locator("#catalog-search").pressSequentially(text, { delay: 30 });
    await page.waitForFunction(q => new URLSearchParams(location.search).get("q") === q && document.title.startsWith(q), text);
}

async function signIn(username) {
    await page.locator("#identifier").fill(username);
    await page.locator("#password").fill(password);
    await page.locator("#login-form button[type=submit]").click();
}

const tests = {
    async "search, result, Back, Forward, reload"() {
        await page.goto(site + "/mod-manager");
        await search("skyline");
        const [count, title, url] = [await results(), await first(), page.url()];
        assert(count > 5 && /skyline/i.test(title));
        const link = page.locator("#catalog-results h3 a").nth(5);
        await link.scrollIntoViewIfNeeded();
        await page.mouse.wheel(0, 300);
        await settle();
        const at = await scroll();
        assert(at > 100);
        await link.click();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await settle();
        assert.equal(page.url(), url);
        assert.equal(await page.locator("#catalog-search").inputValue(), "skyline");
        assert.deepEqual([await results(), await first()], [count, title]);
        near(await scroll(), at, "scroll after Back");
        await page.goForward();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await page.reload();
        await settle();
        assert.deepEqual([await results(), await first()], [count, title]);
        near(await scroll(), at, "scroll after reload");
        await page.evaluate(() => scrollTo(0, 0));
        await page.goBack(); // the whole word was one step
        await page.waitForFunction(() => !location.search && document.querySelectorAll("#catalog-results article").length === 50);
        assert.equal(await page.locator("#catalog-search").inputValue(), "");
        await page.goForward();
        await page.waitForFunction(n => document.querySelectorAll("#catalog-results article").length === n, count);
        assert.equal(await page.locator("#catalog-search").inputValue(), "skyline");
        const shared = await page.context().newPage();
        await shared.goto(url);
        assert.equal(await shared.locator("#catalog-results h3").first().textContent(), title);
        await shared.close();
    },
    async "filters are steps and links"() {
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-filters a", { hasText: "Cars" }).click();
        await page.waitForURL("**/mod-manager?category=cars");
        await page.locator("#catalog-filters a.make", { hasText: "Nissan" }).click();
        await page.waitForFunction(() => document.querySelector(".make.selected") && !/Ferrari/.test(document.querySelector("#catalog-results").textContent));
        await page.locator(".game-card.gt3").click();
        await page.waitForURL("**/mod-manager?category=cars&game=gt3r&make=nissan");
        await page.waitForFunction(() => document.getElementById("catalog-title").textContent === "GT3-Revisited modifications");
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
    async "Load more survives Back"() {
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-more").click();
        await page.waitForFunction(() => document.querySelectorAll("#catalog-results article").length === 100);
        const link = page.locator("#catalog-results h3 a").nth(90);
        const name = await link.textContent();
        await link.scrollIntoViewIfNeeded();
        await settle();
        const at = await scroll();
        await link.click();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await settle();
        assert.equal(await results(), 100);
        assert.equal(await page.locator("#catalog-results h3 a").nth(90).textContent(), name);
        near(await scroll(), at, "scroll after Load more and Back");
        await page.goBack(); // more of the same list is not a step
        assert(!page.url().includes("/mod-manager"));
    },
    async "phone"() {
        await newPage({ viewport: { width: 375, height: 812 }, isMobile: true, hasTouch: true });
        await page.goto(site + "/mod-manager");
        assert(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "the page is wider than the phone");
        await page.locator(".game-card.gt3").tap();
        await page.waitForFunction(() => document.getElementById("catalog-title").textContent === "GT3-Revisited modifications");
        await search("skyline");
        const link = page.locator("#catalog-results h3 a").nth(4);
        await link.scrollIntoViewIfNeeded();
        await settle();
        const at = await scroll();
        await link.tap();
        await page.waitForURL("**/mods/**");
        await page.goBack();
        await settle();
        assert.equal(await page.locator("#catalog-search").inputValue(), "skyline");
        near(await scroll(), at, "scroll on a phone");
    },
    async "without scripts"() {
        await newPage({ javaScriptEnabled: false });
        await page.goto(site + "/mod-manager");
        await page.locator("#catalog-search").fill("skyline");
        await page.locator("#catalog-search").press("Enter");
        await page.waitForURL("**q=skyline**");
        assert.match(await first(), /skyline/i);
    },
    async "calendar month and leaderboard sort"() {
        await page.goto(site + "/races");
        await page.locator("#next-month").click();
        await page.locator("#next-month").click();
        const month = await page.locator("#month-title").textContent();
        await page.reload();
        assert.equal(await page.locator("#month-title").textContent(), month);
        await page.goto(site + "/gt4-re-specii/leaderboards?class=gt500");
        await page.locator("#times-head button", { hasText: "Driver" }).click();
        await page.reload();
        await page.locator("#times-head [aria-sort=ascending]", { hasText: "Driver" }).waitFor();
        assert.match(page.url(), /class=gt500&sort=player$/);
    },
};

const accountTests = {
    async "calendar returns to its place"() {
        await page.goto(site + "/races");
        await page.locator("#race-9").scrollIntoViewIfNeeded();
        await settle();
        const at = await scroll();
        assert(at > 500);
        await page.reload();
        await page.locator("#race-9").waitFor();
        await settle();
        near(await scroll(), at, "scroll in the calendar");
        await page.goto(site + "/races#race-12");
        await page.locator("#race-12").waitFor();
        await settle();
        assert(await scroll() > at, "a link to a race opens at it");
    },
    async "sign in returns to the page that asked"() {
        await page.goto(site + "/mod-manager/submissions");
        await page.locator("#login-dialog[open]").waitFor();
        assert.equal(page.url(), site + "/mod-manager");
        await signIn("driver");
        await page.waitForURL("**/mod-manager/submissions");
        await page.goto(site + "/mod-manager?dialog=login&next=//example.com/");
        await page.locator("#submissions-link").waitFor();
        assert.equal(page.url(), site + "/mod-manager");
    },
    async "My submissions"() {
        await page.locator("#submissions-link").click();
        await page.waitForURL("**/mod-manager/submissions");
        const cards = page.locator("#submissions-list article");
        await page.waitForFunction(() => document.querySelectorAll("#submissions-list article").length === 25);
        assert.match(await cards.first().textContent(), /Waiting mod.*Pending review/s);
        await page.locator("#submissions-more").click();
        await page.waitForFunction(() => document.querySelectorAll("#submissions-list article").length === 50);
        await page.waitForURL("**?show=50");
        await cards.nth(40).scrollIntoViewIfNeeded();
        await settle();
        const at = await scroll();
        await page.goto(site + "/races");
        await page.goBack();
        await page.waitForFunction(() => document.querySelectorAll("#submissions-list article").length === 50);
        await settle();
        near(await scroll(), at, "scroll in My submissions");
        await cards.first().getByRole("button", { name: "Edit" }).click();
        await page.locator("#edit-name").fill("Waiting mod renamed");
        await page.locator("#edit-save").click();
        await cards.first().getByText("Waiting mod renamed").waitFor();
        assert.equal(await cards.first().getByRole("button", { name: "Upload new version" }).count(), 1);
        await page.locator("#logout-button").click();
        await page.waitForURL("**/mod-manager");
        await page.locator("#login-button").waitFor();
    },
    async "moderation and CMS"() {
        await page.locator("#login-button").click();
        await signIn("boss");
        await page.locator("#cms-link").click();
        await page.waitForURL("**/admin/catalog");
        await page.locator("#cms-search").fill("Skyline 15");
        await page.locator("#cms-search").press("Enter");
        await page.waitForFunction(() => document.querySelectorAll("#cms-list a").length < 10);
        const listed = await page.locator("#cms-list a").count();
        await page.locator("#cms-list a").first().click();
        await page.locator("#mod-form").waitFor();
        const title = await page.locator("#editor-title").textContent();
        await page.reload();
        await page.locator("#mod-form").waitFor();
        assert.equal(await page.locator("#editor-title").textContent(), title);
        assert.equal(await page.locator("#cms-list a").count(), listed);
        assert.equal(await page.locator("#cms-list a[aria-current=true]").count(), 1);
        await page.locator("#tab-events").click();
        await page.locator("#event-list a").first().click();
        await page.locator("#event-form").waitFor();
        await page.goBack();
        await page.locator("#event-form").waitFor({ state: "hidden" });
        await page.goBack();
        await page.locator("#mod-form").waitFor();
        await page.locator("#mod-form [name=name]").fill("Unsaved");
        page.once("dialog", dialog => dialog.dismiss());
        const kept = page.url();
        await page.goBack();
        await settle();
        assert.equal(page.url(), kept);
        assert.equal(await page.locator("#mod-form [name=name]").inputValue(), "Unsaved");
        page.on("dialog", dialog => dialog.accept());
        await page.goto(site + "/admin/moderation");
        await page.getByText("Waiting mod renamed").waitFor();
        await page.getByRole("button", { name: "Reject" }).click();
        await page.locator("#reject-form button[value=reject]").click();
        await page.getByText("was rejected").waitFor();
        await page.goto(site + "/admin/analytics");
        await page.locator(".range [data-days='7']").click();
        await page.reload();
        await page.locator(".range [data-days='7'][aria-pressed=true]").waitFor();
    },
};

let failed = 0;
try {
    if (!site) await startSite(process.argv[2]);
    browser = await chromium.launch(executablePath ? { executablePath } : { channel: "chrome" });
    const all = server ? { ...tests, ...accountTests } : tests;
    for (const [name, test] of Object.entries(all)) {
        if (name in tests || name === "calendar returns to its place") await newPage();
        page.setDefaultTimeout(15000);
        try {
            await test();
            console.log("ok    " + name);
        } catch (error) {
            failed++;
            console.log(`FAIL  ${name} (${page.url()})\n${error.stack}`);
        }
    }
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
