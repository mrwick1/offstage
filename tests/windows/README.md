# Windows test VM

The Windows port is tested in a Windows 11 Pro VM under QEMU/KVM. `vm.sh` starts, stops and resets it.

## Build the VM once

1. Run `quickget windows 11 "English (United States)"` in `/data/vms`.
2. If Microsoft blocks the scripted download, get the ISO link from the Microsoft download page in a browser. Save the ISO as `windows-11-English-United-States/windows-11.iso`. Check it against the SHA-256 on the same page.
3. If `virtio-win.iso` is an HTML page, download it again with `curl -A curl/8`. The site sends a bot check to browser user agents.
4. Add `setup-ssh.ps1` and the public key `winvm.pub` to `unattended/`. Add a FirstLogonCommand that runs the script. Rebuild `unattended.iso` with `mkisofs -J`. The script installs OpenSSH Server, accepts only the key, and turns off password and keyboard-interactive logins.
5. Copy quickemu's launch script to `launch-stdvga.sh` and replace `-vga none -device qxl-vga,...` with `-vga std`.
6. Start the VM. Press a key at "Press any key to boot from CD" (`sendkey spc` on the QEMU monitor). Answer the language and keyboard pages. The answer file does the rest.
7. Install the tools: `winget install --id GoLang.Go -e`, then `Git.Git` and `Google.Chrome`.
8. Stop the VM. Run `qemu-img snapshot -c clean-base disk.qcow2`. Copy `OVMF_VARS.fd` and `tpm2-00.permall` to `clean-base/`.

## Use it

```
tests/windows/vm.sh start
tests/windows/vm.sh ssh 'go version'
tests/windows/vm.sh stop
tests/windows/vm.sh reset
```

QEMU forwards guest port 22 to host port 22220 on all interfaces. Only key login works.

## Verify the Windows installer

Build two Windows amd64 Offstage executables with version tags
`v9.1.0-beta.1` and `v9.1.0-beta.2`. Use the release linker flag
`-X github.com/hexadecimil/offstage/internal/version.Version=<tag>`.
Get the Windows native apps helper and the Windows Bare v0.1.34 release assets.
The Bare directory must contain `bare-mcp-windows-amd64.exe`,
`bare-drive-windows-amd64.exe` and `SHA256SUMS`.

Run `bash tests/windows/install-payload-fixture.sh ROOT FIRST SECOND APPS BARE_DIR`
from the checkout. Serve `ROOT` over HTTP. In the VM, run
`powershell -NoProfile -ExecutionPolicy Bypass -File tests/windows/install-payload.ps1 -Base URL`.
Pass `-Installer` and `-Launcher` to test staged copies outside the checkout.
Pass `-BrowserTest` with the Windows build of `./tests/windows/mcp-e2e` to
exercise a headless form, navigation and screenshot after repair.

The test uses temporary config and profile directories. Use
`flock /tmp/offstage-winvm.lock` around VM commands on the host.
