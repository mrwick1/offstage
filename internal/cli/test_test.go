package cli

import (
	"bytes"
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func suiteDir(t *testing.T, names ...string) string {
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n+".steps"), []byte("open x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fakeSuite makes callRunSuite answer with text and records its arguments.
func fakeSuite(t *testing.T, text string, isErr bool) *map[string]any {
	var got map[string]any
	old := callRunSuite
	callRunSuite = func(_ context.Context, args map[string]any) (string, bool, error) {
		got = args
		return text, isErr, nil
	}
	t.Cleanup(func() { callRunSuite = old })
	return &got
}

func runTestCmd(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(append([]string{"test"}, args...), nil, &out, &errb)
	return code, out.String(), errb.String()
}

func TestTestExitCodesAndJUnit(t *testing.T) {
	dir := suiteDir(t, "setup", "login", "pay", "search")
	junit := filepath.Join(t.TempDir(), "out", "junit.xml")
	if err := os.MkdirAll(filepath.Dir(junit), 0o700); err != nil {
		t.Fatal(err)
	}

	got := fakeSuite(t, "ok 3/3 passed, 2 workers, 1500 ms, logins 1\npeak RSS w0:17M", false)
	code, out, _ := runTestCmd(dir, "--workers", "2", "--filter", "", "--junit", junit)
	if code != 0 || !strings.HasPrefix(out, "ok 3/3") {
		t.Fatalf("passing suite: %d %q", code, out)
	}
	if (*got)["workers"] != 2 || (*got)["dir"] != dir {
		t.Fatalf("args: %v", *got)
	}
	if _, ok := (*got)["filter"]; ok {
		t.Fatal("empty filter was passed")
	}

	fakeSuite(t, "FAILED 2/3 passed, 2 workers, 1500 ms, logins 1\nFAIL pay (step line 4, expect): expected text=\"Paid\" <b>&\npeak RSS w0:17M\nout: /tmp/x", false)
	code, out, _ = runTestCmd(dir, "--junit", junit)
	if code != 1 || !strings.HasPrefix(out, "FAILED 2/3") {
		t.Fatalf("failing suite: %d %q", code, out)
	}
	data, err := os.ReadFile(junit)
	if err != nil {
		t.Fatal(err)
	}
	var doc junitSuites
	if err := xml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
	s := doc.Suites[0]
	if s.Tests != 3 || s.Failures != 1 || s.Time != "1.500" || len(s.Cases) != 3 {
		t.Fatalf("%+v", s)
	}
	for _, c := range s.Cases {
		if (c.Name == "pay") != (c.Failure != nil) {
			t.Fatalf("%+v", c)
		}
		if c.Name == "pay" && !strings.Contains(c.Failure.Message, `text="Paid" <b>&`) {
			t.Fatalf("message lost: %q", c.Failure.Message)
		}
	}
}

func TestTestFilterListsOnlyMatchingTests(t *testing.T) {
	dir := suiteDir(t, "setup", "login", "pay")
	fakeSuite(t, "ok 1/1 passed, 1 workers, 5 ms, logins 0", false)
	junit := filepath.Join(t.TempDir(), "j.xml")
	if code, _, _ := runTestCmd(dir, "--filter", "pay", "--junit", junit); code != 0 {
		t.Fatal(code)
	}
	data, _ := os.ReadFile(junit)
	if !strings.Contains(string(data), `name="pay"`) || strings.Contains(string(data), `name="login"`) || strings.Contains(string(data), "setup") {
		t.Fatalf("%s", data)
	}
}

func TestTestSetupErrorsExitTwo(t *testing.T) {
	dir := suiteDir(t, "a")
	cases := map[string][]string{
		"no dir":        {},
		"two dirs":      {dir, dir},
		"bad workers":   {dir, "--workers", "x"},
		"unknown flag":  {dir, "--nope"},
		"missing dir":   {filepath.Join(dir, "nope")},
		"junit unwrite": {dir, "--junit", filepath.Join(dir, "no", "such", "j.xml")},
	}
	fakeSuite(t, "ok 1/1 passed, 1 workers, 5 ms, logins 0", false)
	for name, args := range cases {
		if code, _, _ := runTestCmd(args...); code != 2 {
			t.Errorf("%s: exit %d, want 2", name, code)
		}
	}
	fakeSuite(t, "no test matches the filter", true)
	if code, out, _ := runTestCmd(dir, "--filter", "zzz"); code != 2 || !strings.Contains(out, "no test matches") {
		t.Errorf("bare error: %d %q", code, out)
	}
	fakeSuite(t, "something new", false)
	if code, _, errs := runTestCmd(dir); code != 2 || !strings.Contains(errs, "unexpected run_suite summary") {
		t.Errorf("unknown format: %d %q", code, errs)
	}
	fakeSuite(t, "ok 5/5 passed, 1 workers, 5 ms, logins 0", false)
	if code, _, _ := runTestCmd(dir); code != 2 {
		t.Errorf("count mismatch: %d", code)
	}
}

func TestParseSuiteSummaryMultilineMessage(t *testing.T) {
	sum, err := parseSuiteSummary("FAILED 0/1 passed, 1 workers, 9 ms, logins 0\nFAIL a b (step line 1, steps): bad\nmore detail\npeak RSS w0:1M\nout: /x", []string{"a b"})
	if err != nil || sum.Failures[0].Test != "a b" || sum.Failures[0].Message != "bad\nmore detail" {
		t.Fatalf("%+v %v", sum, err)
	}
}

func TestTestPassesVarsAndSecrets(t *testing.T) {
	dir := suiteDir(t, "a")
	got := fakeSuite(t, "ok 1/1 passed, 1 workers, 5 ms, logins 0", false)
	t.Chdir(t.TempDir())
	cwd, _ := os.Getwd()
	code, _, _ := runTestCmd(dir, "--var", "TEXT_1=hello world", "--var", "TOKEN=a=b", "--secrets", "creds.env", "--var", "TEXT_1=last")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	vars, _ := (*got)["vars"].(map[string]string)
	if len(vars) != 2 || vars["TEXT_1"] != "last" || vars["TOKEN"] != "a=b" {
		t.Errorf("vars = %v", (*got)["vars"])
	}
	if (*got)["secrets_file"] != filepath.Join(cwd, "creds.env") {
		t.Errorf("secrets_file = %v", (*got)["secrets_file"])
	}
	runTestCmd(dir)
	if _, ok := (*got)["vars"]; ok {
		t.Error("vars passed without --var")
	}
	if _, ok := (*got)["secrets_file"]; ok {
		t.Error("secrets_file passed without --secrets")
	}
}

// A --var without = is refused before Bare runs, and the text is not printed.
func TestTestRejectsBadVar(t *testing.T) {
	dir := suiteDir(t, "a")
	fakeSuite(t, "ok 1/1 passed, 1 workers, 5 ms, logins 0", false)
	for _, v := range []string{"hunter2secret", "=x"} {
		code, out, errs := runTestCmd(dir, "--var", v)
		if code != 2 || !strings.Contains(errs, "--var takes NAME=VALUE") || strings.Contains(out+errs, "hunter2secret") {
			t.Errorf("%q: exit %d out=%q err=%q", v, code, out, errs)
		}
	}
}

func TestTestHTMLReport(t *testing.T) {
	dir := suiteDir(t, "a&review", "b")
	path := filepath.Join(t.TempDir(), "review.html")
	fakeSuite(t, "FAILED 1/2 passed, 1 workers, 10 ms\nFAIL b (step line 4, not_found): raw-command-secret\nnetwork trace secret", false)
	if code, _, stderr := runTestCmd(dir, "--html", path); code != 1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"a&amp;review", "Passed", "Failed", "Line 4", "Element not found"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("report lacks %q", want)
		}
	}
	for _, omit := range []string{"<script", "raw-command-secret", "network trace secret", "data:image/png"} {
		if strings.Contains(string(data), omit) {
			t.Errorf("report contains %q", omit)
		}
	}
}

func TestTestHTMLPartialAndWriteFailure(t *testing.T) {
	dir := suiteDir(t, "a", "b", "c")
	parent := t.TempDir()
	path := filepath.Join(parent, "partial.html")
	fakeSuite(t, "FAILED 1/3 passed, 1 workers, 10 ms\nFAIL b (step line 2, expect): actual secret", false)
	if code, _, stderr := runTestCmd(dir, "--html", path); code != 2 || !strings.Contains(stderr, "does not match") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "Incomplete") || strings.Count(got, ">Unknown<") != 2 ||
		!strings.Contains(got, "Line 2 · Expectation not met") || strings.Contains(got, "actual secret") {
		t.Fatal(got)
	}

	fakeSuite(t, "FAILED 2/3 passed, 1 workers, 10 ms\nFAIL b (step line 2, expect): actual secret", false)
	if code, _, stderr := runTestCmd(dir, "--html", path); code != 1 || !strings.Contains(stderr, "HTML review") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	fakeSuite(t, "ok 3/3 passed, 1 workers, 10 ms", false)
	if code, _, stderr := runTestCmd(dir, "--html", filepath.Join(parent, "passed.html")); code != 0 || stderr != "" {
		t.Fatalf("exit %d: %s", code, stderr)
	}
}
