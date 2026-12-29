# GT Mod Manager desktop client

The Qt 6 Widgets client browses approved mods, searches by name, filters by game and category, shows mod details and version history inside the app, and downloads ZIPs with size and SHA-256 verification. The game folder buttons check the Revisited profile paths and prompt for a folder if needed.

The native installer can install an approved version into a Revisited mods folder, keep the previous version for rollback, and uninstall manager-owned mods. Use **Installed mods** to manage them when the repository is offline. The installer reports shared game assets and refuses to overwrite an unmanaged folder or files edited outside the app.

Build from the repository source with CMake, a C++17 compiler, Qt 6.4 or later with Widgets and Network, and the Go toolchain specified in go.mod. CMake builds the installer helper alongside the app.

    cmake -S client -B build/client -DCMAKE_BUILD_TYPE=Release
    cmake --build build/client --parallel 2
    ctest --test-dir build/client --output-on-failure

Run gtmodmanager from the build output. The default repository is https://gtmods.site. Use --repository for an isolated server. Full release history, screenshots, and verified downloads require the current repository API. Older servers provide the catalog description and latest version.

Keep gtmodinstall (gtmodinstall.exe on Windows) next to the app when moving a development build.

## Games and mod updates

GT3-Revisited, GT4-Revisited, GT4 SpecII Revisited and Tourist Trophy: R-Spec each have their mods folder, shown and changed
under **More**. The two GT4 games share a folder unless one was changed; More also says which of them plays it, because GT4
SpecII Revisited's mods can do more and are installed and validated by its own rules.

The app remembers the version of every mod it installs. When the repository has a newer one, a notice appears over the
list and **Installed** shows how many: **Update to ...** updates one, **Update all** the rest. Mods copied into the folder by
hand are not tracked.

## Android

The same client builds as an Android app (arm64-v8a for phones, x86_64 for the emulator). GT3 and GT4 Revisited keep
their user data folder, mods included, in their private storage and show it to other apps through their documents
provider. The first time a game's folder is needed, the app opens Android's folder picker at that folder. The player
taps **Use this folder** and **Allow**, and the app keeps the permission. The installer runs inside the app as a
library (`server/cmd/gtmodinstall-android`). It does the same verified install, rollback and uninstall through the
provider (`client/android/src/org/gtmods/manager/GameFolders.java`). Phones get a single-column layout.

Car conversions work on Android too: **Install for GT3 Revisited** and the **Disc cars** buttons (GT3 → GT4R,
GT4 → GT3R), and **Disc courses**. The converter is built from GT4 Revisited's source as `libgtcarport.so` and runs inside the app. The
player picks each disc image once with the system file picker, and the app keeps read access. The converter cannot
open those documents by path, so the app passes `/gtmm-content/<percent-encoded URI>` and opens them itself; the library
defines its own hidden `fopen64` for that (`converter/gtcarport.cpp`). Conversions run in the app's cache folder and are
then copied into the game's mods folder. PCSX2 pack conversion is still desktop only.

Requirements: Qt 6.12 for Android (`aqt install-qt all_os android 6.12.1 android_arm64_v8a`, plus `android_x86_64`
for the emulator, and the matching `linux desktop` Qt as the host), the Android SDK (platform 36 or later, build-tools)
with NDK r30, JDK 21, Go, and a checkout of https://github.com/KDAB/android_openssl in `~/Android/android_openssl`
(or pass `-DGTMM_ANDROID_OPENSSL=<path>`).

    export JAVA_HOME=/usr/lib/jvm/java-21-openjdk
    ~/Qt/6.12.1/android_arm64_v8a/bin/qt-cmake -S client -B build/android-arm64 -G Ninja \
        -DCMAKE_BUILD_TYPE=Release -DBUILD_TESTING=OFF -DQT_HOST_PATH=$HOME/Qt/6.12.1/gcc_64 \
        -DANDROID_SDK_ROOT=$HOME/Android/Sdk -DANDROID_NDK_ROOT=$HOME/Android/Sdk/ndk/30.0.16248370
    cmake --build build/android-arm64 --target apk
    (cd build/android-arm64/android-build && ./gradlew assembleDebug)

If Gradle cannot find the Android Gradle plugin on a network where Google's download servers fail over IPv4, set
`JAVA_TOOL_OPTIONS=-Djava.net.preferIPv6Addresses=true`. A release APK must be signed before it can be installed.

## Packages

Build the Linux AppImage on Ubuntu 24.04 after compiling the client.

    client/packaging/appimage.sh build/client dist

The package bundles the app, installer, and required Qt plugins. The Windows bundle uses Qt's windeployqt with both the app and installer executables. Build test packages through GitHub Actions, then download and test its artifacts. Repository GitHub Actions is enabled.

## Updates

On launch the app asks GitHub for the latest release of sxdot/GT-Mod-Manager. When it is newer, the app offers
Update now, Skip this version or Later, with the release notes under Show Details.

- **AppImage:** downloads the new AppImage next to the running one, checks its size and its SHA-256 from the
  release's SHA256SUMS, replaces the old file and restarts.
- **Windows ZIP:** downloads the new ZIP into the app folder, and gtmodinstall verifies and unpacks it
  (`-operation extract-update`). The app then moves each new file over its own, keeping replaced files as
  `*.old` (removed on the next start), and restarts. If a file cannot be replaced, every change is undone.
- **pacman or AUR package (`/opt/gt-mod-manager`), other `/usr` installs:** never updated by the app. It only says
  that an update is out and to use the package manager.
- **Other builds:** the app offers to open the release page.

Packages are only downloaded from `https://github.com/sxdot/GT-Mod-Manager/releases/download/`. Set
`GTMODMANAGER_NO_UPDATE_CHECK=1` to turn the check off. `GTMODMANAGER_UPDATE_API` points the check at a local test
server; packages must then come from that server's origin. Each release must publish `SHA256SUMS` beside its
packages, and its asset names must end in `-linux-x86_64.AppImage` and `-windows-x64.zip`.

## Release 0.3.0

The `v0.3.0` GitHub release provides a Linux x86-64 AppImage, a Windows x64 standalone ZIP, and `SHA256SUMS`. Make the AppImage executable before running it. On Windows, extract the entire ZIP and keep the helpers (`gtmodinstall.exe`, `gtcarport.exe`), DLLs, and plugin directories alongside `gtmodmanager.exe`. Run `gtmodmanager --version` to check the desktop version.

Both packages bundle `gtcarport`, which installs GT4 Revisited car packs into GT3 Revisited with the player's own Gran Turismo 3 disc image, and converts the cars of the player's own discs between the games: Gran Turismo 3's for GT4 Revisited and Gran Turismo 4's for GT3 Revisited (**DISC CARS** in the sidebar; see `docs/revisited-compatibility.md`). **DISC COURSES** installs the courses of the player's Gran Turismo 4 disc in GT3 Revisited the same way.

PCSX2 conversion uses a separately installed matching Revisited converter (`gt3tool` or `gt4tool`) and the player's own disc image. Neither converters nor game assets are bundled.

Disc car imports are additive. Already installed cars are green and unticked; select one to reinstall it. Only selected cars are converted, and other installed cars are preserved. Remove the complete set through Installed mods. Empty conversion results leave the installed set intact.

## Settings and uploads (1.0.2)

The gear at the top right opens Settings: website login/logout, installed managed-mod
counts for each game, app version, the website, developer credit, and BuyMeACoffee,
Cash App and Venmo support links. Accounts use the existing website username/email
and password. Passwords are never stored, and the session ends when the app closes.

Upload opens Settings if login is needed, then offers the website's complete new-mod
form: name, URL slug, game, active category, description, version, changelog, package
format, optional license and up to five pictures, and ZIP. Categories and upload limits come
from the site. The app streams the archive, shows progress, supports cancellation,
and reports pending administrator approval. Website upload permissions still apply.
Listings, screenshots and mod downloads use https://gtmods.site by default; the
explicit --repository override remains available for isolated testing.

The converter now gives each glTF primitive only the vertices it uses, addressing
excessive loaded-model memory in converted cars. Existing cars must be explicitly
selected for reinstallation to regenerate their models. This addresses the confirmed
memory defect; the original reported crash has not been reproduced.

New local mock-server coverage is registered as account_smoke. It exercises streamed
body seeks, login, session cookies, upload metadata/archive bytes and logout without
contacting the website. The Linux account and desktop smoke tests pass, including
rendered dark settings and upload panels. Package builds run in the established
platform cache folders with at most four workers.
