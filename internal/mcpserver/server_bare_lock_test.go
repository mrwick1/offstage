package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/config"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// lockFakeBare is a stand-in Bare whose act and snapshot tools sleep delay_ms
// and log "start NAME" and "end NAME" in the order the server sees them.
type lockFakeBare struct {
	mu  sync.Mutex
	log []string
}

func (f *lockFakeBare) note(s string) {
	f.mu.Lock()
	f.log = append(f.log, s)
	f.mu.Unlock()
}

func (f *lockFakeBare) events() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}

func lockServer(t *testing.T) (*Server, *lockFakeBare) {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	f := &lockFakeBare{}
	fb := mcp.NewServer(&mcp.Implementation{Name: "fake-bare"}, nil)
	for _, name := range []string{"act", "snapshot"} {
		fb.AddTool(&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var args struct {
				Session string `json:"session"`
				Label   string `json:"label"`
				DelayMs int    `json:"delay_ms"`
			}
			_ = json.Unmarshal(req.Params.Arguments, &args)
			id := args.Session + "/" + args.Label
			f.note("start " + id)
			time.Sleep(time.Duration(args.DelayMs) * time.Millisecond)
			f.note("end " + id)
			return plain("ok " + id), nil
		})
	}
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := fb.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "c"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	s := newServer(config.Default())
	quiet(s)
	s.bare = map[string]*mcp.ClientSession{"": cs}
	return s, f
}

func (s *Server) lockCall(tool, session, label string, delayMs int) (*mcp.CallToolResult, error) {
	return s.callBare(context.Background(), tool, map[string]any{"session": session, "label": label, "delay_ms": delayMs}, false)
}

func TestBareSessionsDoNotWaitOnEachOther(t *testing.T) {
	s, _ := lockServer(t)
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		close(started)
		if res, err := s.lockCall("act", "a", "slow", 500); err != nil || res.IsError {
			t.Errorf("session a: %v %v", res, err)
		}
	}()
	<-started
	time.Sleep(50 * time.Millisecond) // a is inside its Bare call
	begin := time.Now()
	if res, err := s.lockCall("snapshot", "b", "fast", 0); err != nil || res.IsError {
		t.Fatalf("session b: %v %v", res, err)
	}
	if d := time.Since(begin); d > 50*time.Millisecond {
		t.Fatalf("session b waited %v behind session a", d)
	}
	<-done
}

func TestBareSameSessionRunsInOrder(t *testing.T) {
	s, f := lockServer(t)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = s.lockCall("act", "a", "first", 200)
	}()
	time.Sleep(50 * time.Millisecond)
	if _, err := s.lockCall("snapshot", "a", "second", 0); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	got := strings.Join(f.events(), ",")
	want := "start a/first,end a/first,start a/second,end a/second"
	if got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
}

func TestBareCloseWaitsForInFlightCall(t *testing.T) {
	s, _ := lockServer(t)
	type out struct {
		res *mcp.CallToolResult
		err error
	}
	got := make(chan out, 1)
	go func() {
		res, err := s.lockCall("act", "a", "busy", 300)
		got <- out{res, err}
	}()
	time.Sleep(50 * time.Millisecond)
	begin := time.Now()
	s.closeBare()
	if d := time.Since(begin); d < 150*time.Millisecond {
		t.Fatalf("close did not wait for the call: %v", d)
	}
	if o := <-got; o.err != nil || o.res.IsError {
		t.Fatalf("in-flight call failed: %v %v", o.res, o.err)
	}
	if _, err := s.lockCall("snapshot", "a", "late", 0); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("a call after close = %v, want a clean unavailable error", err)
	}
}

// A call that picked its client before the close, then queued behind another
// call on the same session, must fail cleanly instead of using the closed client.
func TestBareQueuedCallFailsCleanlyAfterClose(t *testing.T) {
	s, _ := lockServer(t)
	go func() { _, _ = s.lockCall("act", "a", "busy", 300) }()
	time.Sleep(50 * time.Millisecond)
	errc := make(chan error, 1)
	go func() {
		_, err := s.lockCall("snapshot", "a", "queued", 0)
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	s.closeBare()
	if err := <-errc; err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("queued call after close = %v, want a closed error", err)
	}
}
