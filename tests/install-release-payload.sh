#!/usr/bin/env bash
# Exercise the piped installer against an isolated home and release fixture.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
a=$(uname -m)
case $a in x86_64) a=amd64 ;; aarch64) a=arm64 ;; *) exit 0 ;; esac
mkdir -p "$tmp/release" "$tmp/bare" "$tmp/home/.local/bin"
mkdir "$tmp/stub"
for command in go git; do
  printf '#!/bin/sh\necho unexpected source build >&2\nexit 1\n' > "$tmp/stub/$command"
  chmod +x "$tmp/stub/$command"
done
release=$tmp/release
bare=$tmp/bare
bin=$tmp/home/.local/bin
printf 'independent bare\n' > "$bin/bare-mcp"
make_release() {
  tag=$1
  printf '#!/usr/bin/env bash\ncase $1 in version) echo %s ;; esac\n' "$tag" > "$release/offstage-linux-$a"
  printf 'server %s\n' "$tag" > "$bare/bare-mcp-linux-$a"
  printf 'driver %s\n' "$tag" > "$bare/bare-drive-linux-$a"
  {
    printf 'format\t1\noffstage\t%s\ncommit\t0708a392a2aa4e9253b3d057e42ce0ae2764104c\nbare\tv0.1.34\n' "$tag"
    for asset in "$release/offstage-linux-$a" "$bare/bare-mcp-linux-$a" "$bare/bare-drive-linux-$a"; do
      read -r digest _ < <(sha256sum "$asset")
      printf 'asset\t%s\t%s\n' "${asset##*/}" "$digest"
    done
  } > "$release/release.tsv"
}
install_release() {
  env -i HOME="$tmp/home" PATH="$tmp/stub:/usr/bin:/bin" OFFSTAGE_VERSION="$1" \
    OFFSTAGE_RELEASE_BASE="file://$release" OFFSTAGE_BARE_RELEASE_BASE="file://$bare" \
    bash -s -- "${2:---binary-only}" < "$root/install.sh"
}
make_release v0.11.0
install_release v0.11.0
test "$("$bin/offstage" version)" = v0.11.0
first=$(readlink -f "$bin/offstage")
test "$(cat "$(dirname "$first")/bare-mcp")" = 'server v0.11.0'
test "$(cat "$bin/bare-mcp")" = 'independent bare'
make_release v0.11.1
cp "$bare/bare-drive-linux-$a" "$tmp/driver"
printf 'bad driver\n' > "$bare/bare-drive-linux-$a"
if install_release v0.11.1; then echo 'installed a corrupt payload' >&2; exit 1; fi
test "$(readlink -f "$bin/offstage")" = "$first"
test "$("$bin/offstage" version)" = v0.11.0
mv "$tmp/driver" "$bare/bare-drive-linux-$a"
install_release v0.11.1
test "$("$bin/offstage" version)" = v0.11.1
test "$(readlink -f "$bin/.offstage-releases/previous/offstage")" = "$first"
second=$(readlink -f "$bin/offstage")
install_release v0.11.1
test "$(readlink -f "$bin/offstage")" = "$second"
unlink "$(dirname "$second")/bare-drive"
install_release v0.11.0 --bare-only
test "$("$bin/offstage" version)" = v0.11.1
test "$(readlink -f "$bin/.offstage-releases/previous/offstage")" = "$first"
test -x "$(dirname "$(readlink -f "$bin/offstage")")/bare-drive"
mv "$release/release.tsv" "$tmp/manifest"
if install_release v0.11.2; then echo 'installed a stable release without a manifest' >&2; exit 1; fi
test "$("$bin/offstage" version)" = v0.11.1
echo 'PASS clean install, failed upgrade, retry, complete previous payload and independent Bare'
