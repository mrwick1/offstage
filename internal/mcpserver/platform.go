package mcpserver

import "runtime"

// goos is the system the server runs on; a test sets it.
var goos = runtime.GOOS

// offLinux lists native tools available off Linux. Bare tools are registered
// separately on every platform.
var offLinux = map[string]bool{"report_issue": true, "browser_save_test": true}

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
	"scroll": true, "move": true, "drag": true, "snapshot": true, "act": true, "steps": true, "find": true, "read_page": true,
	"app_launch": true, "app_close": true, "windows": true, "wait": true,
	"checkpoint_capture": true, "checkpoint_compare": true,
}

const windowsInstructions = `
Headed Chrome on Windows: screen_create kind="windows-chrome" in the interactive session (needs installed Chrome), then chrome_navigate, snapshot, act, find, screenshot or the coordinate tools. Open the read-only mirror only when the human asks. Call screen_destroy when done.
Native apps: screen_create kind="windows-apps", then app_launch (warn the human first), snapshot, find, act and screenshot. Coordinate tools, key and hover are refused there.
`

// instructionsOffLinux replaces the instructions where there are only
// headless screens.
const instructionsOffLinux = `offstage ships Bare, its own headless browser. Chrome is not required.
browser_* tools need no screen_create; close each session with browser_close. Native app and desktop tools are unavailable on this system.
` + bareLoop + reportNote
