// Package setup installs what offstage needs on the machine, with the
// human's authorisation: cage, the agent's compositor, and its helpers
// (ffmpeg, wl-clipboard, tesseract with its English data), through the
// distribution's package manager. Root is obtained the way a desktop
// application store does it: sudo when it needs no password or a terminal
// is there, otherwise a polkit dialog (pkexec) on the human's screen.
package setup

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/hexadecimil/offstage/contrib"
	"github.com/hexadecimil/offstage/internal/sysd"
)

// HasEnglishOCR checks Tesseract's configured language data directory.
func HasEnglishOCR() bool {
	out, _ := exec.Command("tesseract", "--list-langs").Output()
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == "eng" {
			return true
		}
	}
	return false
}

// CageExecutable returns the compositor pinned beside the running Offstage binary.
// Unmanaged installations use the distro or user binary on PATH.
func CageExecutable() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		if _, err := os.Stat(filepath.Join(dir, "cage.asset")); !os.IsNotExist(err) {
			cage, err := exec.LookPath(filepath.Join(dir, "cage"))
			if err != nil {
				return "", fmt.Errorf("managed Cage is missing or unusable: %w", err)
			}
			return cage, nil
		}
	}
	return exec.LookPath("cage")
}

// CageHint says how to get a Cage that works.
const CageHint = "offstage needs Cage 0.3.0 or newer. The cage packages of Ubuntu 26.04 and Debian 13 are older: there, rerun the offstage installer, which brings its own Cage"

var cageVersion = regexp.MustCompile(`version v?(\d+)\.(\d+)`)

// cageTooOld reads the output of cage -v. Cage 0.3.0 is the first with
// wlr-foreign-toplevel-management. An unknown version counts as new.
func cageTooOld(out string) bool {
	m := cageVersion.FindStringSubmatch(out)
	if m == nil {
		return false
	}
	minor, _ := strconv.Atoi(m[2])
	return m[1] == "0" && minor < 3
}

// CageCheck returns the Cage in use, or an error when it is missing, does
// not start or is too old for offstage.
func CageCheck() (string, error) {
	cage, err := CageExecutable()
	if err != nil {
		return "", fmt.Errorf("%w. %s", err, CageHint)
	}
	out, err := exec.Command(cage, "-v").CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("%s could not start: %s", cage, text)
	}
	if cageTooOld(text) {
		return "", fmt.Errorf("%s is too old (%s). %s", cage, text, CageHint)
	}
	return cage, nil
}

// Package is one package offstage needs. Binary in PATH, or File on disk
// when File is set, proves that the package is present.
type Package struct{ Package, Binary, File string }

// Packages lists what offstage needs.
var Packages = []Package{
	{Package: "cage", Binary: "cage"},
	{Package: "ffmpeg", Binary: "ffmpeg"},        // recording
	{Package: "wl-clipboard", Binary: "wl-copy"}, // clipboard of a screen
	{Package: "tesseract", Binary: "tesseract"},  // OCR snapshot source
	{Package: "tesseract-data-eng"},
}

// zypperNames maps the pacman package names that differ on openSUSE.
var zypperNames = map[string]string{
	"tesseract":          "tesseract-ocr",
	"tesseract-data-eng": "tesseract-ocr-traineddata-english",
}

var aptNames = map[string]string{
	"tesseract":          "tesseract-ocr",
	"tesseract-data-eng": "tesseract-ocr-eng",
}

var dnfNames = map[string]string{
	"ffmpeg":             "ffmpeg-free",
	"tesseract-data-eng": "tesseract-langpack-eng",
}

// Report says what Run found and did.
type Report struct {
	Missing   []string `json:"missing"`   // before running
	Installed []string `json:"installed"` // by this run
	Method    string   `json:"method"`    // sudo, pkexec, or none
	Manual    string   `json:"manual,omitempty"`
	Notifyd   string   `json:"notifyd,omitempty"` // what happened to the notification daemon's unit
}

// Missing returns the packages whose binary is not in PATH, or whose file
// does not exist when the entry names a file.
func Missing() []string {
	var out []string
	for _, p := range Packages {
		if p.Package == "tesseract-data-eng" {
			if !HasEnglishOCR() {
				out = append(out, p.Package)
			}
			continue
		}
		var err error
		if p.File != "" {
			_, err = os.Stat(p.File)
		} else if p.Binary == "cage" {
			_, err = CageExecutable() // an install can bring its own
		} else {
			_, err = exec.LookPath(p.Binary)
		}
		if err != nil {
			out = append(out, p.Package)
		}
	}
	return out
}

// InstallArgv returns the command that installs pkgs with the first known
// package manager on PATH. Input uses pacman package names.
func InstallArgv(lookPath func(string) (string, error), pkgs []string) ([]string, error) {
	if _, err := lookPath("pacman"); err == nil {
		return append([]string{"pacman", "-S", "--needed", "--noconfirm"}, pkgs...), nil
	}
	var argv []string
	var names map[string]string
	if _, err := lookPath("zypper"); err == nil {
		argv, names = []string{"zypper", "--non-interactive", "install", "--no-recommends"}, zypperNames
	} else if _, err := lookPath("apt-get"); err == nil {
		argv, names = []string{"apt-get", "install", "-y", "--no-install-recommends"}, aptNames
	} else if _, err := lookPath("dnf"); err == nil {
		argv, names = []string{"dnf", "-y", "--setopt=install_weak_deps=False", "install"}, dnfNames
	} else {
		return nil, errors.New("no known package manager (pacman, zypper, apt-get, or dnf): install " + strings.Join(pkgs, " and ") + " by hand")
	}
	for _, p := range pkgs {
		if name, ok := names[p]; ok {
			p = name
		}
		argv = append(argv, p)
	}
	return argv, nil
}

// ManualCommand is what the human can run themselves.
func ManualCommand(pkgs []string) string {
	argv, err := InstallArgv(exec.LookPath, pkgs)
	if err != nil {
		return err.Error()
	}
	return "sudo " + strings.Join(argv, " ")
}

// Run installs the missing packages. It tries sudo without a password
// (NOPASSWD setups), sudo with the terminal when stdin is one, then pkexec,
// which opens the desktop's authentication dialog. When none applies the
// report carries the command for the human and err is non-nil.
func Run() (Report, error) {
	rep := Report{Missing: Missing(), Method: "none"}
	if len(rep.Missing) == 0 {
		_, err := CageCheck()
		return rep, err
	}
	pm, err := InstallArgv(exec.LookPath, rep.Missing)
	if err != nil {
		rep.Manual = err.Error()
		return rep, err
	}
	var attempts []struct {
		method string
		argv   []string
	}
	if exec.Command("sudo", "-n", "true").Run() == nil {
		attempts = append(attempts, struct {
			method string
			argv   []string
		}{"sudo", append([]string{"sudo", "-n"}, pm...)})
	} else if stdinIsTerminal() {
		attempts = append(attempts, struct {
			method string
			argv   []string
		}{"sudo", append([]string{"sudo"}, pm...)})
	}
	if _, err := exec.LookPath("pkexec"); err == nil {
		attempts = append(attempts, struct {
			method string
			argv   []string
		}{"pkexec", append([]string{"pkexec"}, pm...)})
	}
	var last error
	for _, a := range attempts {
		cmd := exec.Command(a.argv[0], a.argv[1:]...)
		cmd.Stdin = os.Stdin
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Run(); err != nil {
			last = fmt.Errorf("%s: %v: %s", a.method, err, strings.TrimSpace(lastLine(out.String())))
			continue
		}
		rep.Method = a.method
		rep.Installed = rep.Missing
		if still := Missing(); len(still) > 0 {
			rep.Installed = diff(rep.Missing, still)
			return rep, fmt.Errorf("%s ran but %s still missing", a.method, strings.Join(still, ", "))
		}
		_, err := CageCheck()
		return rep, err
	}
	rep.Manual = ManualCommand(rep.Missing)
	if last == nil {
		last = errors.New("no way to ask for root here (no sudo without password, no terminal, no pkexec)")
	}
	return rep, fmt.Errorf("%v. From a terminal: %s", last, rep.Manual)
}

func stdinIsTerminal() bool {
	fi, err := os.Stdin.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func lastLine(s string) string {
	s = strings.TrimRight(s, "\n")
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func diff(all, still []string) []string {
	var out []string
	for _, p := range all {
		found := false
		for _, s := range still {
			if s == p {
				found = true
			}
		}
		if !found {
			out = append(out, p)
		}
	}
	return out
}

// NotifydUnit is the name of the notification daemon's user unit.
const NotifydUnit = "offstage-notifyd.service"

// Notifyd installs the notification daemon's user unit into
// ~/.config/systemd/user and enables and starts it. Without a systemd user
// manager it skips the unit. It returns what it did.
func Notifyd() (string, error) {
	if !sysd.Available() {
		return "skipped " + NotifydUnit + ": no systemd user manager", nil
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", err
	}
	dir := filepath.Join(os.Getenv("HOME"), ".config", "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, NotifydUnit), notifydUnit(exe), 0o644); err != nil {
		return "", err
	}
	for _, argv := range [][]string{
		{"systemctl", "--user", "daemon-reload"},
		{"systemctl", "--user", "enable", "--now", NotifydUnit},
	} {
		if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
			return "", fmt.Errorf("%s: %v: %s", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return "enabled " + NotifydUnit, nil
}

// notifydUnit is the embedded unit with exe, quoted for systemd, as the
// binary of ExecStart.
func notifydUnit(exe string) []byte {
	q := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(exe) + `"`
	return bytes.Replace(contrib.NotifydUnit, []byte("%h/.local/bin/offstage"), []byte(q), 1)
}
