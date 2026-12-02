package mcpserver

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hexadecimil/offstage/internal/report"
)

// TestBareJournalKeepsNoTypedText runs the journal steps of the Bare handler
// (journalEntries, callBare, writeJournal) against the in-memory Bare.
func TestBareJournalKeepsNoTypedText(t *testing.T) {
	s := reportServer(t, &reportFakeBare{})
	run := func(tool string, args map[string]any) {
		t.Helper()
		j := journalEntries(tool, args)
		start := time.Now()
		res, err := s.callBare(context.Background(), tool, args, false)
		writeJournal(j, err, res, time.Since(start))
	}
	run("open", map[string]any{"session": "one", "url": "https://x.test/login?token=abc#frag"})
	run("act", map[string]any{"session": "one", "op": "fill", "loc": `label="Email"`, "text": "hunter2secret"})
	data, err := os.ReadFile(report.JournalPath())
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, bad := range []string{"hunter2secret", "token=abc", "frag"} {
		if strings.Contains(got, bad) {
			t.Errorf("journal has %q: %s", bad, got)
		}
	}
	for _, want := range []string{`"url":"https://x.test/login"`, `"op":"fill"`, `"text_len":13`, `"browser":"one"`, `"status":"ok"`} {
		if !strings.Contains(got, want) {
			t.Errorf("journal lacks %s: %s", want, got)
		}
	}
	t.Log(got)
}
