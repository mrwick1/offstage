#!/usr/bin/env bash
# Write a versioned, tab-separated manifest for a complete release payload.
set -euo pipefail

if [ "$#" -ne 4 ]; then
  echo 'usage: release-manifest.sh TAG COMMIT DIST_DIR BARE_CHECKSUMS' >&2
  exit 2
fi
tag=$1 commit=$2 dist=$3 bare_sums=$4
root=$(cd "$(dirname "$0")/.." && pwd)
bare=$(<"$root/BARE_VERSION")
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || { echo "invalid Offstage tag: $tag" >&2; exit 2; }
[[ $commit =~ ^[0-9a-f]{40}$ ]] || { echo "invalid commit: $commit" >&2; exit 2; }
[[ $bare =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "invalid Bare version: $bare" >&2; exit 2; }

offstage_assets=('offstage-linux-amd64' 'offstage-linux-arm64'
  'offstage-darwin-arm64' 'offstage-windows-amd64.exe' 'offstage-apps-windows-amd64.exe')
apt_assets=(cage-ubuntu-26.04-amd64 cage-debian-13-amd64 cage-sources.tar.gz)
for asset in "${apt_assets[@]}"; do
  if [[ -e $dist/$asset ]]; then
    offstage_assets+=("${apt_assets[@]}")
    break
  fi
done
bare_assets=('bare-mcp-linux-amd64' 'bare-drive-linux-amd64'
  'bare-mcp-linux-arm64' 'bare-drive-linux-arm64'
  'bare-mcp-windows-amd64.exe' 'bare-drive-windows-amd64.exe')
# A Bare release can go out without the Mac builds. Macs then keep their version.
if grep -q -- '-darwin-arm64$' "$bare_sums"; then
  bare_assets+=('bare-mcp-darwin-arm64' 'bare-drive-darwin-arm64')
fi

checksums() {
  local sums=$1
  shift
  LC_ALL=C awk -v assets="$*" '
    BEGIN {
      count = split(assets, expected, " ")
      for (i = 1; i <= count; i++) wanted[expected[i]] = 1
    }
    {
      name = $2
      sub(/^\*/, "", name)
      if (name in wanted) {
        if (NF != 2 || length($1) != 64 || $1 !~ /^[0-9a-f]+$/ || name in digest) {
          print "invalid or duplicate checksum for " name > "/dev/stderr"
          failed = 1
        }
        digest[name] = $1
      }
    }
    END {
      for (i = 1; i <= count; i++) {
        name = expected[i]
        if (!(name in digest)) {
          print "missing checksum for " name > "/dev/stderr"
          failed = 1
        }
      }
      if (failed) exit 1
      for (i = 1; i <= count; i++) {
        name = expected[i]
        printf "asset\t%s\t%s\n", name, digest[name]
      }
    }
  ' "$sums"
}

offstage_rows=$(checksums "$dist/SHA256SUMS" "${offstage_assets[@]}")
bare_rows=$(checksums "$bare_sums" "${bare_assets[@]}")
while IFS=$'\t' read -r _ name expected; do
  actual=$(sha256sum < "$dist/$name")
  if [ "${actual%% *}" != "$expected" ]; then
    echo "checksum mismatch for $name" >&2
    exit 1
  fi
done <<< "$offstage_rows"

printf 'format\t1\noffstage\t%s\ncommit\t%s\nbare\t%s\n' "$tag" "$commit" "$bare"
printf '%s\n' "$offstage_rows" "$bare_rows"
