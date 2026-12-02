package cli

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/mcpserver"
	"github.com/hexadecimil/offstage/internal/report"
)

const replayUsage = `usage: offstage replay [--pace D] [--keep] <bundle.zip | bundle dir | trace.jsonl>
       offstage replay --bare-steps [--browser NAME] <bundle.zip | bundle dir | journal.jsonl>`

func runReplay(e *Env) int {
	fs := e.flags("replay")
	pace := fs.Duration("pace", 2*time.Second, "longest pause kept between two steps")
	keep := fs.Bool("keep", false, "keep the screens the replay created")
	bareSteps := fs.Bool("bare-steps", false, "print the Bare journal as a bare-drive step file")
	browser := fs.String("browser", "", "with --bare-steps: the Bare session name (default: the first in the journal)")
	if err := e.parse(fs); err != nil {
		return ExitUsage
	}
	if fs.NArg() != 1 {
		return e.errorf("%s", replayUsage)
	}
	if *bareSteps {
		return runBareSteps(e, fs.Arg(0), *browser)
	}
	trace, err := readTrace(fs.Arg(0))
	if err != nil {
		return e.errorf("%v", err)
	}
	steps, err := mcpserver.Replay(context.Background(), trace, mcpserver.ReplayOptions{Pace: *pace, Keep: *keep})
	for _, st := range steps {
		mark := "  "
		if !st.Same() {
			mark = "!="
		}
		got := st.Got
		if got == "" {
			got = "skipped"
		}
		line := fmt.Sprintf("%3d %s %-16s was %-12s got %s", st.N, mark, st.Tool, st.Was, got)
		if st.Note != "" {
			line += "  (" + st.Note + ")"
		}
		fmt.Fprintln(e.Stdout, line)
	}
	if err != nil {
		return e.errorf("%v", err)
	}
	if mcpserver.Reproduced(steps) {
		fmt.Fprintln(e.Stdout, "reproduced")
	} else {
		fmt.Fprintln(e.Stdout, "needs-repro: the last failure of the trace did not happen again")
	}
	return ExitOK
}

// readTrace reads trace.jsonl from a report bundle: a zip, a directory of
// the queue that holds bundle.zip, or an unpacked bundle. Any other file is
// read as the trace itself.
func readTrace(path string) ([]audit.Entry, error) {
	if zp := filepath.Join(path, "bundle.zip"); fileExists(zp) {
		path = zp
	}
	var data []byte
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, err
	case fi.IsDir():
		data, err = os.ReadFile(filepath.Join(path, "trace.jsonl"))
	case strings.HasSuffix(path, ".zip"):
		var zr *zip.ReadCloser
		if zr, err = zip.OpenReader(path); err != nil {
			return nil, err
		}
		defer zr.Close()
		var rc io.ReadCloser
		if rc, err = zr.Open("trace.jsonl"); err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err = io.ReadAll(rc)
	default:
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var out []audit.Entry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var en audit.Entry
		if err := json.Unmarshal(sc.Bytes(), &en); err != nil {
			return nil, fmt.Errorf("%s: line %d: %v", path, len(out)+1, err)
		}
		out = append(out, en)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: the trace is empty", path)
	}
	return out, sc.Err()
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// readJournal reads bare/journal.jsonl from a report bundle (zip, queue
// directory or unpacked bundle). Any other file is the journal itself.
func readJournal(path string) ([]report.JournalEntry, error) {
	if zp := filepath.Join(path, "bundle.zip"); fileExists(zp) {
		path = zp
	}
	var data []byte
	fi, err := os.Stat(path)
	switch {
	case err != nil:
		return nil, err
	case fi.IsDir():
		data, err = os.ReadFile(filepath.Join(path, "bare", "journal.jsonl"))
	case strings.HasSuffix(path, ".zip"):
		var zr *zip.ReadCloser
		if zr, err = zip.OpenReader(path); err != nil {
			return nil, err
		}
		defer zr.Close()
		var rc io.ReadCloser
		if rc, err = zr.Open("bare/journal.jsonl"); err != nil {
			return nil, err
		}
		defer rc.Close()
		data, err = io.ReadAll(rc)
	default:
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	var out []report.JournalEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var en report.JournalEntry
		if err := json.Unmarshal(sc.Bytes(), &en); err != nil {
			return nil, fmt.Errorf("%s: line %d: %v", path, len(out)+1, err)
		}
		out = append(out, en)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: the journal is empty", path)
	}
	return out, sc.Err()
}

func runBareSteps(e *Env, path, browser string) int {
	j, err := readJournal(path)
	if err != nil {
		return e.errorf("%v", err)
	}
	fmt.Fprint(e.Stdout, bareSteps(j, browser))
	return ExitOK
}

var maskedText = regexp.MustCompile(`"<\d+ chars>"`)

// bareSteps turns the journal of one Bare session into a bare-drive step file.
func bareSteps(j []report.JournalEntry, browser string) string {
	if browser == "" {
		browser = j[0].Browser
	}
	n := 0
	var body []string
	for _, en := range j {
		if en.Browser != browser {
			continue
		}
		text := func() string { n++; return `"${TEXT_` + strconv.Itoa(n) + `}"` }
		ref := strings.HasPrefix(en.Loc, "ref=")
		var line string
		switch {
		case en.Tool == "open" && en.URL != "":
			line = "open " + en.URL
		case en.Tool == "step" || en.Tool == "run_steps":
			line = maskedText.ReplaceAllStringFunc(en.Loc, func(string) string { return text() })
		case en.Tool == "eval":
			line = fmt.Sprintf("# eval (%d chars, sha256 %s) not replayable", en.CodeLen, en.CodeHash)
		case en.Tool != "act":
			line = "# " + strings.TrimSpace(en.Tool+" "+en.Op)
		case ref:
			line = fmt.Sprintf("# %s: find the element by its name (%s)", strings.Replace(en.Loc, "=", " ", 1), en.Op)
			if en.Op == "type" || en.Op == "fill" {
				n++
			}
		case en.Op == "goto" && en.URL != "":
			line = "goto " + en.URL
		case en.Op == "click" && en.Loc != "":
			line = "click " + en.Loc
		case (en.Op == "type" || en.Op == "fill") && en.Loc != "":
			line = "fill " + en.Loc + " " + text()
		case en.Op == "press" && en.Key != "":
			line = strings.TrimSpace("press " + en.Loc + " " + en.Key)
		case en.Op == "scroll" && en.DY != 0:
			target := en.Loc
			if target == "" {
				target = "page"
			}
			line = fmt.Sprintf("scroll %s %g", target, en.DY)
		case en.Op == "wait" && en.Loc != "":
			line = "wait " + en.Loc + " visible"
		default:
			line = "# act " + en.Op
		}
		body = append(body, line)
	}
	var b strings.Builder
	b.WriteString("# bare-drive steps from the offstage Bare journal\n")
	if n > 0 {
		var vars []string
		for i := 1; i <= n; i++ {
			vars = append(vars, "TEXT_"+strconv.Itoa(i))
		}
		b.WriteString("# set these variables (the journal keeps no typed text): " + strings.Join(vars, " ") + "\n")
	}
	for _, l := range body {
		b.WriteString(l + "\n")
	}
	return b.String()
}
