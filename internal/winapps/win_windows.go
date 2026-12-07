package winapps

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/session"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows      = user32.NewProc("EnumWindows")
	procEnumChildWindows = user32.NewProc("EnumChildWindows")
	procGetWindowTextW   = user32.NewProc("GetWindowTextW")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procIsWindow         = user32.NewProc("IsWindow")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procGetForeground    = user32.NewProc("GetForegroundWindow")
	procGetClassNameW    = user32.NewProc("GetClassNameW")
)

// gwlExStyle is GWL_EXSTYLE (-20) as the uintptr that the call takes.
const gwlExStyle = ^uintptr(19)

const (
	hwndBottom        = 1
	swpNoSize         = 0x0001
	swpNoActivate     = 0x0010
	swpNoOwnerZOrder  = 0x0200
	wmClose           = 0x0010
	swpNoMove         = 0x0002
	swpFrameChanged   = 0x0020
	wsExToolWindow    = 0x00000080
	wsExAppWindow     = 0x00040000
	swShowNoActivate  = 4
	createNoWindow    = 0x08000000
	createUnicodeEnv  = 0x00000400
	startfUseShowWind = 0x00000001
)

// sharedHosts host windows of many apps: offstage never adds them to a
// screen's processes and never ends them.
var sharedHosts = []string{"applicationframehost.exe", "explorer.exe", "svchost.exe", "dllhost.exe", "runtimebroker.exe", "sihost.exe"}

func noWindow() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNoWindow}
}

// Window is one top-level window.
type Window struct {
	HWND  uint64 `json:"id"`
	PID   int    `json:"pid"`
	Title string `json:"title"`
	Image string `json:"app_id"`
}

var (
	enumMu   sync.Mutex
	enumList []uintptr
	enumCB   = syscall.NewCallback(func(h, _ uintptr) uintptr {
		enumList = append(enumList, h)
		return 1
	})
)

// tops lists the visible top-level windows, owned ones (dialogs) included.
func tops() []uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumList = nil
	procEnumWindows.Call(enumCB, 0)
	out := enumList[:0:0]
	for _, h := range enumList {
		if v, _, _ := procIsWindowVisible.Call(h); v != 0 {
			out = append(out, h)
		}
	}
	return out
}

func children(h uintptr) []uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumList = nil
	procEnumChildWindows.Call(h, enumCB, 0)
	return slices.Clone(enumList)
}

func pidOf(h uintptr) int {
	var pid uint32
	windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
	return int(pid)
}

func text(h uintptr) string {
	buf := make([]uint16, 512)
	n, _, _ := procGetWindowTextW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func class(h uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return windows.UTF16ToString(buf[:n])
}

func imageOf(pid int) string {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) != nil {
		return ""
	}
	return strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:n])))
}

func alive(h uint64) bool {
	r, _, _ := procIsWindow.Call(uintptr(h))
	return r != 0
}

// owner is the process that draws a window: the app inside an
// ApplicationFrameHost frame for a packaged (UWP) app.
func owner(h uintptr) int {
	pid := pidOf(h)
	if imageOf(pid) != "applicationframehost.exe" {
		return pid
	}
	for _, c := range children(h) {
		if class(c) == "Windows.UI.Core.CoreWindow" {
			return pidOf(c)
		}
	}
	return pid
}

// Visible returns the visible top-level windows as a set, taken before a
// launch.
func Visible() map[uint64]bool {
	set := map[uint64]bool{}
	for _, h := range tops() {
		set[uint64(h)] = true
	}
	return set
}

// Foreground is the window that has the foreground now.
func Foreground() uint64 {
	h, _, _ := procGetForeground.Call()
	return uint64(h)
}

// Restore gives the foreground back to h. Windows refuses it unless this
// process may set the foreground; it reports whether h has it after.
func Restore(h uint64) bool {
	if h == 0 {
		return false
	}
	procSetForeground.Call(uintptr(h))
	return Foreground() == h
}

// Park puts h at the bottom of the z-order, behind the human's windows,
// as a tool window without a taskbar button, and never activates it. It
// stays on screen: an app whose window is off every monitor stops
// painting, so its captures go stale (VM probe, 2026-12-02).
func Park(h uint64) {
	ex, _, _ := procGetWindowLongPtr.Call(uintptr(h), gwlExStyle)
	procSetWindowLongPtr.Call(uintptr(h), gwlExStyle, (ex|wsExToolWindow)&^wsExAppWindow)
	procSetWindowPos.Call(uintptr(h), hwndBottom, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerZOrder|swpFrameChanged)
}

// Launch starts argv without activating its first window.
func Launch(argv []string, cwd string, env map[string]string) (registry.App, error) {
	si := &windows.StartupInfo{Flags: startfUseShowWind, ShowWindow: swShowNoActivate}
	si.Cb = uint32(unsafe.Sizeof(*si))
	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(argv))
	if err != nil {
		return registry.App{}, err
	}
	var dir *uint16
	if cwd != "" {
		if dir, err = windows.UTF16PtrFromString(cwd); err != nil {
			return registry.App{}, err
		}
	}
	var block *uint16
	flags := uint32(createUnicodeEnv)
	if len(env) > 0 {
		vars := os.Environ()
		for k, v := range env {
			vars = append(vars, k+"="+v)
		}
		u := []uint16{}
		for _, kv := range vars {
			s, err := windows.UTF16FromString(kv)
			if err != nil {
				return registry.App{}, err
			}
			u = append(u, s...)
		}
		u = append(u, 0)
		block = &u[0]
	}
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, cmdline, nil, nil, false, flags, block, dir, si, &pi); err != nil {
		return registry.App{}, fmt.Errorf("start %s: %w", argv[0], err)
	}
	windows.CloseHandle(pi.Thread)
	windows.CloseHandle(pi.Process)
	pid := int(pi.ProcessId)
	start, _ := session.ProcStart(pid)
	return registry.App{PID: pid, Start: start, Image: imageOf(pid)}, nil
}

// parents maps each running process to its parent.
func parents() map[int]int {
	out := map[int]int{}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return out
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		out[int(e.ProcessID)] = int(e.ParentProcessID)
	}
	return out
}

// ours reports whether pid is one of apps or descends from one.
func ours(pid int, apps []registry.App, tree map[int]int) bool {
	for i := 0; pid != 0 && i < 64; i++ {
		for _, a := range apps {
			if a.PID == pid {
				return true
			}
		}
		pid = tree[pid]
	}
	return false
}

// Claim adds to rec the windows that appeared after before and belong to
// the launched app: windows of its process tree, of a packaged-app frame,
// or of a process with the same image (a single-instance app). It
// parks them and records the processes that started after the launch. It
// reports the claimed windows.
func Claim(rec *registry.Screen, app registry.App, before map[uint64]bool, launched time.Time) []Window {
	tree := parents()
	want := strings.ToLower(filepath.Base(app.Image))
	var got []Window
	for _, h := range tops() {
		if before[uint64(h)] || slices.Contains(rec.Windows, uint64(h)) {
			continue
		}
		pid := pidOf(h)
		img := imageOf(pid)
		// Leave a packaged app's splash frame alone until its content is attached.
		if img == "applicationframehost.exe" && owner(h) == pid {
			continue
		}
		if !ours(pid, []registry.App{app}, tree) && img != "applicationframehost.exe" && (want == "" || img != want) {
			continue
		}
		got = append(got, adopt(rec, h, launched))
	}
	return got
}

// adopt parks h, adds it to rec, and records its drawing process.
func adopt(rec *registry.Screen, h uintptr, since time.Time) Window {
	Park(uint64(h))
	rec.Windows = append(rec.Windows, uint64(h))
	pid, img := record(rec, h, since)
	return Window{HWND: uint64(h), PID: pid, Title: text(h), Image: img}
}

// record adds the drawing process of h to rec when it is no shared host
// and started after since. It returns the process and its image.
func record(rec *registry.Screen, h uintptr, since time.Time) (int, string) {
	pid := owner(h)
	img := imageOf(pid)
	if !slices.Contains(sharedHosts, img) && !slices.ContainsFunc(rec.Apps, func(a registry.App) bool { return a.PID == pid }) {
		if start, err := session.ProcStart(pid); err == nil && startedAfter(start, since) {
			rec.Apps = append(rec.Apps, registry.App{PID: pid, Start: start, Image: img})
		}
	}
	return pid, img
}

// startedAfter compares a FILETIME start, in 100 ns since 1601, with t.
func startedAfter(start uint64, t time.Time) bool {
	ft := windows.NsecToFiletime(t.Add(-2 * time.Second).UnixNano())
	return start >= uint64(ft.HighDateTime)<<32|uint64(ft.LowDateTime)
}

// Refresh drops the closed windows of rec and adopts the new visible
// windows of its processes, such as a dialog that an action opened. It
// reports whether rec changed.
func Refresh(rec *registry.Screen) bool {
	n := len(rec.Windows)
	rec.Windows = slices.DeleteFunc(rec.Windows, func(h uint64) bool { return !alive(h) })
	// A packaged app's frame gets its content window seconds after the
	// launch: record the app's process then.
	apps := len(rec.Apps)
	for _, h := range rec.Windows {
		record(rec, uintptr(h), rec.CreatedAt)
	}
	changed := len(rec.Windows) != n || len(rec.Apps) != apps
	if len(rec.Apps) == 0 {
		return changed
	}
	tree := parents()
	for _, h := range tops() {
		if slices.Contains(rec.Windows, uint64(h)) || !ours(pidOf(h), rec.Apps, tree) {
			continue
		}
		adopt(rec, h, rec.CreatedAt)
		changed = true
	}
	return changed
}

// List describes the windows of rec that are still open.
func List(rec *registry.Screen) []Window {
	out := []Window{}
	for _, h := range rec.Windows {
		if alive(h) {
			out = append(out, Window{HWND: h, PID: owner(uintptr(h)), Title: text(uintptr(h)), Image: imageOf(owner(uintptr(h)))})
		}
	}
	return out
}

// Close asks h to close.
func Close(h uint64) error {
	if r, _, err := procPostMessageW.Call(uintptr(h), wmClose, 0, 0); r == 0 {
		return err
	}
	return nil
}

// End closes the windows of rec, waits up to 3 s for its processes to
// exit, and then ends the ones left. A process whose start time changed is
// another process with a reused pid and is left alone.
func End(rec *registry.Screen) error {
	for _, h := range rec.Windows {
		if alive(h) {
			_ = Close(h)
		}
	}
	running := func(a registry.App) bool {
		s, err := session.ProcStart(a.PID)
		return err == nil && s == a.Start
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline) && slices.ContainsFunc(rec.Apps, running); {
		time.Sleep(100 * time.Millisecond)
	}
	var errs []error
	for _, a := range rec.Apps {
		if !running(a) || slices.Contains(sharedHosts, a.Image) {
			continue
		}
		p, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(a.PID))
		if err != nil {
			errs = append(errs, fmt.Errorf("end %s (%d): %w", a.Image, a.PID, err))
			continue
		}
		if err := windows.TerminateProcess(p, 1); err != nil {
			errs = append(errs, fmt.Errorf("end %s (%d): %w", a.Image, a.PID, err))
		}
		windows.CloseHandle(p)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%v", errs)
	}
	return nil
}
