# offstage beta guide: macOS

On a Mac, offstage gives the agent the Bare browser through the `browser_*`
tools. The browser is headless: it opens no window and does not touch your
screen, cursor or keyboard.

## Requirements

- A Mac with Apple silicon. Verified: macOS 27.2 on an M1 Pro. Intel Macs do
  not work.
- An agent that speaks MCP. Claude Code is the main target.
- A beta key is optional. It lets you send reports to the beta relay.

You need no admin rights, no Homebrew and no permission in System Settings.

## Install

In a terminal:

```sh
claude plugin marketplace add mrwick1/offstage#beta
claude plugin install offstage@offstage-mrwick1
```

Start Claude Code again. The first start downloads offstage and Bare (about
100 MB), checks their SHA-256 and puts them in `~/.local/bin`.
Claude Code waits 30 seconds for it. On a slow connection it shows that
offstage failed to connect, but the download continues. Wait until
`~/.local/bin/offstage version` works, then reconnect offstage with `/mcp`.

For another agent, run the installer. It registers offstage with the agents
that it finds, or with the ones that you name:

```sh
curl -fsSL https://raw.githubusercontent.com/mrwick1/offstage/beta/install.sh | bash -s -- --channel beta --agents codex
```

Check the install with `~/.local/bin/offstage doctor`.

The programs are not signed with an Apple developer account. The installer
downloads them with `curl`, so macOS does not block them. A file that you
download with a web browser is blocked until you allow it in System Settings.

## What works

- All `browser_*` tools of the bundled Bare, screenshots included.
- `browser_save_test` and `report_issue`.
- Updates, `--rollback` and `--uninstall`, as on Linux.

Bare uses the fonts of the Mac and the certificates that the Mac trusts, also
the ones that you or your company added in Keychain Access.

## Known limits

- No native apps: `screen_create`, `app_launch`, `snapshot`, the `desktop_*`
  tools and recording are not available.
- Bare opens no window on macOS.
- No PingFang text: its file has a format that Bare cannot read. Chinese text
  has another font of the Mac.
