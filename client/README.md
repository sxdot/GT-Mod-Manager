# GT Mod Manager desktop client

The Qt 6 Widgets client browses approved mods, searches by name, filters by game and category, shows mod details and version history inside the app, and downloads ZIPs with size and SHA-256 verification. The game folder buttons check the Revisited profile paths and prompt for a folder if needed.

The native installer can install an approved version into a Revisited mods folder, keep the previous version for rollback, and uninstall manager-owned mods. Use **Installed mods** to manage them when the repository is offline. The installer reports shared game assets and refuses to overwrite an unmanaged folder or files edited outside the app.

Build from the repository source with CMake, a C++17 compiler, Qt 6.4 or later with Widgets and Network, and the Go toolchain specified in go.mod. CMake builds the installer helper alongside the app.

    cmake -S client -B build/client -DCMAKE_BUILD_TYPE=Release
    cmake --build build/client --parallel 2
    ctest --test-dir build/client --output-on-failure

Run gtmodmanager from the build output. The default repository is https://gtmods.privatedns.org. Use --repository for an isolated server. Full release history, screenshots, and verified downloads require the current repository API. Older servers provide the catalog description and latest version.

Keep gtmodinstall (gtmodinstall.exe on Windows) next to the app when moving a development build.

## Packages

Build the Linux AppImage on Ubuntu 24.04 after compiling the client.

    client/packaging/appimage.sh build/client dist

The package bundles the app, installer, and required Qt plugins. The Windows bundle uses Qt's windeployqt with both the app and installer executables. Build and test packages locally. Repository GitHub Actions is disabled.

## Release 0.3.0

The `v0.3.0` GitHub release provides a Linux x86-64 AppImage, a Windows x64 standalone ZIP, and `SHA256SUMS`. Make the AppImage executable before running it. On Windows, extract the entire ZIP and keep the helpers (`gtmodinstall.exe`, `gtcarport.exe`), DLLs, and plugin directories alongside `gtmodmanager.exe`. Run `gtmodmanager --version` to check the desktop version.

Both packages bundle `gtcarport`, which installs GT4 Revisited car packs into GT3 Revisited with the player's own Gran Turismo 3 disc image.

PCSX2 conversion uses a separately installed matching Revisited converter (`gt3tool` or `gt4tool`) and the player's own disc image. Neither converters nor game assets are bundled.
