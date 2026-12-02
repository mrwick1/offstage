# offstage on Windows: spike rulings

Date: 2026-11-16
Plan: `2026-11-16-offstage-windows-port-plan.md`

## Spike B: hidden desktop

Setup: Windows 11 Pro build 26300 in the test VM (QEMU/KVM, `-vga std`, no GPU passthrough). Chrome 157. The spike `tests/windows/spike-hiddendesk` runs in the interactive session through a scheduled task with `/it`. A process started from SSH runs in session 0 and cannot reach `WinSta0`.

The spike creates the desktop `hc-spike-b` with `CreateDesktopW`. It starts Chrome, Character Map (Win32) and Notepad (packaged, WinUI) with `STARTUPINFO.lpDesktop = WinSta0\hc-spike-b`. It captures each window with `PrintWindow(PW_RENDERFULLCONTENT)`. It sends text with `PostMessage(WM_CHAR)`. A PowerShell helper on the hidden desktop dumps the UI Automation tree.

### Results

| Check | Result | Note |
| --- | --- | --- |
| 1. Chrome renders | Pass with flags | Without flags, only the browser frame renders and the page is white or stays "Loading...". With `--disable-features=CalculateNativeWinOcclusion --disable-backgrounding-occluded-windows --disable-renderer-backgrounding`, the page renders, GPU on. VM only: no real GPU. |
| 2. Win32 and WinUI apps render | Partial | Character Map renders fully. Notepad renders its frame and text, but not its XAML menu bar and toolbar. Calculator and Settings: not tested. |
| 3. Input arrives, human untouched | Pass | `WM_CHAR` reached the Character Map edit box, the Notepad editor and the Chrome page (with the occlusion flags). CDP `Input.dispatchKeyEvent` also reached the page. The cursor and the foreground window of the input desktop did not change in three runs. The first run measured on the wrong desktop and does not count. `SendInput` was not used: it only reaches the input desktop. |
| 4. UI Automation | Pass | A helper started on the hidden desktop reads the full UIA tree of Notepad and Chrome's top window. |
| 5. Two screens at once | Not tested | |
| 6. Close ends all processes | Partial | Chrome and Character Map end with `taskkill /T`. Packaged Notepad is single-instance: the launched pid exits, and a broker process owns the window. Closing must enumerate the desktop's windows and end their owner processes. |
| 7. Capture time | Fail at 200 ms | `PrintWindow` of one 1280x800 window takes 190 to 270 ms. Chrome through CDP `Page.captureScreenshot` is the fast path for browsers. |
| 8. Requirements | Pass | No admin rights, no registry change, any edition. The spike must run in the interactive session. |

### Consequences for the design

- A screen is a set of windows, not one framebuffer. A screenshot composes the windows from `PrintWindow` at their positions.
- Input goes to a window, not to a seat. `click` maps a point to the window under it and its child, then posts mouse messages with client coordinates. Apps that read raw input or check the foreground window may ignore posted messages. This needs a test per app class.
- offstage starts every Chrome with the three occlusion flags.
- Browsers use CDP for capture and input, as `browser_open` already does on Linux.
- WinUI and XAML content does not capture with `PrintWindow`. Hypothesis: Windows.Graphics.Capture of a window on a hidden desktop also fails, because DWM does not compose that desktop. To verify.

## Spike A: loopback RDP session

Setup: the same VM, Windows 11 Pro 26H2. The console user `Quickemu` is signed in (session 1). The spike enabled Remote Desktop, created a local user `hcagent` in "Remote Desktop Users", stored its credential with `cmdkey /generic:TERMSRV/127.0.0.2`, and started `mstsc` with an `.rdp` file for `127.0.0.2` (1280x800) from session 1 through a scheduled task with `/it`.

### Results

- The connection reaches the server: `qwinsta` shows `rdp-tcp#0` in state `Conn`.
- The logon is refused: "The number of connections to this computer is limited and all connections are in use right now."
- The same refusal comes with the policy values `MaxInstanceCount = 2` and `fSingleSessionPerUser = 0` (under `HKLM\SOFTWARE\Policies\Microsoft\Windows NT\Terminal Services`), after `gpupdate /force` and a restart of `TermService`.
- Before the logon, Windows shows three prompts: the self-signed certificate warning (removed by `authentication level:i:0`), a one-time consent for unsigned `.rdp` files per account, and an "Unknown remote connection" warning on every launch of an unsigned `.rdp` file. To verify: whether `rdpsign` with a trusted certificate removes the last one.
- Not tested: an RDP logon from another machine while the console user is signed in.
- All changes were undone after the test: user, credential, task, policy values, firewall rule and `fDenyTSConnections`.

### Ruling

Spike A fails check 8. A Windows 11 client edition allows one interactive session at a time. A second session needs a patched `termsrv.dll` (for example RDP Wrapper). That breaks the license terms and breaks on Windows updates, so offstage does not use it. Checks 1 to 7 were not run, because no second session started.

## Decision

The plan says: if spike A fails check 8 and spike B passes checks 1 to 4 with Chrome, choose B. Spike B passes checks 1, 3 and 4 with Chrome. Check 2 is partial: XAML content does not capture. The isolation model is B, the hidden desktop. Its open items: two screens at once (check 5), closing single-instance packaged apps (check 6), capture time for non-browser windows (check 7), and Calculator and Settings (check 2).

## Spike C: headless Chrome through CDP only

Setup: the same VM, Chrome 157. The spike `tests/windows/spike-headless` starts Chrome with `--headless=new` and a DevTools port and drives it with `internal/cdp`. A test page has a form, a link and a moving box. It ran twice: from SSH (session 0, which has no desktop) and in the interactive session through a scheduled task.

| Check | Session 0 | Interactive session |
| --- | --- | --- |
| Text and Enter (`Input.insertText`, `Input.dispatchKeyEvent`) submit the form | Pass | Pass |
| A click (`Input.dispatchMouseEvent`) reaches the link's handler | Pass | Pass |
| Screenshot (`Page.captureScreenshot`, 1280x800 PNG) | 82 ms | 61 ms |
| Screencast (`Page.startScreencast`, JPEG frames with ack) | 238 frames in 3.97 s, 59.8 fps | 311 frames in 6.00 s, 51.7 fps |
| Chrome processes after close | 0 | 0 |
| Human cursor before and after | n/a | 646,406 both |

- The frames from session 0 encode with ffmpeg on the host into a 1280x800 H.264 video of 3.97 s. The box moves between frames.
- No Chrome window appeared on the human's desktop. The only window was the console of the test launcher.
- The foreground check is weak: the "before" value was read after the launcher's console opened.
- The link's `href="#next"` did not change `location.hash` on the `data:` page. The click handler ran. Hypothesis: fragment navigation does not apply to a `data:` URL in a new target. Not checked on an `http` page.
- Screencast frames come only when the page repaints. A still page gives few frames, so a recorder must repeat the last frame to keep a fixed frame rate.
- Not tested: ffmpeg on Windows, file chooser, downloads, permission prompts, JS dialogs, two Chrome instances at once.

### Ruling

A headless browser on Windows needs no desktop, no RDP and no hidden desktop. Input, screenshots and recording work through CDP. Version 1 for Windows is the headless browser. The hidden desktop (spike B) comes after v1, for native apps.

## Finding: Chrome locks the Windows account (2026-11-16)

During the phase 3 tests, the account `Quickemu` was locked out. The Security log showed event 4625 (logon type 2, status `0xc000006d`/`0xc000006a`) from `chrome.exe` for each headless Chrome start, then event 4740. The VM policy locks an account after 10 failures in 10 minutes. This is the Windows default.

Cause: Chrome's password manager tests for a blank Windows password with `LogonUser(user, ".", "", LOGON32_LOGON_INTERACTIVE)` (`chrome/browser/password_manager/password_manager_util_win.cc`). It skips the test when `Local State` has `password_manager.os_password_last_changed` at or after the time of the last password change. A new profile has no `Local State`, so each screen costs one failed logon.

Fix: `internal/headless` writes `Local State` with `os_password_blank = false` and `os_password_last_changed` at the largest int64 into each new profile before Chrome starts. Check: the `internal/headless` and `mcpserver` headless tests in the VM gave 0 new 4625 events.

Not tested: Chrome on a domain-joined machine (Chrome skips the test there) and Chrome versions after 157.

## Spike B2: hidden desktop, open items (2026-12-02)

Setup: the same VM (Windows 11 Pro, `-vga std`, no GPU). The spike `tests/windows/spike-hiddendesk2` runs in the interactive session through the scheduled task `spikeb2`. It creates two desktops, `hc-b2-a` and `hc-b2-b`. Test apps: a WinForms form and a WPF window from `apps.ps1`, Chrome 159 with the occlusion flags and `--force-renderer-accessibility`, Notepad, Paint, Calculator, Settings and Character Map. Posted clicks use `ChildWindowFromPointEx` and `WM_LBUTTONDOWN`/`WM_LBUTTONUP` with client coordinates. UIA actions use the managed UIA client in `uia.ps1`, started on the hidden desktop. Calculator and Settings ran in the first run only. Run the spike with `-uwp` to start them again.

### Results

| Check | WinForms | WPF | Chrome | Packaged XAML (Notepad, Paint) | UWP (Calculator, Settings) |
| --- | --- | --- | --- | --- | --- |
| Window on the hidden desktop | Yes | Yes | Yes | Yes | No: the window opens on the human's desktop |
| `PrintWindow` capture | Full | Frame only, content white | Full | Paint: frame only, content blank | n/a |
| Posted click | No effect | No effect | Pass | Not tested | n/a |
| UIA invoke | Fail: "Unsupported Pattern" | Pass | Pass | Not tested | n/a |
| UIA set value | Fail: element not found | Pass | Pass | Not tested | n/a |

- Keys: posted `WM_CHAR` text arrives. A posted ctrl+a does not: Notepad received "a" as text. Posted messages do not set the keyboard state, so modifier shortcuts fail.
- Windows.Graphics.Capture through ffmpeg `gfxcapture`: not testable in this VM. ffmpeg fails with "Failed to create D3D11VA device" on the hidden desktop and on the human's desktop. To verify on a machine with a GPU.
- `PrintWindow` time: 180 to 330 ms for most windows, 2151 ms for Paint.
- Two desktops: each desktop lists only its own windows. Pass.
- Human untouched: the cursor did not move. No window appeared on the human's desktop, except the UWP apps above and the spike's own console. Pass for non-UWP apps.
- Cleanup: ending the owner process of each window ends all apps on the hidden desktops. Calculator and Settings stayed alive, because they ran on the human's desktop.
- The WinForms UIA failures are hypothesis: a limit of the managed UIA client with the MSAA proxy. To verify with the native UIA COM client, `LegacyIAccessible.DoDefaultAction` and `BM_CLICK`.

### Ruling

The hidden desktop cannot drive every app. UWP apps leave it. DirectX-rendered content (WPF, WinUI) captures blank with `PrintWindow`. Posted mouse input works only for Chrome, and posted keys carry no modifiers. UIA is the reliable input path for WPF and Chrome. A hidden-desktop screen fits Win32, WinForms and Chromium/Electron apps, with UIA for input. "Any app" needs a full separate session, for example Windows Sandbox or a VM.

## Spike M: apps on the human's desktop (2026-12-02)

Question: can an agent drive apps on the human's own desktop without taking the human's focus or cursor?

Setup: the same VM. The spike `tests/windows/spike-maindesk` runs in the interactive session through the scheduled task `spikem`. A stand-in for the human's window (`apps.ps1 human`) clicks itself when shown and sends a zero mouse move every second. It does this from its own process, so the spike that starts the agent's apps holds no foreground rights. The spike starts WinForms, WPF, Notepad, Paint, Calculator, Settings and Character Map with `STARTF_USESHOWWINDOW` and `SW_SHOWNOACTIVATE`. It moves each window to the bottom of the z-order, then to x = -4000. It captures each window with `PrintWindow` and with Windows.Graphics.Capture (`wgc/`, a .NET 9 helper). It acts through the managed UIA client and window messages. A monitor reads the foreground window and the cursor every 20 ms.

An earlier run had a notification toast as the foreground window, and a second run sent the human's input from the spike process. Both gave false focus changes at launch. The results below are from the third run.

### Results

| Check | Result |
| --- | --- |
| Launch of all 7 apps, Calculator and Settings included | Pass: no foreground change, no cursor change |
| WGC capture, bottom of z-order and off-screen | Pass for all 7 apps, XAML, WPF and UWP content included. 80 to 600 ms per window. `D3D_DRIVER_TYPE_HARDWARE` works on the VM's basic display adapter. Borderless capture was allowed without a prompt. |
| `PrintWindow` on the human's desktop | Full content for all 7 apps after they finish loading. 40 to 400 ms. |
| UIA act, off-screen | Calculator 7 + 8 = 15 by `Invoke` (AutomationId `num7Button` and others). WPF `Invoke` and `SetValue`. Notepad `SetValue`. Settings `SelectionItem.Select`. All pass. |
| UIA and focus | Fail: each UIA action above made its app the foreground window. The human window got the focus back only when the agent's windows closed. |
| Window messages and focus | Pass: `BM_CLICK` on the WinForms button and posted `WM_CHAR` into Notepad worked with no foreground change. |
| WinForms through the managed UIA client | Fail: the button shows as `Pane` with no patterns. Hypothesis: the managed client has no proxy for `WindowsForms10.*` classes. To verify with the native UIA COM client. |
| Packaged apps right after launch | Calculator and Settings show the splash screen for about 20 s while not active. Then they load. |

### Ruling

On the human's desktop, launch and capture work for every app tested, without a touch on the focus or cursor. Input is the open problem. UIA actions take the foreground, so keys that the human types at that moment can go to the agent's app. Window messages do not take the foreground, but they work only for some apps (see spike B2). Next probe: `WS_EX_NOACTIVATE` on the agent's windows before a UIA action, and the native UIA COM client.

## Spike M2: one action at a time, with focus fixes (2026-12-02)

Changes from spike M, after a review: a `SetWinEventHook(EVENT_SYSTEM_FOREGROUND)` hook replaces the 20 ms poll for the foreground, and it writes each event to `focus.jsonl` at once. The human stand-in stays on top. It types a key every 150 ms, clicks itself every second and counts the keys that reach it. The helper `act/` runs one action per step through the native UIA client (FlaUI UIA3) or window messages. Each step waits 1.5 s first, so the human stand-in takes the focus back. A step counts as a steal when a foreground event for an agent window falls between the step's start and 400 ms after its call. Plans: `plan.json` (10 trials per row, 5 for Settings) and `plan-idle.json` (3 trials, after 215 s without human input). Run: `spike-m.exe -plan plan.json`.

Two earlier runs of this probe do not count. In the first, the report was lost when the run was stopped. In the second, the human stand-in never got the focus back.

### Results (last run)

| Action | No fix | `WS_EX_NOACTIVATE` on the top-level window | `EnableWindow(FALSE)` |
| --- | --- | --- | --- |
| Calculator UIA `Invoke` | 10/10 steals | 0/10 steals, action works | 10/10 steals, action works |
| WPF UIA `Invoke` | 10/10 steals | 0/10 steals, action works | 10/10 steals, action works |
| WPF UIA `SetValue` | 10/10 steals | not tested | not tested |
| Notepad UIA `SetValue` | 10/10 steals | 0/10 steals, action works | not tested |
| Settings UIA `SelectionItem.Select` | 5/5 steals | not tested: the lookup found an element without the pattern | not tested |
| WinForms UIA `Invoke` (native client) | 10/10 steals | not tested | not tested |
| WinForms UIA `LegacyIAccessible.DoDefaultAction` | 0/10 steals, action works | | |
| WinForms `BM_CLICK` | 0/10 steals, action works | | |
| Notepad posted `WM_CHAR` | 0/10 steals, action works | | |
| UIA lookup only (Calculator, WPF) | 0/20 steals | | |

- A steal comes 1 to 10 ms after the UIA call.
- Launch: each of the 6 apps with a window took the foreground when it started, even with `SW_SHOWNOACTIVATE`, while the human stand-in was active and on top. Every app ignored `STARTF_USEPOSITION` with x = -4000 and first appeared on the screen. Spike M run 3 saw no launch steal with an idle human. The cause of the difference is not known.
- Keys: the human stand-in sent 2283 keys and received 2065. The other 218 went to the agent's apps during launches and unfixed UIA actions.
- Idle (215 s without human input): Calculator `Invoke` without a fix took the foreground. WPF `Invoke` with `WS_EX_NOACTIVATE`, `BM_CLICK` and `WM_CHAR` did not. 3 trials each.
- The cursor did not move in any run.
- Not tested: 100 trials per row, hardware input, a GPU, more than one monitor, DPI scaling, owned dialogs that an action opens.

### Ruling

`WS_EX_NOACTIVATE` on the agent's top-level window stops the UIA focus steal in this VM, and the actions still work. Window messages and `LegacyIAccessible.DoDefaultAction` do not steal. `EnableWindow(FALSE)` does not help. Launch is the open problem: apps take the foreground and show on the screen when they start.

## Build finding: off-screen windows stop painting (2026-12-02)

The first build moved each agent window to x = -4000. WGC captured Notepad off the screen, but the capture did not change after a UIA `type`. On the screen, the same capture showed the new text. A 1-pixel strip on the screen did not help. An alpha-1 layered window that ignores clicks stopped Notepad from building its UI.

### Ruling

A windows-apps window stays on the screen. offstage puts it at the bottom of the z-order, behind the human's windows, and makes it a tool window, so it leaves Alt-Tab. The human can see it where the desktop is empty. Captures behind other windows stay current in the VM. Not tested: a taskbar button that stays, a real GPU, more than one monitor.
