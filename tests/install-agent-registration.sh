#!/usr/bin/env bash
# Check the installer probes without changing system packages or client files.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp/home PATH=$tmp/bin:/usr/bin:/bin
mkdir -p "$HOME" "$tmp/bin"
# Load the installer functions without running its entry point.
sed '/^# --- main /,$d' "$root/install.sh" > "$tmp/functions.sh"
source "$tmp/functions.sh"

packages() {
  cat > "$tmp/bin/ldconfig" <<'SH'
#!/bin/sh
if [ "${LIB_PRESENT:-1}" = 1 ]; then
  printf '\tlibxkbcommon.so.0 (libc6,x86-64) => /usr/lib/libxkbcommon.so.0\n'
fi
yes 'libxkbcommon.so.0-extra (libc6,x86-64) => /usr/lib/libother.so.0' | head -n 100000
SH
  chmod +x "$tmp/bin/ldconfig"
  PACKAGES=(bash:bash home:"$HOME" libxkbcommon:ldconfig:libxkbcommon.so.0)
  sudo() { echo 'unexpected package install' >&2; exit 1; }
  install_packages
  [ "$(LIB_PRESENT=0 missing_packages)" = libxkbcommon ]
}

claude_registration() {
  AGENTS=claude
  claude() {
    case "$*" in
      'mcp get plugin:offstage:offstage') [ "$plugin" = enabled ] ;;
      'mcp get offstage') [ "$direct" = present ] ;;
      "mcp add --scope user offstage -- $BIN_DIR/offstage mcp") direct=present ;;
      *) echo "unexpected Claude command: $*" >&2; exit 1 ;;
    esac
  }
  plugin=enabled direct=absent
  register_agents
  [ "$direct" = absent ] || { echo 'created a second Offstage registration' >&2; exit 1; }
  direct=present
  register_agents
  [ "$direct" = present ]
  plugin=disabled direct=absent
  register_agents
  register_agents
  [ "$direct" = present ]
}

case ${1:-all} in
  packages) packages ;;
  claude) claude_registration ;;
  all) packages; claude_registration ;;
esac
