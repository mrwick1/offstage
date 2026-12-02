package screen

import (
	"fmt"
	"syscall"
	"time"

	"github.com/hexadecimil/offstage/internal/proc"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/winapps"
)

// The kinds of screen. A cage screen has the empty Kind in its record.
const (
	KindCage     = "cage"
	KindHeadless = "headless"
	KindApps     = winapps.Kind // native apps on the Windows desktop
)

// RefuseHeadless answers CodeUnsupportedKind when rec is a headless screen,
// for a tool that needs a cage: what names the tool.
func RefuseHeadless(rec *registry.Screen, what string) error {
	if rec.Kind != KindHeadless {
		return nil
	}
	return errf(CodeUnsupportedKind, "a headless screen is one browser: use browser_open, snapshot, act, click and type",
		"%s does not work on headless screen %s", what, rec.Name)
}

// headlessAlive reports whether the Chrome of a headless screen still runs.
func headlessAlive(rec *registry.Screen) bool {
	return pidAlive(rec.DebugPID, rec.DebugPIDStart) && !zombie(rec.DebugPID)
}

// destroyHeadless ends the Chrome of a headless screen and its children,
// then removes its profile. The caller holds the lock.
func destroyHeadless(rec *registry.Screen) error {
	if headlessAlive(rec) {
		if rec.Headed {
			// The launcher closes the kill-on-close job when Chrome exits.
			// Ending its root directly also avoids opening a taskkill console.
			if err := proc.Kill(rec.DebugPID, syscall.SIGKILL); err != nil && headlessAlive(rec) {
				return err
			}
		} else {
			proc.KillTree(rec.DebugPID)
		}
		for deadline := time.Now().Add(3 * time.Second); headlessAlive(rec) && time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond)
		}
		if rec.Headed && headlessAlive(rec) {
			return fmt.Errorf("Chrome process %d did not exit", rec.DebugPID)
		}
	} else if !rec.Headed && rec.DebugPID > 0 && proc.Kill(rec.DebugPID, 0) != nil {
		// Chrome died, but its children may live on and write to the
		// profile. No process has its pid, so the pid still names only
		// Chrome's group, which the system does not reuse while it has members.
		proc.KillTree(rec.DebugPID)
	}
	// Killed processes still write to the profile until the system reaps them.
	for deadline := time.Now().Add(3 * time.Second); rec.DebugPID > 0 && !groupGone(rec.DebugPID) && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	// Chrome may hold files for a moment after it is killed.
	for i := 0; i < 20; i++ {
		removeProfiles(rec.Name)
		if len(profileDirs(rec.Name)) == 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if rec.Headed && len(profileDirs(rec.Name)) != 0 {
		return fmt.Errorf("could not remove Chrome profile for %s", rec.Name)
	}
	return registry.Delete(rec.Name)
}
