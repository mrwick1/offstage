package screen

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"time"

	"github.com/hexadecimil/offstage/internal/lock"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/session"
)

// The takeover lease pauses the agent on one screen while the human drives
// it. It is two files in the registry directory, so that it works across
// processes (the MCP server, the CLI and the human's controller):
//
//   - <name>.lease exists while the screen is paused. Its content says who
//     took it. Only Resume, or the removal of the screen, deletes it. A
//     controller that dies leaves it behind: the screen stays paused.
//   - <name>.gate is a flock. Every agent action that changes the screen
//     holds it shared for the whole action (Gate). Takeover holds it
//     exclusive for a moment, so it waits for the actions in flight.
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
	if rec.Kind != "" {
		return nil, errf(CodeUnsupportedKind, "only a cage screen can be taken over", "takeover does not work on %s screen %s", rec.Kind, rec.Name)
	}
	if !Alive(rec) {
		return nil, errf(CodeDead, "offstage destroy "+rec.Name, "screen %s is dead: its cage is gone", rec.Name)
	}
	if _, err := registry.EnsureDir(); err != nil {
		return nil, err
	}
	tok := make([]byte, 8)
	_, _ = rand.Read(tok)
	l := &Lease{Token: hex.EncodeToString(tok), Holder: holder, PID: os.Getpid(), State: LeaseDraining, Since: time.Now().UTC()}
	l.PIDStart, _ = session.ProcStart(l.PID)
	path := registry.LeasePath(rec.Name)
	// Writing a temporary file and linking it makes the marker appear whole
	// and fails if one exists: two takeovers never both win.
	tmp := path + "." + l.Token
	if err := writeLease(tmp, l); err != nil {
		return nil, err
	}
	err := os.Link(tmp, path)
	_ = os.Remove(tmp)
	if errors.Is(err, os.ErrExist) {
		cur, _ := ReadLease(rec.Name)
		return nil, errf(CodeTakeover, "resume the screen first", "screen %s is already under human control (%s)", rec.Name, leaseWho(cur))
	}
	if err != nil {
		return nil, err
	}
	withdraw := func() {
		if cur, _ := ReadLease(rec.Name); cur != nil && cur.Token == l.Token {
			_ = os.Remove(path)
		}
	}
	// New actions are refused from here on. Taking the gate exclusive waits
	// for the ones that started before the marker.
	release, err := lock.File(registry.GatePath(rec.Name), drain)
	if err != nil {
		withdraw()
		if errors.Is(err, lock.ErrBusy) {
			return nil, errf(CodeTimeout, "retry when the agent is idle", "an agent action on screen %s did not finish within %s", rec.Name, drain)
		}
		return nil, err
	}
	defer release()
	// A Resume or a removal of the screen during the drain withdraws the
	// marker: do not bring it back.
	if cur, _ := ReadLease(rec.Name); cur == nil || cur.Token != l.Token {
		return nil, errf(CodeTakeover, "", "the takeover of screen %s was withdrawn while it drained", rec.Name)
	}
	l.State = LeaseHeld
	if err := writeLease(path, l); err != nil {
		withdraw()
		return nil, err
	}
	return l, nil
}

func leaseWho(l *LeaseInfo) string {
	if l == nil || l.Holder == "" {
		return "unknown holder"
	}
	return l.Holder
}

// Resume lets the agent act on the screen again. It is the explicit local
// act that ends a takeover, also one whose controller died. It reports
// whether the screen was paused.
func Resume(name string) (bool, error) {
	if err := ValidateName(name); err != nil {
		return false, err
	}
	err := os.Remove(registry.LeasePath(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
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
