# GT Mod Manager desktop client

The Qt 6 Widgets client browses approved mods, searches by name, filters by game and category, shows mod details and version history inside the app, and downloads ZIPs with size and SHA-256 verification. The game folder buttons check the Revisited profile paths and prompt for a folder if needed.

Build with CMake, a C++17 compiler, and Qt 6.4 or later with Widgets and Network.

    cmake -S client -B build/client -DCMAKE_BUILD_TYPE=Release
    cmake --build build/client --parallel 2
    ctest --test-dir build/client --output-on-failure

Run gtmodmanager from the build output. The default repository is https://gtmods.privatedns.org. Use --repository for an isolated server. Full release history, screenshots, and verified downloads require the current repository API. Older servers provide the catalog description and latest version.

Automatic installation, conflict handling, rollback, and standalone packages are pending.
