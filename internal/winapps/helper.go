// Package winapps drives native Windows apps on the human's desktop for a
// windows-apps screen. Their windows wait behind the human's windows.
// offstage-apps.exe, a helper
// next to offstage.exe, reads them through UI Automation, acts on them with
// WS_EX_NOACTIVATE so that they never take the foreground, and captures
// their windows with Windows.Graphics.Capture. See the spike M2 ruling in
// docs/superpowers/specs/2026-11-16-offstage-windows-spike-rulings.md.
package winapps

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// Kind is the screen kind of native apps on the Windows desktop.
const Kind = "windows-apps"

// HelperName is the file name of the helper, next to offstage.exe.
const HelperName = "offstage-apps.exe"

// Node is one UI Automation element. X and Y are the centre and W and H the
// size of its box, in pixels of its window's capture.
type Node struct {
	Key    string   `json:"key"`
	Parent string   `json:"parent"`
	Role   string   `json:"role"`
	Name   string   `json:"name"`
	Value  string   `json:"value"`
	Range  string   `json:"range"`
	Desc   string   `json:"desc"`
	ID     string   `json:"id"`
	States []string `json:"states"`
	X      int      `json:"x"`
	Y      int      `json:"y"`
	W      int      `json:"w"`
	H      int      `json:"h"`
}

// UnsupportedError is an action that the element cannot take.
type UnsupportedError struct{ Msg string }

func (e *UnsupportedError) Error() string { return e.Msg }

type reply struct {
	Error       string `json:"error"`
	Unsupported bool   `json:"unsupported"`
	Note        string `json:"note"`
	Nodes       []Node `json:"nodes"`
	Truncated   bool   `json:"truncated"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
}

type helper struct {
	cmd *exec.Cmd
	in  io.WriteCloser
	out *bufio.Reader
}

// One helper serves the process. mu serialises the requests: the helper
// answers one line per request, in order.
var (
	mu  sync.Mutex
	cur *helper
)

// HelperPath is the helper next to the running executable, or
// OFFSTAGE_APPS_HELPER when set.
func HelperPath() (string, error) {
	if p := os.Getenv("OFFSTAGE_APPS_HELPER"); p != "" {
		return p, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(exe), HelperName), nil
}

func start() (*helper, error) {
	path, err := HelperPath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("%s is missing next to offstage.exe; run install.ps1 again: %w", HelperName, err)
	}
	cmd := exec.Command(path)
	cmd.SysProcAttr = noWindow()
	cmd.Stderr = io.Discard
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &helper{cmd: cmd, in: in, out: bufio.NewReaderSize(out, 1<<20)}, nil
}

func (h *helper) stop() {
	_ = h.in.Close()
	_ = h.cmd.Process.Kill()
	_ = h.cmd.Wait()
}

// call sends one request and reads its reply. A helper that fails or
// misses ctx is stopped; the next call starts a new one.
func call(ctx context.Context, req map[string]any) (*reply, error) {
	mu.Lock()
	defer mu.Unlock()
	if cur == nil {
		h, err := start()
		if err != nil {
			return nil, err
		}
		cur = h
	}
	h := cur
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		if _, err := h.in.Write(append(line, '\n')); err != nil {
			done <- result{nil, err}
			return
		}
		data, err := h.out.ReadBytes('\n')
		done <- result{data, err}
	}()
	var r result
	select {
	case r = <-done:
	case <-ctx.Done():
		h.stop()
		cur = nil
		return nil, fmt.Errorf("%s did not answer %v: %w", HelperName, req["op"], ctx.Err())
	}
	if r.err != nil {
		h.stop()
		cur = nil
		return nil, fmt.Errorf("%s stopped: %w", HelperName, r.err)
	}
	var rep reply
	if err := json.Unmarshal(r.data, &rep); err != nil {
		return nil, fmt.Errorf("%s answered %q: %w", HelperName, r.data, err)
	}
	if rep.Unsupported {
		return nil, &UnsupportedError{rep.Error}
	}
	if rep.Error != "" {
		return nil, errors.New(rep.Error)
	}
	return &rep, nil
}

// Tree returns the elements of the windows in document order. truncated
// is true when the helper stopped at its node cap.
func Tree(ctx context.Context, hwnds []uint64) (nodes []Node, truncated bool, err error) {
	rep, err := call(ctx, map[string]any{"op": "tree", "hwnds": hwnds})
	if err != nil {
		return nil, false, err
	}
	return rep.Nodes, rep.Truncated, nil
}

// Do runs act (click, double_click, type or scroll) on the element key of
// the last Tree. note is set when the action did not return in time.
func Do(ctx context.Context, key, act, text, direction string) (note string, err error) {
	rep, err := call(ctx, map[string]any{"op": "do", "key": key, "act": act, "text": text, "direction": direction})
	if err != nil {
		return "", err
	}
	return rep.Note, nil
}

// Shot captures one window.
func Shot(ctx context.Context, hwnd uint64) (*image.RGBA, error) {
	f, err := os.CreateTemp("", "offstage-shot-*.png")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	f.Close()
	defer os.Remove(path)
	if _, err := call(ctx, map[string]any{"op": "shot", "hwnd": hwnd, "path": path}); err != nil {
		return nil, err
	}
	f, err = os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	return rgba, nil
}
