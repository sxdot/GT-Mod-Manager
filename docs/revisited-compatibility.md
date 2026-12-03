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
