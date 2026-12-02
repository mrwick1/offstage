package report

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	maskedText = regexp.MustCompile(`"<\d+ chars>"`)
	// expectSplit cuts the joined expect lines of one journal entry.
	expectSplit = regexp.MustCompile(`; (expect|wait)( |$)`)
	// hiddenWord is the first word that StepLine leaves alone on a line whose arguments it hid.
	hiddenWord = map[string]bool{"cookie": true, "save-state": true, "expect": true, "wait": true}
)

// BareSteps turns the journal of one Bare session into a bare-drive step file.
// A line the journal cannot rebuild becomes a comment: a ref, eval code, a
// hidden value or a line cut short. An expect line of an act call follows
// its action, as a comment when the action is one.
func BareSteps(j []JournalEntry, browser string) string {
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
			if f := strings.Fields(line); len(f) == 1 && hiddenWord[f[0]] || strings.Contains(line, `"<hidden>"`) {
				line = "# " + line + " (hidden by the journal)"
			}
		case en.Tool == "eval":
			line = fmt.Sprintf("# eval (%d chars, sha256 %s) not replayable", en.CodeLen, en.CodeHash)
		case en.Tool != "act":
			line = "# " + strings.TrimSpace(en.Tool+" "+en.Op)
		case ref:
			line = fmt.Sprintf("# %s: find the element by its name (%s)", strings.Replace(en.Loc, "=", " ", 1), en.Op)
		case en.Op == "goto" && en.URL != "":
			line = "goto " + en.URL
		case en.Op == "click" && en.Loc != "":
			line = "click " + en.Loc
		case (en.Op == "type" || en.Op == "fill") && en.Loc != "":
			line = "fill " + en.Loc + " " + text()
		case en.Op == "press" && en.Key != "":
			line = "press " + en.Key
			if en.Loc != "" {
				line = "press " + en.Loc + " " + en.Key
			}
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
		if en.Tool == "act" && en.Expect != "" {
			for _, x := range strings.Split(expectSplit.ReplaceAllString(en.Expect, "\n$1$2"), "\n") {
				if strings.HasPrefix(line, "#") || strings.HasSuffix(x, "…") || strings.Contains(x, `"<hidden>"`) || len(strings.Fields(x)) < 2 {
					x = "# " + x
				}
				body = append(body, x)
			}
		}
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
