#!/usr/bin/env bash
set -euo pipefail

if [[ $# -ne 2 || "$(uname -m)" != x86_64 ]]; then
    printf 'Usage on Linux x86_64: %s <desktop build directory> <output directory>\n' "$0" >&2
    exit 2
fi
build=$(realpath "$1")
mkdir -p "$2"
output=$(realpath "$2")
assets=$(dirname "$(realpath "$0")")
test -x "$build/gtmodmanager"
test -x "$build/gtmodinstall"
test -x "$build/gtcarport"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
fetch_tool() {
    local filename=$1 url=$2 expected=$3
    curl --fail --silent --show-error --location --retry 3 --output "$filename" "$url"
    printf '%s  %s\n' "$expected" "$filename" | sha256sum --check
    chmod 755 "$filename"
}

fetch_tool linuxdeploy-x86_64.AppImage \
    https://github.com/linuxdeploy/linuxdeploy/releases/download/1-alpha-20251107-1/linuxdeploy-x86_64.AppImage \
    c20cd71e3a4e3b80c3483cef793cda3f4e990aca14014d23c544ca3ce1270b4d
fetch_tool linuxdeploy-plugin-qt-x86_64.AppImage \
    https://github.com/linuxdeploy/linuxdeploy-plugin-qt/releases/download/1-alpha-20250213-1/linuxdeploy-plugin-qt-x86_64.AppImage \
    15106be885c1c48a021198e7e1e9a48ce9d02a86dd0a1848f00bdbf3c1c92724

export APPIMAGE_EXTRACT_AND_RUN=1
QMAKE=$(command -v qmake6)
export QMAKE
export EXTRA_QT_MODULES="waylandcompositor"
export EXTRA_PLATFORM_PLUGINS="libqoffscreen.so;libqwayland-egl.so;libqwayland-generic.so"
export PATH="$work:$PATH"
export OUTPUT="$work/GTModManager-x86_64.AppImage"

./linuxdeploy-x86_64.AppImage --appdir AppDir --executable "$build/gtmodmanager" \
    --desktop-file "$assets/gtmodmanager.desktop" --icon-file "$assets/gtmodmanager.png" --plugin qt
install -m 755 "$build/gtmodinstall" AppDir/usr/bin/gtmodinstall
install -m 755 "$build/gtcarport" AppDir/usr/bin/gtcarport
./linuxdeploy-x86_64.AppImage --appdir AppDir --output appimage

QT_QPA_PLATFORM=offscreen "$OUTPUT" --help
install -m 755 "$OUTPUT" "$output/GTModManager-x86_64.AppImage"
