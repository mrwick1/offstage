#!/usr/bin/env bash
# Build Cage in the target Ubuntu or Debian build environment. This does not
# install any system packages or replace the distribution's compositor.
# Install git, build-essential, meson, ninja-build, pkg-config and xwayland.
# Use libwlroots-0.19-dev on Ubuntu 26.04 to supply the development libraries.
# On Debian 13 use libwlroots-0.18-dev, with libwayland-dev, wayland-protocols
# and libxkbcommon-dev from trixie-backports.
set -euo pipefail

if [[ $# != 1 ]]; then
    echo 'usage: bash tools/build-apt-cage.sh OUTPUT_DIRECTORY' >&2
    exit 2
fi

output=$1
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

fetch() {
    local remote=$1 tag=$2 commit=$3 dir=$4
    git -c advice.detachedHead=false clone --depth 1 --branch "$tag" "$remote" "$dir"
    if [[ $(git -C "$dir" rev-parse HEAD) != "$commit" ]]; then
        echo "unexpected commit for $remote $tag" >&2
        exit 1
    fi
}

src=$work/cage
fetch https://github.com/cage-kiosk/cage.git v0.3.1 b7b774ac957b6d8c7b39f0dcb9ebe19de3e8a45d "$src"
fetch https://gitlab.freedesktop.org/wlroots/wlroots.git 0.20.0 c1d38536c926134698ff2615843e0d4103e84ac4 "$src/subprojects/wlroots"

options=(
    --wrap-mode=nodownload --buildtype=release -Ddefault_library=static
    -Dc_link_args=-Wl,--exclude-libs,ALL -Dman-pages=disabled
    -Dwlroots:examples=false -Dwlroots:renderers=gles2 -Dwlroots:xwayland=enabled
)
if ! pkg-config --atleast-version=2.4.129 libdrm; then
    fetch https://gitlab.freedesktop.org/mesa/drm.git libdrm-2.4.129 a8e5e10a873f67f557dc70e5407af4553f35edd9 "$src/subprojects/libdrm"
    options+=(-Dlibdrm:werror=false)
fi
if ! pkg-config --atleast-version=0.46.0 pixman-1; then
    fetch https://gitlab.freedesktop.org/pixman/pixman.git pixman-0.46.4 9cc163c9da0fb4da430641715313d95a6ec466d9 "$src/subprojects/pixman"
    options+=(--force-fallback-for=pixman-1 -Dpixman:tests=disabled -Dpixman:demos=disabled)
fi

meson setup "$work/build" "$src" "${options[@]}"
meson compile -C "$work/build" -j "${OFFSTAGE_CAGE_JOBS:-2}"
install -Dm755 "$work/build/cage" "$output/cage"
tar --exclude=.git -czf "$output/cage-sources.tar.gz" -C "$work" cage
