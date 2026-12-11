# Revisited mod compatibility

Source checked December 3, 2026.

| Game | Data directory override | Default Linux profile | Default Windows profile |
| --- | --- | --- | --- |
| GT3 Revisited | GT3R_DATA_DIR | $XDG_DATA_HOME/GT3Revisited/GT3Revisited, with ~/.local/share as the default data home | %APPDATA%\GT3Revisited\GT3Revisited |
| GT4 Revisited | GT4R_DATA_DIR | $XDG_DATA_HOME/GT4Revisited/GT4Revisited, with ~/.local/share as the default data home | %APPDATA%\GT4Revisited\GT4Revisited |

Both games use mods/ under the chosen profile. When the environment override is absent and portable.ini exists alongside the program, the program directory takes precedence over the SDL profile. The in-game Mods screen opens the active directory. [GT3 profile source](https://github.com/matt-pulsipher/GT3-revisited/blob/af8f0d93f006ab76fe2523e7b8c7059033b74fe9/src/game/gt_save.cpp#L662), [GT4 profile source](https://github.com/matt-pulsipher/GT4-revisited/blob/323ea19a419a25deec83b42afbfe3088e2881871/src/gt4r/app/app.cpp#L122), [SDL profile API](https://wiki.libsdl.org/SDL3/SDL_GetPrefPath).

A native mod normally contains a mod.ini manifest and content folders such as files/, textures/, cars/, makers/, or events/. The game archive planner accepts ZIPs containing one or more mod roots. It can also recognize specific content folders at the archive root or in a single enclosing folder without a manifest. Manifest roots, wrapper folders, and the ZIP basename affect the installed folder name. The game handles Store, Deflate, and ZIP64. [GT3 modding manual](https://github.com/matt-pulsipher/GT3-revisited/blob/af8f0d93f006ab76fe2523e7b8c7059033b74fe9/docs/MODDING.md), [GT3 ZIP implementation](https://github.com/matt-pulsipher/GT3-revisited/blob/af8f0d93f006ab76fe2523e7b8c7059033b74fe9/src/vfs/mod_archive.cpp), [GT4 engine pin](https://github.com/matt-pulsipher/GT4-revisited/tree/323ea19a419a25deec83b42afbfe3088e2881871/engine), [GT4 pinned ZIP implementation](https://github.com/matt-pulsipher/GT3-revisited/blob/fb905fcc88fa0a174dff1a2201b74a4e58a8c2cd/src/vfs/mod_archive.cpp).

The catalog category describes the mod. Installation must inspect ZIP contents and follow the game planner's mod-root rules. The repository's existing archive validation checks ZIP safety, and the upstream game determines how a specific mod loads. The public GT PSP Supercars 1.2 archive has a single enclosing psp-supercars folder and a mod.ini inside it. Its layout was inspected without extracting the archive or launching the game.

## PCSX2 texture packs

Catalog releases can be marked as PCSX2 texture packs. A ZIP must contain one pack with PNG replacements under replacements/. It can include matching PNG dumps under dumps/. The desktop importer can use a separately selected dumps directory when the ZIP has none. Some textures can match by filename alone. Others need corresponding dumps from the same disc release.

Conversion uses the gt3tool or gt4tool executable from the installed Revisited project and a matching disc image on the player's computer. The helper verifies the repository ZIP, stages the PNGs, runs the converter in a temporary workspace, and installs the resulting native texture mod through the existing managed installer. The disc and local dumps stay on the computer. [GT3 conversion command](https://github.com/matt-pulsipher/GT3-revisited/blob/af8f0d93f006ab76fe2523e7b8c7059033b74fe9/tools/gt3tool/cmd_texture_pack.cpp), [GT4 conversion command](https://github.com/matt-pulsipher/GT4-revisited/blob/323ea19a419a25deec83b42afbfe3088e2881871/tools/gt4tool/cmd_textures.cpp).

## GT4 Revisited car mods in GT3 Revisited

A GT4 Revisited car mod made with the Car database's export holds per car a `cars/<label>.ini`, a `.records` file with every database row the car names, its CAR4 models under `files/car/lod` and `files/car/menu`, and Tex1 pictures under `files/piece/car_*`. GT3 Revisited's own car files take figures instead (dimensions, weight, torque curve, gearing, tire sizes), a donor car from the GT3 disc, an optional binary glTF body and PNG pictures. The GT4 files cannot load in GT3 Revisited directly.

**Install for GT3 Revisited** on a GT4 Revisited release in the Cars category converts it. The desktop app downloads and verifies the ZIP as usual, then the installer helper runs the bundled `gtcarport` on each mod folder with the player's Gran Turismo 3 disc and installs the result under the key `gt3r-<slug>` (shown under Installed mods for GT3 Revisited, with rollback and uninstall). `car-conversion-log.txt` in the installed folder lists each car, its donor and anything left to the donor.

Per car, `gtcarport` writes:

- the figures from the car's stock rows: CHASSIS (weight, front weight share, length, height, wheelbase), RACINGMODIFY (tracks, drag coefficient), ENGINE (torque curve, at most 16 points, rev limit, idle, output factor, display texts), DRIVETRAIN (layout, front torque share), GEAR (stored ratios, final drive, reverse) and the tires' TIRESIZE rows. Computed gearboxes use the source game's stock computed ratios;
- the body as a `.glb` from the race model with its first paint and without wheels (the car's own rim is exported separately and assigned as its default), and the width measured from it. The body's draw switches are settled as a race standing still settles them (brake lamps and headlamps off; the brake parts drawn in each wheel's frame and the other per-part frames left out; the spoiler as built). The model's y = 0 is the ride height, so the body is lifted by the stock front and rear ride heights (SUSPENSION +0x04 / +0x0A) to put its origin on the ground, and `ride_height_mm` is the front's. Flat wheel faces some bodies draw in the plane of the tires' outer faces (CHASSIS +0x12 / +0x14), which GT4 textures with the wheel set's picture, are left out inside 1.3 tire radii of each hub; the surfaces GT4 draws a reflection pass over become `paint_` materials (GT3 Revisited's car lighting and reflections; blended ones stay glass), and the vertex colours are doubled from the PS2's 0x80 = 1.0 to glTF's 255 = 1.0;
- the dealer picture (640x448), strip button (51x27) and name logo (256x80) as PNG;
- a `makers/<maker>.ini` for a maker the GT3 disc lacks, with a region from the source maker file's country, and its pictures: the mod's own, else (GT4 disc cars) the GT4 disc's region-page button (`piece/tuner_logo2/<key>.img`, 51x27) and dealer logo (`piece/tuner_logo/<key>.img`, 475x190), `<key>` the maker's name in lower-case letters and digits, else its first word. Without a button GT3 Revisited shows a blank one;
- GT4's other paints as liveries of the car (`liveries/<label>_<n>/`, named from VARIATION +0x0C): each holds the body textures that differ in that paint, under the paint-0 picture's key, since GT3 Revisited can only tint a glTF body.

The donor is the GT3 car with the same label when there is one, otherwise the GT3 car with the same drive layout closest in power and weight. It lends suspension geometry, steering, brakes, tire compounds, driving aids, the engine sound. The converted car wears its source rim through `[model] wheel`. The menu model is not converted. A formula car (mid-engined past 1.3 PS/kg, or open-wheeled and light) borrows from GT3's formula cars only and keeps their engine sound; a computed gearbox gets the ratios GT4 makes for the car as sold.

`gtcarport` is compiled from GT4 Revisited's unchanged source (its engine library, which includes GT3 Revisited's engine) at the commit in `client/CMakeLists.txt` (`GTMM_GT4R_COMMIT`); `converter/gtcarport.cmake` adds the program to that project through `CMAKE_PROJECT_GT4Revisited_INCLUDE`. Set `GTMM_GT4R_SOURCE` to build against a local checkout, or `GTMM_BUILD_CARPORT=OFF` to leave it out.

### How gtcarport converts a body

These rules live in `converter/gtcarport.cpp` and apply to every pack the app converts, so a fix found on one car carries
over to the next pack:

- **Model and frame.** Model 0, LOD 0 of the body set, with its first paint. GT4's frame puts y = 0 at the body's
  underside and the front at -z; the converter lifts every vertex by the stock ride heights (SUSPENSION +0x04 front,
  +0x0A rear), interpolated from axle to axle, because a GT3 Revisited body sits on the ground.
- **Draw-program switches.** Brake lamps and headlamps are off (callbacks 0 and 7). Shapes drawn in a wheel's frame
  (11-18, brake discs and calipers) and in the other part frames (20-39) are skipped. The spoiler stays as built (47).
- **Alpha test.** GT4 body textures keep reflectivity in their alpha. Texels with alpha 0 are holes that GT4 removes
  with an alpha test (arches, grilles, wiper strips). Those holes are often filled with a loud key colour, such as the
  red under a wiper. The body is decoded with `program_alpha_test`, as GT4 Revisited's race renderer does, so those
  surfaces export as glTF `MASK` materials.
- **Wheel faces.** Some bodies draw flat wheel faces in the plane of the tyres' outer faces. GT3 Revisited draws its own
  wheels, so these must go. A shape is removed only when every vertex lies within 3 cm of that plane and inside the
  hub's disc. Removing single triangles cut jagged holes in arch bodywork that shares the plane.
- **Lighting.** PS2 vertex colours use 0x80 = 1.0, so they are doubled for glTF. Surfaces that GT4 draws a reflection
  pass over export as `paint_*` materials, which GT3 Revisited lights and reflects as paint. Blended surfaces export as
  `glass_*`. Without this, cars turn black in dark areas.
- **Paint brightness.** GT4 draws paint as a dark base texture plus an additive reflection pass weighted by texel alpha.
  The converter bakes that light into copies of the paint textures by scaling each colour (`kBakedReflection`, up to
  x1.5). Adding white instead washed saturated paints out. Each car gets one paint, its first paint's name `= #FFFFFF`, because
  GT3 Revisited multiplies paint materials by the chosen colour; the others are liveries.
- **Glass and stickers.** Only blended surfaces that GT4 draws a reflection pass over (real windows) export as `glass_*`.
  Other blended surfaces (window stickers, lamp lenses, wiper blades, glare streaks) export as plain see-through
  `mat_*`. Otherwise GT3 Revisited lays its glass reflection over them, which looks like a film over the windscreen.
- **Lamps.** GT4 lights a lamp by swapping its lens picture or by drawing an additive glow over it. GT3 Revisited lights
  `brake_*` materials while braking and `lamp_*` ones all the time. The converter builds each body three times: as is,
  with the brake on, and with the night lamps on. A shape whose picture changes, or which lies under a glow that only the
  lit build draws, becomes `brake` or `lamp`. GT3 Revisited multiplies the lens picture by its light, so lit lenses get
  about twice as bright, not haloed like GT4's glows.
- **Lamp glows.** Both directions write explicit `[lamps] head`, `tail` and `brake` lists using the engines' shared
  format. Positions and sight-test points get the same ride-height lift as the exported body; axes, size, colour,
  power and fade are retained, including empty lists, so cars with no headlights do not inherit donor headlights.
  GT4 flashing/spoiler fields are retained in the text (GT3R currently ignores them). Donor car files are no longer
  copied or patched just to relocate lights.
- **Night bodies.** The actual GT4 lights-on draw is exported, preserving pop-up headlight positions and the night
  textures. Night tail emission is written into the material lighting state alongside dynamic brake emission; a
  separate centre brake light is not treated as a tail light. Brake detection compares texture pixels and UVs, not
  texture names, and splits only the changed triangles out of shared bumper/trim primitives.
- **Original wheels.** The stock GT4 rim becomes a mod wheel assigned by `[model] wheel`. Its still-face callbacks
  select the correct face texture rather than always forcing set 3. Wheel GLBs use the engine's rim export mode.
- **Reverse.** Both stored and computed GT4 reverse ratios are written as negative magnitudes for GT3R. Forward
  ratios keep their positive values. This fixes new conversions; existing imported cars must be selected again
  for reinstallation. Unrelated hand-authored GT3R mods with a positive reverse ratio need that value corrected too.
- **Scripted bodies.** Bodies are decoded with GT4 Revisited's car settings: reflection passes kept apart (the export drops
  them) and the script's still registers set for brake and time of day.
- **Known issue.** The Tuscani CCS's black glass roof shows body-colour bars in GT3 Revisited. They come from the roof glass
  picture itself; the cause is not found yet.
- **Reinstalling.** If GT3 Revisited's own mod screen removed a converted pack, every folder of the installed version
  is gone. The installer then drops the stale record, so the app can install the pack again.

## Disc cars between the games

**DISC CARS** in the sidebar installs the cars of one game's disc in the other game: **GT3 cars for GT4R** picks from
the player's Gran Turismo 3 disc, **GT4 cars for GT3R** from their Gran Turismo 4 disc. The app finds both disc images
the way the other conversions do (the one chosen before, else the game's own `config.ini` `[game] disc`, else it asks),
lists the other disc's cars with `gtcarport list gt3|gt4 <disc>` and shows them with a search box and Select all /
Select none. Already installed cars are green and unticked; select one to reinstall it. **Install** runs the installer helper with `-disc-cars`, which calls
`gtcarport gt3-to-gt4` or `gt4-to-gt3` into one folder, `gt3_disc_cars` (GT4 Revisited) or `gt4_disc_cars`
(GT3 Revisited), managed under the key `gt4r-gt3-disc-cars` or `gt3r-gt4-disc-cars`. Importing again adds the selection to that
folder, preserving other cars and their assets. Only selected cars are converted. Empty conversions leave the installed
set intact. Use **Installed mods** to uninstall a complete set. `car-conversion-log.txt` in the
folder lists each car and its donor. The converted cars hold the player's disc data and are only for their own use.

Converting all 234 GT3 cars takes about a minute; all 722 GT4 cars take about two and a half minutes and 1.9 GB.

### GT3 cars in GT4 Revisited (`converter/gt3togt4.cpp`)

Each GT3 car becomes a GT4 Revisited mod car (`cars/<label>_gt3.ini`, the format GT4 Revisited's PLAYING.md describes)
with a body of its own:

- **Donor.** The driver, shadow and physics fields not exported still come from the donor. Lamps and rims come from the source car. The donor is the GT4
  car with the same label, else one whose name covers at least 80 % of the GT3 name's words with the same year and
  drive, else the nearest in power and weight with the same drive. 171 of the 234 cars find themselves.
- **Figures.** Weight, dimensions, tracks, the torque curve (scaled so its peak matches the catalogue PS), rev limit,
  gear ratios, tire sizes, price, year and category come from the GT3 database. `frontal_area_m2` is 0.82 x width x
  height. The engine sound is the donor's when it is the same car, else the GT4 car's whose engine is most alike
  (layout, aspiration, displacement).
- **Body.** The source menu and separate day, evening and night race models at their top level of detail, exported as glTF. GT3's body frame sits at the car's
  stock ride height (SUSPENSION +0x54); the converter lifts the body by it, since a glTF body has its origin on the
  ground. Lamp lenses are tagged as in the GT4 direction (built again with the brake lamps on).
- **Paint.** GT3 bakes each colour into its own body textures. Texels that differ between the first two paints are
  paint; triangles that sample them become tintable `paint_*` materials over the computed white paint, and the
  `[paints]` list carries each colour's name (carcolor) and RGB. Triangles that only touch paint texels keep the first
  paint's picture with those texels dark, as window seals are. A car with one paint keeps its baked colour.
- **Dealers.** Every chosen car is on sale, GT3's prize-only and hidden cars too. A car GT3 gives no price costs what
  the same maker's car nearest its year costs, else 100 Cr. A car names GT4's own maker where GT4 has
  it, matched by name. A maker GT4 lacks gets a maker file (`makers/<key>.ini`) with its country, so it has a dealer of
  its own on that country's page: McLaren and Williams (UK), Porsche (Germany), Lamborghini (Italy). GT3 files its
  hidden cars under the maker "-"; they get theirs by label. Cars of GT4's tuners (Nismo, Mugen, Spoon, TRD, Tom's,
  Mine's) stay with their donor's maker.
- **Night.** Each time of day's original geometry and textures are retained, with dynamic brake emission.
  The source GTCI lamp lists supply the actual lamp glows in the body's frame.
- **Wheels.** Original menu and race rims become a mod wheel assigned through `[model] wheel`. Stock rims embedded
  only in a car file are supported too. Current GT4R fits that wheel automatically in menus and races; no purchase
  or manual wheel selection is required. The car's original tire dimensions are exported separately.
- **Pictures.** The dealer picture and thumbnail are drawn by a software renderer (`converter/render.cpp`) from the
  front three-quarters on the car's stock rims, with a soft ground shadow.

### GT4 cars in GT3 Revisited

GT4's makers come out under their own names (Alfa Romeo, Mercedes-Benz, MG) and join GT3's dealers where GT3 has the
maker. A maker GT3 lacks gets a dealer on its country's page, or on the nearest one GT3's map has: Volvo goes to
Germany, SEAT to France, Spyker to Belgium, Hyundai and Proto Motors to Japan. Tire sizes outside GT3 Revisited's
limits (the oldest cars' narrow tires on tall rims) become the nearest size with the same diameter.

- **Dealers.** Every chosen car is on sale, GT4's prize-only cars too. GT4's concept and prize cars have no price, so
  each gets one in line with the cars like it that GT4 does sell (the Acura DN-X 90,000 Cr, the Nike One 1,000,000 Cr).
  Any other car without a price costs what the same maker's car nearest its year costs, else 100 Cr. A GT4 Revisited
  car pack keeps its own `for_sale`.
- **Lamps.** A lens is found by building the body again with the brake lamps on and with the lamps on: triangles that
  take another picture there, or that a glow shape covers, become `brake_*` or `lamp_*` materials. A lens that shares
  its shape with the bodywork round it (the Amuse S2000's) is cut out into a shape of its own. For races at dusk and at
  night the car gets a second body, `<label>_night.glb`, whose brake lenses also glow as tail lamps.
- **Open-wheel cars.** GT4 draws a few cars' moving parts in frames of their own: each wheel's (uprights, brake discs,
  the Caterham's cycle wings) and each suspension link's (wishbones, springs; car info +0x48). For the cars with
  suspension links they are placed as the car stands, wheels straight, and become part of the body; they do not steer
  or move with the suspension in GT3 Revisited, which draws a glTF body as one piece.
- **Wheels.** The car wears its own rim: the car file's wheel set, model 0 at its nearest level with its still face, as GT4
  Revisited draws it, exported in the engine's rim frame as a mod wheel (`wheels/g4_<label>.ini`, not for sale) that the
  car's `[model] wheel` names. GT3 Revisited puts its tyre round it, sized from the car's tyres.
- **Wheel openings.** GT3 Revisited draws its own wheels, so flat shapes in the plane of the tires' outer faces inside
  the wheel go, whole shapes or single triangles below the hub (the Audi TT-R's strip). Cut-out arch panels in that plane
  whose lower edge reads past their clamped picture are held inside it, since GT3 Revisited's smaller mip levels would
  draw that edge as a line across the wheel.

`gtcarport gt4-to-gt3` exports each chosen car as GT4 Revisited's Car database export does (`db::export_car`, with the
GT4 program's maker names) into a scratch folder, then converts it as a downloaded GT4 Revisited car pack (above).

## Gran Turismo 4 courses in GT3 Revisited (`converter/courses.cpp`)

**DISC COURSES**, **GT4 courses for GT3R**, lists the circuits of the player's Gran Turismo 4 disc
(`gtcarport list-courses <disc>`) the way Disc cars lists cars. **Install** runs the installer helper with `-disc-cars`
under the key `gt3r-gt4-disc-courses-<serial>`, which calls `gtcarport gt4-courses` into `gt4_disc_courses_<serial>`.
Choosing again replaces that disc's set. A course another mod already adds is shown but cannot be chosen, since the game
lists a label once. The converted courses hold the player's disc data and are only for their own use.

The game side is GT3 Revisited's `courses/<label>.ini` (its `docs/MODDING.md`, "Adding courses"): the courses appear in
custom races and the Event creator. GT3 Revisited 0.9.4 and older ignore them.

- **Course file.** `files/courses/US/gt4_<label>`, a genuine GT3 course file: scenery, sky and backdrop models, the road
  with its walls, gates, grid and lookup grids, the AI's lines, replay cameras, environment, visibility lists, billboards,
  lamp glows and map. A GT3 course (Trial Mountain, Smokey Mountain on dirt and snow) lends the tire smoke.
- **Left out.** The road's reflections, cones, moving scenery (a still pose), night road lamps and the start's camera shots.
- **Surface.** GT4's dirt and snow courses are `dirt`, dry and wet ones `tarmac`.
- **Name and pictures.** The disc's menu name without accents; logo, tile and map from `piece/crs_logo` and `crs_map`, the
  still from `mpeg/main/course.ipic`. A reversed course uses the forward course's where it has none.
- **Not listed.** Photo locations, the test course's license sections, the Fuji slalom and Sarthe's separate 24-hour
  files. The gymkhana pads and the Las Vegas drag strip are listed.

### Conversion regression checks

Use current Revisited builds with explicit mod lamps and default mod-car wheels. Older game builds can ignore
these fields. These changes affect newly generated files: explicitly select already imported cars to reinstall
and regenerate them; game updates alone do not rewrite existing conversions.

GitHub Actions runs `gtcarport_conversion_tests` on Linux. For test packages, download the Actions artifact and
exercise its bundled `gtcarport` with the player's discs. No disc data is uploaded to Actions. The converter tests
cover reverse sign, lossless lamp-list round trips, palette and UV-switched lenses, partial-primitive lamps,
centre brake lights and material-lighting GLB round trips. Synthetic tests do not replace in-game visual checks.
