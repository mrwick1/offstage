package mcpserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/report"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type saveTestIn struct {
	Session   string `json:"session,omitempty" jsonschema:"the Bare session to save; default main"`
	Path      string `json:"path" jsonschema:"the .steps file to write, for example tests/login.steps"`
	From      int    `json:"from,omitempty" jsonschema:"the first journal line to keep, counted from 1 over the calls of this session and browser; default 1"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"true to replace an existing file"`
}

const saveTestDesc = "Save what you did in a Bare session as a bare-drive step file that browser_run_suite can run. It keeps successful calls and your expect lines, never typed text (fill lines use ${TEXT_N}); lines it cannot rebuild, such as a ref, are comments."

func (s *Server) registerSaveTest(srv *mcp.Server) {
	unlocked(srv, "browser_save_test", saveTestDesc, saveTest)
}

func saveTest(in saveTestIn) (*mcp.CallToolResult, error) {
	if !strings.HasSuffix(in.Path, ".steps") {
		return nil, fmt.Errorf("path must end in .steps")
	}
	if in.Session == "" {
		in.Session = "main"
	}
	id, _ := audit.Session()
	var kept []report.JournalEntry
	failed := 0
	for _, e := range report.SessionJournalEntries(id) {
		if e.Browser != in.Session {
			continue
		}
		if e.Status != "" && e.Status != "ok" {
			failed++
			continue
		}
		kept = append(kept, e)
	}
	if in.From > 1 {
		kept = kept[min(in.From-1, len(kept)):]
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("the journal has no successful call for session %q", in.Session)
	}
	steps := report.BareSteps(kept, in.Session)
	n, comments := 0, 0
	first := ""
	for _, l := range strings.Split(steps, "\n") {
		switch {
		case l == "" || strings.HasPrefix(l, "# bare-drive steps") || strings.HasPrefix(l, "# set these variables"):
		case strings.HasPrefix(l, "#"):
			comments++
		default:
			if n++; first == "" {
				first = l
			}
		}
	}
	if !strings.HasPrefix(first, "open ") {
		return nil, fmt.Errorf("a test starts with open: the first step is %q; save from a call that opens a page", first)
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if in.Overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	if err := os.MkdirAll(filepath.Dir(in.Path), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(in.Path, flags, 0o644)
	if os.IsExist(err) {
		return nil, fmt.Errorf("%s exists; pass overwrite: true to replace it", in.Path)
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.WriteString(steps); err != nil {
		return nil, err
	}
	msg := fmt.Sprintf("saved %s: %d steps", in.Path, n)
	if comments > 0 {
		msg += fmt.Sprintf(", %d comment lines to fix by hand", comments)
	}
	if failed > 0 {
		msg += fmt.Sprintf(", skipped %d failed call(s)", failed)
	}
	return plain(msg), nil
}
