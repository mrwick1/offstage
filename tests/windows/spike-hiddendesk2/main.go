//go:build windows

// Spike B2: the open items of spike B (hidden desktop). It checks posted mouse
// clicks and keys, UI Automation actions, Windows.Graphics.Capture through
// ffmpeg gfxcapture, Calculator, Paint and Settings, two hidden desktops at
// once, and cleanup. It also checks that no window appears on the human's
// desktop and that the cursor and foreground window stay the same.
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
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")

	pCreateDesktop       = user32.NewProc("CreateDesktopW")
	pOpenDesktop         = user32.NewProc("OpenDesktopW")
	pCloseDesktop        = user32.NewProc("CloseDesktop")
	pSetThreadDesktop    = user32.NewProc("SetThreadDesktop")
	pEnumDesktopWindows  = user32.NewProc("EnumDesktopWindows")
	pEnumChildWindows    = user32.NewProc("EnumChildWindows")
	pIsWindowVisible     = user32.NewProc("IsWindowVisible")
	pGetWindowText       = user32.NewProc("GetWindowTextW")
	pGetClassName        = user32.NewProc("GetClassNameW")
	pGetWindowRect       = user32.NewProc("GetWindowRect")
	pGetWindowThreadPID  = user32.NewProc("GetWindowThreadProcessId")
	pPrintWindow         = user32.NewProc("PrintWindow")
	pGetDC               = user32.NewProc("GetDC")
	pReleaseDC           = user32.NewProc("ReleaseDC")
	pPostMessage         = user32.NewProc("PostMessageW")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	pScreenToClient      = user32.NewProc("ScreenToClient")
	pChildFromPointEx    = user32.NewProc("ChildWindowFromPointEx")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteObject        = gdi32.NewProc("DeleteObject")
	pDeleteDC            = gdi32.NewProc("DeleteDC")
)

const (
	genericAll          = 0x10000000
	pwRenderFullContent = 2
	wmChar              = 0x0102
	wmKeyDown           = 0x0100
	wmKeyUp             = 0x0101
	wmMouseMove         = 0x0200
	wmLButtonDown       = 0x0201
	wmLButtonUp         = 0x0202
	mkLButton           = 0x0001
	cwpSkipInvisible    = 0x0001
	cwpSkipTransparent  = 0x0004
	vkControl           = 0x11
	deskA               = "hc-b2-a"
	deskB               = "hc-b2-b"
)

type rect struct{ L, T, R, B int32 }

type win struct {
	Desk     string  `json:"desk"`
	HWND     uintptr `json:"hwnd"`
	Title    string  `json:"title"`
	Class    string  `json:"class"`
	PID      uint32  `json:"pid"`
	Exe      string  `json:"exe"`
	W        int32   `json:"w"`
	H        int32   `json:"h"`
	PrintMS  int64   `json:"print_ms,omitempty"`
	PrintCol int     `json:"print_colors,omitempty"`
	WGCMS    int64   `json:"wgc_ms,omitempty"`
	WGCCol   int     `json:"wgc_colors,omitempty"`
	WGCErr   string  `json:"wgc_err,omitempty"`
}

type report struct {
	Launched     map[string]string `json:"launched"`
	Windows      []win             `json:"windows"`
	NewOnHuman   []string          `json:"new_on_human_desktop"`
	Checks       map[string]string `json:"checks"`
	UIA          []json.RawMessage `json:"uia"`
	CursorBefore [2]int32          `json:"cursor_before"`
	CursorAfter  [2]int32          `json:"cursor_after"`
	FgBefore     string            `json:"foreground_before"`
	FgAfter      string            `json:"foreground_after"`
	Cleanup      []string          `json:"cleanup"`
	Leftover     []string          `json:"leftover"`
	Errors       []string          `json:"errors"`
}

var (
	out  string
	here string
	r    = report{Launched: map[string]string{}, Checks: map[string]string{}}
)

func u16(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

func text(h uintptr, p *windows.LazyProc) string {
	b := make([]uint16, 512)
	p.Call(h, uintptr(unsafe.Pointer(&b[0])), 512)
	return windows.UTF16ToString(b)
}

func errf(f string, a ...any) { r.Errors = append(r.Errors, fmt.Sprintf(f, a...)) }

// onInputDesktop reads the cursor and the foreground window from a new OS
// thread. A new thread starts on the process's desktop, the input desktop.
func onInputDesktop() ([2]int32, string) {
	type res struct {
		c [2]int32
		f string
	}
	ch := make(chan res)
	go func() {
		runtime.LockOSThread()
		var pt [2]int32
		pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
		h, _, _ := pGetForegroundWindow.Call()
		ch <- res{pt, fmt.Sprintf("%x %s", h, text(h, pGetWindowText))}
	}()
	x := <-ch
	return x.c, x.f
}

// launch starts argv on a desktop and returns the process handle.
func launch(desk string, argv []string) (windows.Handle, uint32, error) {
	si := &windows.StartupInfo{Desktop: u16(`WinSta0\` + desk)}
	si.Cb = uint32(unsafe.Sizeof(*si))
	pi := &windows.ProcessInformation{}
	err := windows.CreateProcess(nil, u16(windows.ComposeCommandLine(argv)), nil, nil, false, 0, nil, nil, si, pi)
	if err != nil {
		return 0, 0, err
	}
	windows.CloseHandle(pi.Thread)
	return pi.Process, pi.ProcessId, nil
}

// run starts argv on a desktop and waits for it to end.
func run(desk string, argv []string, limit time.Duration) (time.Duration, error) {
	t := time.Now()
	h, _, err := launch(desk, argv)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(h)
	ev, _ := windows.WaitForSingleObject(h, uint32(limit.Milliseconds()))
	if ev != windows.WAIT_OBJECT_0 {
		windows.TerminateProcess(h, 1)
		return time.Since(t), fmt.Errorf("timeout")
	}
	return time.Since(t), nil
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

func enum(desk uintptr) []uintptr {
	var hs []uintptr
	cb := windows.NewCallback(func(h, _ uintptr) uintptr { hs = append(hs, h); return 1 })
	pEnumDesktopWindows.Call(desk, cb, 0)
	return hs
}

func visible(desk uintptr, name string) []win {
	var ws []win
	for _, h := range enum(desk) {
		if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
			continue
		}
		var rc rect
		pGetWindowRect.Call(h, uintptr(unsafe.Pointer(&rc)))
		w := win{Desk: name, HWND: h, Title: text(h, pGetWindowText), Class: text(h, pGetClassName), W: rc.R - rc.L, H: rc.B - rc.T}
		pGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&w.PID)))
		w.Exe = exeOf(w.PID)
		ws = append(ws, w)
	}
	return ws
}

func children(h uintptr) []uintptr {
	var hs []uintptr
	cb := windows.NewCallback(func(c, _ uintptr) uintptr { hs = append(hs, c); return 1 })
	pEnumChildWindows.Call(h, cb, 0)
	return hs
}

// printShot captures a window with PrintWindow.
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
	pPrintWindow.Call(h, mdc, pwRenderFullContent)
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(ht)))
	src := unsafe.Slice((*byte)(bits), int(w*ht*4))
	for i := 0; i < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	return img
}

// colors counts distinct colors up to 5000. A blank capture has 1 or 2.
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

func save(img image.Image, name string) {
	if f, err := os.Create(filepath.Join(out, name)); err == nil {
		png.Encode(f, img)
		f.Close()
	}
}

func load(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}

// wgc captures one window with ffmpeg gfxcapture (Windows.Graphics.Capture),
// started on the desktop that holds the window.
func wgc(desk string, w *win, tag string) {
	p := filepath.Join(out, fmt.Sprintf("wgc-%s-%x.png", tag, w.HWND))
	os.Remove(p)
	logf := strings.TrimSuffix(p, ".png") + ".log"
	d, err := run(desk, []string{`C:\Windows\System32\cmd.exe`, "/c", fmt.Sprintf(
		`ffmpeg -y -hide_banner -loglevel error -filter_complex gfxcapture=hwnd=%d:capture_cursor=0,hwdownload,format=bgra -frames:v 1 %s 2> %s`,
		w.HWND, p, logf)}, 20*time.Second)
	w.WGCMS = d.Milliseconds()
	if err != nil {
		w.WGCErr = err.Error()
		return
	}
	img, err := load(p)
	if err != nil {
		msg, _ := os.ReadFile(logf)
		w.WGCErr = "no frame: " + strings.TrimSpace(string(msg))
		return
	}
	w.WGCCol = colors(img)
}

// deepest finds the child window under a screen point.
func deepest(top uintptr, x, y int32) uintptr {
	h := top
	for i := 0; i < 10; i++ {
		pt := [2]int32{x, y}
		pScreenToClient.Call(h, uintptr(unsafe.Pointer(&pt)))
		c, _, _ := pChildFromPointEx.Call(h, uintptr(pt[0])|uintptr(pt[1])<<32, cwpSkipInvisible|cwpSkipTransparent)
		if c == 0 || c == h {
			break
		}
		h = c
	}
	return h
}

// postClick posts a left click at a screen point to the window under it.
func postClick(top uintptr, x, y int32) string {
	h := deepest(top, x, y)
	pt := [2]int32{x, y}
	pScreenToClient.Call(h, uintptr(unsafe.Pointer(&pt)))
	lp := uintptr(uint16(pt[0])) | uintptr(uint16(pt[1]))<<16
	pPostMessage.Call(h, wmMouseMove, 0, lp)
	pPostMessage.Call(h, wmLButtonDown, mkLButton, lp)
	time.Sleep(50 * time.Millisecond)
	pPostMessage.Call(h, wmLButtonUp, 0, lp)
	return fmt.Sprintf("%x %s @%d,%d", h, text(h, pGetClassName), pt[0], pt[1])
}

func postText(h uintptr, s string) {
	for _, c := range s {
		pPostMessage.Call(h, wmChar, uintptr(c), 1)
		time.Sleep(30 * time.Millisecond)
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

type res struct {
	Op     string `json:"op"`
	Win    string `json:"win"`
	Name   string `json:"name"`
	Top    string `json:"top"`
	Rect   []int  `json:"rect"`
	ElName string `json:"elname"`
	Value  any    `json:"value"`
	Err    string `json:"err"`
	MS     int64  `json:"ms"`
}

var uiaN int

// uia runs UI Automation operations on a desktop through uia.ps1.
func uia(desk string, ops ...op) []res {
	uiaN++
	in := filepath.Join(out, fmt.Sprintf("uia-%d-in.json", uiaN))
	o := filepath.Join(out, fmt.Sprintf("uia-%d-out.json", uiaN))
	b, _ := json.Marshal(ops)
	os.WriteFile(in, b, 0o644)
	if _, err := run(desk, []string{`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "uia.ps1"), in, o}, 120*time.Second); err != nil {
		errf("uia %d: %v", uiaN, err)
	}
	raw, _ := os.ReadFile(o)
	raw = []byte(strings.TrimPrefix(string(raw), "\ufeff"))
	r.UIA = append(r.UIA, raw)
	var rs []res
	if err := json.Unmarshal(raw, &rs); err != nil {
		errf("uia %d parse: %v", uiaN, err)
	}
	return rs
}

func center(x res) (int32, int32, bool) {
	if len(x.Rect) != 4 || x.Err != "" {
		return 0, 0, false
	}
	return int32(x.Rect[0] + x.Rect[2]/2), int32(x.Rect[1] + x.Rect[3]/2), true
}

func find(ws []win, desk, title string) *win {
	re := regexp.MustCompile(title)
	for i := range ws {
		if ws[i].Desk == desk && re.MatchString(ws[i].Title) && ws[i].W >= 100 {
			return &ws[i]
		}
	}
	return nil
}

func titleNow(h uintptr) string { return text(h, pGetWindowText) }

var shared = map[string]bool{"explorer.exe": true, "ApplicationFrameHost.exe": true, "svchost.exe": true,
	"dwm.exe": true, "csrss.exe": true, "sihost.exe": true, "ShellExperienceHost.exe": true, "TextInputHost.exe": true,
	"StartMenuExperienceHost.exe": true, "SearchHost.exe": true, "RuntimeBroker.exe": true, "ctfmon.exe": true}

func main() {
	flag.StringVar(&out, "out", `C:\spike-b2`, "output directory")
	settle := flag.Duration("settle", 15*time.Second, "wait for apps to start")
	uwp := flag.Bool("uwp", false, "also start Calculator and Settings; they open on the human's desktop")
	flag.Parse()
	runtime.LockOSThread()
	os.MkdirAll(out, 0o755)
	exe, _ := os.Executable()
	here = filepath.Dir(exe)
	defer write()

	r.CursorBefore, r.FgBefore = onInputDesktop()
	human, _, e := pOpenDesktop.Call(uintptr(unsafe.Pointer(u16("Default"))), 0, 0, genericAll)
	if human == 0 {
		errf("OpenDesktop Default: %v", e)
	}
	before := map[uintptr]bool{}
	for _, w := range visible(human, "human") {
		before[w.HWND] = true
	}

	desks := map[string]uintptr{}
	for _, n := range []string{deskA, deskB} {
		d, _, e := pCreateDesktop.Call(uintptr(unsafe.Pointer(u16(n))), 0, 0, 0, genericAll, 0)
		if d == 0 {
			errf("CreateDesktop %s: %v", n, e)
			return
		}
		desks[n] = d
		defer pCloseDesktop.Call(d)
	}

	ps := `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	chrome := `C:\Program Files\Google\Chrome\Application\chrome.exe`
	apps := []struct {
		name, desk string
		argv       []string
	}{
		{"winforms", deskA, []string{ps, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "apps.ps1"), "winforms"}},
		{"wpf", deskA, []string{ps, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", filepath.Join(here, "apps.ps1"), "wpf"}},
		{"chrome", deskA, []string{chrome, "--user-data-dir=" + filepath.Join(out, "chrome-profile"), "--no-first-run",
			"--no-default-browser-check", "--disable-features=CalculateNativeWinOcclusion", "--disable-backgrounding-occluded-windows",
			"--disable-renderer-backgrounding", "--force-renderer-accessibility", "--window-size=900,600", "--window-position=40,400",
			"--new-window", "file:///" + filepath.ToSlash(filepath.Join(here, "page.html"))}},
		{"notepad", deskA, []string{`C:\Windows\System32\notepad.exe`}},
		{"paint", deskA, []string{filepath.Join(os.Getenv("LOCALAPPDATA"), `Microsoft\WindowsApps\mspaint.exe`)}},
		{"charmap-a", deskA, []string{`C:\Windows\System32\charmap.exe`}},
		{"charmap-b", deskB, []string{`C:\Windows\System32\charmap.exe`}},
	}
	if *uwp {
		apps = append(apps, struct {
			name, desk string
			argv       []string
		}{"calc", deskA, []string{`C:\Windows\System32\calc.exe`}}, struct {
			name, desk string
			argv       []string
		}{"settings", deskA, []string{`C:\Windows\explorer.exe`, "ms-settings:about"}})
	}
	for _, a := range apps {
		h, pid, err := launch(a.desk, a.argv)
		if err != nil {
			r.Launched[a.name] = "error: " + err.Error()
			continue
		}
		windows.CloseHandle(h)
		r.Launched[a.name] = fmt.Sprintf("pid %d on %s", pid, a.desk)
	}
	time.Sleep(*settle)

	if ok, _, e := pSetThreadDesktop.Call(desks[deskA]); ok == 0 {
		errf("SetThreadDesktop: %v", e)
	}
	var ws []win
	for t := time.Now(); ; {
		ws = append(visible(desks[deskA], deskA), visible(desks[deskB], deskB)...)
		up := 0
		for _, k := range []string{"^wf-", "^wpf-", "^cr-", "Notepad", "Paint", "Character Map"} {
			if find(ws, deskA, k) != nil {
				up++
			}
		}
		if up == 6 || time.Since(t) > 60*time.Second {
			r.Checks["windows up"] = fmt.Sprintf("%d of 6 after %s", up, time.Since(t).Round(time.Second))
			break
		}
		time.Sleep(2 * time.Second)
	}
	for _, w := range visible(human, "human") {
		if !before[w.HWND] {
			r.NewOnHuman = append(r.NewOnHuman, fmt.Sprintf("%x %s | %s | %s", w.HWND, w.Exe, w.Class, w.Title))
		}
	}

	// Capture: PrintWindow and Windows.Graphics.Capture for each window.
	for i := range ws {
		w := &ws[i]
		if w.W < 100 || w.H < 100 {
			continue
		}
		t := time.Now()
		if img := printShot(w.HWND, w.W, w.H); img != nil {
			w.PrintMS = time.Since(t).Milliseconds()
			w.PrintCol = colors(img)
			save(img, fmt.Sprintf("print-%s-%x.png", w.Desk, w.HWND))
		}
		wgc(w.Desk, w, w.Desk)
	}
	// One WGC capture from the human's desktop, to see if the caller's desktop matters.
	if w := find(ws, deskA, "^wf-"); w != nil {
		c := *w
		wgc("Default", &c, "from-default")
		r.Checks["wgc_from_default_desktop"] = fmt.Sprintf("ms %d colors %d err %q", c.WGCMS, c.WGCCol, c.WGCErr)
	}

	// Find the targets with UI Automation.
	found := uia(deskA,
		op{Op: "tops"},
		op{Op: "find", Win: "^wf-", Name: "Press"},
		op{Op: "find", Win: "^wpf-", Name: "Tap"},
		op{Op: "find", Win: "^cr-", Name: "Go"},
		op{Op: "find", Win: "Paint", Type: "Pane"},
	)
	tops := map[string]string{"^wf-": "", "^wpf-": "", "^cr-": "", "Paint": ""}
	for k := range tops {
		if w := find(ws, deskA, k); w != nil {
			tops[k] = fmt.Sprintf("%x", w.HWND)
		}
	}
	r.Checks["targets"] = fmt.Sprint(tops)

	// Posted clicks.
	for i, k := range []string{"^wf-", "^wpf-", "^cr-"} {
		w := find(ws, deskA, k)
		if w == nil || i+1 >= len(found) {
			r.Checks["click "+k] = "no window"
			continue
		}
		x, y, ok := center(found[i+1])
		if !ok {
			r.Checks["click "+k] = "no element: " + found[i+1].Err
			continue
		}
		r.Checks["click "+k] = postClick(w.HWND, x, y)
	}
	time.Sleep(time.Second)
	for _, k := range []string{"^wf-", "^wpf-", "^cr-"} {
		if w := find(ws, deskA, k); w != nil {
			r.Checks["title after click "+k] = titleNow(w.HWND)
		}
	}

	// UI Automation actions.
	acts := uia(deskA,
		op{Op: "invoke", Win: "^wf-", Name: "Press"},
		op{Op: "invoke", Win: "^wpf-", Name: "Tap"},
		op{Op: "invoke", Win: "^cr-", Name: "Go"},
		op{Op: "set", Win: "^wf-", Name: "wfbox", Value: "uia-wf"},
		op{Op: "set", Win: "^wpf-", Name: "wpfbox", Value: "uia-wpf"},
		op{Op: "set", Win: "^cr-", Name: "crbox", Value: "uia-cr"},
	)
	time.Sleep(time.Second)
	for i, a := range acts {
		r.Checks[fmt.Sprintf("uia %d %s %s %s", i, a.Op, a.Win, a.Name)] = fmt.Sprintf("err %q ms %d", a.Err, a.MS)
	}
	for _, k := range []string{"^wf-", "^wpf-", "^cr-"} {
		if w := find(ws, deskA, k); w != nil {
			r.Checks["title after uia "+k] = titleNow(w.HWND)
		}
	}
	reads := uia(deskA,
		op{Op: "read", Win: "^wf-", Name: "wfbox"},
		op{Op: "read", Win: "^wpf-", Name: "wpfbox"},
		op{Op: "read", Win: "^cr-", Name: "crbox"},
	)
	for _, x := range reads {
		r.Checks["read "+x.Win+" "+x.Name] = fmt.Sprintf("%v %s", x.Value, x.Err)
	}

	// Keys: typed text, then a posted ctrl+a and one more character.
	if w := find(ws, deskA, "Notepad"); w != nil {
		var edit uintptr
		for _, c := range children(w.HWND) {
			if cls := text(c, pGetClassName); strings.HasPrefix(cls, "RichEdit") {
				edit = c
			}
		}
		if edit == 0 {
			r.Checks["keys"] = "no RichEdit child"
		} else {
			postText(edit, "hello")
			pPostMessage.Call(edit, wmKeyDown, vkControl, 1)
			pPostMessage.Call(edit, wmKeyDown, 'A', 1)
			pPostMessage.Call(edit, wmKeyUp, 'A', 1|0xC0000000)
			pPostMessage.Call(edit, wmKeyUp, vkControl, 1|0xC0000000)
			postText(edit, "X")
			time.Sleep(time.Second)
			k := uia(deskA, op{Op: "read", Win: "Notepad", Type: "Document"})
			if len(k) > 0 {
				r.Checks["keys notepad (ctrl+a worked if text is X)"] = fmt.Sprintf("%q %s", fmt.Sprint(k[0].Value), k[0].Err)
			}
		}
	} else {
		r.Checks["keys"] = "no Notepad window"
	}

	// Two desktops: type into Character Map on each, then read each.
	for _, d := range []string{deskA, deskB} {
		if w := find(ws, d, "Character Map"); w != nil {
			for _, c := range children(w.HWND) {
				if text(c, pGetClassName) == "Edit" {
					postText(c, "on-"+d)
				}
			}
		}
	}
	time.Sleep(time.Second)
	for _, d := range []string{deskA, deskB} {
		k := uia(d, op{Op: "read", Win: "Character Map", Type: "Edit"}, op{Op: "tops"})
		if len(k) > 1 {
			r.Checks["charmap "+d] = fmt.Sprintf("%v %s | tops %v", k[0].Value, k[0].Err, k[1].Value)
		}
	}

	// Capture again after the input, for a visual check.
	for _, w := range ws {
		if w.W >= 100 && w.H >= 100 && w.Desk == deskA {
			if img := printShot(w.HWND, w.W, w.H); img != nil {
				save(img, fmt.Sprintf("after-%x.png", w.HWND))
			}
		}
	}

	for _, w := range visible(human, "human") {
		if !before[w.HWND] {
			r.NewOnHuman = append(r.NewOnHuman, fmt.Sprintf("late %x %s | %s | %s", w.HWND, w.Exe, w.Class, w.Title))
		}
	}
	r.CursorAfter, r.FgAfter = onInputDesktop()
	r.Windows = ws
	write()

	// Cleanup: end the owner of every window on the hidden desktops, except
	// processes the human's session shares.
	for _, d := range []string{deskA, deskB} {
		pids := map[uint32]string{}
		for _, h := range enum(desks[d]) {
			var pid uint32
			pGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
			pids[pid] = exeOf(pid)
		}
		for pid, exe := range pids {
			if shared[exe] {
				r.Cleanup = append(r.Cleanup, fmt.Sprintf("%s: kept shared %s pid %d", d, exe, pid))
				continue
			}
			err := exec.Command("taskkill", "/F", "/T", "/PID", fmt.Sprint(pid)).Run()
			r.Cleanup = append(r.Cleanup, fmt.Sprintf("%s: killed %s pid %d err %v", d, exe, pid, err))
		}
	}
	time.Sleep(3 * time.Second)
	for _, d := range []string{deskA, deskB} {
		for _, w := range visible(desks[d], d) {
			r.Leftover = append(r.Leftover, fmt.Sprintf("%s: %s | %s | %s", d, w.Exe, w.Class, w.Title))
		}
	}
	for _, n := range []string{"mspaint.exe", "Notepad.exe", "chrome.exe", "charmap.exe"} {
		o, _ := exec.Command("tasklist", "/FI", "IMAGENAME eq "+n, "/NH").Output()
		if strings.Contains(string(o), n) {
			r.Leftover = append(r.Leftover, "process still running: "+n)
		}
	}
}

func write() {
	b, _ := json.MarshalIndent(r, "", "  ")
	os.WriteFile(filepath.Join(out, "report.json"), b, 0o644)
}
