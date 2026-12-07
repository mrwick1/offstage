#!/usr/bin/env bash
# Populate an HTTP document root from two Windows builds, the native helper and
# the Windows Bare v0.1.34 release assets plus SHA256SUMS.
set -euo pipefail
root=$1 first=$2 second=$3 apps=$4 bare=$5
commit=$(git rev-parse HEAD)
mkdir -p "$root"/{release,upgrade,corrupt,missing,duplicate,invalid,incomplete,legacy,bare/v0.1.34}
cp "$first" "$root/release/offstage-windows-amd64.exe"
cp "$second" "$root/upgrade/offstage-windows-amd64.exe"
cp "$apps" "$root/upgrade/offstage-apps-windows-amd64.exe"
cp "$apps" "$root/release/offstage-apps-windows-amd64.exe"
printf 'first helper\n' >> "$root/release/offstage-apps-windows-amd64.exe"
cp "$bare"/{bare-{mcp,drive}-windows-amd64.exe,SHA256SUMS} "$root/bare/v0.1.34/"
for dir in release upgrade; do
  case "$dir" in release) ver=1 ;; upgrade) ver=2 ;; esac
  (
    cd "$root/$dir"
    sha256sum ./*.exe | sed 's|  \./|  |' > SHA256SUMS
    printf 'format\t1\noffstage\tv9.1.0-beta.%s\ncommit\t%s\nbare\tv0.1.34\n' "$ver" "$commit"
    awk '$2 ~ /windows-amd64.exe$/ { printf "asset\t%s\t%s\n", $2, $1 }' SHA256SUMS ../bare/v0.1.34/SHA256SUMS
  ) > "$root/$dir/release.tsv"
done
cp "$root/upgrade/release.tsv" "$root"/corrupt/
cp "$root/release/offstage-apps-windows-amd64.exe" "$root"/corrupt/
cp "$root/upgrade/release.tsv" "$root"/incomplete/
sed '/^asset.*offstage-apps-windows-amd64.exe/d' "$root/upgrade/release.tsv" > "$root/missing/release.tsv"
{ cat "$root/upgrade/release.tsv"; tail -n 1 "$root/upgrade/release.tsv"; } > "$root/duplicate/release.tsv"
sed '/^asset.*offstage-apps-windows-amd64.exe/s/[0-9a-f]$/z/' "$root/upgrade/release.tsv" > "$root/invalid/release.tsv"
cp "$root/release/"{offstage-windows-amd64.exe,SHA256SUMS,offstage-apps-windows-amd64.exe} "$root/legacy/"
