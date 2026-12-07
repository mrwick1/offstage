package checkpoint

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/hexadecimil/offstage/internal/session"
)

func TestStoreIsPrivateAndOwned(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	me := session.Identity{SessionID: "me", PID: 10}
	other := session.Identity{SessionID: "other", PID: 11}
	data, err := Encode(image.NewRGBA(image.Rect(0, 0, 6, 4)))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Save(Checkpoint{Run: "r", Name: "n", Source: SourceBare, Session: "x"}, data, me)
	if err != nil || c.Width != 6 || c.Height != 4 {
		t.Fatalf("%+v %v", c, err)
	}
	for path, want := range map[string]os.FileMode{Root(): 0o700, runDir("r"): 0o700, c.Path: 0o600, filepath.Join(runDir("r"), "owner.json"): 0o600} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, st, err)
		}
	}
	if _, err := Save(Checkpoint{Run: "r", Name: "m", Source: SourceBare}, data, other); err == nil {
		t.Error("another session saved into the run")
	}
	if _, _, err := Load("r", "n", other); err == nil {
		t.Error("another session loaded the run")
	}
	if _, err := Save(Checkpoint{Run: "r", Name: "m", Source: SourceBare}, []byte("not a png"), me); err == nil {
		t.Error("a non-PNG frame was stored")
	}
	if _, err := Save(Checkpoint{Run: "r", Name: "m", Source: "x"}, data, me); err == nil {
		t.Error("unknown source accepted")
	}
}

func TestConcurrentCapturesKeepFirstOwner(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	frame, err := Encode(image.NewRGBA(image.Rect(0, 0, 6, 4)))
	if err != nil {
		t.Fatal(err)
	}
	owners := []session.Identity{{SessionID: "a", PID: 10}, {SessionID: "b", PID: 11}}
	for i := 0; i < 32; i++ {
		run := fmt.Sprintf("run-%d", i)
		start := make(chan struct{})
		result := make(chan error, len(owners))
		for _, owner := range owners {
			go func() {
				<-start
				_, err := Save(Checkpoint{Run: run, Name: owner.SessionID, Source: SourceBare}, frame, owner)
				result <- err
			}()
		}
		close(start)
		passed := 0
		for range owners {
			if <-result == nil {
				passed++
			}
		}
		if passed != 1 {
			t.Fatalf("%s: %d sessions saved to a run, want 1", run, passed)
		}
	}
}

func TestLoadLimited(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	id := session.Identity{SessionID: "owner"}
	data, err := Encode(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Save(Checkpoint{Run: "before", Name: "home", Source: SourceBare}, data, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadLimited("before", "home", id, int64(len(data)-1)); err == nil {
		t.Fatal("oversized frame was accepted")
	}
	if _, got, err := LoadLimited("before", "home", id, int64(len(data))); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("frame at the limit: %v", err)
	}
}
