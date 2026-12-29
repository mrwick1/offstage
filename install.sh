#!/usr/bin/env bash
# offstage installer: one command, everything in place.
#
#   curl -fsSL https://raw.githubusercontent.com/mrwick1/offstage/main/install.sh | bash
#
# Set OFFSTAGE_FROM_SOURCE=1 in a checkout to build with Go.
#
# What it does, in order, skipping what is already there:
#   1. cage (the agent's compositor), ffmpeg, wl-clipboard, tesseract and its
#      English data (OCR snapshots), and at-spi2-core (the a11y bus that
#      snapshots of GTK and Qt apps read), through pacman, zypper, or APT. sudo asks
#      for your password once.
#   2. the offstage binary for this machine, from the GitHub release, checksum
#      verified against the SHA256SUMS published with it, into ~/.local/bin.
#   3. the agents it finds: the MCP server for Claude Code, and the MCP server
#      plus the skill for Codex, Cursor, Gemini CLI, Windsurf and OpenCode.
#      bare, the e2e browser, comes with it: bare-mcp and bare-drive from the
#      bare release, checksum verified, into the same directory. A bare
#      download that fails stops installation. The offstage MCP server
#      exposes Bare through its browser_* tools.
#   4. the user unit offstage-notifyd.service, which keeps 48 hours of
#      desktop notifications for the notify tools.
#   5. offstage doctor.
#
# macOS (Apple silicon) has only the headless browser: steps 1 and 4 do not run.
#
# Options and environment:
#   --agents LIST            which agents to register, comma-separated among
#                            claude, codex, gemini, cursor, windsurf, opencode,
#                            or none (default: every agent found on the machine)
#   --binary-only            step 2 only, bare included (what the plugin's launcher runs)
#   --bare-only              bare only (what the plugin's launcher and hook run)
#   --channel stable|beta    select a release channel explicitly
#   --rollback              use the previous verified payload
#   --uninstall             remove the binaries and agent registrations
#   --purge                 with --uninstall, remove saved configuration and state
#   OFFSTAGE_VERSION=vX.Y.Z  pin a release (default: the latest stable)
#   OFFSTAGE_FROM_SOURCE=1  build from source with Go
#   OFFSTAGE_BIN_DIR=DIR     where the binary goes (default ~/.local/bin)
#   OFFSTAGE_RELEASE_BASE=URL  where the assets are fetched from (tests; default
#                            the GitHub release of the version)
#   OFFSTAGE_BARE_VERSION=vX.Y.Z  pin the bare release (default: the newest)
#   OFFSTAGE_NO_BARE=1       rejected: Bare is required
#   OFFSTAGE_BARE_RELEASE_BASE=URL  where the bare assets are fetched from (tests)
set -euo pipefail

REPO=${OFFSTAGE_REPO:-mrwick1/offstage}
BIN_DIR=${OFFSTAGE_BIN_DIR:-$HOME/.local/bin}
AGENTS=${OFFSTAGE_AGENTS:-all}
CHANNEL=
PURGE=0
# The bare release: "latest" is the newest one. Keep the default equal to the
# one in install.ps1.
BARE_VERSION=${OFFSTAGE_BARE_VERSION:-latest}
BARE_REPO=mrwick1/bare
# Its file marks a bare that this installer put in BIN_DIR. Uninstall removes
# only that one.
BARE_MARK_DIR=${XDG_STATE_HOME:-$HOME/.local/state}/offstage
# The checkout this script runs from. Piped from curl, BASH_SOURCE is empty
# and there is no checkout: the current directory is never taken for one.
SRC_DIR=""
if [ -n "${BASH_SOURCE[0]:-}" ] && [ -f "${BASH_SOURCE[0]}" ]; then
  SRC_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" 2>/dev/null && pwd || echo "")
fi
# package:proof. The proof is a binary in PATH, or a file when it starts with /.
PACKAGES=(cage:cage ffmpeg:ffmpeg wl-clipboard:wl-copy tesseract:tesseract
  tesseract-data-eng:tesseract-eng
  at-spi2-core:/usr/share/dbus-1/services/org.a11y.Bus.service
  libxkbcommon:ldconfig:libxkbcommon.so.0)

say() { printf '\033[1;36m==>\033[0m %s\n' "$*" >&2; }
warn() { printf '\033[1;33mwarning:\033[0m %s\n' "$*" >&2; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }
have() { command -v "$1" >/dev/null 2>&1; }
# curl waits minutes for a server address that does not answer. With a limit it tries the next address in seconds.
curl() { command curl --connect-timeout 10 --retry 2 "$@"; }

OS=linux
if [ "$(uname -s)" = Darwin ]; then
  OS=darwin
  # macOS has no flock command, and its checksum command depends on the version.
  sha256sum() { shasum -a 256 "$@"; }
  flock() { # flock -w SECONDS FD: the shell keeps the lock through its own FD
    perl -e 'use Fcntl ":flock"; open(F, ">&=", $ARGV[1]) or exit 1;
      for (0 .. $ARGV[0] * 10) { flock(F, LOCK_EX | LOCK_NB) and exit 0; select(undef, undef, undef, 0.1) } exit 1' "$2" "$3"
  }
fi

# replace NEW OLD: renames NEW over OLD. OLD can be a link to a directory.
replace() {
  if [ "$OS" = darwin ]; then perl -e 'rename($ARGV[0], $ARGV[1]) or die "$!\n"' "$1" "$2"
  else mv -Tf "$1" "$2"; fi
}

arch() {
  if [ "$OS" = darwin ]; then
    # A shell under Rosetta says x86_64 on Apple silicon.
    [ "$(/usr/sbin/sysctl -n hw.optional.arm64 2>/dev/null)" = 1 ] || die "offstage needs a Mac with Apple silicon"
    echo arm64
    return
  fi
  case $(uname -m) in
    x86_64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
    *) die "unsupported architecture $(uname -m) (releases cover x86_64 and aarch64)" ;;
  esac
}

# --- 1. packages -------------------------------------------------------------

missing_packages() {
  local p c; for p in "${PACKAGES[@]}"; do
    c=${p#*:}  # the proof may hold colons: ldconfig:LIB
    case $c in
      ldconfig:*)
        # Read the whole cache so ldconfig can exit without SIGPIPE.
        PATH=$PATH:/sbin:/usr/sbin ldconfig -p 2>/dev/null |
          awk -v lib="${c#ldconfig:}" '$1 == lib { found = 1 } END { exit !found }' || echo "${p%%:*}" ;;
      tesseract-eng)
        if ! { tesseract --list-langs 2>/dev/null || true; } | grep -x 'eng' >/dev/null; then
          echo "${p%%:*}"
        fi ;;
      /*) [ -e "$c" ] || echo "${p%%:*}" ;;
      *) have "$c" || echo "${p%%:*}" ;;
    esac
  done
}

# zypper_name PACKAGE: the openSUSE name of a pacman package.
zypper_name() {
  case $1 in
    tesseract) echo tesseract-ocr ;;
    tesseract-data-eng) echo tesseract-ocr-traineddata-english ;;
    libxkbcommon) echo libxkbcommon0 ;;
    *) echo "$1" ;;
  esac
}

apt_name() {
  case $1 in
    tesseract) echo tesseract-ocr ;;
    tesseract-data-eng) echo tesseract-ocr-eng ;;
    libxkbcommon) echo libxkbcommon0 ;;
    *) echo "$1" ;;
  esac
}

dnf_name() {
  case $1 in
    ffmpeg) echo ffmpeg-free ;;
    tesseract-data-eng) echo tesseract-langpack-eng ;;
    *) echo "$1" ;;
  esac
}

pm_install() {
  if have pacman; then echo "pacman -S --needed --noconfirm"
  elif have zypper; then echo "zypper --non-interactive install --no-recommends"
  elif have apt-get; then echo "apt-get install -y --no-install-recommends"
  elif have dnf; then echo "dnf -y --setopt=install_weak_deps=False install"
  else return 1; fi
}

install_packages() {
  local -a missing
  local pm
  mapfile -t missing < <(missing_packages)
  if [ -z "${missing[0]:-}" ]; then say "packages already installed"; return; fi
  pm=$(pm_install) || die "no pacman, zypper, apt-get, or dnf: install ${missing[*]} with your package manager, then rerun"
  local i
  for i in "${!missing[@]}"; do
    case ${pm%% *} in
      zypper) missing[i]=$(zypper_name "${missing[i]}") ;;
      apt-get) missing[i]=$(apt_name "${missing[i]}") ;;
      dnf) missing[i]=$(dnf_name "${missing[i]}") ;;
    esac
  done
  say "installing ${missing[*]} (sudo will ask for your password)"
  if sudo -n true 2>/dev/null || [ -t 0 ]; then
    sudo $pm "${missing[@]}" || die "package install failed"
  elif have pkexec; then
    pkexec $pm "${missing[@]}" || die "package install failed"
  else
    die "no terminal for sudo and no pkexec: run  sudo $pm ${missing[*]}  then rerun"
  fi
}

# --- 2. binary -------------------------------------------------------------------

latest_version() {
  # The release page of "latest" redirects to the tagged one. A repository
  # without a release redirects to its release list instead: no version.
  local url
  url=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest") || return 1
  case $url in */tag/*) echo "${url##*/tag/}" ;; *) return 1 ;; esac
}

latest_beta() {
  curl -fsSL "https://raw.githubusercontent.com/$REPO/beta/.claude-plugin/plugin.json" \
    | sed -n 's/.*"version": *"\([^"]*\)".*/v\1/p' | head -1
}

# A managed install retains the channel of its selected tag.
installed_channel() {
  if [ "$(readlink "$BIN_DIR/offstage" 2>/dev/null || true)" = '.offstage-releases/current/offstage' ] &&
     grep -q $'^offstage\tv[0-9].*-.*$' "$BIN_DIR/.offstage-releases/current/release.tsv"; then
    echo beta
  else
    echo stable
  fi
}


# is_checkout reports whether SRC_DIR is a offstage source checkout.
is_checkout() { [ -f "$SRC_DIR/go.mod" ] && [ -f "$SRC_DIR/cmd/offstage/main.go" ]; }

build_from_source() {
  have go || return 1
  local src=$SRC_DIR
  if ! is_checkout; then
    src=$(mktemp -d); say "cloning $REPO"; git clone -q --depth 1 "https://github.com/$REPO" "$src" || return 1
  fi
  say "building from source in $src"
  (cd "$src" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/hexadecimil/offstage/internal/version.Version=$(git -C "$src" describe --tags --always --dirty 2>/dev/null || echo source)" -o "$BIN_DIR/offstage" ./cmd/offstage)
}

clear_hold() {
  if [ "$mode" != bare ] && [ -e "$1/hold" ]; then unlink "$1/hold" || true; fi
}

cage_asset() {
  [ "$2" = amd64 ] && [ -r /etc/os-release ] || return 0
  local id version asset
  id=$(sed -n 's/^ID=//p' /etc/os-release | tr -d '"')
  version=$(sed -n 's/^VERSION_ID=//p' /etc/os-release | tr -d '"')
  case "$id:$version" in
    ubuntu:26.04) asset=cage-ubuntu-26.04-amd64 ;;
    debian:13) asset=cage-debian-13-amd64 ;;
    *) return 0 ;;
  esac
  if awk -F '\t' -v name="$asset" '$1=="asset" && $2==name {found=1} END {exit !found}' "$1"; then
    printf '%s\n' "$asset"
  fi
}

asset_digest() {
  awk -F '\t' -v asset="$2" '$1=="asset" && $2==asset {print $3}' "$1"
}

asset_ok() {
  local digest actual
  digest=$(asset_digest "$1" "$2") || return 1
  actual=$(sha256sum < "$3") || return 1
  [ "${actual%% *}" = "$digest" ]
}

payload_ok() {
  local dir=$1 a=$2 output cage
  for output in offstage bare-mcp bare-drive; do
    [ -x "$dir/$output" ] || return 1
    asset_ok "$dir/release.tsv" "$output-$OS-$a" "$dir/$output" || return 1
  done
  cage=$(cage_asset "$dir/release.tsv" "$a") || return 1
  if [ -n "$cage" ]; then
    [ -f "$dir/cage.asset" ] && [ "$(<"$dir/cage.asset")" = "$cage" ] &&
      [ -x "$dir/cage" ] && asset_ok "$dir/release.tsv" "$cage" "$dir/cage"
  else
    [ ! -e "$dir/cage.asset" ]
  fi
}

# Install a verified payload beside the public symlink. Only a missing
# manifest returns 3, so a bad manifest cannot fall back to a legacy install.
install_payload() (
  local tag=$1 a=$2 base=$3
  local scratch status manifest release_dir stage previous bare bare_base asset output url digest cage
  scratch=$(mktemp -d) || die "cannot create a download directory"
  stage=
  trap 'if [ -n "$stage" ] && [ "$(readlink "$release_dir/current" 2>/dev/null)" != "${stage##*/}" ]; then rm -rf -- "$stage"; fi; rm -rf -- "$scratch"' EXIT
  manifest=$scratch/release.tsv
  if ! status=$(curl -sSL -o "$manifest" -w '%{http_code}' "$base/release.tsv"); then
    case "$base" in file://*) [ -e "${base#file://}/release.tsv" ] || return 3 ;; esac
    die "could not fetch the release manifest for $tag"
  fi
  [ "$status" != 404 ] || return 3
  case "$status:$base" in 200:* | 000:file://*) ;; *) die "release manifest for $tag returned HTTP $status" ;; esac

  # The tag and format are single-valued. Reject duplicate asset rows.
  awk -F '\t' -v tag="$tag" '
    $1 == "format" { formats++; if (NF != 2 || $2 != "1") bad = 1 }
    $1 == "offstage" { tags++; if (NF != 2 || $2 != tag) bad = 1 }
    $1 == "commit" { commits++; if (NF != 2 || length($2) != 40 || $2 !~ /^[0-9a-f]+$/) bad = 1 }
    $1 == "bare" { versions++; if (NF != 2 || $2 !~ /^v[0-9]+\.[0-9]+\.[0-9]+$/) bad = 1 }
    $1 == "asset" {
      if (NF != 3 || length($3) != 64 || $3 !~ /^[0-9a-f]+$/ || seen[$2]++) bad = 1
    }
    END { if (bad || formats != 1 || tags != 1 || commits != 1 || versions != 1) exit 1 }
  ' "$manifest" || die "invalid release manifest for $tag"
  bare=$(awk -F '\t' '$1=="bare" { print $2 }' "$manifest")
  bare_base=${OFFSTAGE_BARE_RELEASE_BASE:-"https://github.com/$BARE_REPO/releases/download/$bare"}

  release_dir=$BIN_DIR/.offstage-releases
  [ ! -L "$release_dir" ] || die "release store is a symlink: $release_dir"
  mkdir -m 0700 -p "$release_dir" || die "cannot create release store"
  exec 9>"$release_dir/install.lock" || die "cannot open the install lock"
  flock -w 30 9 || die "another offstage installation is in progress"
  [ ! -d "$BIN_DIR/offstage" ] || die "$BIN_DIR/offstage is a directory"
  previous=$(readlink "$release_dir/current" 2>/dev/null || true)
  if [ "$(readlink "$BIN_DIR/offstage" 2>/dev/null || true)" = '.offstage-releases/current/offstage' ] &&
    [ -f "$release_dir/current/release.tsv" ] &&
    [[ $(<"$manifest") == $(<"$release_dir/current/release.tsv") ]] &&
    payload_ok "$release_dir/current" "$a"; then
    clear_hold "$release_dir"
    say "offstage $tag and Bare $bare already installed"
    return
  fi
  stage=$(mktemp -d "$release_dir/payload-$tag.XXXXXXXX") || die "cannot stage $tag"
  say "verifying offstage $tag and Bare $bare for $OS/$a"
  for output in offstage bare-mcp bare-drive; do
    asset=$output-$OS-$a
    case $output in offstage) url=$base ;; *) url=$bare_base ;; esac
    digest=$(asset_digest "$manifest" "$asset")
    [ -n "$digest" ] || die "no checksum for $asset in the release manifest"
    curl -fsSL -o "$stage/$output" "$url/$asset" || die "could not fetch $asset"
    asset_ok "$manifest" "$asset" "$stage/$output" || die "checksum mismatch for $asset"
    chmod 0755 "$stage/$output" || die "could not stage $asset"
  done
  cage=$(cage_asset "$manifest" "$a")
  if [ -n "$cage" ]; then
    curl -fsSL -o "$stage/cage" "$base/$cage" || die "could not fetch $cage"
    asset_ok "$manifest" "$cage" "$stage/cage" || die "checksum mismatch for $cage"
    chmod 0755 "$stage/cage" || die "could not stage $cage"
    printf '%s\n' "$cage" > "$stage/cage.asset"
  fi
  [ "$("$stage/offstage" version)" = "$tag" ] || die "offstage binary did not report $tag"
  install -m 0600 "$manifest" "$stage/release.tsv" || die "could not save the release manifest"

  # A single current link selects the full payload. Existing processes
  # keep using their old directory and the binaries that were tested with it.
  if [ -n "$previous" ] && payload_ok "$release_dir/current" "$a"; then
    ln -s "$previous" "$stage/previous" || die "could not stage the previous link"
    replace "$stage/previous" "$release_dir/previous" || die "could not retain the previous payload"
  fi
  ln -s "${stage##*/}" "$stage/current" || die "could not stage the current link"
  ln -s '.offstage-releases/current/offstage' "$stage/entry" || die "could not stage the entry point"
  replace "$stage/current" "$release_dir/current" || die "could not select the new payload"
  if [ "$(readlink "$BIN_DIR/offstage" 2>/dev/null || true)" = '.offstage-releases/current/offstage' ]; then
    unlink "$stage/entry" || true
  elif ! replace "$stage/entry" "$BIN_DIR/offstage"; then
    if [ -n "$previous" ]; then
      ln -s "$previous" "$stage/restore" && replace "$stage/restore" "$release_dir/current"
    else
      unlink "$release_dir/current"
    fi
    die "could not update $BIN_DIR/offstage"
  fi
  stage=
  clear_hold "$release_dir"
  say "installed $BIN_DIR/offstage ($tag, Bare $bare)"
)

install_binary() {
  mkdir -p "$BIN_DIR"
  local version=${OFFSTAGE_VERSION:-} a base status tmp
  if [ "${OFFSTAGE_FROM_SOURCE:-0}" = 1 ]; then
    build_from_source || die "build failed"
    install_bare
    return
  fi
  a=$(arch)
  local channel=${CHANNEL:-$(installed_channel)}
  if [ -z "$version" ]; then
    if [ "$channel" = beta ]; then
      version=$(latest_beta) || true
      [ -n "$version" ] || die "could not resolve the beta release of $REPO"
      [[ $version = *-* ]] || die "the beta channel returned a stable version"
    else
      version=$(latest_version) || true
      [ -n "$version" ] || die "no stable release of $REPO; set OFFSTAGE_VERSION to install a beta"
      [[ $version != *-* ]] || die "the stable channel returned a prerelease"
    fi
  fi
  [[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]] || die "invalid release version: $version"
  case "$CHANNEL:$version" in
    stable:*-*) die "$version is outside the selected channel" ;;
    beta:*) [[ $version = *-* ]] || die "$version is outside the selected channel" ;;
  esac
  [ "${OFFSTAGE_NO_BARE:-0}" != 1 ] || die "Bare is required; OFFSTAGE_NO_BARE is no longer supported"
  VERSION=$version
  base=${OFFSTAGE_RELEASE_BASE:-"https://github.com/$REPO/releases/download/$version"}
  if install_payload "$version" "$a" "$base"; then
    return
  else
    status=$?
  fi
  [[ $status = 3 && $version == *-* ]] || die "could not install $version; the current install was kept"

  # Older prereleases predate the manifest. Keep their explicit install path.
  if [ ! -x "$BIN_DIR/offstage" ] || [ "$("$BIN_DIR/offstage" version 2>/dev/null)" != "$version" ]; then
    tmp=$(mktemp -d)
    say "downloading legacy prerelease $version for $OS/$a"
    curl -fsSL -o "$tmp/offstage-$OS-$a" "$base/offstage-$OS-$a" &&
      curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" ||
      die "could not download legacy prerelease $version"
    (cd "$tmp" && sha256sum -c --ignore-missing --quiet SHA256SUMS) ||
      die "checksum mismatch for offstage-$OS-$a: not installing"
    install -m 0755 "$tmp/offstage-$OS-$a" "$BIN_DIR/offstage"
    rm -rf -- "$tmp"
  fi
  install_bare
}

# _install_bare TMPDIR: downloads, verifies and installs bare-mcp and bare-drive.
# Every failure returns 1. Bare is required.
_install_bare() {
  local tmp=$1 a base m d want want_drive
  a=$(arch) || return 1
  m=bare-mcp-$OS-$a; d=bare-drive-$OS-$a
  base="https://github.com/$BARE_REPO/releases/download/$BARE_VERSION"
  [ "$BARE_VERSION" = latest ] && base="https://github.com/$BARE_REPO/releases/latest/download"
  base=${OFFSTAGE_BARE_RELEASE_BASE:-$base}
  curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" || return 1
  want=$(awk -v n="$m" '$2 == n || $2 == "*" n { print $1 }' "$tmp/SHA256SUMS")
  want_drive=$(awk -v n="$d" '$2 == n || $2 == "*" n { print $1 }' "$tmp/SHA256SUMS")
  if [ -n "$want" ] && [ -n "$want_drive" ] && [ -x "$BIN_DIR/bare-drive" ] && [ -x "$BIN_DIR/bare-mcp" ] \
    && [ "$(sha256sum "$BIN_DIR/bare-mcp" | cut -d' ' -f1)" = "$want" ] && [ "$(sha256sum "$BIN_DIR/bare-drive" | cut -d' ' -f1)" = "$want_drive" ]; then
    say "bare $BARE_VERSION already in $BIN_DIR"; return 0
  fi
  say "downloading bare $BARE_VERSION for $OS/$a"
  curl -fsSL -o "$tmp/$m" "$base/$m" || return 1
  curl -fsSL -o "$tmp/$d" "$base/$d" || return 1
  # --ignore-missing passes when no line names a file, so check both are named.
  grep -qE " \*?$m\$" "$tmp/SHA256SUMS" && grep -qE " \*?$d\$" "$tmp/SHA256SUMS" || { warn "no checksum for $m or $d in SHA256SUMS"; return 1; }
  (cd "$tmp" && sha256sum -c --ignore-missing --quiet SHA256SUMS) || { warn "checksum mismatch for the bare assets: not installing"; return 1; }
  mkdir -p "$BIN_DIR"
  install -m 0755 "$tmp/$m" "$BIN_DIR/bare-mcp" || return 1
  install -m 0755 "$tmp/$d" "$BIN_DIR/bare-drive" || return 1
  mkdir -p "$BARE_MARK_DIR" && : >"$BARE_MARK_DIR/bare-installed"
  say "installed bare-mcp and bare-drive in $BIN_DIR"
}

# install_bare fails installation when the browser cannot be installed.
install_bare() {
  [ "${OFFSTAGE_NO_BARE:-0}" != 1 ] || { warn "Bare is required; OFFSTAGE_NO_BARE is no longer supported"; return 1; }
  local tmp; tmp=$(mktemp -d)
  local status=0
  _install_bare "$tmp" || status=$?
  rm -rf "$tmp"
  [ "$status" = 0 ] || { warn "could not install required Bare $BARE_VERSION; rerun the installer"; return "$status"; }
}

# The configuration file, every key at its default, so that a setting is a
# line to edit rather than a key to discover. An existing file is kept.
write_config() {
  local out; out=$("$BIN_DIR/offstage" config 2>/dev/null) || return 0
  case $out in wrote*) say "$out" ;; esac
}

check_path() {
  case ":$PATH:" in *":$BIN_DIR:"*) return ;; esac
  warn "$BIN_DIR is not on your PATH; add it to your shell profile$([ "$OS" = darwin ] || echo " and to your graphical session (Hyprland's env)"), or the agents will not find offstage"
}

# --- 3. agents -------------------------------------------------------------------

# json_set FILE TOPKEY JSON [NAME [keep]]: writes the entry NAME (default
# offstage) under TOPKEY in a JSON config file, creating or preserving the
# rest of it. With keep, an existing entry stays and the status is 3.
json_set() {
  have python3 || { warn "python3 missing: add offstage by hand to $1 (see the README)"; return 1; }
  python3 - "$1" "$2" "$3" "${4:-offstage}" "${5:-}" <<'PY'
import json, os, sys
path, top, entry, name, keep = sys.argv[1], sys.argv[2], json.loads(sys.argv[3]), sys.argv[4], sys.argv[5]
data = {}
if os.path.exists(path):
    with open(path) as f:
        text = f.read().strip()
    if text:
        data = json.loads(text)
if keep and name in data.get(top, {}):
    sys.exit(3)
data.setdefault(top, {})[name] = entry
os.makedirs(os.path.dirname(path), exist_ok=True)
with open(path, "w") as f:
    json.dump(data, f, indent=2); f.write("\n")
PY
}

# json_unset FILE TOPKEY [NAME]: removes the entry NAME (default offstage),
# leaving the rest.
json_unset() {
  [ -f "$1" ] && have python3 || return 0
  python3 - "$1" "$2" "${3:-offstage}" <<'PY'
import json, sys
path, top, name = sys.argv[1], sys.argv[2], sys.argv[3]
with open(path) as f:
    data = json.load(f)
if isinstance(data.get(top), dict) and data[top].pop(name, None) is not None:
    with open(path, "w") as f:
        json.dump(data, f, indent=2); f.write("\n")
PY
}

# install_skill DIR: copies the skill for an agent that has no plugin system.
install_skill() {
  local dst=$1/offstage src=$SRC_DIR/skills/offstage/SKILL.md
  mkdir -p "$dst"
  if [ -f "$src" ]; then
    cp -f "$src" "$dst/SKILL.md"
  else
    curl -fsSL -o "$dst/SKILL.md" "https://raw.githubusercontent.com/$REPO/${VERSION:-main}/skills/offstage/SKILL.md" || { warn "could not fetch the skill for $dst"; rmdir "$dst" 2>/dev/null; return; }
  fi
}

# Each agent gets the MCP server (the absolute path, so PATH does not matter)
# and, outside Claude Code, a copy of the skill. The safety timer closes the
# screens of a finished session.
# wanted NAME: is this agent selected by --agents (default: all found)?
wanted() { case ",$AGENTS," in *,all,* | *,"$1",*) return 0 ;; esac; return 1; }

register_agents() {
  local bin=$BIN_DIR/offstage found=0
  [ "$AGENTS" = none ] && { say "no agent registration asked (--agents none)"; return; }
  if wanted claude && have claude; then
    found=1
    # Claude resolves the plugin server in the current project and settings scopes.
    if claude mcp get plugin:offstage:offstage >/dev/null 2>&1; then
      say "claude: using the Offstage plugin"
      if claude mcp get offstage >/dev/null 2>&1; then
        warn "claude: a separate offstage MCP entry also exists; inspect it with claude mcp get offstage"
      fi
    elif claude mcp get offstage >/dev/null 2>&1; then say "claude: already registered"
    elif claude mcp add --scope user offstage -- "$bin" mcp >/dev/null 2>&1; then say "claude: MCP server registered"
    else warn "claude: run  claude mcp add --scope user offstage -- $bin mcp"; fi
  elif wanted claude && [ -d "$HOME/.claude" ]; then found=1; say "Claude Code (no claude CLI in PATH): run  claude mcp add --scope user offstage -- $bin mcp"
  fi
  if wanted codex && have codex; then
    found=1
    if grep -qs '^\[mcp_servers\.offstage\]' "$HOME/.codex/config.toml"; then say "codex: already registered"
    elif codex mcp add offstage -- "$bin" mcp >/dev/null 2>&1; then say "codex: MCP server registered"
    else warn "codex: run  codex mcp add offstage -- $bin mcp"; fi
    install_skill "$HOME/.codex/skills"
  fi
  if wanted gemini && have gemini; then
    found=1
    if gemini mcp list 2>/dev/null | grep -q offstage; then say "gemini: already registered"
    elif gemini mcp add -s user offstage "$bin" mcp >/dev/null 2>&1; then say "gemini: MCP server registered"
    else warn "gemini: run  gemini mcp add -s user offstage $bin mcp"; fi
  fi
  if wanted cursor && [ -d "$HOME/.cursor" ]; then
    found=1; json_set "$HOME/.cursor/mcp.json" mcpServers "{\"command\":\"$bin\",\"args\":[\"mcp\"]}" && say "cursor: MCP server registered"
    install_skill "$HOME/.cursor/skills"
  fi
  if wanted windsurf && [ -d "$HOME/.codeium/windsurf" ]; then
    found=1; json_set "$HOME/.codeium/windsurf/mcp_config.json" mcpServers "{\"command\":\"$bin\",\"args\":[\"mcp\"]}" && say "windsurf: MCP server registered"
    install_skill "$HOME/.codeium/windsurf/skills"
  fi
  if wanted opencode && { have opencode || [ -d "$HOME/.config/opencode" ]; }; then
    found=1; json_set "$HOME/.config/opencode/opencode.json" mcp "{\"type\":\"local\",\"command\":[\"$bin\",\"mcp\"],\"enabled\":true}" && say "opencode: MCP server registered"
    install_skill "$HOME/.config/opencode/skills"
  fi
  [ $found = 1 ] || say "no selected agent found; any MCP client can run  $bin mcp  (see the README)"
}


# unregister_agents [NAME]: removes the registrations named NAME (default offstage).
unregister_agents() {
  local name=${1:-offstage}
  # Each remove fails when the name is not registered. Under set -e, a failed
  # last command of an && list ends the script, so each one ends in || true.
  have claude && claude mcp remove --scope user "$name" >/dev/null 2>&1 || true
  have codex && codex mcp remove "$name" >/dev/null 2>&1 || true
  have gemini && gemini mcp remove -s user "$name" >/dev/null 2>&1 || true
  json_unset "$HOME/.cursor/mcp.json" mcpServers "$name"
  json_unset "$HOME/.codeium/windsurf/mcp_config.json" mcpServers "$name"
  json_unset "$HOME/.config/opencode/opencode.json" mcp "$name"
  local d; for d in .codex/skills .cursor/skills .codeium/windsurf/skills .config/opencode/skills; do [ "$name" = bare ] || rm -rf "${HOME:?}/$d/$name"; done
  return 0
}

# drop_old_name: offstage was called hyprcage before 0.10. Removes the old
# binary, its registrations and its notification unit. The binary moves the
# old config, state and data on its first run.
drop_old_name() {
  [ -e "$BIN_DIR/hyprcage" ] || [ -f "$UNIT_DIR/hyprcage-notifyd.service" ] || return 0
  say "removing the old name hyprcage (settings, logs and browser profiles move to offstage)"
  systemctl --user disable --now hyprcage-notifyd.service >/dev/null 2>&1 || true
  rm -f "$UNIT_DIR/hyprcage-notifyd.service"
  if [ -x "$BIN_DIR/hyprcage" ]; then "$BIN_DIR/hyprcage" gc --all >/dev/null 2>&1 || true; fi
  rm -f "$BIN_DIR/hyprcage"
  unregister_agents hyprcage
}

# --- 4. notification daemon ---------------------------------------------------------

UNIT_DIR=$HOME/.config/systemd/user

install_notifyd() {
  local src=$SRC_DIR/contrib/offstage-notifyd.service unit exe
  if [ -f "$src" ]; then
    unit=$(cat "$src")
  else
    unit=$(curl -fsSL "https://raw.githubusercontent.com/$REPO/${VERSION:-main}/contrib/offstage-notifyd.service") || { warn "could not fetch offstage-notifyd.service"; return; }
  fi
  # ExecStart runs the binary installed above, quoted for systemd.
  exe=$(cd "$BIN_DIR" && pwd -P)/offstage
  exe=${exe//\\/\\\\}; exe=${exe//\"/\\\"}; exe=${exe//%/%%}
  mkdir -p "$UNIT_DIR"
  printf '%s\n' "${unit/"%h/.local/bin/offstage"/"\"$exe\""}" >"$UNIT_DIR/offstage-notifyd.service"
  systemctl --user daemon-reload && systemctl --user enable --now offstage-notifyd.service >/dev/null 2>&1 \
    && say "offstage-notifyd.service enabled" || warn "could not enable offstage-notifyd.service; run  systemctl --user enable --now offstage-notifyd.service"
}

# Rollback updates the same link that selects a payload at install time.
rollback() (
  local release_dir=$BIN_DIR/.offstage-releases previous a pointer
  [ "$(readlink "$BIN_DIR/offstage" 2>/dev/null || true)" = '.offstage-releases/current/offstage' ] ||
    die "no managed Offstage installation"
  [ ! -L "$release_dir" ] || die "release store is a symlink: $release_dir"
  exec 9>"$release_dir/install.lock" && flock -w 30 9 || die "another offstage installation is in progress"
  previous=$(readlink "$release_dir/previous") || die "no previous payload"
  [[ $previous =~ ^payload-v[0-9A-Za-z.-]+$ ]] || die "invalid previous payload"
  a=$(arch)
  payload_ok "$release_dir/$previous" "$a" || die "previous payload is incomplete or corrupt"
  pointer=$(mktemp -d "$release_dir/.rollback.XXXXXXXX") || die "could not stage rollback"
  trap 'if [ -L "$pointer/current" ]; then unlink "$pointer/current"; fi; rmdir "$pointer"' EXIT
  ln -s "$previous" "$pointer/current" || die "could not stage rollback"
  : > "$release_dir/hold" || die "could not leave updates on hold"
  replace "$pointer/current" "$release_dir/current" || die "could not select the previous payload"
  say "rolled back to $("$BIN_DIR/offstage" version); restart your agent to use it"
)

# --- uninstall ---------------------------------------------------------------------

uninstall() {
  local release_dir=$BIN_DIR/.offstage-releases payload
  if [ -d "$release_dir" ]; then
    [ ! -L "$release_dir" ] || die "release store is a symlink: $release_dir"
    exec 9>"$release_dir/install.lock" && flock -w 30 9 || die "another offstage installation is in progress"
  fi
  say "removing offstage and its agent registrations"
  unregister_agents
  systemctl --user disable --now offstage-notifyd.service >/dev/null 2>&1 || true
  rm -f "$UNIT_DIR/offstage-notifyd.service"
  if [ -x "$BIN_DIR/offstage" ]; then
    "$BIN_DIR/offstage" agent-rule remove || true
    "$BIN_DIR/offstage" gc --all >/dev/null 2>&1 || true
  fi
  rm -f "$BIN_DIR/offstage"
  if [ -d "$release_dir" ]; then
    rm -f "$release_dir/current" "$release_dir/previous" "$release_dir/hold"
    for payload in "$release_dir"/payload-v*; do
      if [ -d "$payload" ] && [ ! -L "$payload" ]; then rm -rf -- "$payload"; fi
    done
  fi
  if [ "$PURGE" = 1 ]; then
    rm -rf "${XDG_STATE_HOME:-$HOME/.local/state}/offstage" "${XDG_CONFIG_HOME:-$HOME/.config}/offstage" "${XDG_DATA_HOME:-$HOME/.local/share}/offstage"
  else
    say "saved state and settings stay; add --purge to remove them"
  fi
  [ "$OS" = linux ] || { say "done"; return; }
  say "done. cage, ffmpeg, wl-clipboard, tesseract, its English data and at-spi2-core stay installed; remove them with your package manager"
}

# --- main ------------------------------------------------------------------------------

mode=install
while [ $# -gt 0 ]; do
  case $1 in
    --binary-only) mode=binary ;;
    --bare-only) mode=bare ;;
    --uninstall) mode=uninstall ;;
    --purge) PURGE=1 ;;
    --rollback) mode=rollback ;;
    --channel) shift; CHANNEL=${1:-}; case "$CHANNEL" in stable|beta) ;; *) die "--channel needs stable or beta" ;; esac ;;
    --agents) shift; AGENTS=${1:-}; [ -n "$AGENTS" ] || die "--agents needs a list" ;;
    --agents=*) AGENTS=${1#--agents=} ;;
    *) die "usage: install.sh [--agents LIST] [--channel stable|beta] [--binary-only | --bare-only | --rollback | --uninstall [--purge]]" ;;
  esac
  shift
done
[ "$PURGE" = 0 ] || [ "$mode" = uninstall ] || die "--purge requires --uninstall"
case $mode in
  rollback) rollback ;;
  binary) install_binary; write_config ;;
  bare)
    if [ "$(readlink "$BIN_DIR/offstage" 2>/dev/null || true)" = '.offstage-releases/current/offstage' ]; then
      OFFSTAGE_VERSION=$("$BIN_DIR/offstage" version)
      install_binary
    else
      install_bare
    fi
    ;;
  uninstall) uninstall ;;
  install)
    if [ "$OS" = linux ]; then
      have Hyprland || warn "Hyprland not found in PATH; offstage needs a running Hyprland to do anything"
      install_packages
    fi
    install_binary
    [ "$OS" = darwin ] || drop_old_name
    write_config
    check_path
    register_agents
    [ "$AGENTS" = none ] || "$BIN_DIR/offstage" agent-rule install || warn "could not add the beta reporting rule; run  offstage agent-rule install"
    [ "$OS" = darwin ] || install_notifyd
    say "checking the installation"
    "$BIN_DIR/offstage" doctor || true
    [ -s "${XDG_CONFIG_HOME:-$HOME/.config}/offstage/beta-key" ] || say "beta tester? store your beta key once:  $BIN_DIR/offstage report login"
    ;;
esac
