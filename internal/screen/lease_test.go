//go:build linux

package screen

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/hexadecimil/offstage/internal/registry"
	"github.com/hexadecimil/offstage/internal/session"
)

// leaseRuntime points the registry at a temporary directory and saves a
// fake cage screen whose cage is this process, so that Alive holds.
func leaseRuntime(t *testing.T, name string) *registry.Screen {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	return saveFake(t, name)
}

func saveFake(t *testing.T, name string) *registry.Screen {
	t.Helper()
	rec := &registry.Screen{Name: name, Version: RecordVersion, State: "ready", CagePID: os.Getpid(), Owner: session.Current().Owner()}
	rec.CagePIDStart, _ = session.ProcStart(rec.CagePID)
	if err := registry.Save(rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func wantCode(t *testing.T, err error, code Code) {
	t.Helper()
	var se *Error
	if !errors.As(err, &se) || se.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

// A takeover waits for the action in flight, and an action that starts
// during the drain is refused rather than let in.
func TestTakeoverDrainsInFlightAction(t *testing.T) {
	rec := leaseRuntime(t, "hc-drain")
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var l *Lease
	var terr error
	var took time.Time
	returned := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		l, terr = Takeover(rec, "test", 5*time.Second)
		took = time.Now()
		close(returned)
	}()
	deadline := time.Now().Add(2 * time.Second)
	for info, _ := ReadLease(rec.Name); info == nil; info, _ = ReadLease(rec.Name) {
		if time.Now().After(deadline) {
			t.Fatal("takeover wrote no marker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := Gate(rec.Name); err == nil {
		t.Fatal("an action started during the drain")
	} else {
		wantCode(t, err, CodeTakeover)
	}
	select {
	case <-returned:
		t.Fatal("takeover returned while an action was in flight")
	case <-time.After(150 * time.Millisecond):
	}
	released := time.Now()
	release()
	wg.Wait()
	if terr != nil {
		t.Fatal(terr)
	}
	if took.Before(released) {
		t.Fatal("takeover finished before the action did")
	}
	if l.State != LeaseHeld {
		t.Errorf("state = %s, want held", l.State)
	}
	if info, _ := ReadLease(rec.Name); info == nil || info.State != LeaseHeld || !info.HolderAlive || info.PID != os.Getpid() {
		t.Errorf("lease on disk = %+v", info)
	}
}

// An action that never ends withdraws the takeover: the screen is as it was.
func TestTakeoverDrainTimeoutWithdraws(t *testing.T) {
	rec := leaseRuntime(t, "hc-timeout")
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Takeover(rec, "test", 200*time.Millisecond)
	wantCode(t, err, CodeTimeout)
	if info, _ := ReadLease(rec.Name); info != nil {
		t.Fatalf("lease left after a failed drain: %+v", info)
	}
	release()
	r2, err := Gate(rec.Name)
	if err != nil {
		t.Fatalf("screen stayed paused after a failed takeover: %v", err)
	}
	r2()
}

func TestPausedScreenRequiresCurrentHandbackToken(t *testing.T) {
	rec := leaseRuntime(t, "hc-pause")
	lease, err := Takeover(rec, "mirror", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = Gate(rec.Name)
	wantCode(t, err, CodeTakeover)
	if !strings.Contains(err.Error(), "mirror") {
		t.Errorf("error does not name the holder: %v", err)
	}
	_, err = Takeover(rec, "other", time.Second)
	wantCode(t, err, CodeTakeover)
	if info, _ := ReadLease(rec.Name); info.Holder != "mirror" {
		t.Errorf("a refused takeover changed the lease: %+v", info)
	}
	if ok, err := Handback(rec.Name, "wrong-token"); ok || err == nil {
		t.Fatalf("handback with the wrong token = %v, %v", ok, err)
	}
	if ok, err := Handback(rec.Name, lease.Token); !ok || err != nil {
		t.Fatalf("resume = %v, %v", ok, err)
	}
	if ok, err := Handback(rec.Name, lease.Token); ok || err != nil {
		t.Fatalf("second resume = %v, %v", ok, err)
	}
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatal(err)
	}
	release()
	next, err := Takeover(rec, "mirror", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := Handback(rec.Name, lease.Token); ok || err == nil {
		t.Fatalf("a previous token ended the new takeover: %v, %v", ok, err)
	}
	if ok, err := Handback(rec.Name, next.Token); !ok || err != nil {
		t.Fatalf("handback of the new lease = %v, %v", ok, err)
	}
}

// Recovery must never remove the marker of the live controller.
func TestRecoveryRefusesLiveControllerDuringDrain(t *testing.T) {
	rec := leaseRuntime(t, "hc-resume")
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := Takeover(rec, "test", 2*time.Second); done <- err }()
	deadline := time.Now().Add(time.Second)
	for info, _ := ReadLease(rec.Name); info == nil; info, _ = ReadLease(rec.Name) {
		if time.Now().After(deadline) {
			release()
			t.Fatal("takeover wrote no marker")
		}
		time.Sleep(10 * time.Millisecond)
	}
	ok, err := Recover(rec.Name)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if ok || err == nil {
		t.Fatalf("recovery during live drain = %v, %v", ok, err)
	}
}

func TestTakeoverRefusesOtherKinds(t *testing.T) {
	rec := leaseRuntime(t, "hc-kind")
	rec.Kind = KindHeadless
	_, err := Takeover(rec, "test", time.Second)
	wantCode(t, err, CodeUnsupportedKind)
	rec.Kind = ""
	rec.CagePID = 0
	_, err = Takeover(rec, "test", time.Second)
	wantCode(t, err, CodeDead)
}

func TestLeaseNamesAreValidated(t *testing.T) {
	leaseRuntime(t, "hc-names")
	for _, n := range []string{"../x", "a/b", ""} {
		if _, err := Gate(n); err == nil {
			t.Errorf("Gate(%q) passed", n)
		}
		if _, err := Recover(n); err == nil {
			t.Errorf("Recover(%q) passed", n)
		}
	}
}

// Teardown is never gated: the removal of a paused screen takes the lease
// and the gate with it, so a screen of the same name starts free.
func TestDestroyPausedScreen(t *testing.T) {
	rec := leaseRuntime(t, "hc-teardown")
	rec.CagePID = 0 // Destroy must not signal this test process
	if err := registry.Save(rec); err != nil {
		t.Fatal(err)
	}
	rel, err := Gate(rec.Name)
	if err != nil {
		t.Fatal(err)
	}
	rel()
	rec = saveFake(t, rec.Name)
	if _, err := Takeover(rec, "test", time.Second); err != nil {
		t.Fatal(err)
	}
	rec.CagePID = 0 // Do not signal the test process.
	cfg := config.Default()
	cfg.Notify = false
	if err := Destroy(&Ctx{Cfg: cfg}, rec); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{registry.Path(rec.Name), registry.LeasePath(rec.Name), registry.GatePath(rec.Name)} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s survived the destroy: %v", p, err)
		}
	}
	saveFake(t, rec.Name)
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatalf("new screen of the same name starts paused: %v", err)
	}
	release()
}

// The helper process of the cross-process tests. TestMain-free: the tests
// run the test binary again with OFFSTAGE_LEASE_HELPER set.
func TestLeaseHelperProcess(t *testing.T) {
	role := os.Getenv("OFFSTAGE_LEASE_HELPER")
	if role == "" {
		t.Skip("helper only")
	}
	name := os.Getenv("OFFSTAGE_LEASE_SCREEN")
	switch role {
	case "action": // holds the gate until stdin closes
		release, err := Gate(name)
		if err != nil {
			os.Stdout.WriteString("error " + err.Error() + "\n")
			os.Exit(2)
		}
		os.Stdout.WriteString("ready\n")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		release()
	case "controller": // takes the screen and dies without resuming
		rec, err := registry.Load(name)
		if err != nil {
			os.Stdout.WriteString("error " + err.Error() + "\n")
			os.Exit(2)
		}
		if _, err := Takeover(rec, "dying controller", time.Second); err != nil {
			os.Stdout.WriteString("error " + err.Error() + "\n")
			os.Exit(2)
		}
		os.Stdout.WriteString("ready\n")
	}
	os.Exit(0)
}

func helper(t *testing.T, role, name string) (*exec.Cmd, *bufio.Reader, interface{ Close() error }) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLeaseHelperProcess$")
	cmd.Env = append(os.Environ(), "OFFSTAGE_LEASE_HELPER="+role, "OFFSTAGE_LEASE_SCREEN="+name)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	r := bufio.NewReader(out)
	line, _ := r.ReadString('\n')
	if strings.TrimSpace(line) != "ready" {
		t.Fatalf("%s helper: %q", role, line)
	}
	return cmd, r, in
}

// An action in another process holds the takeover back, as one in this
// process does.
func TestTakeoverWaitsForActionInAnotherProcess(t *testing.T) {
	rec := leaseRuntime(t, "hc-xproc")
	_, _, stdin := helper(t, "action", rec.Name)
	_, err := Takeover(rec, "test", 300*time.Millisecond)
	wantCode(t, err, CodeTimeout)
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatalf("withdrawn takeover left the screen paused: %v", err)
	}
	release()
	stdin.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		_, err = Takeover(rec, "test", time.Second)
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// The controller dies holding the lease: the screen stays paused, the
// lease says its holder is gone, and only Resume or the destroy frees it.
func TestDeadControllerLeavesScreenPaused(t *testing.T) {
	rec := leaseRuntime(t, "hc-stale")
	cmd, _, stdin := helper(t, "controller", rec.Name)
	_ = stdin.Close()
	_ = cmd.Wait()
	info, err := ReadLease(rec.Name)
	if err != nil || info == nil {
		t.Fatalf("no lease after the controller exited: %v, %v", info, err)
	}
	if info.HolderAlive || info.State != LeaseHeld || info.PID != cmd.Process.Pid {
		t.Fatalf("lease = %+v, want held by dead pid %d", info, cmd.Process.Pid)
	}
	_, err = Gate(rec.Name)
	wantCode(t, err, CodeTakeover)
	_, err = Takeover(rec, "new controller", time.Second)
	wantCode(t, err, CodeTakeover) // not silently taken over from a dead holder
	if ok, err := Recover(rec.Name); !ok || err != nil {
		t.Fatalf("resume = %v, %v", ok, err)
	}
	release, err := Gate(rec.Name)
	if err != nil {
		t.Fatal(err)
	}
	release()
}

// An action on a screen that does not exist passes the gate, so that it
// reports the missing screen, and leaves no gate file behind.
func TestGateOfMissingScreenMakesNoFile(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	release, err := Gate("hc-nope")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := os.Stat(registry.GatePath("hc-nope")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("gate file made for a missing screen: %v", err)
	}
}
