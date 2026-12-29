#!/usr/bin/env bash
# Exercise the payload validator with local artifacts and checksum inputs.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
payload=(offstage-linux-amd64 offstage-linux-arm64 offstage-darwin-arm64 offstage-windows-amd64.exe offstage-apps-windows-amd64.exe)
bare=(bare-mcp-linux-amd64 bare-drive-linux-amd64 bare-mcp-linux-arm64 bare-drive-linux-arm64 bare-mcp-windows-amd64.exe bare-drive-windows-amd64.exe)
for asset in "${payload[@]}" "${bare[@]}"; do printf '%s\n' "$asset" > "$asset"; done
sha256sum "${payload[@]}" > SHA256SUMS
sha256sum -b "${bare[@]}" > bare.sums
commit=0708a392a2aa4e9253b3d057e42ce0ae2764104c
manifest() { bash "$root/tools/release-manifest.sh" v0.11.0-rc.1 "$commit" "$tmp" "$1"; }
{
  printf 'format\t1\noffstage\tv0.11.0-rc.1\ncommit\t%s\nbare\t%s\n' "$commit" "$(<"$root/BARE_VERSION")"
  for asset in "${payload[@]}" "${bare[@]}"; do
    read -r digest _ < <(sha256sum "$asset")
    printf 'asset\t%s\t%s\n' "$asset" "$digest"
  done
} > expected
manifest bare.sums | diff -u expected -
reject() {
  if manifest "$1" > failed 2> error; then echo "accepted invalid release: $2" >&2; exit 1; fi
  test ! -s failed
  test -s error
}
mac=(bare-mcp-darwin-arm64 bare-drive-darwin-arm64)
for asset in "${mac[@]}"; do printf '%s\n' "$asset" > "$asset"; done
{ cat bare.sums; sha256sum "${mac[@]}"; } > mac.sums
test "$(manifest mac.sums | grep -c 'bare-.*-darwin-arm64')" = 2
sed '$d' mac.sums > half-mac.sums
reject half-mac.sums 'missing Bare driver for the Mac'
apt_assets=(cage-ubuntu-26.04-amd64 cage-debian-13-amd64 cage-sources.tar.gz)
for asset in "${apt_assets[@]}"; do printf '%s\n' "$asset" > "$asset"; done
reject bare.sums 'missing Cage checksums'
sha256sum "${apt_assets[@]}" >> SHA256SUMS
manifest bare.sums > apt.manifest
for asset in "${apt_assets[@]}"; do
  digest=$(sha256sum "$asset" | cut -d' ' -f 1)
  grep -Fxq "$(printf 'asset\t%s\t%s' "$asset" "$digest")" apt.manifest
done
sed '/bare-drive-linux-amd64$/d' bare.sums > missing.sums
reject missing.sums 'missing Bare driver'
cp bare.sums bare.sums.duplicate
sed -n '1p' bare.sums >> bare.sums.duplicate
reject bare.sums.duplicate 'duplicate Bare server'
sed '1s/^[0-9a-f]\+/xyz/' bare.sums > malformed.sums
reject malformed.sums 'invalid digest'
printf 'tampered\n' > offstage-apps-windows-amd64.exe
reject bare.sums 'Offstage asset differs from checksums'
printf '%s\n' offstage-apps-windows-amd64.exe > offstage-apps-windows-amd64.exe
sed -i '/offstage-apps-windows-amd64.exe$/d' SHA256SUMS
reject bare.sums 'missing Windows helper checksum'
echo 'PASS release payload compatibility and integrity'
