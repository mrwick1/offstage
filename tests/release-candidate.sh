#!/usr/bin/env bash
# Run on a clean Hyprland guest after installing a tagged Linux candidate.
set -euo pipefail

if [ "$#" -ne 3 ]; then
  echo 'usage: release-candidate.sh TAG INSTALLED_OFFSTAGE MCP_TEST_BINARY' >&2
  exit 2
fi
tag=$1
binary=$(readlink -f "$2")
mcp_test=$(readlink -f "$3")
dir=$(dirname "$binary")
manifest=$dir/release.tsv
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  *) echo 'unsupported Linux architecture' >&2; exit 1 ;;
esac
test -x "$binary"
test -x "$mcp_test"
test "$("$binary" version)" = "$tag"
test "$(awk -F '\t' '$1=="offstage" { print $2 }' "$manifest")" = "$tag"
for executable in offstage bare-mcp bare-drive; do
  wanted=$(awk -F '\t' -v asset="$executable-linux-$arch" '$1=="asset" && $2==asset { print $3 }' "$manifest")
  actual=$(sha256sum < "$dir/$executable")
  if [ "${actual%% *}" != "$wanted" ]; then
    echo "candidate digest mismatch: $executable" >&2
    exit 1
  fi
  printf '%s %s\n' "$executable" "$wanted"
done

"$binary" doctor
export OFFSTAGE_TEST_BINARY=$binary
export OFFSTAGE_NO_AUTO_UPDATE=1
out=$(mktemp -d)
"$mcp_test" -test.run '^Test(BareVisible|ReportConsentStaged)$' -test.v | tee "$out/mcp.log"
grep -q '^--- PASS: TestBareVisible ' "$out/mcp.log"
grep -q '^--- PASS: TestReportConsentStaged ' "$out/mcp.log"

mkdir "$out/pass" "$out/fail"
open='open data:text/html,%3Cbutton%3EReady%3C%2Fbutton%3E'
printf '%s\n' "$open" 'expect role=button name="Ready" visible' > "$out/pass/checkout.steps"
printf '%s\n' "$open" 'expect role=button name="Missing" visible' > "$out/fail/checkout.steps"
"$binary" test "$out/pass" --workers 1 --html "$out/pass.html" --junit "$out/pass.xml"
failed=0
"$binary" test "$out/fail" --workers 1 --html "$out/fail.html" || failed=$?
test "$failed" = 1
grep -q 'data-status="Passed"' "$out/pass.html"
grep -q 'data-status="Failed"' "$out/fail.html"
grep -q 'Line 2' "$out/fail.html"
grep -q "default-src 'none'" "$out/fail.html"
test "$(stat -c %a "$out/fail.html")" = 600
printf 'Release smoke passed. Browser reports in %s\n' "$out"
