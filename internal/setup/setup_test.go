package setup

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func fakeLook(present ...string) func(string) (string, error) {
	return func(name string) (string, error) {
		for _, p := range present {
			if p == name {
				return "/usr/bin/" + name, nil
			}
		}
		return "", errors.New("not found")
	}
}

func TestInstallArgv(t *testing.T) {
	pkgs := []string{"cage", "ffmpeg"}
	cases := []struct {
		name    string
		present []string
		want    []string
	}{
		{"arch", []string{"pacman"}, []string{"pacman", "-S", "--needed", "--noconfirm", "cage", "ffmpeg"}},
		{"opensuse", []string{"zypper"}, []string{"zypper", "--non-interactive", "install", "--no-recommends", "cage", "ffmpeg"}},
		{"apt", []string{"apt-get"}, []string{"apt-get", "install", "-y", "--no-install-recommends", "cage", "ffmpeg"}},
	}
	for _, c := range cases {
		got, err := InstallArgv(fakeLook(c.present...), pkgs)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, %v; want %v", c.name, got, err, c.want)
		}
	}
	if _, err := InstallArgv(fakeLook("apt"), pkgs); err == nil {
		t.Error("no known package manager: want an error")
	}
}

func TestPackagesCoverTheNewTools(t *testing.T) {
	want := map[string]string{"cage": "cage", "ffmpeg": "ffmpeg", "wl-clipboard": "wl-copy"}
	for _, p := range Packages {
		if want[p.Package] == p.Binary {
			delete(want, p.Package)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing packages: %v", want)
	}
}

func TestMissingFilePackage(t *testing.T) {
	saved := Packages
	defer func() { Packages = saved }()
	Packages = []Package{
		{Package: "present-file", File: "setup_test.go"},
		{Package: "absent-file", File: "/nonexistent/offstage/eng.traineddata"},
	}
	if got := Missing(); !reflect.DeepEqual(got, []string{"absent-file"}) {
		t.Fatalf("Missing() = %v, want [absent-file]", got)
	}
}

func TestInstallArgvZypperNames(t *testing.T) {
	got, _ := InstallArgv(fakeLook("zypper"), []string{"cage", "tesseract", "tesseract-data-eng"})
	want := []string{"zypper", "--non-interactive", "install", "--no-recommends", "cage", "tesseract-ocr", "tesseract-ocr-traineddata-english"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	got, _ = InstallArgv(fakeLook("pacman"), []string{"tesseract", "tesseract-data-eng"})
	if want := []string{"pacman", "-S", "--needed", "--noconfirm", "tesseract", "tesseract-data-eng"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestInstallArgvAPTNames(t *testing.T) {
	got, err := InstallArgv(fakeLook("apt-get"), []string{"tesseract", "tesseract-data-eng"})
	want := []string{"apt-get", "install", "-y", "--no-install-recommends", "tesseract-ocr", "tesseract-ocr-eng"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v, want %v", got, err, want)
	}
}

func TestInstallArgvDNFNames(t *testing.T) {
	got, err := InstallArgv(fakeLook("dnf"), []string{"cage", "ffmpeg", "tesseract", "tesseract-data-eng", "wl-clipboard"})
	want := []string{"dnf", "-y", "--setopt=install_weak_deps=False", "install", "cage", "ffmpeg-free", "tesseract", "tesseract-langpack-eng", "wl-clipboard"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v, want %v", got, err, want)
	}
}

func TestNotifydUnitExecStart(t *testing.T) {
	got := string(notifydUnit(`/opt/my bin/100%/offstage`))
	if !strings.Contains(got, `ExecStart="/opt/my bin/100%%/offstage" notifyd`+"\n") {
		t.Fatalf("unit:\n%s", got)
	}
}

// Ubuntu 26.04 ships Cage 0.2.1, which starts but lacks a protocol offstage needs.
func TestCageCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cage runs on Linux only")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := CageCheck(); err == nil || !strings.Contains(err.Error(), CageHint) {
		t.Errorf("no cage: got %v, want the hint", err)
	}
	for out, ok := range map[string]bool{
		"Cage version 0.2.1":                         false,
		"Cage version 0.3.0":                         true,
		"Cage version 0.3.1-b7b774a (branch 'HEAD')": true,
		"Cage version 0.10.0":                        true,
		"Cage version 1.0.0":                         true,
		"Cage version b7b774a":                       true,
	} {
		script := "#!/bin/sh\necho \"" + out + "\"\n"
		if err := os.WriteFile(filepath.Join(dir, "cage"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := CageCheck()
		if (err == nil) != ok || (err != nil && !strings.Contains(err.Error(), CageHint)) {
			t.Errorf("%q: got %v, want ok=%v with the hint on failure", out, err, ok)
		}
	}
}
