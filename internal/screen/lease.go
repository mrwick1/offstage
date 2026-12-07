package screen

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/hexadecimil/offstage/internal/lock"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/session"
)

// The takeover lease pauses the agent on one screen while the human drives
// it. Its files are in the registry directory, so it works across
// processes (the MCP server, the CLI and the human's controller):
//
//   - <name>.lease exists while the screen is paused. Its content says who
//     took it. Its controller can hand back a live lease. Recovery or
//     teardown can remove a dead controller's marker.
//   - <name>.gate is a flock. Every agent action that changes the screen
//     holds it shared for the whole action (Gate). Takeover holds it
//     exclusive for a moment, so it waits for the actions in flight.
//   - .leases.lock serializes marker changes and cage record removal.
//
// Observation (screenshot, snapshot, find, read) never takes the gate.

// Lease states.
const (
	LeaseDraining = "draining" // marker written, actions in flight still run
	LeaseHeld     = "held"     // no agent action runs on the screen
)

// gateWait is how long an agent action waits for a takeover that holds the
// gate exclusive. That hold lasts one lock round trip.
const gateWait = 5 * time.Second

// Lease is the content of <name>.lease.
type Lease struct {
	Token    string    `json:"token"`
	Holder   string    `json:"holder"` // free text from the controller, e.g. "mirror"
	PID      int       `json:"pid"`
	PIDStart uint64    `json:"pid_start"`
	State    string    `json:"state"`
	Since    time.Time `json:"since"`
}

// LeaseInfo is a lease and whether the process that took it still runs.
type LeaseInfo struct {
	Lease
	HolderAlive bool `json:"holder_alive"`
}

func paused(name string, l *Lease) error {
	who := "the human"
	if l != nil && l.Holder != "" {
		who = l.Holder
	}
	return errf(CodeTakeover, "the human has the screen: observe with screenshot or snapshot and wait; do not retry the action",
		"screen %s is under human control (%s): agent actions are paused", name, who)
}

// ReadLease returns the lease of a screen, nil when it is not paused. A
// lease file that cannot be read still counts as a lease, with only its
// state known, so that a torn file never lets the agent in.
func ReadLease(name string) (*LeaseInfo, error) {
	data, err := os.ReadFile(registry.LeasePath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	info := &LeaseInfo{}
	if err != nil {
		info.State = LeaseHeld
		return info, nil
	}
	if json.Unmarshal(data, &info.Lease) != nil {
		info.Lease = Lease{State: LeaseHeld}
		return info, nil
	}
	info.HolderAlive = info.PID > 0 && session.PIDAlive(info.PID, info.PIDStart)
	return info, nil
}

func writeLease(path string, l *Lease) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	return registry.WriteAtomic(path, data, 0o600)
}

// Takeover pauses the agent on a screen and returns once no agent action is
// in flight. holder names the controller for the agent's error message.
// drain bounds the wait for the actions in flight: when it runs out the
// takeover is withdrawn and the screen is as before. A screen that is
// already paused is refused. The caller is the holder: its pid is recorded.
func Takeover(rec *registry.Screen, holder string, drain time.Duration) (*Lease, error) {
	if err := ValidateName(rec.Name); err != nil {
		return nil, err
	}
	if runtime.GOOS != "linux" || rec.Kind != "" || rec.Version < RecordVersion {
		return nil, errf(CodeUnsupportedKind, "only a Linux cage screen can be taken over", "takeover is unavailable on screen %s", rec.Name)
	}
	pid := os.Getpid()
	start, err := session.ProcStart(pid)
	if err != nil {
		return nil, err
	}
	var token [16]byte
	_, _ = rand.Read(token[:])
	l := &Lease{Token: hex.EncodeToString(token[:]), Holder: holder, PID: pid, PIDStart: start, State: LeaseDraining, Since: time.Now().UTC()}
	path := registry.LeasePath(rec.Name)
	err = withLeaseLock(func() error {
		current, err := registry.Load(rec.Name)
		if err != nil || current.CagePID != rec.CagePID || current.CagePIDStart != rec.CagePIDStart ||
			!current.CreatedAt.Equal(rec.CreatedAt) || current.State != "ready" || !Alive(current) {
			return errf(CodeDead, "", "screen %s has closed or changed", rec.Name)
		}
		if err := leaseErr(rec.Name); err != nil {
			return err
		}
		return writeLease(path, l)
	})
	if err != nil {
		return nil, err
	}

	// New actions see the marker. The exclusive gate drains those in flight.
	release, err := lock.File(registry.GatePath(rec.Name), drain)
	if err == nil {
		defer release()
		err = withLeaseLock(func() error {
			cur, _ := ReadLease(rec.Name)
			if cur == nil || cur.Token != l.Token {
				return errf(CodeTakeover, "", "the takeover of screen %s ended while it drained", rec.Name)
			}
			l.State = LeaseHeld
			return writeLease(path, l)
		})
	}
	if err != nil {
		if errors.Is(err, lock.ErrBusy) {
			err = errf(CodeTimeout, "retry when the agent is idle", "an agent action on screen %s did not finish within %s", rec.Name, drain)
		}
		cleanup := withLeaseLock(func() error {
			cur, _ := ReadLease(rec.Name)
			if cur != nil && cur.Token == l.Token {
				return os.Remove(path)
			}
			return nil
		})
		if cleanup != nil {
			err = errors.Join(err, cleanup)
		}
		return nil, err
	}
	return l, nil
}

func withLeaseLock(fn func() error) error {
	if _, err := registry.EnsureDir(); err != nil {
		return err
	}
	release, err := lock.File(filepath.Join(registry.Dir(), ".leases.lock"), gateWait)
	if err != nil {
		return err
	}
	defer release()
	return fn()
}

// deleteCageRecord serializes teardown with marker creation and promotion.
func deleteCageRecord(name string) error {
	return withLeaseLock(func() error { return registry.Delete(name) })
}

// Handback ends a live lease. The controller must stop sending input and
// release its virtual devices before calling this.
func Handback(name, token string) (bool, error) {
	return endLease(name, func(cur *LeaseInfo) error {
		if token == "" || token != cur.Token || cur.State != LeaseHeld || cur.PID != os.Getpid() || !cur.HolderAlive {
			return errf(CodeTakeover, "return control in the mirror that took it", "screen %s has a different controller", name)
		}
		return nil
	})
}

// Recover ends a lease whose controller has exited. A live controller can
// only hand back its own lease. A malformed marker requires screen teardown.
func Recover(name string) (bool, error) {
	return endLease(name, func(cur *LeaseInfo) error {
		if cur.PID <= 0 || cur.PIDStart == 0 || cur.Token == "" {
			return errf(CodeTakeover, "destroy the screen", "screen %s has an unreadable takeover marker", name)
		}
		start, err := session.ProcStart(cur.PID)
		if errors.Is(err, os.ErrNotExist) || (err == nil && start != cur.PIDStart) {
			return nil
		}
		if err != nil {
			return err
		}
		return errf(CodeTakeover, "return control in the mirror that took it", "screen %s still has a live controller", name)
	})
}

func endLease(name string, check func(*LeaseInfo) error) (bool, error) {
	if err := ValidateName(name); err != nil {
		return false, err
	}
	var ended bool
	err := withLeaseLock(func() error {
		cur, err := ReadLease(name)
		if err != nil || cur == nil {
			return err
		}
		if err := check(cur); err != nil {
			return err
		}
		if err := os.Remove(registry.LeasePath(name)); err != nil {
			return err
		}
		ended = true
		return nil
	})
	return ended, err
}

// Gate admits one agent action that changes the screen, or refuses it with
// human_control while the screen is paused. The caller holds the gate until
// it calls release, at the end of the action: a takeover waits for it.
// Actions that only look at the screen do not call Gate.
func Gate(name string) (release func(), err error) {
	if err := ValidateName(name); err != nil {
		return nil, err
	}
	if err := leaseErr(name); err != nil {
		return nil, err
	}
	// No screen, nothing to hold: the action reports that itself, and no
	// gate file is made for a screen that is gone.
	if _, err := os.Stat(registry.Path(name)); errors.Is(err, os.ErrNotExist) {
		return func() {}, nil
	}
	release, err = lock.FileShared(registry.GatePath(name), gateWait)
	if err != nil {
		if errors.Is(err, lock.ErrBusy) {
			return nil, errf(CodeTakeover, "the human is taking the screen: observe and wait", "screen %s is being taken over", name)
		}
		return nil, err
	}
	// The marker is written before the exclusive wait, so an action that got
	// the gate after it must see it.
	if err := leaseErr(name); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// leaseErr fails closed: a lease that cannot be statted pauses the screen.
func leaseErr(name string) error {
	if _, err := os.Stat(registry.LeasePath(name)); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	l, _ := ReadLease(name)
	return paused(name, l.leasePtr())
}

func (i *LeaseInfo) leasePtr() *Lease {
	if i == nil {
		return nil
	}
	return &i.Lease
}
