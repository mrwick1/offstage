package screen

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/hexadecimil/offstage/internal/registry"
	"golang.org/x/sys/windows"
)

func startWindowsMirror(rec *registry.Screen, exe string) error {
	cmd := exec.Command(exe, "_mirror", rec.Name)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return fmt.Errorf("mirror exited before opening, see %s (%v)", filepath.Join(LogDir(), rec.Name+"-mirror.log"), err)
		case <-timer.C:
			_ = cmd.Process.Kill()
			<-done
			return fmt.Errorf("mirror did not open, see %s", filepath.Join(LogDir(), rec.Name+"-mirror.log"))
		case <-ticker.C:
			if st, alive := ReadMirror(rec.Name); alive && st.PID == cmd.Process.Pid {
				return nil
			}
		}
	}
}
