package cli

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"

	"github.com/hexadecimil/offstage/internal/report"
)

func TestReadTraceTakesZipQueueDirAndFile(t *testing.T) {
	dir := t.TempDir()
	line := `{"time":"2026-11-16T10:00:00Z","tool":"screen_create"}` + "\n"
	plain := filepath.Join(dir, "trace.jsonl")
	os.WriteFile(plain, []byte(line), 0o600)
	queue := filepath.Join(dir, "queued")
	os.Mkdir(queue, 0o700)
	f, _ := os.Create(filepath.Join(queue, "bundle.zip"))
	zw := zip.NewWriter(f)
	w, _ := zw.Create("trace.jsonl")
	w.Write([]byte(line))
	zw.Close()
	f.Close()
	for _, p := range []string{plain, dir, queue, filepath.Join(queue, "bundle.zip")} {
		tr, err := readTrace(p)
		if err != nil || len(tr) != 1 || tr[0].Tool != "screen_create" {
			t.Errorf("%s: %v, %v", p, tr, err)
		}
	}
	if _, err := readTrace(filepath.Join(dir, "missing")); err == nil {
		t.Error("a missing path gave no error")
	}
}

func TestReplayBareSteps(t *testing.T) {
	journal := `{"time":"t","browser":"main","tool":"open","url":"https://x.test/login"}
{"time":"t","browser":"other","tool":"open","url":"https://other.test/"}
{"time":"t","browser":"main","tool":"act","op":"fill","loc":"label=\"Email\"","text_len":5}
{"time":"t","browser":"main","tool":"act","op":"fill","loc":"label=\"Pass\"","text_len":9}
{"time":"t","browser":"main","tool":"act","op":"press","key":"Enter"}
{"time":"t","browser":"main","tool":"act","op":"click","loc":"ref=e7"}
{"time":"t","browser":"main","tool":"act","op":"scroll","dy":400}
{"time":"t","browser":"main","tool":"act","op":"scroll"}
{"time":"t","browser":"main","tool":"act","op":"wait","loc":"role=button name=\"Save\""}
{"time":"t","browser":"main","tool":"eval","code_len":15,"code_hash":"abc123abc123"}
{"time":"t","browser":"main","tool":"step","op":"fill","loc":"fill label=\"Name\" \"<4 chars>\""}
{"time":"t","browser":"main","tool":"snapshot"}
`
	dir := t.TempDir()
	p := filepath.Join(dir, "journal.jsonl")
	os.WriteFile(p, []byte(journal), 0o600)
	zp := filepath.Join(dir, "bundle.zip")
	f, _ := os.Create(zp)
	zw := zip.NewWriter(f)
	w, _ := zw.Create("bare/journal.jsonl")
	w.Write([]byte(journal))
	zw.Close()
	f.Close()
	want := `# bare-drive steps from the offstage Bare journal
# set these variables (the journal keeps no typed text): TEXT_1 TEXT_2 TEXT_3
open https://x.test/login
fill label="Email" "${TEXT_1}"
fill label="Pass" "${TEXT_2}"
press Enter
# ref e7: find the element by its name (click)
scroll page 400
# act scroll
wait role=button name="Save" visible
# eval (15 chars, sha256 abc123abc123) not replayable
fill label="Name" "${TEXT_3}"
# snapshot
`
	for _, in := range []string{p, zp} {
		j, err := readJournal(in)
		if err != nil {
			t.Fatal(err)
		}
		if got := report.BareSteps(j, ""); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", in, got, want)
		}
	}
}
