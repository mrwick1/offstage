//go:build windows

// apps-e2e drives Calculator and Notepad on a windows-apps screen through
// offstage MCP. It checks that their windows are parked as tool windows, that act
// works without taking the foreground, and that screen_destroy closes them.
// Run it in the interactive session, with offstage-apps.exe next to
// offstage.exe.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var (
	user32     = syscall.NewLazyDLL("user32.dll")
	getCursor  = user32.NewProc("GetCursorPos")
	foreground = user32.NewProc("GetForegroundWindow")
	getLong    = user32.NewProc("GetWindowLongPtrW")
	isWindow   = user32.NewProc("IsWindow")
)

var cs *mcp.ClientSession
var failed bool

func fail(format string, a ...any) {
	failed = true
	fmt.Printf("FAIL "+format+"\n", a...)
}

func call(name string, args map[string]any) (string, bool) {
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		fail("%s: %v", name, err)
		return "", false
	}
	var b strings.Builder
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			b.WriteString(t.Text)
		}
	}
	if res.IsError {
		fail("%s: %s", name, b.String())
		return b.String(), false
	}
	return b.String(), true
}

// ref finds the ref of the first snapshot line that matches re.
func ref(snapshot string, re string) string {
	for _, line := range strings.Split(snapshot, "\n") {
		if regexp.MustCompile(re).MatchString(line) {
			if m := regexp.MustCompile(`\[(e\d+)\]|ref=(e\d+)|\b(e\d+)\b`).FindStringSubmatch(line); m != nil {
				for _, g := range m[1:] {
					if g != "" {
						return g
					}
				}
			}
		}
	}
	return ""
}

func fg() uint64 { h, _, _ := foreground.Call(); return uint64(h) }

func cursor() string {
	var p struct{ X, Y int32 }
	getCursor.Call(uintptr(unsafe.Pointer(&p)))
	return fmt.Sprintf("%d,%d", p.X, p.Y)
}

// parked reports whether h is a tool window, as Park leaves it.
func parked(h uint64) bool {
	ex, _, _ := getLong.Call(uintptr(h), ^uintptr(19)) // GWL_EXSTYLE
	return ex&0x80 != 0
}

func main() {
	exe := flag.String("offstage", `C:\hc\offstage.exe`, "offstage binary")
	flag.Parse()
	ctx := context.Background()
	var err error
	cs, err = mcp.NewClient(&mcp.Implementation{Name: "apps-e2e", Version: "0"}, nil).
		Connect(ctx, &mcp.CommandTransport{Command: exec.Command(*exe, "mcp")}, nil)
	if err != nil {
		fmt.Println("FAIL connect:", err)
		os.Exit(1)
	}
	defer cs.Close()
	cur := cursor()

	out, _ := call("screen_create", map[string]any{"kind": "windows-apps", "name": "apps"})
	var created struct{ Screen string }
	json.Unmarshal([]byte(out), &created)
	scr := created.Screen
	fmt.Println("screen", scr)

	var mine []uint64
	launch := func(cmd ...string) {
		out, ok := call("app_launch", map[string]any{"screen": scr, "command": cmd, "wait_window_ms": 30000})
		fmt.Println("launch", cmd, out)
		var r struct {
			Windows []struct{ ID uint64 }
		}
		json.Unmarshal([]byte(out), &r)
		if ok && len(r.Windows) == 0 {
			fail("%v: no window claimed", cmd)
		}
		for _, w := range r.Windows {
			mine = append(mine, w.ID)
			if !parked(w.ID) {
				fail("window %#x of %v is not parked", w.ID, cmd)
			}
		}
		fmt.Println("foreground after launch is an app window:", slices.Contains(mine, fg()))
	}

	// Watch the foreground from here on: an act must never give it to an app window.
	var mu sync.Mutex
	stolen := map[uint64]int{}
	acting := false
	// Count moves of the foreground into an app window during act. Focus
	// that a launch left on an app is the launch warning's case.
	go func() {
		prev := fg()
		for {
			h := fg()
			mu.Lock()
			if acting && h != prev {
				for _, w := range mine {
					if w == h {
						stolen[h]++
					}
				}
			}
			prev = h
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
		}
	}()
	setActing := func(on bool) { mu.Lock(); acting = on; mu.Unlock() }

	launch("calc.exe")
	if out, ok := call("find", map[string]any{"screen": scr, "text": "^Seven$", "timeout_ms": 90000}); ok {
		fmt.Println("find seven", out)
	}
	snap, _ := call("snapshot", map[string]any{"screen": scr})
	fmt.Println(snap)
	setActing(true)
	for _, name := range []string{"Seven", "Plus", "Eight", "Equals"} {
		r := ref(snap, `button "`+name+`"`)
		if r == "" {
			fail("no ref for %s", name)
			continue
		}
		out, _ := call("act", map[string]any{"screen": scr, "ref": r, "op": "click"})
		fmt.Println("act", name, strings.ReplaceAll(out, "\n", " | "))
	}
	setActing(false)
	if out, ok := call("find", map[string]any{"screen": scr, "text": "15", "timeout_ms": 5000}); ok {
		fmt.Println("find 15", out)
	}
	if out, ok := call("screenshot", map[string]any{"screen": scr, "path": "auto"}); ok {
		fmt.Println("screenshot", out)
	}

	launch("notepad.exe")
	snap, _ = call("snapshot", map[string]any{"screen": scr})
	fmt.Println(snap)
	if r := ref(snap, `(textbox|document) `); r == "" {
		fail("no text area in notepad")
	} else {
		setActing(true)
		out, _ := call("act", map[string]any{"screen": scr, "ref": r, "op": "type", "text": "hello offstage"})
		setActing(false)
		fmt.Println("type", strings.ReplaceAll(out, "\n", " | "))
		if !strings.Contains(out, "hello offstage") {
			snap, _ = call("snapshot", map[string]any{"screen": scr, "mode": "full"})
			if !strings.Contains(snap, "hello offstage") {
				fail("typed text not in notepad")
			}
		}
	}
	if out, ok := call("windows", map[string]any{"screen": scr}); ok {
		fmt.Println("windows", out)
	}
	// Pointer input would land on the human's desktop: refused.
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "click", Arguments: map[string]any{"screen": scr, "x": 10, "y": 10}})
	if err != nil || !res.IsError {
		fail("click was not refused: %v", err)
	}

	// Notepad asks to save: screen_destroy ends it.
	call("screen_destroy", map[string]any{"screen": scr})
	time.Sleep(time.Second)
	for _, h := range mine {
		if r, _, _ := isWindow.Call(uintptr(h)); r != 0 {
			fail("window %#x still open after screen_destroy", h)
		}
	}
	mu.Lock()
	for h, n := range stolen {
		fail("window %#x took the foreground %d times during act", h, n)
	}
	mu.Unlock()
	if c := cursor(); c != cur {
		fail("cursor moved from %s to %s", cur, c)
	}
	if failed {
		fmt.Println("RESULT FAIL")
		os.Exit(1)
	}
	fmt.Println("RESULT PASS")
}
