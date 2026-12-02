//go:build windows

// Spike M: can an agent drive apps on the human's own desktop without taking
// the human's focus or cursor? It starts apps without activation, pushes them
// to the bottom of the z-order and then off-screen, captures them with
// PrintWindow and Windows.Graphics.Capture (wgc helper), and drives them only
// through UI Automation and window messages. A monitor samples the foreground
// window and the cursor every 20 ms for the whole run.
// Run it inside the interactive session, not from an SSH session.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	pEnumWindows          = user32.NewProc("EnumWindows")
	pEnumChildWindows     = user32.NewProc("EnumChildWindows")
	pIsWindowVisible      = user32.NewProc("IsWindowVisible")
	pGetWindowText        = user32.NewProc("GetWindowTextW")
	pGetClassName         = user32.NewProc("GetClassNameW")
	pGetWindowRect        = user32.NewProc("GetWindowRect")
	pGetWindowThreadPID   = user32.NewProc("GetWindowThreadProcessId")
	pSetWindowPos         = user32.NewProc("SetWindowPos")
	pPrintWindow          = user32.NewProc("PrintWindow")
	pGetDC                = user32.NewProc("GetDC")
	pReleaseDC            = user32.NewProc("ReleaseDC")
	pPostMessage          = user32.NewProc("PostMessageW")
	pSendMessageTimeout   = user32.NewProc("SendMessageTimeoutW")
	pGetCursorPos         = user32.NewProc("GetCursorPos")
	pGetForegroundWindow  = user32.NewProc("GetForegroundWindow")
	pSetWinEventHook      = user32.NewProc("SetWinEventHook")
	pUnhookWinEvent       = user32.NewProc("UnhookWinEvent")
	pGetMessage           = user32.NewProc("GetMessageW")
	pPostThreadMessage    = user32.NewProc("PostThreadMessageW")
	pSystemParametersInfo = user32.NewProc("SystemParametersInfoW")
	pCreateCompatibleDC   = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection     = gdi32.NewProc("CreateDIBSection")
	pSelectObject         = gdi32.NewProc("SelectObject")
	pDeleteObject         = gdi32.NewProc("DeleteObject")
	pDeleteDC             = gdi32.NewProc("DeleteDC")
)

const (
	pwRenderFullContent = 2
	wmChar              = 0x0102
	wmClose             = 0x0010
	bmClick             = 0x00F5
	swpNoSize           = 0x0001
	swpNoMove           = 0x0002
	swpNoZOrder         = 0x0004
	swpNoActivate       = 0x0010
	hwndBottom          = 1
	startfUseShowWindow = 0x1
	startfUsePosition   = 0x4
	swShowNoActivate    = 4
	createNoWindow      = 0x08000000
)

type rect struct{ L, T, R, B int32 }

type win struct {
	Name   string  `json:"name"`
	HWND   uintptr `json:"hwnd"`
	Title  string  `json:"title"`
	Class  string  `json:"class"`
	Exe    string  `json:"exe"`
	W      int32   `json:"w"`
	H      int32   `json:"h"`
	Shots  []shot  `json:"shots"`
	Placed string  `json:"placed"`
}

type shot struct {
	Phase  string `json:"phase"`
	Method string `json:"method"`
	MS     int64  `json:"ms"`
	Colors int    `json:"colors"`
	Err    string `json:"err,omitempty"`
}

type event struct {
	T     int64  `json:"t_ms"`
	Unix  int64  `json:"unix_ms"`
	Phase string `json:"phase"`
	What  string `json:"what"`
}

type report struct {
	Launched map[string]string `json:"launched"`
	Windows  []*win            `json:"windows"`
	Checks   map[string]string `json:"checks"`
	Focus    []event           `json:"focus_and_cursor_changes"`
	WGC      []string          `json:"wgc_raw"`
	Cleanup  []string          `json:"cleanup"`
	Leftover []string          `json:"leftover"`
	Errors   []string          `json:"errors"`
}

var (
	out, here string
	r         = report{Launched: map[string]string{}, Checks: map[string]string{}}
	mu        sync.Mutex
	phase     = "start"
	start     = time.Now()
)

func u16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func text(h uintptr, p *windows.LazyProc) string {
	b := make([]uint16, 512)
	p.Call(h, uintptr(unsafe.Pointer(&b[0])), 512)
	return windows.UTF16ToString(b)
}

func errf(f string, a ...any) {
	mu.Lock()
	r.Errors = append(r.Errors, fmt.Sprintf(f, a...))
	mu.Unlock()
}

func setPhase(p string) { mu.Lock(); phase = p; mu.Unlock() }

var events *os.File

var offX = int32(-4000)

// record adds a focus or cursor event and appends it to focus.jsonl at once,
// so a killed run keeps it. The caller holds mu.
func record(e event) {
	r.Focus = append(r.Focus, e)
	if events != nil {
		b, _ := json.Marshal(e)
		events.Write(append(b, '\n'))
	}
}

func exeOf(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "?"
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 512)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return "?"
	}
	return filepath.Base(windows.UTF16ToString(b[:n]))
}

func pidOf(h uintptr) uint32 {
	var pid uint32
	pGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func describe(h uintptr) string {
	return fmt.Sprintf("%x %s | %s | %s", h, exeOf(pidOf(h)), text(h, pGetClassName), text(h, pGetWindowText))
}

// monitor records every change of the foreground window and the cursor.
func monitor(stop chan struct{}) {
	runtime.LockOSThread()
	var lastFg uintptr
	var lastPt [2]int32
	first := true
	for {
		select {
		case <-stop:
			return
		default:
		}
		fg, _, _ := pGetForegroundWindow.Call()
		var pt [2]int32
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		if first || fg != lastFg || pt != lastPt {
			mu.Lock()
			what := ""
			if first || fg != lastFg {
				what = "foreground " + describe(fg)
			}
			if first || pt != lastPt {
				what += fmt.Sprintf(" cursor %d,%d", pt[0], pt[1])
			}
			record(event{time.Since(start).Milliseconds(), time.Now().UnixMilli(), phase, strings.TrimSpace(what)})
			mu.Unlock()
			lastFg, lastPt, first = fg, pt, false
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// hook records every foreground change with a WinEvent hook, which a poll
// can miss. It runs until stop closes.
func hook(stop chan struct{}) {
	runtime.LockOSThread()
	cb := windows.NewCallback(func(_, _, hwnd, _, _, _, _ uintptr) uintptr {
		d := describe(hwnd)
		mu.Lock()
		record(event{time.Since(start).Milliseconds(), time.Now().UnixMilli(), phase, "hook foreground " + d})
		mu.Unlock()
		return 0
	})
	const eventSystemForeground = 3
	h, _, _ := pSetWinEventHook.Call(eventSystemForeground, eventSystemForeground, 0, cb, 0, 0, 0)
	if h == 0 {
		errf("SetWinEventHook failed")
		return
	}
	defer pUnhookWinEvent.Call(h)
	tid := windows.GetCurrentThreadId()
	go func() { <-stop; pPostThreadMessage.Call(uintptr(tid), 0x0012, 0, 0) }()
	var msg [48]byte
	for {
		if ret, _, _ := pGetMessage.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0); ret == 0 || int32(ret) == -1 {
			return
		}
	}
}

// act runs one plan with the act helper (native UIA and window messages).
func act(plan, label string) {
	setPhase(label)
	o, err := run([]string{filepath.Join(here, "act", "act.exe"), filepath.Join(here, plan),
		filepath.Join(out, "act-"+label+".jsonl")}, 30*time.Minute)
	if err != nil {
		errf("act %s: %v %s", label, err, o)
	}
}

// launch starts argv without activation. noWindow hides a console.
func launch(argv []string, noWindow bool) (windows.Handle, uint32, error) {
	// Ask for an off-screen position from the first frame. Apps may ignore it.
	si := &windows.StartupInfo{Flags: startfUseShowWindow | startfUsePosition, ShowWindow: swShowNoActivate, X: uint32(offX), Y: 100}
	si.Cb = uint32(unsafe.Sizeof(*si))
	pi := &windows.ProcessInformation{}
	var flags uint32
	if noWindow {
		flags = createNoWindow
	}
	err := windows.CreateProcess(nil, u16(windows.ComposeCommandLine(argv)), nil, nil, false, flags, nil, nil, si, pi)
	if err != nil {
		return 0, 0, err
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, pi.ProcessId, nil
}

func run(argv []string, limit time.Duration) (string, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow, HideWindow: true}
	done := make(chan struct{})
	var b []byte
	var err error
	go func() { b, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
		return string(b), err
	case <-time.After(limit):
		cmd.Process.Kill()
		return "", fmt.Errorf("timeout")
	}
}

func tops() []uintptr {
	var hs []uintptr
	cb := windows.NewCallback(func(h, _ uintptr) uintptr {
		if v, _, _ := pIsWindowVisible.Call(h); v != 0 {
			hs = append(hs, h)
		}
		return 1
	})
	pEnumWindows.Call(cb, 0)
	return hs
}

func children(h uintptr) []uintptr {
	var hs []uintptr
	cb := windows.NewCallback(func(c, _ uintptr) uintptr { hs = append(hs, c); return 1 })
	pEnumChildWindows.Call(h, cb, 0)
	return hs
}

func size(h uintptr) (rect, int32, int32) {
	var rc rect
	pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc)))
	return rc, rc.R - rc.L, rc.B - rc.T
}

func printShot(h uintptr, w, ht int32) *image.RGBA {
	sdc, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, sdc)
	mdc, _, _ := pCreateCompatibleDC.Call(sdc)
	defer pDeleteDC.Call(mdc)
	type bih struct {
		Size                  uint32
		W, H                  int32
		Planes, Bits          uint16
		Compr, SizeImg        uint32
		XPPM, YPPM            int32
		ClrUsed, ClrImportant uint32
	}
	bi := bih{Size: 40, W: w, H: -ht, Planes: 1, Bits: 32}
	var bits unsafe.Pointer
	bmp, _, _ := pCreateDIBSection.Call(mdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 {
		return nil
	}
	defer pDeleteObject.Call(bmp)
	pSelectObject.Call(mdc, bmp)
	if ok, _, _ := pPrintWindow.Call(h, mdc, pwRenderFullContent); ok == 0 {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(ht)))
	src := unsafe.Slice((*byte)(bits), int(w*ht*4))
	for i := 0; i < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img
}

func colors(img image.Image) int {
	b := img.Bounds()
	rgba := image.NewRGBA(b)
	draw.Draw(rgba, b, img, b.Min, draw.Src)
	seen := map[uint32]bool{}
	for i := 0; i < len(rgba.Pix) && len(seen) < 5000; i += 4 {
		seen[uint32(rgba.Pix[i])<<16|uint32(rgba.Pix[i+1])<<8|uint32(rgba.Pix[i+2])] = true
	}
	return len(seen)
}

func savePNG(img image.Image, name string) {
	if f, err := os.Create(filepath.Join(out, name)); err == nil {
		png.Encode(f, img)
		f.Close()
	}
}

// capture takes a PrintWindow and a WGC shot of every agent window.
func capture(ws []*win, ph string) {
	setPhase("capture-" + ph)
	var args []string
	for _, w := range ws {
		_, wd, ht := size(w.HWND)
		t := time.Now()
		s := shot{Phase: ph, Method: "printwindow"}
		if img := printShot(w.HWND, wd, ht); img != nil {
			s.Colors = colors(img)
			savePNG(img, fmt.Sprintf("%s-%s-print.png", ph, w.Name))
		} else {
			s.Err = "PrintWindow failed"
		}
		s.MS = time.Since(t).Milliseconds()
		w.Shots = append(w.Shots, s)
		args = append(args, fmt.Sprintf("%x", w.HWND))
	}
	dir := filepath.Join(out, "wgc-"+ph)
	os.MkdirAll(dir, 0o755)
	o, err := run(append([]string{filepath.Join(here, "wgc", "wgc.exe"), dir}, args...), 120*time.Second)
	if err != nil {
		errf("wgc %s: %v %s", ph, err, o)
	}
	r.WGC = append(r.WGC, ph+": "+o)
	for _, line := range strings.Split(strings.TrimSpace(o), "\n") {
		var x struct {
			HWND, Driver, Err string
			MS                int64
		}
		if json.Unmarshal([]byte(line), &x) != nil {
			continue
		}
		for _, w := range ws {
			if fmt.Sprintf("%x", w.HWND) != x.HWND {
				continue
			}
			s := shot{Phase: ph, Method: "wgc-" + x.Driver, MS: x.MS, Err: x.Err}
			p := filepath.Join(dir, "wgc-"+x.HWND+".png")
			if f, err := os.Open(p); err == nil {
				if img, err := png.Decode(f); err == nil {
					s.Colors = colors(img)
				}
				f.Close()
				os.Rename(p, filepath.Join(out, fmt.Sprintf("%s-%s-wgc.png", ph, w.Name)))
			}
			w.Shots = append(w.Shots, s)
		}
	}
}

type op struct {
	Op    string `json:"op"`
	Win   string `json:"win,omitempty"`
	Name  string `json:"name,omitempty"`
	ID    string `json:"id,omitempty"`
	Type  string `json:"type,omitempty"`
	Value string `json:"value,omitempty"`
}

var uiaN int

// uia runs UI Automation operations through uia.ps1 with no console window.
func uia(label string, ops ...op) []map[string]any {
	setPhase("uia-" + label)
	uiaN++
	in := filepath.Join(out, fmt.Sprintf("uia-%d-%s-in.json", uiaN, label))
	o := filepath.Join(out, fmt.Sprintf("uia-%d-%s-out.json", uiaN, label))
	b, _ := json.Marshal(ops)
	os.WriteFile(in, b, 0o644)
	if s, err := run([]string{`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "uia.ps1"), in, o}, 180*time.Second); err != nil {
		errf("uia %s: %v %s", label, err, s)
	}
	raw, _ := os.ReadFile(o)
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	var rs []map[string]any
	if err := json.Unmarshal(raw, &rs); err != nil {
		errf("uia %s parse: %v", label, err)
	}
	for i, x := range rs {
		r.Checks[fmt.Sprintf("uia %s %02d %v %v %v", label, i, x["op"], x["win"], x["name"])] =
			fmt.Sprintf("value=%v err=%v el=%v patterns=%v ms=%v", x["value"], x["err"], x["elname"], x["patterns"], x["ms"])
	}
	return rs
}

func main() {
	flag.StringVar(&out, "out", `C:\spike-m`, "output directory")
	plan := flag.String("plan", "", "run this act plan instead of the UIA batch, then an idle phase")
	idlePlan := flag.String("idle-plan", "plan-idle.json", "act plan for the idle phase")
	idleWait := flag.Duration("idle-wait", 215*time.Second, "no human input this long before the idle plan (default lock timeout is 200 s)")
	flag.Parse()
	os.MkdirAll(out, 0o755)
	events, _ = os.Create(filepath.Join(out, "focus.jsonl"))
	exe, _ := os.Executable()
	here = filepath.Dir(exe)
	defer write()

	ps := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	stop := make(chan struct{})
	go hook(stop) // first: the human window's activation checks that the hook works
	human := startHuman(ps)
	r.Checks["human window"] = describe(human)
	go monitor(stop)
	time.Sleep(300 * time.Millisecond)

	before := map[uintptr]bool{}
	for _, h := range tops() {
		before[h] = true
	}

	apps := []struct {
		name     string
		argv     []string
		noWindow bool
		match    string
	}{
		{"winforms", []string{ps, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "apps.ps1"), "winforms"}, true, `^wf-`},
		{"wpf", []string{ps, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "apps.ps1"), "wpf"}, true, `^wpf-`},
		{"notepad", []string{`C:\Windows\System32\notepad.exe`}, false, `Notepad$`},
		{"paint", []string{filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps\mspaint.exe`)}, false, `Paint$`},
		{"calc", []string{`C:\Windows\System32\calc.exe`}, false, `^Calculator$`},
		{"settings", []string{`C:\Windows\explorer.exe`, "ms-settings:about"}, false, `^Settings$`},
		{"charmap", []string{`C:\Windows\System32\charmap.exe`}, false, `^Character Map$`},
	}
	var ws []*win
	for _, a := range apps {
		setPhase("launch-" + a.name)
		h, pid, err := launch(a.argv, a.noWindow)
		if err != nil {
			r.Launched[a.name] = "error: " + err.Error()
			continue
		}
		windows.CloseHandle(h)
		r.Launched[a.name] = fmt.Sprintf("pid %d", pid)
		// Wait for the app's window, then push it down at once.
		re := regexp.MustCompile(a.match)
		t := time.Now()
		for time.Since(t) < 30*time.Second {
			var hit uintptr
			for _, h := range tops() {
				if !before[h] && re.MatchString(text(h, pGetWindowText)) {
					hit = h
				}
			}
			if hit != 0 {
				_, wd, ht := size(hit)
				rc0, _, _ := size(hit)
				r.Checks["first position "+a.name] = fmt.Sprintf("%d,%d", rc0.L, rc0.T)
				w := &win{Name: a.name, HWND: hit, Title: text(hit, pGetWindowText), Class: text(hit, pGetClassName), Exe: exeOf(pidOf(hit)), W: wd, H: ht}
				ok, _, e := pSetWindowPos.Call(hit, hwndBottom, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
				w.Placed = fmt.Sprintf("bottom after %s ok=%d %v", time.Since(t).Round(time.Millisecond), ok, e)
				ws = append(ws, w)
				before[hit] = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if len(ws) == 0 || ws[len(ws)-1].Name != a.name {
			r.Checks["window "+a.name] = "not found in 30 s"
		}
		time.Sleep(2 * time.Second) // let late activation show up in the monitor
	}
	r.Windows = ws
	write()
	setPhase("settle")
	time.Sleep(25 * time.Second) // let packaged apps leave the splash screen

	capture(ws, "bottom")

	setPhase("offscreen")
	off := offX
	for _, w := range ws {
		ok, _, e := pSetWindowPos.Call(w.HWND, 0, uintptr(uint32(off)), 100, 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
		rc, _, _ := size(w.HWND)
		w.Placed += fmt.Sprintf("; offscreen ok=%d %v at %d,%d", ok, e, rc.L, rc.T)
	}
	time.Sleep(time.Second)
	capture(ws, "offscreen")

	if *plan != "" {
		act(*plan, "act")
		// Idle: no human input for longer than the foreground lock timeout.
		write()
		var lock uint32
		ok, _, e := pSystemParametersInfo.Call(0x2000, 0, uintptr(unsafe.Pointer(&lock)), 0)
		r.Checks["foreground lock timeout ms (SPI)"] = fmt.Sprintf("%d ok=%d %v", lock, ok, e)
		os.WriteFile(filepath.Join(out, "idle"), nil, 0o644)
		setPhase("idle-wait")
		time.Sleep(*idleWait)
		act(*idlePlan, "idle")
		os.Remove(filepath.Join(out, "idle"))
		time.Sleep(1500 * time.Millisecond)
		b, _ := os.ReadFile(filepath.Join(out, "human.json"))
		r.Checks["human keys"] = strings.TrimSpace(string(b))
		capture(ws, "after-act")
	} else {
		batch(ws)
	}

	// Cleanup: close each window, then end the processes that own them,
	// except shared shell hosts.
	setPhase("cleanup")
	for _, w := range ws {
		pPostMessage.Call(w.HWND, wmClose, 0, 0)
	}
	time.Sleep(3 * time.Second)
	shared := map[string]bool{"explorer.exe": true, "ApplicationFrameHost.exe": true}
	for _, w := range ws {
		owners := []uintptr{w.HWND}
		owners = append(owners, children(w.HWND)...)
		for _, h := range owners {
			pid := pidOf(h)
			e := exeOf(pid)
			if e == "?" || shared[e] || !strings.HasSuffix(strings.ToLower(e), ".exe") {
				continue
			}
			if e == "powershell.exe" || e == "Notepad.exe" || e == "mspaint.exe" || e == "CalculatorApp.exe" || e == "SystemSettings.exe" || e == "charmap.exe" {
				err := exec.Command("taskkill", "/F", "/PID", fmt.Sprint(pid)).Run()
				r.Cleanup = append(r.Cleanup, fmt.Sprintf("%s: %s pid %d err %v", w.Name, e, pid, err))
				break
			}
		}
	}
	time.Sleep(2 * time.Second)
	for _, h := range tops() {
		found := false
		for _, w := range ws {
			if w.HWND == h {
				found = true
			}
		}
		if found {
			r.Leftover = append(r.Leftover, describe(h))
		}
	}
	setPhase("end")
	pPostMessage.Call(human, wmClose, 0, 0)
	time.Sleep(500 * time.Millisecond)
	close(stop)
	time.Sleep(100 * time.Millisecond)
}

// batch is the UIA batch and message test of the first runs of spike M.
func batch(ws []*win) {
	// Act through UI Automation only.
	uia("act",
		op{Op: "tops"},
		op{Op: "invoke", Win: `^Calculator$`, ID: "num7Button"},
		op{Op: "invoke", Win: `^Calculator$`, ID: "plusButton"},
		op{Op: "invoke", Win: `^Calculator$`, ID: "num8Button"},
		op{Op: "invoke", Win: `^Calculator$`, ID: "equalButton"},
		op{Op: "read", Win: `^Calculator$`, ID: "CalculatorResults"},
		op{Op: "invoke", Win: `^wf-`, Name: "Press"},
		op{Op: "set", Win: `^wf-`, Name: "wfbox"},
		op{Op: "read", Win: `^wf-`, Name: "wfbox"},
		op{Op: "invoke", Win: `^wpf-`, Name: "Tap", Type: "Button"},
		op{Op: "set", Win: `^wpf-`, Name: "wpfbox", Type: "Edit", Value: "uia-wpf"},
		op{Op: "read", Win: `^wpf-`, Name: "wpfbox", Type: "Edit"},
		op{Op: "set", Win: `Notepad$`, Type: "Document", Value: "uia-np"},
		op{Op: "count", Win: `^Settings$`},
		op{Op: "select", Win: `^Settings$`, Name: "Bluetooth & devices", Type: "ListItem"},
		op{Op: "count", Win: `Paint$`},
	)

	// Window messages: BM_CLICK on the WinForms button, WM_CHAR into Notepad.
	setPhase("messages")
	for _, w := range ws {
		switch w.Name {
		case "winforms":
			for _, c := range children(w.HWND) {
				if strings.Contains(text(c, pGetClassName), "BUTTON") {
					var res uintptr
					pSendMessageTimeout.Call(c, bmClick, 0, 0, 0x2, 2000, uintptr(unsafe.Pointer(&res)))
				}
			}
			time.Sleep(500 * time.Millisecond)
			r.Checks["winforms title after uia invoke and BM_CLICK (2 = both worked)"] = text(w.HWND, pGetWindowText)
		case "wpf":
			r.Checks["wpf title after uia invoke"] = text(w.HWND, pGetWindowText)
		case "notepad":
			for _, c := range children(w.HWND) {
				if strings.HasPrefix(text(c, pGetClassName), "RichEdit") {
					for _, ch := range "posted" {
						pPostMessage.Call(c, wmChar, uintptr(ch), 1)
						time.Sleep(20 * time.Millisecond)
					}
				}
			}
		}
	}
	time.Sleep(time.Second)
	uia("verify",
		op{Op: "read", Win: `^Calculator$`, ID: "CalculatorResults"},
		op{Op: "read", Win: `Notepad$`, Type: "Document"},
		op{Op: "read", Win: `^wf-`, Name: "wfbox"},
		op{Op: "tops"},
	)
	capture(ws, "after-act")
}

// startHuman opens the stand-in for the human's window. That window makes its
// own input, so it holds the foreground like a window the human uses.
func startHuman(ps string) uintptr {
	setPhase("human")
	h, _, err := launch([]string{ps, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "apps.ps1"), "human"}, true)
	if err != nil {
		errf("human: %v", err)
		return 0
	}
	windows.CloseHandle(h)
	re := regexp.MustCompile(`^human-window$`)
	for t := time.Now(); time.Since(t) < 30*time.Second; time.Sleep(100 * time.Millisecond) {
		for _, w := range tops() {
			if re.MatchString(text(w, pGetWindowText)) {
				time.Sleep(time.Second) // the window clicks itself when shown
				return w
			}
		}
	}
	errf("human window not found")
	return 0
}

func write() {
	mu.Lock()
	defer mu.Unlock()
	b, _ := json.MarshalIndent(r, "", "  ")
	os.WriteFile(filepath.Join(out, "report.json"), b, 0o644)
}
