package wl

import (
	"fmt"
	"image"
	"os"

	"golang.org/x/sys/unix"
)

// RelayInput is a private connection to the cage. Its devices only exist
// while the local mirror holds the screen.
type RelayInput struct {
	*Client
	keys, buttons map[uint32]bool
	scroll120     [2]int32
}

func OpenRelayInput(display string, cagePID int, keymap *os.File, size uint32) (*RelayInput, error) {
	fd, err := dial(display)
	if err != nil {
		return nil, err
	}
	peer, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || int(peer.Pid) != cagePID {
		closeFD(fd)
		return nil, fmt.Errorf("wl: the control socket does not belong to cage pid %d", cagePID)
	}
	c := newClient(fd, display)
	c.privateInput = true
	r := &RelayInput{Client: c, keys: map[uint32]bool{}, buttons: map[uint32]bool{}}
	err = c.setup(true)
	if err == nil {
		err = c.EnsureInput()
	}
	if err == nil && c.pointer == 0 {
		err = c.pointerErr()
	}
	if err == nil && c.keyboard == 0 {
		err = c.keyboardErr()
	}
	if err == nil {
		c.send(c.keyboard, reqZwpVirtualKeyboardV1Keymap, uint32(keymapFormatXKBV1), int(keymap.Fd()), size)
		err = c.Roundtrip()
	}
	if err != nil {
		c.Close()
		return nil, err
	}
	return r, nil
}

func (r *RelayInput) Motion(at, extent image.Point) {
	r.send(r.pointer, reqZwlrVirtualPointerV1MotionAbsolute, r.now(),
		uint32(at.X), uint32(at.Y), uint32(extent.X), uint32(extent.Y))
	r.send(r.pointer, reqZwlrVirtualPointerV1Frame)
}

func (r *RelayInput) Button(code uint32, down bool) {
	if r.buttons[code] == down {
		return
	}
	var state uint32
	if down {
		r.buttons[code], state = true, 1
	} else {
		delete(r.buttons, code)
	}
	r.send(r.pointer, reqZwlrVirtualPointerV1Button, r.now(), code, state)
	r.send(r.pointer, reqZwlrVirtualPointerV1Frame)
}

func (r *RelayInput) Key(code uint32, down bool) {
	if r.keys[code] == down {
		return
	}
	var state uint32
	if down {
		r.keys[code], state = true, 1
	} else {
		delete(r.keys, code)
	}
	r.send(r.keyboard, reqZwpVirtualKeyboardV1Key, r.now(), code, state)
}

func (r *RelayInput) Modifiers(m [4]uint32) {
	r.send(r.keyboard, reqZwpVirtualKeyboardV1Modifiers, m[0], m[1], m[2], m[3])
}

func (r *RelayInput) ScrollFrame(f ScrollFrame) {
	first := true
	for i, a := range f.Axes {
		if a.Distance == 0 && a.Steps == 0 && a.Value120 == 0 && !a.Stop {
			continue
		}
		if first {
			r.send(r.pointer, reqZwlrVirtualPointerV1AxisSource, f.Source)
			first = false
		}
		steps := a.Steps
		if a.Value120 != 0 {
			r.scroll120[i] += a.Value120
			steps, r.scroll120[i] = r.scroll120[i]/120, r.scroll120[i]%120
		}
		switch {
		case steps != 0:
			r.send(r.pointer, reqZwlrVirtualPointerV1AxisDiscrete, r.now(), uint32(i), fixed(a.Distance), steps)
		case a.Distance != 0:
			r.send(r.pointer, reqZwlrVirtualPointerV1Axis, r.now(), uint32(i), fixed(a.Distance))
		}
		if a.Stop {
			r.send(r.pointer, reqZwlrVirtualPointerV1AxisStop, r.now(), uint32(i))
		}
	}
	if !first {
		r.send(r.pointer, reqZwlrVirtualPointerV1Frame)
	}
}

func (r *RelayInput) ReleaseButtons() {
	for code := range r.buttons {
		r.Button(code, false)
	}
	r.scroll120 = [2]int32{}
}

func (r *RelayInput) ReleaseInput() {
	r.ReleaseButtons()
	for code := range r.keys {
		r.Key(code, false)
	}
	r.Modifiers([4]uint32{})
}

// Finish has the cage consume all releases and destroy both devices before
// the lease is removed. If the compositor fails, the screen stays paused.
func (r *RelayInput) Finish() error {
	defer r.Close()
	r.ReleaseInput()
	r.destroyObject(r.pointer, reqZwlrVirtualPointerV1Destroy)
	r.destroyObject(r.keyboard, reqZwpVirtualKeyboardV1Destroy)
	r.pointer, r.keyboard = 0, 0
	return r.Roundtrip()
}
