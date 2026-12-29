// Checks the live map of an online race in a real browser, against a stand-in for the relay server.
//
//   node watch.mjs <gtmodrepo>
//   RECORDING=race.jsonl SHOTS=dir node watch.mjs <gtmodrepo>    replays a race recorded from the relay ([seconds, "hex"] a
//                                                                line) and keeps pictures of the page
//
// Needs playwright-core and Chrome, as navigation.mjs.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createSocket } from "node:dgram";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { chromium } from "playwright-core";

const code = "ABCD2345", cookie = 0x1122334455667788n;
const head = kind => { const b = Buffer.from("GT3S\x03\x00\x00", "latin1"); b[6] = kind; return b; };
const u8 = (...v) => Buffer.from(v);
const u16 = v => { const b = Buffer.alloc(2); b.writeUInt16LE(v); return b; };
const u32 = v => { const b = Buffer.alloc(4); b.writeUInt32LE(v >>> 0); return b; };
const str = s => Buffer.concat([u8(Buffer.byteLength(s)), Buffer.from(s)]);

function hash(b) {
    let h = 2166136261;
    for (const v of b) h = Math.imul(h ^ v, 16777619) >>> 0;
    return h || 1;
}

// A made-up race: six cars on a bean-shaped track of about 700 m.
const names = ["Ann", "Bo", "Cy", "Dee", "Eve", "Flo"];
const card = Buffer.concat([u8(1), str("gt4-specii"), str("test_bean"), str("Browser test"), u16(1), u8(5, 0, 0, 0, 0, 0, names.length),
    ...names.map((name, i) => {
        const choice = Buffer.concat([str(`car_${i}`), u8(0, 0, 1, 0), Buffer.alloc(8)]);
        return Buffer.concat([u8(i), str(name), u16(choice.length), choice]);
    })]);
const outline = Array.from({ length: 721 }, (_, i) => {
    const a = i / 720 * 2 * Math.PI, r = 100 + 30 * Math.cos(2 * a) + 12 * Math.sin(3 * a);
    return [1.3 * r * Math.cos(a), 0.8 * r * Math.sin(a)];
});
const lengths = [0];
for (let i = 1; i < outline.length; i++) lengths.push(lengths[i - 1] + Math.hypot(outline[i][0] - outline[i - 1][0], outline[i][1] - outline[i - 1][1]));
const lap = lengths.at(-1);
function onTrack(d) {
    const at = ((d % lap) + lap) % lap, i = Math.max(1, lengths.findIndex(l => l >= at)), t = (at - lengths[i - 1]) / (lengths[i] - lengths[i - 1]);
    const a = outline[i - 1], b = outline[i];
    return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, Math.atan2(b[1] - a[1], b[0] - a[0])];
}
// Flo starts last and is the quickest: she passes everybody.
const speed = i => 52 + i * 1.6, raced = (i, s) => -8 * (i + 1) + speed(i) * Math.max(0, s);

function feed(seconds) {
    const states = names.map((_, i) => {
        const d = raced(i, seconds), [x, y, direction] = onTrack(d), v = speed(i);
        const floats = Buffer.alloc(96);
        [x, y, 0, v * Math.cos(direction), v * Math.sin(direction), 0, direction - Math.PI / 2].forEach((f, k) => floats.writeFloatLE(f, k * 4));
        const s = Buffer.concat([u8(i), u32(seconds * 60), u32(seconds * 3000), u8(0, Math.max(0, Math.floor(d / lap)), 0, 0), floats, u8(3, 0, 0)]);
        return Buffer.concat([u8(s.length), s]);
    });
    return Buffer.concat([head(36), u8(states.length), ...states]);
}
function note(seconds) {
    return Buffer.concat([head(37), u8(1), u16(1), u8(names.length), ...names.map((_, i) => {
        const d = raced(i, seconds), laps = Math.max(0, Math.floor(d / lap)), crossed = n => Math.round((n * lap + 8 * (i + 1)) / speed(i) * 1000);
        const last = laps > 0 ? crossed(laps) - (laps > 1 ? crossed(laps - 1) : 0) : -1;
        return Buffer.concat([u8(i, 0, d < 0 ? 0 : laps + 1, laps), u32(laps > 0 ? crossed(laps) : 0), u32(last + 1), u32(last + 1)]);
    })]);
}

const relay = createSocket("udp4");
let viewer = null, closed = false, spectators = 0;
const recording = process.env.RECORDING && readFileSync(process.env.RECORDING, "utf8").trim().split("\n").map(l => JSON.parse(l))
    .map(([at, hex]) => [at, Buffer.from(hex, "hex")]).filter(([, b]) => b[6] !== 11);
relay.on("message", (b, from) => {
    if (b.toString("latin1", 0, 4) !== "GT3S" || b.length < 64) return;
    const reply = d => relay.send(d, from.port, from.address);
    if (b.readBigUInt64LE(7) !== cookie) {
        const c = Buffer.alloc(8);
        c.writeBigUInt64LE(cookie);
        return reply(Buffer.concat([head(11), u8(b[6]), c]));
    }
    if (b[6] === 38) viewer = null;
    if (b[6] === 32) {
        if (!viewer) spectators++;
        const first = !viewer;
        viewer = from;
        if (recording) {
            if (first) for (const [at, d] of recording) setTimeout(() => viewer && reply(d), at * 1000);
            return;
        }
        reply(Buffer.concat([head(33), u8(closed ? 3 : 0), u16(1), u16(1), u32(hash(card)), u8(1)]));
    }
    if (b[6] === 34) recording ? reply(recording.find(([, d]) => d[6] === 35)[1]) : reply(Buffer.concat([head(35), u32(hash(card)), u8(0, 1), card]));
});
await new Promise(resolve => relay.bind(0, "127.0.0.1", resolve));
const began = Date.now();
const seconds = () => (Date.now() - began) / 1000 - 1;
if (!recording) {
    setInterval(() => viewer && relay.send(feed(seconds()), viewer.port, viewer.address), 100);
    setInterval(() => viewer && relay.send(note(seconds()), viewer.port, viewer.address), 500);
}

const dir = mkdtempSync(join(tmpdir(), "gtmodrepo-watch-")), port = 18091, site = `http://localhost:${port}`;
const server = spawn(process.argv[2], [], {
    stdio: ["ignore", "ignore", "inherit"],
    env: {
        PATH: process.env.PATH, LISTEN_ADDR: `127.0.0.1:${port}`, PUBLIC_URL: site, DATA_DIR: dir, DATABASE_PATH: join(dir, "repository.db"),
        ANALYTICS_GEOIP: "off", WATCH_RELAY: `127.0.0.1:${relay.address().port}`,
    },
});
let browser;
try {
    for (let attempt = 0; !await fetch(site + "/api/v1/health").then(r => r.ok, () => false); attempt++) {
        assert(attempt < 100, "the server did not start");
        await new Promise(resolve => setTimeout(resolve, 100));
    }
    browser = await chromium.launch({ executablePath: process.env.CHROME, channel: process.env.CHROME ? undefined : "chrome" });
    const errors = [];
    const open = async viewport => {
        const page = await (await browser.newContext({ viewport })).newPage();
        page.setDefaultTimeout(20000);
        page.on("pageerror", error => errors.push(String(error)));
        await page.goto(`${site}/gt4-re-specii/watch/${code}`);
        return page;
    };
    const shot = (page, name) => process.env.SHOTS && page.screenshot({ path: join(process.env.SHOTS, `${name}.png`), fullPage: true });
    const page = await open({ width: 1280, height: 860 });
    if (recording) {
        await page.locator("#watch-list li").first().waitFor();
        const length = recording.at(-1)[0];
        for (let at = 10; at < length; at += Number(process.env.EVERY || 60)) {
            await page.waitForTimeout(Math.max(0, at * 1000 - (Date.now() - began)));
            await shot(page, `race-${at}`);
        }
        console.log(await page.locator("#watch-list").innerText());
    } else {
        const drivers = () => page.locator("#watch-list .watch-driver").allTextContents();
        await page.locator("#watch-list li").nth(5).waitFor();
        assert.equal(await page.locator("#watch-track").textContent(), "test_bean");
        assert.match(await page.locator("#watch-lap").textContent(), /^Lap \d of 5$/);
        assert((await drivers()).includes("Flo"));
        await shot(page, "learning");
        // The map is learned from a whole lap; then the order is that of the road.
        await page.waitForFunction(() => !document.getElementById("watch-map-note").textContent, null, { timeout: 45000 });
        await page.waitForTimeout(1500);
        const real = names.map((name, i) => [name, raced(i, seconds() - 1)]).sort((a, b) => b[1] - a[1]).map(([name]) => name);
        assert.deepEqual(await drivers(), real);
        await page.waitForFunction(() => [...document.querySelectorAll("#watch-list .watch-gap")].slice(1).every(e => /^\+/.test(e.textContent)));
        await page.locator("#watch-list button", { hasText: "Bo" }).click();
        await page.locator("#watch-list button[aria-pressed=true]", { hasText: "Bo" }).waitFor();
        assert(await page.locator("#watch-canvas").evaluate(c => {
            const d = c.getContext("2d").getImageData(0, 0, c.width, c.height).data;
            let n = 0;
            for (let i = 3; i < d.length; i += 4) n += d[i] > 0;
            return n;
        }) > 5000, "the map is empty");
        await shot(page, "race");
        // Another visitor sees the race so far; the relay still has one spectator.
        const phone = await open({ width: 375, height: 800 });
        await phone.locator("#watch-list li").nth(5).waitFor();
        await phone.waitForTimeout(1200);
        // (the slowest is not yet a lap down, also when it crosses the line just then)
        for (let i = 0; i < 20; i++, await phone.waitForTimeout(100)) {
            const gaps = await phone.locator("#watch-list .watch-gap").allTextContents();
            assert(!gaps.some(text => text.includes("lap")), `gaps ${gaps}`);
        }
        assert.equal(await phone.locator("#watch-map-note").textContent(), "");
        assert(await phone.evaluate(() => document.documentElement.scrollWidth <= innerWidth), "too wide for a phone");
        await shot(phone, "phone");
        assert.equal(spectators, 1);
        closed = true;
        await page.locator("#watch-status", { hasText: "The lobby is closed." }).waitFor();
        await shot(page, "closed");
    }
    assert.deepEqual(errors, []);
    console.log("ok: a race on the live map");
} finally {
    await browser?.close();
    server.kill();
    relay.close();
    rmSync(dir, { recursive: true, force: true });
}
process.exit();
