#!/usr/bin/env bash
# Build the release assets of a tag on this machine and publish them with gh. There is no GitHub Actions.
#
#   tools/release-local.sh --candidate v0.11.0  # publish a prerelease for acceptance
#   tools/release-local.sh --dry-run v0.11.0  # build only, do not publish
#
# HEAD must be the tag's commit and the tree must be clean. Assets go to dist/: offstage-linux-amd64,
# offstage-linux-arm64, offstage-darwin-arm64, offstage-windows-amd64.exe, offstage-apps-windows-amd64.exe, SHA256SUMS and release.tsv.
# The release text is the body of the annotated tag, followed by the generated notes. A tag with `-` is a prerelease.
# offstage-apps.exe needs .NET 9. It builds in a Docker container.
# Point OFFSTAGE_APT_CAGE_DIST at the verified Cage builds from each APT guest
# and the source archive from the Debian build.
set -euo pipefail

dry=false
candidate=false
tag=
while (($#)); do
    case $1 in
        --dry-run) dry=true ;;
        --candidate) candidate=true ;;
        -*) echo 'Usage: tools/release-local.sh [--dry-run | --candidate] TAG' >&2; exit 2 ;;
        *) [[ -z $tag ]] || { echo 'release-local: one tag only' >&2; exit 2; }; tag=$1 ;;
    esac
    shift
done
[[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || { echo "release-local: bad or missing tag '$tag'" >&2; exit 2; }

if [[ $tag != *-* ]] && ! $dry && ! $candidate; then
    echo 'release-local: publish a stable tag with --candidate, then promote the tested assets' >&2
    exit 2
fi

# Without them, an install on Ubuntu 26.04 or Debian 13 falls back to a distribution Cage that is too old.
if ! $dry && [[ -z ${OFFSTAGE_APT_CAGE_DIST:-} ]]; then
    echo 'release-local: set OFFSTAGE_APT_CAGE_DIST to the Cage builds; they can come from the last release that has them' >&2
    exit 1
fi

cd "$(git rev-parse --show-toplevel)"
[[ -z $(git status --porcelain) ]] || { echo 'release-local: the tree is not clean' >&2; exit 1; }
[[ $(git rev-parse HEAD) == "$(git rev-parse -q --verify "refs/tags/$tag^{commit}" || true)" ]] \
    || { echo "release-local: HEAD is not the commit of $tag" >&2; exit 1; }

stage() { printf '== %s (%ds)\n' "$1" "$SECONDS"; }

stage 'Go binaries (make dist)'
make dist VERSION="$tag"

# offstage-apps.exe, the native app helper of windows-apps screens.
stage 'offstage-apps.exe in a .NET 9 container'
docker run --rm -v "$PWD":/src -w /src -e HOME=/tmp -e DOTNET_CLI_TELEMETRY_OPTOUT=1 mcr.microsoft.com/dotnet/sdk:9.0 sh -c '
    dotnet publish cmd/offstage-apps -c Release -o build/apps
    chown -R '"$(id -u):$(id -g)"' build cmd/offstage-apps/bin cmd/offstage-apps/obj'
cp build/apps/offstage-apps.exe dist/offstage-apps-windows-amd64.exe
(cd dist && sha256sum offstage-apps-windows-amd64.exe >> SHA256SUMS)

if [[ -n ${OFFSTAGE_APT_CAGE_DIST:-} ]]; then
    stage 'include Cage builds for Ubuntu and Debian'
    apt_assets=(cage-ubuntu-26.04-amd64 cage-debian-13-amd64 cage-sources.tar.gz)
    for asset in "${apt_assets[@]}"; do
        cp "$OFFSTAGE_APT_CAGE_DIST/$asset" "dist/$asset"
    done
    (cd dist && sha256sum "${apt_assets[@]}" >> SHA256SUMS)
fi

stage 'verify release payload and pin Bare'
inputs=$(mktemp -d)
trap 'rm -rf "$inputs"' EXIT
bare=$(<BARE_VERSION)
[[ $bare =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "release-local: invalid Bare version '$bare'" >&2; exit 1; }
if [[ -z ${OFFSTAGE_BARE_RELEASE_BASE:-} ]]; then
    # Installs keep the Bare of their release, so an old pin keeps fixed Bare bugs from testers.
    latest=$(curl -fsSLI -o /dev/null -w '%{url_effective}' https://github.com/mrwick1/bare/releases/latest)
    latest=${latest##*/}
    [[ $latest =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "release-local: no newest Bare release found ('$latest')" >&2; exit 1; }
    [[ $bare == "$latest" ]] || { echo "release-local: BARE_VERSION is $bare, but the newest Bare is $latest" >&2; exit 1; }
fi
bare_base=${OFFSTAGE_BARE_RELEASE_BASE:-"https://github.com/mrwick1/bare/releases/download/$bare"}
curl -fsSL "$bare_base/SHA256SUMS" -o "$inputs/bare.sums"
tools/release-manifest.sh "$tag" "$(git rev-parse HEAD)" dist "$inputs/bare.sums" > "$inputs/release.tsv"
mv "$inputs/release.tsv" dist/release.tsv

notes=$inputs/notes
git tag -l --format='%(contents:body)' "$tag" > "$notes"

if $dry; then
    stage "dry run done, nothing published: $PWD/dist"
    exit 0
fi

stage "publish $tag"
# Pin the personal account for this run. Other sessions switch the global gh account at any time.
GH_TOKEN=$(gh auth token --user mrwick1) || { echo 'release-local: no gh login for mrwick1' >&2; exit 1; }
export GH_TOKEN
flags=(--verify-tag --notes-file "$notes" --generate-notes)
if $candidate || [[ $tag == *-* ]]; then flags+=(--prerelease); fi
gh release create "$tag" dist/* "${flags[@]}"
stage "published $tag"
