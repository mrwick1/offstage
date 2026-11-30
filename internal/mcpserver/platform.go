package mcpserver

import "runtime"

// goos is the system the server runs on; a test sets it.
var goos = runtime.GOOS

// offLinux lists native tools available off Linux. Bare tools are registered
// separately on every platform.
var offLinux = map[string]bool{"report_issue": true}

// available reports whether the tool is registered on this system.
func available(name string) bool {
	if name == "chrome_navigate" {
		return goos == "windows"
	}
	return goos == "linux" || offLinux[name] || (goos == "windows" && windowsTools[name])
}

var windowsTools = map[string]bool{
	"screen_create": true, "screen_destroy": true, "screen_list": true, "mirror": true,
	"screenshot": true, "click": true, "double_click": true, "type": true, "key": true,
	"scroll": true, "move": true, "drag": true, "snapshot": true, "act": true, "find": true, "read_page": true,
}

const windowsInstructions = `
For headed Chrome on Windows, explicitly call screen_create with kind="windows-chrome" in the interactive Windows session. Installed Chrome is required for this mode. Use chrome_navigate, then snapshot, act, find, screenshot, or the coordinate input tools. Open the read-only mirror only when the human asks to watch. Call screen_destroy when done. Use browser_* for the bundled Bare browser.
`

// instructionsOffLinux replaces the instructions where there are only
// headless screens.
const instructionsOffLinux = `offstage ships Bare, its own headless browser. Chrome is not required.
Use browser_open, browser_snapshot, browser_act and browser_find. Use browser_ensure_session and browser_save_state for login state, browser_run_steps or browser_run_suite for journeys, and browser_console, browser_network and browser_diagnose to inspect failures. Close each session with browser_close.
The browser_* tools do not need screen_create. Native app and desktop tools are unavailable on this system.
` + bareLoop + reportNote
