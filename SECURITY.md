# Security

What offstage isolates, and what it does not.

## What it does

- The agent's clicks and keystrokes go to a nested compositor with its own
  seat. They cannot land on the human's windows by accident.
- The agent's windows open on a headless output that no physical screen shows.
  They cannot steal the human's focus, cursor or workspaces.
- Screens are closed when the agent asks, when its session ends, and at the
  latest 15 minutes after its session is found dead.

## What it does not do

1. **It is not a sandbox.** An application launched with `app_launch` runs as
   your user, with your files, SSH keys, tokens and browser profiles.
   `app_launch` is arbitrary code execution, exactly like a shell.
2. **The graphical isolation is one environment variable deep.** The
   application sees `$XDG_RUNTIME_DIR` and can connect to the human's own
   compositor socket (`wayland-N`, Hyprland's `.socket.sock`) and inject
   input there, despite offstage removing `HYPRLAND_INSTANCE_SIGNATURE` from
   its environment. Only a real sandbox (bubblewrap, a mount namespace hiding
   `$XDG_RUNTIME_DIR` except cage's socket) would prevent that. It is out of
   scope for now.
3. **State is shared within the user.** The registry
   (`$XDG_RUNTIME_DIR/offstage`) and cage's socket are readable by every
   process of the user, including the agent's applications: an agent can list
   the screens of other sessions and could capture or inject into any cage.
   Ownership checks (`not_owner`) protect against mistakes, not against a
   malicious agent with a shell.

If you need to contain an agent, contain the agent: run it in a VM or a
container, and give it offstage inside.

## What the installer and the plugin do

- The installers verify the asset digests in the release manifest before
  replacing a managed payload. The manifest comes from this repository's
  GitHub release and pins the Offstage and Bare versions. Trust the GitHub
  repository and its maintainers when you install or update.
- Root is used for one thing: the package install of cage, ffmpeg and
  wl-clipboard (`pacman -S` or `zypper install`), through `sudo`
  when a terminal is there or through `pkexec`, which opens your desktop's
  own authentication dialog. Nothing else runs as root, and `offstage setup`
  prints the exact command if you prefer to run it yourself.
- Offstage and the apps it starts run as your user. The plugin hooks manage
  session cleanup and check the installed release channel for updates.

## The audit log

offstage appends one JSON line per tool call to
`$XDG_STATE_HOME/offstage/actions.jsonl` (default
`~/.local/state/offstage/actions.jsonl`). The file has mode 0600. The log
never records typed or pasted text, script text, environment values, command
arguments, URL queries or printable keys. It records the `ack` reason that
the caller gives for a guarded action. Do not put a secret in an `ack`.

## Reporting

Automatic diagnostics are off by default. A manual report is saved as a
local preview and requires approval before sending. Logs and images each
have a separate setting. Review attachments before sharing them.

Open a private security advisory on GitHub or write to the maintainer.
