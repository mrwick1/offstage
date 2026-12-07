# Tests

- Install the pinned Bare release with `bash install.sh --bare-only` before
  browser integration tests. Tests skip the engine checks when Bare is absent.
- `go test $(go list ./... | rg -v '/internal/headless$')` runs the current
  tests without launching Chrome. The legacy headless package still tests the
  former Chrome backend for compatibility code.
- Build offstage, then set `OFFSTAGE_TEST_BINARY` to its absolute path and run
  `go test ./internal/mcpserver -run TestBareVisible -v` on Hyprland to check a
  real cage, a visible Bare page and screen teardown.
- `bash tests/install-bare-required.sh` checks missing downloads, checksum
  rejection and driver repair with local assets.
- `bash tests/plugin-launcher.sh` checks plugin updates with local assets.
- For a Linux release candidate, compile the test client on the build host
  with `CGO_ENABLED=0 go test -c -o mcp.test ./internal/mcpserver`. Copy it
  and `tests/release-candidate.sh` into a clean Hyprland VM. Install the
  candidate there, then run
  `bash release-candidate.sh TAG ~/.local/bin/offstage ./mcp.test`.
  This checks the installed digests, doctor, visible Bare and its cleanup,
  diagnostics against a local relay, and passing and failing browser reports.
  Run the supported-client, takeover, rollback, and notification checks
  separately before promoting the candidate.
