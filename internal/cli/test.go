package cli

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hexadecimil/offstage/internal/bare"
	"github.com/hexadecimil/offstage/internal/reviewhtml"
	"github.com/hexadecimil/offstage/internal/session"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Exit codes of `offstage test`. They differ from the table in cli.go so that
// CI can tell a failed test (1) from a run that did not happen (2).
const (
	testExitFailed = 1
	testExitSetup  = 2
)

const testUsage = "usage: offstage test DIR [--workers N] [--filter TEXT] [--junit FILE] [--html FILE] [--before-checkpoint RUN/NAME] [--after-checkpoint RUN/NAME] [--var NAME=VALUE]... [--secrets FILE]"

// callRunSuite runs the Bare run_suite tool and returns its text and whether
// Bare flagged an error. Tests replace it.
var callRunSuite = func(ctx context.Context, args map[string]any) (string, bool, error) {
	b, err := bare.Start(ctx, "")
	if err != nil {
		return "", false, err
	}
	defer b.Close()
	res, err := b.CallTool(ctx, &mcp.CallToolParams{Name: "run_suite", Arguments: args})
	if err != nil {
		return "", false, err
	}
	var text []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			text = append(text, t.Text)
		}
	}
	return strings.Join(text, "\n"), res.IsError, nil
}

func runTest(e *Env) (code int) {
	fs := e.flags("test")
	workers := fs.String("workers", "", "worker processes: a number or auto (default auto)")
	filter := fs.String("filter", "", "run only the tests whose name holds this text")
	junit := fs.String("junit", "", "write a JUnit XML report to this file")
	html := fs.String("html", "", "write a private offline review to a new .html file")
	before := fs.String("before-checkpoint", "", "include the owned before checkpoint RUN/NAME in the review")
	after := fs.String("after-checkpoint", "", "include the owned after checkpoint RUN/NAME in the review")
	secrets := fs.String("secrets", "", "file of NAME=value lines: secret values for ${NAME} in the steps")
	var rawVars []string
	fs.Func("var", "NAME=VALUE for ${NAME} in the steps; repeatable", func(v string) error { rawVars = append(rawVars, v); return nil })
	if err := e.parse(fs); err != nil {
		return testExitSetup
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(e.Stderr, "offstage: "+testUsage)
		return testExitSetup
	}
	if *html == "" && (*before != "" || *after != "") {
		fmt.Fprintln(e.Stderr, "offstage: checkpoint selection needs --html")
		return testExitSetup
	}
	if *html != "" && *junit != "" {
		htmlPath, htmlErr := filepath.Abs(*html)
		junitPath, junitErr := filepath.Abs(*junit)
		if htmlErr == nil && junitErr == nil && htmlPath == junitPath {
			fmt.Fprintln(e.Stderr, "offstage: --html and --junit need different files")
			return testExitSetup
		}
	}
	dir, err := filepath.Abs(fs.Arg(0))
	if err != nil {
		fmt.Fprintf(e.Stderr, "offstage: %v\n", err)
		return testExitSetup
	}
	args := map[string]any{"dir": dir}
	if *workers != "" {
		if n, err := strconv.Atoi(*workers); err == nil && n > 0 {
			args["workers"] = n
		} else if *workers == "auto" {
			args["workers"] = "auto"
		} else {
			fmt.Fprintf(e.Stderr, "offstage: --workers takes a positive number or auto, not %q\n", *workers)
			return testExitSetup
		}
	}
	if *filter != "" {
		args["filter"] = *filter
	}
	if len(rawVars) > 0 {
		vars := map[string]string{}
		for _, v := range rawVars {
			name, val, ok := strings.Cut(v, "=")
			if !ok || name == "" { // the text may hold a secret: do not print it
				fmt.Fprintln(e.Stderr, "offstage: --var takes NAME=VALUE")
				return testExitSetup
			}
			vars[name] = val
		}
		args["vars"] = vars
	}
	if *secrets != "" {
		path, err := filepath.Abs(*secrets)
		if err != nil {
			fmt.Fprintf(e.Stderr, "offstage: %v\n", err)
			return testExitSetup
		}
		args["secrets_file"] = path
	}
	tests, err := suiteTests(dir, *filter)
	if err != nil {
		fmt.Fprintf(e.Stderr, "offstage: %v\n", err)
		return testExitSetup
	}
	var sum *suiteSummary
	reviewReason := "Bare did not return a suite result."
	setupFailed := false
	if *html != "" {
		defer func() {
			run := suiteReview(filepath.Base(dir), sum, reviewReason, setupFailed)
			selection := reviewhtml.Selection{Before: *before, After: *after}
			if err := reviewhtml.Write(*html, run, selection, session.Current()); err != nil {
				fmt.Fprintf(e.Stderr, "offstage: HTML review: %v\n", err)
				if code == ExitOK {
					code = testExitSetup
				}
			}
		}()
	}
	text, isErr, err := callRunSuite(context.Background(), args)
	if err != nil {
		fmt.Fprintf(e.Stderr, "offstage: %v\n", err)
		return testExitSetup
	}
	fmt.Fprintln(e.Stdout, strings.TrimRight(text, "\n"))
	if isErr {
		return testExitSetup
	}
	sum, err = parseSuiteSummary(text, tests)
	if err != nil {
		reviewReason = "Bare returned an incomplete suite summary."
		if at := summarySetup.FindStringSubmatch(text); at != nil {
			setupFailed = true
			line, _ := strconv.Atoi(at[1])
			reviewReason = "Suite setup failed."
			if line > 0 {
				reviewReason = fmt.Sprintf("Suite setup failed at line %d.", line)
			}
		}
		fmt.Fprintf(e.Stderr, "offstage: %v\n", err)
		return testExitSetup
	}
	reviewReason = ""
	if *junit != "" {
		if err := writeJUnit(*junit, filepath.Base(dir), sum); err != nil {
			fmt.Fprintf(e.Stderr, "offstage: %v\n", err)
			return testExitSetup
		}
	}
	if sum.OK {
		return ExitOK
	}
	return testExitFailed
}

// suiteTests lists the tests of a suite folder as Bare does: each NAME.steps
// of the folder itself except setup.steps, kept when NAME holds the filter.
func suiteTests(dir, filter string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.steps"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".steps")
		if name != "setup" && strings.Contains(name, filter) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// suiteFailure is one FAIL line of the run_suite summary.
type suiteFailure struct {
	Test, Where, Message string
}

// suiteSummary is the run_suite summary: the per-test results and the wall time.
type suiteSummary struct {
	OK       bool
	Tests    []string
	Failures []suiteFailure
	Ms       int64
}

var (
	summaryHead  = regexp.MustCompile(`^(ok|FAILED) (\d+)/(\d+) passed, \d+ workers, (\d+) ms`)
	summaryAt    = regexp.MustCompile(`^step line (\d+), (.*)$`)
	summarySetup = regexp.MustCompile(`(?m)^setup FAILED at line (\d+) `)
	summaryFail  = regexp.MustCompile(`^FAIL (.+?) \((step line \d+, [^)]*)\): (.*)$`)
)

// parseSuiteSummary reads the text of run_suite. Bare lists only the failed
// tests, so the passed ones are the tests of the folder that no FAIL line
// names. The counts of the first line must agree with that list, else the
// summary cannot be mapped to the tests.
func parseSuiteSummary(text string, tests []string) (*suiteSummary, error) {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	m := summaryHead.FindStringSubmatch(lines[0])
	if m == nil {
		return nil, fmt.Errorf("unexpected run_suite summary: %q", lines[0])
	}
	passed, _ := strconv.Atoi(m[2])
	total, _ := strconv.Atoi(m[3])
	ms, _ := strconv.ParseInt(m[4], 10, 64)
	sum := &suiteSummary{OK: m[1] == "ok", Tests: tests, Ms: ms}
	var cur *suiteFailure
	for _, l := range lines[1:] {
		switch f := summaryFail.FindStringSubmatch(l); {
		case f != nil:
			sum.Failures = append(sum.Failures, suiteFailure{f[1], f[2], f[3]})
			cur = &sum.Failures[len(sum.Failures)-1]
		case strings.HasPrefix(l, "peak RSS") || strings.HasPrefix(l, "out: "):
			cur = nil
		case cur != nil:
			cur.Message += "\n" + l
		}
	}
	known := map[string]bool{}
	for _, t := range tests {
		known[t] = true
	}
	for _, f := range sum.Failures {
		if !known[f.Test] {
			return sum, fmt.Errorf("run_suite reports a failure of %q, which is not a test of the folder or appears more than once", f.Test)
		}
		delete(known, f.Test)
	}
	if total != len(tests) || total-passed != len(sum.Failures) || sum.OK != (len(sum.Failures) == 0) {
		return sum, fmt.Errorf("run_suite summary (%d/%d passed, %d failures) does not match the %d tests of the folder", passed, total, len(sum.Failures), len(tests))
	}
	return sum, nil
}

// Bare summarizes whole tests and names the failed step. Its free-text
// diagnostics can include locators, page contents, and command arguments.
func suiteReview(title string, sum *suiteSummary, reason string, setupFailed bool) reviewhtml.Run {
	run := reviewhtml.Run{Title: title, Item: "Browser tests", Status: reviewhtml.Incomplete, Reason: reason}
	if sum == nil {
		return run
	}
	if reason == "" {
		run.Status = reviewhtml.Failed
		if sum.OK {
			run.Status = reviewhtml.Passed
		}
	}
	failed := map[string]suiteFailure{}
	for _, f := range sum.Failures {
		failed[f.Test] = f
	}
	for _, name := range sum.Tests {
		r := reviewhtml.Row{Name: name, Status: reviewhtml.Unknown}
		if f, ok := failed[name]; ok {
			r.Status = reviewhtml.Failed
			r.Reason = suiteReason("")
			if at := summaryAt.FindStringSubmatch(f.Where); at != nil {
				r.Line, _ = strconv.Atoi(at[1])
				r.Reason = suiteReason(at[2])
			}
		} else if setupFailed {
			r.Status = reviewhtml.NotRun
		} else if reason == "" {
			r.Status = reviewhtml.Passed
		}
		run.Rows = append(run.Rows, r)
	}
	return run
}

func suiteReason(kind string) string {
	switch kind {
	case "not_found":
		return "Element not found"
	case "duplicate":
		return "Multiple elements matched"
	case "expect":
		return "Expectation not met"
	case "steps":
		return "Invalid steps file"
	case "hidden", "covered", "disabled", "not_editable":
		return "Element unavailable for the action"
	case "stale_ref", "detached", "frame":
		return "Element or frame no longer available"
	case "worker":
		return "Worker stopped or timed out"
	case "page":
		return "Page operation failed"
	case "cancelled":
		return "Test cancelled"
	default:
		return "Browser step failed"
	}
}

type junitSuites struct {
	XMLName xml.Name     `xml:"testsuites"`
	Suites  []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name     string      `xml:"name,attr"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Time     string      `xml:"time,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Failure   *junitFailure `xml:"failure,omitempty"`
}

type junitFailure struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// writeJUnit writes one testcase per test. Bare gives one wall time for the
// run, so it goes on the suite and the cases carry none.
func writeJUnit(path, suite string, sum *suiteSummary) error {
	failed := map[string]suiteFailure{}
	for _, f := range sum.Failures {
		failed[f.Test] = f
	}
	s := junitSuite{Name: suite, Tests: len(sum.Tests), Failures: len(sum.Failures), Time: strconv.FormatFloat(float64(sum.Ms)/1000, 'f', 3, 64)}
	for _, t := range sum.Tests {
		c := junitCase{Name: t, Classname: suite}
		if f, ok := failed[t]; ok {
			c.Failure = &junitFailure{Message: f.Message, Text: f.Where + ": " + f.Message}
		}
		s.Cases = append(s.Cases, c)
	}
	data, err := xml.MarshalIndent(junitSuites{Suites: []junitSuite{s}}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append([]byte(xml.Header), append(data, '\n')...), 0o644)
}
