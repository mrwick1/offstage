package headless

import (
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func startHeaded(args []string, exited chan struct{}) (int, func(), error) {
	user32 := windows.NewLazySystemDLL("user32.dll")
	station, _, err := user32.NewProc("GetProcessWindowStation").Call()
	if station == 0 {
		return 0, nil, fmt.Errorf("get Windows window station: %w", err)
	}
	var flags struct {
		inherit, reserved int32
		flags             uint32
	}
	var needed uint32
	const uoiFlags = 1
	ok, _, err := user32.NewProc("GetUserObjectInformationW").Call(station, uoiFlags,
		uintptr(unsafe.Pointer(&flags)), unsafe.Sizeof(flags), uintptr(unsafe.Pointer(&needed)))
	if ok == 0 {
		return 0, nil, fmt.Errorf("query Windows window station: %w", err)
	}
	if flags.flags&1 == 0 { // WSF_VISIBLE
		return 0, nil, fmt.Errorf("headed Chrome requires an interactive Windows login")
	}

	closeDesktop := user32.NewProc("CloseDesktop")
	name := "offstage-" + strings.ToLower(rand.Text())
	desktop, _, err := user32.NewProc("CreateDesktopW").Call(
		uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(name))), 0, 0, 0, windows.GENERIC_ALL, 0)
	if desktop == 0 {
		return 0, nil, fmt.Errorf("create private desktop in the interactive Windows session: %w", err)
	}
	started := false
	defer func() {
		if !started {
			closeDesktop.Call(desktop)
		}
	}()
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, nil, err
	}
	defer func() {
		if !started {
			windows.CloseHandle(job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return 0, nil, err
	}

	args = append(args[:len(args)-1],
		"--disable-features=CalculateNativeWinOcclusion",
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding", args[len(args)-1])
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return 0, nil, err
	}
	si := windows.StartupInfo{Desktop: windows.StringToUTF16Ptr(`WinSta0\` + name)}
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	if err := windows.CreateProcess(nil, line, nil, nil, false, windows.CREATE_SUSPENDED, nil, nil, &si, &pi); err != nil {
		return 0, nil, fmt.Errorf("launch on private desktop: %w", err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer func() {
		if !started {
			windows.TerminateProcess(pi.Process, 1)
			windows.CloseHandle(pi.Process)
		}
	}()
	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		return 0, nil, fmt.Errorf("assign Chrome to session job: %w", err)
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		return 0, nil, err
	}
	started = true
	closeJob := sync.OnceFunc(func() { windows.CloseHandle(job) })
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		closeJob()
		windows.CloseHandle(pi.Process)
		closeDesktop.Call(desktop)
		close(exited)
	}()
	return int(pi.ProcessId), closeJob, nil
}
