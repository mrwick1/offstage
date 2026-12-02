package report

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hexadecimil/offstage/internal/audit"
	"github.com/hexadecimil/offstage/internal/redact"
)

// JournalEntry is one Bare browser call in the journal. It keeps locator
// names and the URL origin and path. It never keeps typed text, eval code,
// URL queries, cookies or secrets. Only lengths and a short hash remain.
type JournalEntry struct {
	Time       string  `json:"time"`
	Session    string  `json:"session,omitempty"`
	Client     string  `json:"client,omitempty"`
	Browser    string  `json:"browser,omitempty"`
	Tool       string  `json:"tool"`
	Op         string  `json:"op,omitempty"`
	Loc        string  `json:"loc,omitempty"`
	URL        string  `json:"url,omitempty"`
	TextLen    int     `json:"text_len,omitempty"`
	CodeLen    int     `json:"code_len,omitempty"`
	CodeHash   string  `json:"code_hash,omitempty"`
	Key        string  `json:"key,omitempty"`
	DY         float64 `json:"dy,omitempty"`
	Expect     string  `json:"expect,omitempty"`
	Status     string  `json:"status,omitempty"`
	PageStatus string  `json:"page_status,omitempty"`
	Failure    string  `json:"failure,omitempty"`
	Ms         int64   `json:"ms,omitempty"`
}

const sessionJournalMax = 500

// JournalPath is the Bare journal, beside the action log.
func JournalPath() string { return filepath.Join(filepath.Dir(audit.Path()), "bare-journal.jsonl") }

// CodeHash is the first 12 hex characters of the SHA-256 of code.
func CodeHash(code string) string {
	h := sha256.Sum256([]byte(code))
	return hex.EncodeToString(h[:])[:12]
}

// URLPath cuts a URL to origin and path. A text that is not a URL goes
// through redact.Text.
func URLPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return redact.Text(raw)
	}
	return u.Scheme + "://" + u.Host + u.Path
}

func cut(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") + "…"
	}
	return s
}

// LogJournal appends e to the journal. Text fields are redacted and cut.
func LogJournal(e JournalEntry) error {
	if e.Time == "" {
		e.Time = time.Now().UTC().Format(time.RFC3339Nano)
	}
	e.Loc = cut(redact.Text(e.Loc), 300)
	e.URL = cut(redact.Text(e.URL), 300)
	e.Expect = cut(redact.Text(e.Expect), 200)
	e.Failure = cut(redact.Text(e.Failure), 300)
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	p := JournalPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(p); err == nil && st.Size() >= blocksMax {
		_ = os.Rename(p, p+".1")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(line, '\n'))
	return err
}

// sessionJournal returns the last journal lines of one agent session.
func sessionJournal(path, id string) []byte {
	if id == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var e JournalEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Session == id {
			lines = append(lines, append([]byte(nil), sc.Bytes()...))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	lines = lines[max(0, len(lines)-sessionJournalMax):]
	return append(bytes.Join(lines, []byte("\n")), '\n')
}

// SessionJournalEntries returns the journal lines of one agent session, oldest first.
func SessionJournalEntries(id string) []JournalEntry {
	var out []JournalEntry
	for _, l := range bytes.Split(sessionJournal(JournalPath(), id), []byte("\n")) {
		var e JournalEntry
		if json.Unmarshal(l, &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

var quotedText = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// expectedValue is the value an expect or wait line compares: a typed value or a cookie value.
var expectedValue = regexp.MustCompile(`\bvalue([=~])"(?:[^"\\]|\\.)*"`)

// StepLine makes a step file line safe for the journal. The quoted text of
// type and fill becomes "<N chars>". A line that can hold a secret (cookie,
// save-state, expect js) keeps its first word only. The value that an expect
// or wait line compares becomes "<hidden>".
func StepLine(line string) string {
	line = strings.TrimSpace(line)
	f := strings.Fields(line)
	if len(f) == 0 {
		return ""
	}
	switch {
	case f[0] == "cookie" || f[0] == "save-state" || (len(f) > 1 && (f[0] == "expect" || f[0] == "wait") && f[1] == "js"):
		return f[0]
	case f[0] == "type" || f[0] == "fill":
		if i := quotedText.FindAllStringIndex(line, -1); len(i) > 0 {
			last := i[len(i)-1]
			n := len([]rune(line[last[0]+1 : last[1]-1]))
			return line[:last[0]] + `"<` + strconv.Itoa(n) + ` chars>"` + line[last[1]:]
		}
		return f[0]
	case f[0] == "expect" || f[0] == "wait":
		return expectedValue.ReplaceAllString(line, `value$1"<hidden>"`)
	}
	return line
}
