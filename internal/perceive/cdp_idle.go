package perceive

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/hexadecimil/offstage/internal/cdp"
)

// idleWatcher is a Source that can prove that a page has no work left after
// an input. Without one, or without a proof, settle waits settleFirstQuiet.
type idleWatcher interface {
	// WatchIdle starts to watch, and must run before the input of op. The
	// returned function ends the watch and reports whether the input has
	// arrived and left nothing pending. The caller must call it once. It is nil
	// when op cannot be judged.
	WatchIdle(ctx context.Context, op string) func(context.Context) bool
}

// idleTimeout bounds the start and the end of a trace.
const idleTimeout = time.Second

// inputEvents names the DOM event that shows that the page has handled op.
// The other ops have no event that every page dispatches.
var inputEvents = map[string]string{"click": "click", "double_click": "dblclick", "open": "keyup", "key": "keyup"}

// traceEvent is the part of a trace event that the verdict needs.
type traceEvent struct {
	Name string
	PID  int
	TID  int
	Args struct {
		Data struct {
			Type       string
			Frame      string
			ID         int // of a frame or idle callback
			TimerID    int
			TaskID     int
			Delay      float64
			Timeout    float64
			SingleShot bool
		}
	}
}

// tracer collects the events of one browser trace at a time.
type tracer struct {
	busy   chan struct{} // holds a value while a trace runs
	mu     sync.Mutex
	events []traceEvent
	done   chan struct{} // gets a value when Chrome has sent the whole trace
}

func newTracer() *tracer { return &tracer{busy: make(chan struct{}, 1), done: make(chan struct{}, 1)} }

// onEvent runs on the read loop of the connection: it must not block.
func (t *tracer) onEvent(e cdp.Event) {
	switch e.Method {
	case "Tracing.dataCollected":
		var d struct{ Value []json.RawMessage }
		if json.Unmarshal(e.Params, &d) != nil {
			return
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		for _, raw := range d.Value {
			var ev traceEvent
			// Args differ by event: one that does not decode still counts by its name.
			_ = json.Unmarshal(raw, &ev)
			t.events = append(t.events, ev)
		}
	case "Tracing.tracingComplete":
		select {
		case t.done <- struct{}{}:
		default:
		}
	}
}

// WatchIdle traces the browser. A trace shows what no other DevTools call
// tells: the timers that a handler has set. Chrome runs one trace at a time,
// so while another one runs there is no proof, and the act waits as before.
func (s *cdpSource) WatchIdle(ctx context.Context, op string) func(context.Context) bool {
	input := inputEvents[op]
	if s.trace == nil || input == "" {
		return nil
	}
	started := make(chan bool, 1)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, idleTimeout)
		defer cancel()
		select {
		case s.trace.busy <- struct{}{}: // the watch before this one has ended
		case <-ctx.Done():
			started <- false
			return
		}
		// The input does not wait for the start. A trace that starts too late
		// lacks the input event, and then proves nothing.
		err := s.call(ctx, "", "Tracing.start", map[string]any{"transferMode": "ReportEvents", "traceConfig": map[string]any{
			"includedCategories": []string{"devtools.timeline", "navigation"}, "excludedCategories": []string{"*"}}}, nil)
		if err != nil {
			<-s.trace.busy
		}
		started <- err == nil
	}()
	return func(ctx context.Context) bool {
		ctx, cancel := context.WithTimeout(ctx, idleTimeout)
		defer cancel()
		select {
		case ok := <-started:
			if !ok {
				return false
			}
		case <-ctx.Done():
			return false
		}
		if s.call(ctx, "", "Tracing.end", nil, nil) != nil {
			return false
		}
		select {
		case <-s.trace.done:
		case <-ctx.Done():
			return false
		}
		s.trace.mu.Lock()
		defer s.trace.mu.Unlock()
		events := s.trace.events
		s.trace.events = nil
		// Only a trace that has ended in full frees the tracer: after a lost end,
		// the late events could pass for those of the next trace.
		<-s.trace.busy
		return idleAfter(events, input)
	}
}

// idleAfter reports whether the trace holds the input event and no work that
// can still change the page within settleFirstQuiet. Any request, navigation,
// WebSocket or worker message, or animation counts as pending, also a
// finished one. So does an animation loop: its next frame can change the page.
// Not visible in a trace, so not seen here: a pending IndexedDB,
// BroadcastChannel or WebCrypto call, or an AbortSignal.timeout.
func idleAfter(events []traceEvent, input string) bool {
	// The end of a callback that was requested before the trace must not hide a
	// new one, so each is known by its id and not only counted.
	type callback struct {
		kind         string
		pid, tid, id int
		frame        string
	}
	seen := false
	open := map[callback]bool{} // requested and not yet run
	longest := float64(settleFirstQuiet.Milliseconds())
	for _, e := range events {
		d := e.Args.Data
		key := func(kind string, id int) callback { return callback{kind, e.PID, e.TID, id, d.Frame} }
		switch e.Name {
		case "EventDispatch":
			seen = seen || d.Type == input
		case "ResourceSendRequest", "WebSocketCreate", "WebSocketSend", "SchedulePostMessage", "Animation",
			"FrameStartedLoading", "BeginNavigation", "NavigationRequest":
			return false
		case "TimerInstall":
			if !d.SingleShot || d.Timeout <= longest {
				open[key("timer", d.TimerID)] = true
			}
		case "TimerFire", "TimerRemove":
			delete(open, key("timer", d.TimerID))
		case "SchedulePostTaskCallback":
			if d.Delay <= longest {
				open[key("task", d.TaskID)] = true
			}
		case "RunPostTaskCallback", "AbortPostTaskCallback":
			delete(open, key("task", d.TaskID))
		case "RequestAnimationFrame":
			open[key("frame", d.ID)] = true
		case "FireAnimationFrame", "CancelAnimationFrame":
			delete(open, key("frame", d.ID))
		case "RequestIdleCallback":
			open[key("idle", d.ID)] = true
		case "FireIdleCallback", "CancelIdleCallback":
			delete(open, key("idle", d.ID))
		}
	}
	return seen && len(open) == 0
}
