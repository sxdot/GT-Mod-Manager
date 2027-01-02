# Development status

## January 2, 2027: GT Mod Manager 1.10

- Downloads follow the site's links to Cloudflare R2 (`?direct=1`), so they no longer pass through the site's server.
- More › Game folders: **Move the GT4 R-Spec mods…** (computers) copies them to `<chosen place>/GT4 R-Spec/mods` with the
  installer's records and names the folder in `r-spec-mods.txt` in the game's data folder, which GT4 R-Spec reads. GT4
  Revisited's folder is not changed. Needs a GT4 R-Spec newer than 1.2.0-rc1, started once (it makes the file). Change…
  for that game writes the file too.

## December 31, 2026: star ratings

- People give a mod 1 to 5 stars: on its page when signed in, and in GT4 R-Spec's mod store. Mods show their average in half
  stars and the number of votes, or "Not rated yet". Sort by has Highest rated (`sort=rated`).
- One vote a person and mod, which can be changed or removed. On the site a person is an account; nobody rates their own mod.
  The game sends a key made from a random secret of its own and the mod's name: it differs from mod to mod, and the site
  keeps only its hash. An address may bring 3 new voters to a mod in 30 days and send 60 votes an hour; addresses are in
  memory only (a restart forgets them). Someone who votes on the site and in the game counts twice: nothing links the two.
- Highest rated: (stars + 5 x 3.5) / (votes + 5), so one 5 comes below many good votes. Mods without votes come last.
- New table `mod_ratings`, by mod, so votes stay with new versions. It is only added (`CREATE TABLE IF NOT EXISTS`): the server
  before it runs on the same database, and deleting a mod there deletes its votes too.
- API: `GET` and `POST /api/v1/mods/{game}/{slug}/rating` (`{"stars":4}`, 0 removes; the game adds `"voter"`). `rating`, `votes` and
  `rating_score` in `/api/v1/mods`, a mod's details and `/api/v1/store/{game}`, which takes `?sort=rated|popular|name|oldest`.

## December 31, 2026: more than one R2 bucket

- Popular mods can be spread over several R2 buckets, also of different Cloudflare accounts (`R2_2_*` settings, new column
  `remote_archives.bucket`). See `docs/r2.md`.
- After an upload a dialog says that the mod waits for approval (or is live, for trusted uploaders) and that updates belong in
  My submissions, not in another upload.

## December 31, 2026: GT4 R-Spec name, sorting, how many mods are listed

- The site says GT4 R-Spec everywhere, also in page titles and the icon. The catalog's sections are named GT3 Race Edition
  ("Also works with GT3 Revisited") and GT4 R-Spec ("Also works with GT4 Revisited*"; not every mod does, though the page does not explain the asterisk). The ids `gt3r` and
  `gt4r`, the addresses and the API are unchanged. Races and lobbies still name the game they are held in.
- Discover: Sort by Newest, Most popular (downloads since December 26), Name or Oldest (`sort=popular|name|oldest`). The list
  says "Showing 50 of 412 mods", and Load more is a full-width button. After 1000 mods it continues with `skip=` (was `before=`).
- The counts beside the makes follow the chosen game and the search, so they match the list. Before, they were of both games.

## December 31, 2026: popular mods in Cloudflare R2

- Site: the most popular archives can be kept in a private R2 bucket. Browsers are redirected there; the app and the games
  get them through the site as before. New commands `check-r2`, `move-to-r2` and `move-from-r2`, new table
  `remote_archives`. Packs with cars for online races can be there too (`remote_car_layouts`), and `balance-r2` swaps
  archives as their popularity changes. Off until the `R2_*` settings are there. See `docs/r2.md`, also before rolling back.

## December 26, 2026: phone filters, race pages, GT4 R-Spec logo

- Every race has a page, `/races/7` (also when it is over), with its title and time in link previews; Discord messages
  link to it. Older messages' `/races#race-7` forwards to it, and the bot still finds its old announcements by that link.
  New: `GET /api/v1/races/{id}`.
- Discover on a phone: a Filters button opens the games, categories and makes. While searching or filtering the banner
  is small, so the list starts near the top.
- Mod pages and the calendar have the full top bar with the account buttons; the three SpecII pages share theirs, now
  with the GT4 R-Spec logo. Names, texts and the icon still say GT4 SpecII Revisited.
- CI: a push that touches only the website (`changes` job in `ci.yml`) no longer builds the apps.

## December 26, 2026: the site keeps the visitor's place

- Discover: the address holds the search, game, category, make and how many mods are listed
  (`/mod-manager?category=cars&game=gt4r&q=skyline&show=100`). The server makes the list from it, so Back, reload, shared
  links and new tabs give the same list, also without scripts. Filters are links; `catalog.js` swaps in
  `/mod-manager/results` (the same templates, not counted as a page view) instead of loading the page.
- My submissions (`/mod-manager/submissions`) and Moderation (`/admin/moderation`) are pages, no longer dialogs over
  Discover. Signing in returns to the page that asked (`/mod-manager?dialog=login&next=/races`).
- In the address too: calendar month, leaderboard sort, CMS tab, search, mod and event, analytics range.
- No new stack: Go templates, SQLite and small scripts. No schema change; the app and game API is unchanged.
- `server/browsertest/navigation.mjs` checks all this in Chrome; CI runs it on the built server.

## December 26, 2026: GT Mod Manager 1.9, choose the game when installing

- A GT4 Revisited mod can go to GT4 Revisited or GT4 SpecII Revisited: Install asks which when each has a mods folder of
  its own (Android with both games installed; a computer where either has a changed folder). Before, Android always used
  GT4 Revisited's folder when it had one, so the mod never showed in SpecII. On a computer with the shared folder nothing
  is asked. Status, Installed, Roll back, Uninstall and Validate follow each game's own folder. The installer key stays
  `gt4r-<slug>` in both.

## December 23, 2026: Car mods keep one version

- Site: once a newer version of a car mod is approved (auto-approved upload or moderator approval), its older approved
  and rejected versions are deleted with their archives, screenshots and car-package rows, to save VPS disk. Pending
  versions wait for a moderator; other categories keep every version. `gtmodrepo prune-car-versions [--apply]` applies
  the rule to the mods already stored (dry run without `--apply`).

## December 22, 2026: GT Mod Manager 1.8

- Android: GT4 SpecII Revisited is listed (org.gt4revisited.gt4r.specii, documents root gt3r). A GT4 Revisited mod goes
  to GT4 Revisited's folder, else SpecII's, so players with only SpecII can install GT4 Revisited mods.
- INI Editor and Hybrid: GT4 SpecII Revisited in the game list (its own disc, GT4 rules).
- INI Editor: `[model] exhaust` (GT4 Revisited, SpecII) and `[model] driver` (SpecII), checked; GT3 Revisited reads neither.
- More › Game folders: Change… under each game chooses its mods folder (desktop picker; Android asks the game again).

## December 20, 2026: GT Mod Manager 1.7

- Updater: versions compared with trailing zeros dropped, so the tag v1.6.0 is no longer offered to the app's own "1.6";
  Linux AppImage found by the name releases give it (`GTModManager-x86_64.AppImage`).
- GT4 Revisited mods are labelled "GT4-Revisited/GT4 SpecII Revisited" in the catalog; the GT4-Revisited filter's tooltip
  says they also work with SpecII. The site's home counts skip the GT4 Rebadged collection.

## December 18, 2026: GT Mod Manager 1.6

- GT4 SpecII Revisited is a game of its own (desktop): sidebar, Installed, folders and its own disc (the Online Public
  Beta). It shares GT4 Revisited's mods folder; the catalog shows GT4 Revisited's mods for it. Its only conversion is GT3
  disc cars (key `specii-gt3-disc-cars-<serial>`, folder `specii_gt3_disc_cars_<serial>`). Not on Android yet.
- Validate (Installed, desktop): chosen or all installed mods; car file settings, named files, donors against the disc, and
  the game's own `modcar` when its tool is installed. Every install is validated; a report shows only on problems.
- Disc car picker: Remove selected takes out ticked installed cars (installer `remove-cars`; Rollback restores them).
- PayPal button with the other support links.

## December 16, 2026: car packages for online races

`GET /api/v1/car-packages/{sha256}` gives GT4 SpecII Revisited one mod car out of a public archive, so players no longer fetch
opponents' cars from each other. Needs a new server binary and a plain-HTTP route in Caddy: see `docs/car-packages.md`. Deployed
December 17, 2026 with the Caddy route; 104 cars found in 99 archives. Backup of the previous binary, config, Caddyfile
and SQLite in `/var/backups/gt-mod-repo.car-packages-20261217T051114Z`.

## December 15, 2026: SpecII leaderboards

Added `/gt4-re-specii/leaderboards`: the 20 fastest laps of each track, by car class,
drivetrain and car. GT4 SpecII Revisited sends laps to the lobby directory, which posts
them to `/api/v1/specii/times` with the key in `SPECII_SCORES_KEY` (the directory's
`GT4R_SCORES_KEY`); without a key none are taken. Players are their Online battle names.
Times are unverified; administrators can remove one or ban the game that sent it. Live.

## December 13, 2026: SpecII release links and live version

Pointed all three platform buttons to the GitHub releases page and added Windows,
Linux/Tux and Android marks. The hero displays the newest published release's
semantic version from GitHub, refreshed server-side every ten minutes.

## December 13, 2026: SpecII page and download analytics

Added a dedicated SpecII page-view total and anonymous per-platform download
click counts to administrator analytics. Platform links now pass through a
counting redirect before opening the matching GitHub release asset. Clicks
indicate redirect requests, not confirmed completed downloads.

## December 13, 2026: SpecII Apex Line branding and page copy

Added a wide Apex Line wordmark to the SpecII page header and a matching square
SVG browser icon. Updated the intro to describe SpecII support and forthcoming
features and online play.

## December 13, 2026: SpecII release downloads

Linked the Windows x64 ZIP, Linux x86_64 archive and Android APK cards to the
matching assets from the v0.2.1-specii GitHub release.

## December 13, 2026: SpecII hero support layout

Moved the four donation buttons into the right side of the SpecII hero section.
They keep a two-column layout on desktop and stack below the intro on narrower screens.

## December 13, 2026: GT4 SpecII Revisited landing page

Added a standalone `/gt4-re-specii` page for the GT4 SpecII Revisited fork. It
uses the site's dark theme, has Windows, Linux and Android download placeholders,
and includes all four support buttons. No main-site navigation links to it.

## December 13, 2026: PayPal support button

Added a PayPal button to the top of the home page support links, using the
existing button shape and layout, PayPal blue, and the PayPal.Me link for sxdot.

## December 11, 2026: Race Calendar navigation and Sunday event

Renamed the Races navigation link to Race Calendar across the home, calendar,
mod details and join pages. Updated the production Super Speeders Sunday event
(id 7) from GT3-Revisited to GT4-Revisited with a SQLite backup and a guarded
single-field update; preserved its schedule, description and signups.

Validation: server formatting, tests, vet and Linux server build through the
laptop build container; production health and rendered navigation/event checks.

## December 11, 2026: Car conversion lighting, wheels and reverse ratios

Updated the converter's GT4R pin to 83b0a3af (shared GT3R engine e5212848).
Both conversion directions now write the source car's complete [lamps] lists,
with the exported body's ride-height transform and explicit empty lists, rather
than approximating donor lights or patching donor car files. Brake-lens detection
compares texture content and UVs and splits only the affected triangles.
GT4 lights-on geometry is retained; GT3 menu/day/eve/night bodies are exported
separately. Tail baseline and dynamic brake emission survive GLB draw-state extras;
separate centre brake lamps stay off unless braking.

Both directions assign the source rim as the car's default wheel. GT4 still-face
callbacks follow the source wheel; GT3 embedded stock rims are a fallback when
standalone wheel files are absent. Rim GLBs use the shared engine's rim exporter.
Both stored and computed GT4 reverse ratios export negatively for GT3R.
Existing conversions require explicitly selecting the cars for reinstallation.

Validation: GitHub Actions run 48889617897 (4ed75f1) passed Linux, Windows,
macOS and server jobs; Linux ran the converter regressions and desktop tests.
Downloaded its Linux artifact and tested its bundled gtcarport, at low priority
on one CPU: eight GT4 cars converted for GT3R and six GT3 cars for GT4R, with
zero conversion failures. Compared every selected car's lamp lists against the
source tools, checked source rim assignments and asset paths, negative GT3R
reverse ratios and all 60 GLBs for valid indices and compact vertices. The RX-7
race rim's indexed geometry matches its source exactly (2,180 shared/duplicated
loaded vertices reduced to 218). GT4R's modcar checker accepts all six cars.
GT3R's viewer rendered the converted W12; a bounded race smoke also loaded its
own rim and six head/four tail/four brake lamps. The software-rendered race
exceeded the 45-second screenshot limit, so this is not an exhaustive nighttime
visual or drive-direction audit. Existing game engine support determines the
remaining cross-game rendering differences.

The earlier local engine build was stopped. Per the owner's instruction,
future test builds must come from GitHub Actions: download its artifacts and
test those. AGENTS.md and the client README now reflect that Actions is enabled.
These fixes are on main and available as Actions test builds; no release tag
or published release assets were changed by this conversion work.

## December 11, 2026: Missing 1.2.0 Android package built

The v1.2.0 GitHub release and its tag Actions run (48549932925) contain no Android
package or job. The newest Actions run (48717946144) likewise has no Android
artifact. Built arm64 Android locally from the exact v1.2.0 commit, 67e86d7,
using build/cache/build-release.sh and the existing Qt/NDK toolchain.

Signed with the existing release key; the certificate SHA-256 matches 1.0.2
(f68a8327b5df3a620204fb775ad74a59f918a1346f5c462392a94b5d4222629c).
Verified APK signature, 16 KiB ZIP alignment, package org.gtmods.manager,
versionName 1.2.0/versionCode 1008, and bundled installer, converter and OpenSSL.
Gradle release build and lint passed. No connected device was available for a
runtime test. APK and separate Android checksum are in
build/releases/1.2.0/dist (outside this source checkout). GitHub release assets
have not been changed.

## December 9, 2026: Support buttons beside the donors

Follow-up: the three README badge images had different widths, so they are now
equal-size page buttons (230 by 52 pixels) in each service's colour with its
logo, name and handle; Venmo uses a "V" mark since its logo is a wordmark. Same
links as the README. Checked in a local preview at 1600, 1100 and 375px wide.

Removed the Buy Me a Coffee button from the header of the home, race calendar
and mod pages. The home page introduction now shows Cash App, Venmo and Buy Me
a Coffee buttons, in that order, to the left of the donor list, with the same
badge images and links as the top of the README. Above 1400px the text, buttons
and donors sit side by side; from 701 to 1400px the buttons and donors share a
row below the text; on phones they stack. `/coffee.svg` stays for the README.

Validation: gofmt, vet, web package tests and build in the podman container;
local preview at 1600, 1450, 1100 and 375px wide.

## December 9, 2026: Second trusted uploader

`AUTO_APPROVE_USERS` now lists FRR35H (user 10) and super_bear_arabic (user 13).
Config change only, no new executable; after the restart the startup log reports
two auto-approved users and the home page answers 200. Previous config:
/var/backups/gt-mod-repo-config.env.20261209T073738Z.

## December 8, 2026: Trusted uploaders and laptop-only development

`AUTO_APPROVE_USERS` in /etc/gt-mod-repo/config.env takes a comma-separated,
case-insensitive list of usernames whose new mods and versions are published
without moderation. It is set to FRR35H (user 10). The website upload form says
the mod is published; the desktop app still shows its fixed approval message.

Validation: upload integration test for trusted and ordinary users, full server
tests, vet and build in the podman container. Deployed 88b344c plus the live
mod-count edits, excluding Discord reminder edits; executable SHA-256
a1c75e7347ccad6ee5ea28ee9094a2aaf09435e8c1f60b2e36fdbecc2fba20ed. The startup log
reports one auto-approved user; public health and the served upload script verified.
Rollback executable and config: /var/backups/gt-mod-repo.autoapprove-20261208T074933Z.

Development moved to the laptop checkout, pushed straight to GitHub. The VPS
checkout /opt/gt-mod-manager was deleted after confirming GitHub held all its
commits and the laptop its uncommitted edits; archive:
/var/backups/gt-mod-manager-repo-20261208T074957Z.tar.gz.

## December 7, 2026: Homepage donors

Added a donor list on the right of the homepage introduction: Alexun (€25),
Alex (R$20, Brazilian reais), and Someone (US$10), in that order. The list
stacks below the introduction on smaller screens. Amounts are displayed in
their original currencies. No database or user data changes.

Validation: server tests, vet, build, and live desktop/mobile layout checks.
Deployment preserves the existing live mod-count updates and excludes unrelated
Discord reminder edits. The prior server executable is backed up for rollback.

## December 7, 2026: 1.0.2 published and desktop update discovery verified

Published https://github.com/sxdot/GT-Mod-Manager/releases/tag/v1.0.2 as the latest
stable release, tagged at c43b062. Uploaded the Linux AppImage, Windows ZIP, signed
Android arm64 APK and SHA256SUMS. All four GitHub asset digests matched the local
files before publication; the public checksum download matches the local copy.

The unauthenticated releases/latest endpoint returns v1.0.2, with draft/prerelease
both false and all four expected assets. The unchanged desktop updater, exercised
with version 1.0.1 and isolated settings, displayed the 1.0.2 update offer with
Update now available; the test chose Later without installing anything.
Desktop users receive the offer on the next app start unless checks are disabled
or this version was skipped. Existing Android apps skip release checks and cannot
be notified retroactively: install the APK manually; its release signer matches 1.0.1.
No game files, real account credentials, or production service configuration changed.

## December 7, 2026: 1.0.2 package validation complete

Built Linux x86-64 AppImage, Windows x64 ZIP and Android arm64 APK in the existing
build/cache platform folders, sequentially, using the compiler/Go/Gradle caches.
Builds were limited to four workers and four CPUs. Packages and SHA256SUMS are in
build/releases/1.0.2/dist on the laptop; no public GitHub release was published.

Linux account/upload and desktop smoke tests pass. Both tests pass under Wine
with the packaged Windows DLLs and installer. The mock HTTP test now handles
case-insensitive header names and supports file diagnostics on GUI platforms.
The AppImage launches with its bundled runtime and reports 1.0.2. Windows ZIP and
APK archive checks pass. APK manifest reports version 1.0.2, version code 1004,
arm64-v8a, and its verified release certificate matches the previous APK.

Earlier full VPS Go tests, vet and server build passed. Real-disc repeated imports
retained both cars without rewriting the first model; fresh converted body, night
and wheel GLBs passed compact-vertex checks. Native Windows hardware and Android
devices were not exercised; the original reported race crash is not reproduced.
Existing unrelated server changes remain outside these commits.

## December 7, 2026: Settings, website login and uploads (1.0.2)

Added a top-right Settings gear and Upload action. Settings includes website account
login/logout, per-game managed-mod counts, app version, https://gtmods.site, credit
to Dylan Harkleroad aka sxdot, and the README's BuyMeACoffee, Cash App and Venmo links.
Sessions use an in-memory cookie jar; passwords are not saved. Upload routes through
Settings when login is needed, rechecks account permissions, loads active categories
and size limits, and offers all fields of the website's new-mod form. ZIP data is
streamed through a seekable device with bounded metadata/screenshot memory. Progress,
cancellation, server errors and administrator-approval status stay in the app.
The app's listing, screenshot and download origin is now https://gtmods.site.

Validation: Linux desktop and account/upload smoke tests pass, including login,
cookie authentication, streamed upload framing, logout and rendered dark panels.
The requested public API domain responds directly with HTTP 200. VPS full Go tests,
vet and server build pass. The owner authorized cached packages for all three
platforms, capped at four workers; package validation is underway.

## December 7, 2026: Converted-car model memory fix (1.0.2)

Preserved and reviewed the prior local trial fix: compact_glb gives each primitive
only its referenced vertices, remaps its indices, and retains material, texture,
transform and LOD data. Applied to bodies, night models and wheels in both conversion
directions. Existing converted cars need explicit reinstallation to regenerate models.
This fixes confirmed vertex duplication; the user's original crash is not reproduced.

Both converter source files passed syntax checks and the Linux converter rebuilt.
A real GT4 disc import of the Peugeot 106 followed by an Acura NSX retained both
cars and preserved the first model without rewriting it (same bytes and inode).
All six fresh body/night/wheel GLBs passed per-primitive compact-vertex validation.
The comparison tool also confirmed unchanged indexed geometry/attributes in a prior
trial model (770,704 loaded vertices reduced to 2,751). New race-crash reproduction
is not claimed; the original reported crash remains unproven.

## December 7, 2026: Additive disc car imports (1.0.2)

Repeated disc car imports now preserve the existing set and convert only selected cars.
Installed cars are green, labelled, selectable, and initially unticked: selecting one
explicitly reinstalls it. Unselected cars and their assets stay installed. Empty
conversion output is rejected before changing the live set. Disc course selection
keeps its existing behavior; complete car sets can be removed through Installed mods.

The installer merges preserved files into its verified transaction, retains the
existing conflict/journal protections, and recalculates the combined fingerprint.
Desktop files are hard-linked into staging where supported, avoiding unchanged model
rewrites; document providers use the existing staged-copy approach.

Validation: complete Go tests, vet and server build; regression tests for both import
directions with desktop and document-provider filesystems, repeated additions,
explicit reinstalls, partial/empty conversions, preserved models/images, and uninstall.
Local packages use the established build/cache folders and compiler/Go caches with
at most four workers. No production service or public release is changed.

## December 7, 2026: New public domain

Updated the app repository default, server PUBLIC_URL fallback, README links,
and analytics test URLs to https://www.gtmods.site. The old domain remains
served by Caddy for existing app versions. No app release or production
service deployment is included in this repository change.

Validation: complete server tests, vet, and memory-limited server build;
tracked-file scan confirms no old-domain references remain.

## December 7, 2026: Live public mod counts

The home page already queried public counts at render time. Added a no-store
`GET /api/v1/mod-counts` endpoint using that same SQLite query: approved, visible
mods with at least one approved version, counted once per mod. The home script
fetches on load and every 30 seconds, and refreshes on visibility/page restoration.
Requests time out after 10 seconds, do not overlap, bypass browser caching, validate
both counts, and retain the previous totals on errors. HTML now uses no-store;
content-versioned scripts deliver the polling update. No schema changes.

Validation: temporary-SQLite HTTP lifecycle coverage for pending/approved mods and
versions, multiple versions, hide/restore, unapproval, deletion, empty game totals,
cache headers and database failure. Node polling harness covers initial fetch,
30-second interval, changed/zero/singular totals, retry, malformed counts and page
restoration. Full server tests, vet, JavaScript syntax and build passed, including a second
server check on an isolated release tree excluding unrelated edits.
Production data is not modified by these checks. Existing Discord reminder edits
are excluded from this change and its deployment build.

Deployed December 7, 2026; service active, health successful, executable SHA-256
434cb03d3867095f74d619c64b252c4eea0a955d3734830f49c344c337498e77.
Public HTTPS counts and HTML matched the read-only database totals (GT3R 14, GT4R 805),
both returned no-store, and the served versioned script matched the tested source.
Rollback executable: /var/backups/gt-mod-repo.counts-20261207T184456Z/gtmodrepo.
Committed and pushed December 9, 2026 after user approval.

## December 6, 2026: Gran Turismo 4 courses for GT3 Revisited

Added **DISC COURSES** (sidebar and phone layout): the app lists the 81 circuits of the player's Gran Turismo 4 disc, and
the bundled converter (`converter/courses.cpp`, modes `list-courses` and `gt4-courses`) installs the chosen ones in GT3
Revisited with their names and pictures, as one managed mod per disc. See docs/revisited-compatibility.md.

GT3 Revisited needs mod course support (https://github.com/matt-pulsipher/GT3-revisited/pull/651); 0.9.4 and older ignore
the courses. Do not release the app with this before a GT3 Revisited release has it, or say so in the notes.

Verified: installer Go tests; the Linux and Windows builds (the converter code alone compiled for Android, no APK built or
run); the dialog's choose, install, choose again and remove with real US discs in an offscreen run; every course converted
(about a minute, 1.2 GB) and driven by GT3 Revisited's autopilot.

Known: the autopilot's Skyline snags on the fence at Swiss Alps and on a wall at Route 5 Reverse and Clubman Stage Route 5
Reverse, so computer opponents may lose time there. Tokyo R246 has no still picture.

## December 5, 2026: Calendar CMS, bot synchronization and admin navigation

Added a CMS Calendar tab for past/upcoming event search, creation, metadata edits, rescheduling
and confirmed deletion. Owner IDs and signups survive edits; capacity cannot fall below signup
count. Stale edits/deletions are rejected and event changes join the CMS audit history.

Calendar edits now queue durable Discord work in the same transaction. Original announcements
are updated by stored message ID (older ones are found by their generated event link). Time
changes reset reminder claims for the new schedule and post an old/new-time notice; deletion
marks the original post cancelled and queues a cancellation notice. Public calendar creation
and deletion use the same queue. Delivery status and retry controls are in the CMS. Existing
bot configuration is reused; no historical notifications are queued during migration.

Removed the public Moderation and Analytics controls; one CMS link remains. Both tools are
linked within the CMS, with an admin-only moderation page reusing the existing dialog/APIs.

Verified: complete Go tests, vet and build; targeted mock-Discord tests for message updates,
legacy lookup safety, role-mention restrictions, retry persistence/rate-limit backoff and stale
reminder suppression; API tests for new-time reminder scheduling, signup preservation, deletion,
authentication, origin validation and audit; real browser CRUD and header checks on isolated
data. A read-only production bot permission check passed. No real events or Discord messages
were changed by validation. See docs/race-discord-sync.md.

## December 5, 2026: Admin catalog CMS

Added `/admin/catalog` and an admin-only Catalog editor navigation link. Administrators can search
all mods, edit titles/descriptions/categories, edit version labels/changelogs/licenses, hide or
restore public listings/downloads, and manage category labels/order/availability. Stable mod
slugs, game keys, upload files, checksums and moderation states are preserved. Category choices
and display labels are database-driven in public pages, catalog JSON and new uploads.

Edits are transactional, validated, protected by admin sessions and same-origin checks, and reject
stale revisions. Before/after history records the administrator and UTC time. Unsaved mod and
category draft protection is included. New additive tables are documented in docs/catalog-editor.md.

Verified: fresh server tests, vet and build; real Chromium workflows against an isolated database
for editing/saving, category creation/rename, hide/restore, public metadata and history; desktop
and phone widths. Production SQLite backup integrity and a repeated migration on its copy were
verified before deployment. No production mod metadata was edited during validation.

## December 5, 2026: GT3 Revisited Web analytics

Game document visits now go through the existing Go analytics middleware. Caddy routes only
`/gt3/` and the `/gt3/index.html` redirect to the application; JS/WASM assets remain static.
Set `GT3_WEB_DIR=/srv/gt3web` in the service environment to enable the document route.
The dashboard adds separate GT Mod Manager and GT3 Revisited Web view totals for the selected
range and labels game visits in recent activity. Combined visitor/browser/location/bot stats
include both sites. No schema migration, tracking script, ISO access, or new public collection API.
Views measure page visits, not game starts or play time; historic unrecorded game visits cannot
be recovered.

Verified: regression coverage for direct visits, redirects, game options, repeat visits, HTTP
metadata, failed responses, asset exclusion, proxy visitor metadata, bot handling, and selected
range site breakdown; fresh complete Go tests, vet, and build. The dashboard renders and updates
both site counts in Chromium with isolated fixture data.

## December 5, 2026: Header support button

Added the yellow Buy Me a Coffee button immediately after the GT Mod Manager brand on the home,
race calendar, and mod detail pages. It links to `https://buymeacoffee.com/sxdot` in a new tab.
The official button artwork from the GT3 Revisited Web README is served as a local SVG asset.
The brand and support button stay grouped while the header and navigation wrap at smaller widths.

Verified: fresh memory-limited server tests, vet, and build. No database or service configuration changes.

## December 5, 2026: GT3 Revisited Web navigation

Added a **GT3 Revisited Web** link beside Download app in the home, race calendar, and mod detail
page headers. It uses the existing navigation button styling and opens `/gt3`; Caddy redirects
that path to the separately hosted browser game at `/gt3/`. Visitors choose their own local ISO.

Verified: fresh server tests (`GOMAXPROCS=2 go test -p 1 -count=1 ./server/...`),
`go vet`, and the memory-limited Go server build. No database or runtime configuration changes.

## December 5, 2026: Android app

The client builds for Android (Qt 6.12.1, NDK r30). GT3 and GT4 Revisited keep their mods folder in private storage
and show it through their documents provider (`GT3DocumentsProvider`). The app gets the game's folder once through the
system folder picker and keeps the permission. The Go installer now works through a `FileSystem` interface
(`server/internal/installer/fs.go`). Desktops use real folders, and Android uses the provider through callbacks into
the app (`server/cmd/gtmodinstall-android`, a c-shared library; `client/android/src/.../GameFolders.java`). The
provider never moves a file over an existing name, so state files are now replaced in three steps: write
`<name>.new`, remove the old file, then move. Readers fall back to `<name>.new`. Phones get a single-column layout:
filters in drop-down lists, and the mod list and details as separate pages. PCSX2 conversions are desktop only.

Car conversions on Android (added the same day): gtcarport builds as `libgtcarport.so` for Android
(`converter/gtcarport.cmake`, entry `gtcarport_run`; only it and `gtcarport_set_opener` are exported, so SDL's
`JNI_OnLoad` stays hidden). The installer gains `Options.RunCarPort` (an in-process converter) and `stageLocally`,
which converts in a local temporary folder and copies the result into a folder that has no real path. The Android
library passes a `carport` callback. The app picks disc images with the system file picker and keeps read permission.
The converter gets `/gtmm-content/<percent-encoded URI>` and opens it through the app: the library defines its own
hidden `fopen64`. SDL on Android looks for any file it cannot open in the app's assets, through Java the converter has
not set up, which crashes. So the converter now reads only files that exist and lists only folders that exist
(`read_file`, `load_ini`, `files_in`). The phone layout has a Disc cars row and shows Install for GT3 Revisited. On
phones the car picker fills the screen and a tap on a row chooses the car. The GT3 → GT4R picker now says the cars keep
their own wheels.

Verified in the emulator with real GT3 (v1.10) and GT4 (v1.01) discs:
- GT3 → GT4R: the GT3 disc's 234 cars listed; two converted and installed with their own GT3 wheels;
- GT4 → GT3R: the GT4 disc's 722 cars listed; two converted and installed with their own GT4 wheels;
- GT PSP Supercars 1.2 converted and installed into GT3 Revisited;
- cars installed before start ticked when the picker is opened again.

Verified in the Android 16 emulator (x86_64) with the GT3R 0.9.3 and GT4R 0.1.4 release APKs:
- the catalog over HTTPS (KDAB OpenSSL);
- the folder picker opens at "GT4 Revisited", and the app keeps access and creates `mods`;
- GT PSP Supercars 1.2 installs into GT4 Revisited's mods folder (the files checked in the Files app), then
  uninstalls.

The Go tests pass, including the full lifecycle run through a provider-like filesystem and an interrupted state-file
replacement. The desktop build and smoke test pass with Qt 6.12.1.

Not yet verified:
- a real phone (arm64);
- the game loading the installed mod (that needs a disc image);
- rollback on Android;
- large packs (each file is a few provider calls, so installs are slower than on desktop);
- signed release APKs.

## December 5, 2026

Added **Install for GT3 Revisited** for GT4 Revisited releases in the Cars category. The bundled `gtcarport` (converter/) turns each exported GT4 car into a GT3 Revisited car file with the player's Gran Turismo 3 disc: figures from the car's database rows, its body as a glTF from its race model, PNG dealer pictures, maker files for makers GT3 lacks, and a GT3 donor car for the rest. The installer helper runs it (`-car-port`, `-disc`) on the verified ZIP and installs the result under `gt3r-<slug>`. gtcarport builds from GT4 Revisited's unchanged source at a pinned commit; neither game's repository changes. See docs/revisited-compatibility.md.

Verified on the laptop: all 55 cars of the three live car packs convert; GT3 Revisited 0.9.x loads them (gt3tool modcar test drive of the Enzo; the Enzo races on Trial Mountain with its own body and GT3 rims); installer helper install and uninstall with the real Spec II pack ZIP; `go test ./server/internal/installer/`; desktop build with gtcarport and the smoke test. Body placement fixed after the first in-game test (bodies sat a ride height low; brake parts, lamp variants and wheel faces drawn into the export; bodies dark in dim parts of a course: vertex colours at half strength and no reflective materials). Not yet verified: Windows (gtcarport is not in the Windows ZIP yet), and the AppImage build.

## December 4, 2026

Added GitHub funding configuration and a README support button for Buy Me a Coffee (`sxdot`). Contributions help cover mod repository hosting costs and continued desktop app and website development. Verified the funding entry, support link, and preservation of existing README content; no application code changed.

## December 3, 2026

Browser uploads are live at https://www.gtmods.site after owner approval. Checked the production HTTPS health endpoint, upload capability (8 GiB), embedded form, and HTTP 401 for an unauthenticated submission. The authenticated end-to-end submission used an isolated database and storage on the VPS. The production SQLite backup passed its integrity check before the restart.

The existing Go, SQLite, embedded web frontend, Caddy, account handling, and pending-submission schema are in place.

- The authenticated upload form supports file selection, drag-and-drop, transfer progress, speed, remaining time, and cancellation. The button is available to contributors and administrators when uploads are enabled.
- The POST route accepts application/vnd.gtmods.upload. Send a fixed-length body with a UTF-8 JSON metadata prefix followed by the ZIP bytes. X-GTMods-Metadata-Length gives the prefix length in bytes. A session cookie and X-GTMods-Upload set to 1 are required. Browser requests must come from the configured site origin. Metadata stays in the request body.
- ZIP checks cover end-record consistency, central and local records, ZIP64 offsets and counts, overlapping records, checksums, safe paths, and expansion limits. Integration tests use real loopback HTTP, including partial TCP uploads and the concurrent reservation limit.
- Startup with uploads enabled validates stored paths and sizes against SQLite, locks upload storage to one server, and moves recognized unreferenced files to DATA_DIR/quarantine. Quarantined files continue to count against the quota. Inspect and resolve them before removing them. A missing or size-mismatched referenced archive blocks startup with uploads enabled.
- Administrators can open Moderation after signing in, review pending ZIPs and metadata, and approve or reject them. Decisions save the administrator, outcome, and timestamp in SQLite. New uploads remain pending until reviewed.
- The public catalog lists approved versions with game, category, and search filters (up to 50 matches). Public ZIP downloads require both the mod and version to be approved. GT PSP Supercars 1.2 was approved manually at the owner's request before deploying the moderation screen. Its public download was checked against the stored SHA-256.
- The moderation release is live. Production catalog, range downloads, upload discovery, health, and the unauthenticated moderation boundary were verified over HTTPS. Authenticated approve and reject tests used isolated databases.

The contributor dashboard is live. The production homepage, versioned script, and HTTP 401 for unauthenticated history requests were verified. Signed-in users can open **My submissions** to see their own pending, approved, and rejected versions. Public download links appear for approved entries. The endpoint and paginated history reuse the existing session and database without a schema migration.

Public mod detail pages and catalog pagination are live. Verified the GT PSP Supercars detail page, catalog link, filtering, and range download over HTTPS. Mod pages show approved version history, changelogs, checksums, and ZIP downloads. The catalog shows the latest approved version of each mod and loads up to 50 mods per page.

Contributors can submit additional versions from **My submissions** on the live site. Verified the version upload controls and HTTP 401 for an unauthenticated submission over HTTPS. Each version has its own changelog and moderation decision. An approved release stays downloadable while an update awaits review. Version labels must be unique within a mod.

Optional license text and one screenshot per version are live. The upload protocol optionally accepts screenshot bytes between JSON metadata and ZIP, with their byte length in X-GTMods-Screenshot-Length. JPEG and PNG uploads up to 4 MiB are normalized to JPEG and counted against the storage quota. Administrators can preview them while reviewing. Approved version pages show the screenshot and license. Existing versions without this information still render.

A version can have up to five pictures. The first stays in `version_presentation`, which the desktop app and the lists use; the others are in `version_screenshots`, and the view `version_pictures` has them all in order. X-GTMods-Screenshot-Length takes a comma-separated list of lengths, and `?picture=2` on a screenshot address gives the second one. The mod page and moderation show them one at a time with previous and next buttons, and My submissions > Edit adds, removes and reorders them. The desktop app still uploads and shows one.

Administrators can add private feedback when rejecting a version on the live site. The contributor sees it in **My submissions**, and decisions continue to use the moderation audit transaction.

Upstream Linux and Windows profile locations and both Revisited ZIP planners are recorded in docs/revisited-compatibility.md, with source commits and the structure of the live GT PSP Supercars ZIP as a reference.

The Qt 6 desktop client now has profile detection, a website-themed catalog with game and category navigation, native mod details and version history, and size/SHA-256-verified ZIP downloads. The mod-details API and catalog archive sizes and checksums are live. The GT PSP Supercars ZIP downloaded over HTTPS matched the checksum returned by the live API. An isolated upgrade from the currently deployed binary preserved an existing mod, account and sessions, and passed screenshot approval and rejection-feedback checks. The app displays available catalog details on older servers. An offscreen Qt smoke test passed on the VPS and covers detection, catalog loading, verified downloads, and rejection of corrupted downloads. GitHub Actions is disabled repository-wide at the owner's request. There were no active runs to cancel. The project is built and tested locally.

The desktop app installs and updates verified native ZIPs, reports overlapping game assets, protects unmanaged or externally edited folders, retains one prior version for rollback, and can uninstall owned folders from its offline **Installed mods** view. The helper journals directory moves and restores the previous state after an interrupted operation. Linux desktop smoke tests exercised actual installation and uninstall using a temporary profile. Go tests cover multi-root ZIPs, duplicate virtual textures, updates, rollback, checksum and path validation, and recovery. Exercise large real-world ZIPs and proxy transfers when representative archives become available. The quota calculation conservatively counts bytes already written by active uploads alongside their reservations.

The Linux x86-64 AppImage was built in an isolated Ubuntu 24.04 container on the laptop and started successfully using its bundled Qt runtime. The bundled installer and Qt plugins passed a smoke test. A local Windows x86-64 standalone ZIP was built with Qt 6.8.3 and MinGW. The packaged app passed its offscreen catalog, download, screenshot, install, and offline uninstall smoke test under Wine with Xvfb. The Windows installer lifecycle and crash recovery tests also passed under Wine. Native Windows hardware has not been tested. The release workflow is inactive while repository Actions is disabled. Package builds were verified locally.

The public homepage renders approved catalog entries in its initial HTML and uses content-versioned CSS and JavaScript URLs.

PCSX2 texture pack support is live on the website after owner-approved deployment on December 3, 2026. The catalog marks raw packs separately, and the desktop app uses the local upstream converter and the player's matching disc image. The Go installer was tested with a converter fixture and the Qt smoke test passed on the laptop. A real disc and replacement pack have not yet been used to verify the full conversion.

Deployment of `7cb3b8f` passed fresh server tests, vet, and build. The previous executable and an integrity-checked SQLite backup are in `/var/backups/gt-mod-repo.pcsx2-20261203T162846Z`. After restart, verified HTTPS health, the PCSX2 upload selector and versioned JavaScript, public catalog, upload discovery, protected endpoint authentication, the new database table, and production SQLite integrity. Real-disc conversion verification remains outstanding.

## Desktop release 0.2.1

Prepared Linux x86-64 AppImage and Windows x64 standalone ZIP from the latest source, including PCSX2 conversion support and dark-dialog fixes. The desktop CMake version and application version are 0.2.1, with a `--version` option. Built on the laptop: Linux in Ubuntu 24.04 with bundled Qt 6.4.2, and Windows using MinGW and Qt 6.8.3. Fresh server tests, vet, and build passed. Linux desktop tests and an extracted AppImage bundled-runtime smoke test passed; the AppImage reports 0.2.1. The packaged Windows desktop smoke test passed under Wine, and ZIP integrity/runtime checks passed. Native Windows hardware and real-disc PCSX2 conversion remain unverified. GitHub Actions remains disabled.

Release assets: `GTModManager-0.2.1-linux-x86_64.AppImage`, `GTModManager-0.2.1-windows-x64.zip`, and `SHA256SUMS`, published under `v0.2.1`. Linux SHA-256: `f959aceb0bdccc7653cb8200fc984f27464aae7883dc84090102bad90f9eafc8`. Windows SHA-256: `552620329a7bce704125ffd02f032b245e0e0ac9fff476ad4cdcd56a0b60d152`. Local packages and logs are in `build/releases/0.2.1` on the laptop.

## Race calendar

The GT4 SpecII Revisited page now links to **Online Races**. The live lobby page
loads all current public lobbies from the SpecII directory API, shows the lobby
host, selected or active track, racers, live race positions and laps, and offers
the game's `gt4specii://` join link. It refreshes automatically every 10 seconds
and can be refreshed manually. The lobby feed exposes live race positions as the
game client reports them; a lobby appears when an updated client registers it.

`/races` shows a month calendar and upcoming multiplayer races for GT3/GT4-Revisited. Any signed-in user can schedule a race (title, game, start time, optional driver limit, details); the organizer or an admin can delete it. Anyone can RSVP with their Discord name without an account; the browser keeps a cancel token so people can drop their own spot, and organizers/admins can remove anyone. Signups are rate-limited per IP. Tables: `race_events`, `race_signups` (created at startup). Deployed December 4, 2026 after tests, vet, and a temp-DB API smoke test; SQLite backup `repository.db.bak-202612042234` in the database folder.

Discord reminders are off until `DISCORD_BOT_TOKEN` and `DISCORD_GUILD_ID` are set in `/etc/gt-mod-repo/config.env` (optional `DISCORD_REMINDER_CHANNEL_ID`, `RACE_REMINDER_LEAD`, default `1h`). The bot needs the Server Members intent. Once per race it matches each name to a server member (username, then nickname, then display name), DMs them, and posts a summary with mentions to the channel if one is configured. The reminder path has not been exercised against Discord yet.

Race time zones: each race stores the IANA zone it was scheduled in (`race_events.timezone`, added by a startup migration; the first race predates it and is labelled UTC). The create API takes a local wall-clock time plus the zone and converts on the server (`time/tzdata` embedded). Viewers choose to see times in their own zone, each race's zone, or any zone; cards also show the organizer's time and the viewer's own time, and calendar days follow the chosen zone. Migration tested on a copy of production; backup `repository.db.bak-202612042246-tz`.

Race sign-ups take a Discord username (validated to current username rules, lowercased, unique per race, used only by the reminder bot and not returned by the public API) and a GT Revisited server nickname shown on the roster. Startup migration adds `race_signups.nickname` and copies the old single name into it. Reminders are enabled in production (DMs only, 1h lead); the bot uses REST only, so it shows offline in Discord. Backup `repository.db.bak-202612042303-nick`.

Race reminders support several lead times: `RACE_REMINDER_LEAD` is a comma list (production: `24h,12h,30m`). Sent reminders are recorded in `race_reminders(event_id, lead_seconds)`; when several leads are reached at once (late-scheduled race or restart), only one DM goes out and the longer leads are marked sent. Covered by `TestDueRaceReminders`. First production reminders and a test DM succeeded on December 4, 2026. Backup `repository.db.bak-202612042310-reminders`.

New races are announced in #online-play (`DISCORD_ANNOUNCE_CHANNEL_ID`) with a Discord timestamp, organizer, details, and RSVP link; mentions are disabled. Covered by `TestAnnounce` against a stub Discord API. Race 2 predated the feature and was announced manually on December 4, 2026. The schedule form can sign the organizer up as a driver (Discord username + server nickname) in the same transaction as the race; on by default.

Race announcements ping the @online racers role (`DISCORD_ANNOUNCE_ROLE_ID`); the role is mentionable, and allowed_mentions permits only that role. Covered by `TestAnnounce`.

Races store the organizer's GT Revisited server nickname (`race_events.organizer_name`, required on the schedule form) and show it as "Organized by" on the site and in announcements; older races fall back to the account username. Race 3 was relabelled to sxdot on December 5, 2026. Backup `repository.db.bak-202612050646-organizer`.

Admin analytics (`/admin/analytics`, data at `GET /api/v1/admin/analytics?days=1..365`): returns 404 to anyone but an admin session; linked from the home nav for admins only. Middleware in `server/internal/analytics` records successful GET page requests (not `/static`, `/api`, `/admin`) into `page_views` (path, client IP via Caddy's X-Forwarded-For, browser/OS/device parsed from the User-Agent, external referrer host, bot flag) through a non-blocking queue written in batches. A background worker resolves public IPs to country/region/city with ip-api.com's free batch endpoint into `ip_geo` (private/Tailscale IPs are labelled locally; set `ANALYTICS_GEOIP=off` to disable lookups). Rows older than `ANALYTICS_RETENTION_DAYS` (default 365) are pruned daily. Both tables are new (`CREATE TABLE IF NOT EXISTS`, no changes to existing tables). Written in a cloud session with UA/IP unit tests and an offline type-check; needs the standard VPS test/vet/build before deploy.

Upload archive rejections name the rule and the entry (`archive.Rejection`): the 422 reads `Archive failed security validation: "<entry>": <reason>`, and the journal logs the same with user, game and size. Before validation, `archive.NormalizeZIP` rewrites `\` folder separators (Windows PowerShell Compress-Archive) to `/` and drops a leading `./`, copying compressed data unchanged; the strict path rules then run as before, so `..`, drive letters and absolute paths are still rejected. A rewritten archive's stored size and SHA-256 describe the rewritten file. Prompted by bmw_m6_gt3.zip being rejected as "unsafe archive path" on December 9, 2026 (the December 6 fix 54eb102 covered a different rule).

## SpecII homepage

The site root now serves GT4 SpecII Revisited. `/gt4-re-specii` remains an alias. The Mod Manager catalog remains available at `/mod-manager`, and its internal home links now point there. The SpecII top navigation includes the Mod Manager, race calendar, desktop app, both browser game links, online races, sign-in, and account creation; sign-in and account-creation links open the matching Mod Manager dialog. The Mod Manager top navigation links back to SpecII. No SpecII side menu was added. Deployed December 14, 2026 with a backup of the previous server binary and production config at `/var/backups/gt-mod-repo.layout-20261214T073301Z`. The service health endpoint and the `/`, `/gt4-re-specii`, and `/mod-manager` pages were checked after restart. The configured Podman build could not start because `newuidmap` lacks capabilities in this environment, so the Linux binary was built with the installed host Go toolchain.

## Hybrid and INI Editor

The desktop app has two more sections in the left column (not on Android, where the mods folder is only reachable through the game's documents provider). **Hybrid** makes a new car from any car of the disc or the mods folder, taking its engine, sound, drivetrain, gearbox, tires and so on from other cars. It is written to its own mod folder, `hybrid_<label>`, because the games do not let a mod car replace a disc car. **INI Editor** edits `cars/*.ini` files with dropdowns for the fixed choices, keeps comments and unknown keys, checks the games' limits, and creates cars from scratch.

Donor figures are read from the player's own disc by `gtcarport specs gt3|gt4 <disc>`; none are shipped. Saving goes through `gtmodinstall -operation edit -folder F -file cars/x.ini -source TMP`, which also updates the installer's record of the folder so edited mods can still be updated and uninstalled. GT3 cars exported from a disc (`records = ...`) ignore their INI's figures, so the editor disables those fields.

GT3 shows nothing for a mod car without `[dealer] picture` and `thumb`, so hybrids and new cars get the original's from the player's disc (`gtcarport pictures gt3`: its dealer pages, then Arcade's `<label>_mini`, else drawn from the model; `pictures glb` for a mod body). GT4 falls back to the donor's itself. Hybrids choose their dealer, as some GT3 makers have none (`car.dealer` in `specs`).

CI keeps compiled C++ in an Actions cache (`ccache-linux-*`, `ccache-macos-*`), and a manual run with `linux_only` skips Windows and macOS.

## GT4 R-Spec's mod store

`GET /api/v1/store/{game}` answers with every public mod of a game at once (`{"mods":[...]}`: newest version, author, size, SHA-256, downloads, number of pictures, upload time; no descriptions), for the store in GT4 R-Spec's own menus. The game sorts, searches and compares versions itself, so the site is not told what a player has installed. The game also works without this route, from `/api/v1/mods`, which has no author and no number of pictures. Each mod also has `folders`: what mod folders the game makes of the newest archive, with each one's name, `mod.ini` version, car labels and a print of its files' paths and sizes (`internal/modfolders`), so the game can recognise mods that were installed by hand. A new table, `version_folders`, holds them; the car package scan fills it in the background after the start and after each upload (only file lists and small `.ini` files are read). Not deployed yet.
