package mirror

import (
	"errors"
	"image"
	"os"
	"time"

	"github.com/hexadecimil/offstage/internal/screen"
	"github.com/hexadecimil/offstage/internal/wl"
)

const controlKey = 66 // Linux KEY_F8

type control struct {
	display    string
	lease      *screen.Lease
	input      *wl.RelayInput
	keymap     *os.File
	keymapSize uint32

	focused, pointerPresent bool
	freshFocus              bool
	pointer                 image.Point
	mods                    [4]uint32
	blockedMods             uint32
	message, banner         string
	bannerWidth             int
}

func (m *Mirror) listen() {
	if err := m.win.Listen(wl.WindowInput{
		Focus: m.focus, Key: m.key, Keymap: m.keymap, Modifiers: m.modifiers,
		Pointer: m.pointer, Button: m.button, Scroll: m.scroll,
	}); err != nil {
		m.control.message = "VIEW ONLY   CONTROL UNAVAILABLE"
		m.opts.Log("mirror: local input unavailable: %v", err)
	}
	if l, _ := screen.ReadLease(m.rec.Name); l != nil {
		m.control.message = "SCREEN PAUSED"
	}
}

func (m *Mirror) keymap(f *os.File, size uint32) error {
	c := &m.control
	if c.keymap != nil {
		c.keymap.Close()
	}
	c.keymap, c.keymapSize = f, size
	c.mods = [4]uint32{}
	if c.input != nil {
		// Key codes and modifier masks belong to this keymap. Stop before
		// the next event if the host keyboard changes. Keep the lease
		// until the human returns it.
		c.message = "CONTROL PAUSED   F8 RETURN"
		return c.stopInput()
	}
	return nil
}

func (m *Mirror) focus(focused bool) {
	c := &m.control
	c.focused, c.freshFocus = focused, focused
	if !focused {
		c.mods = [4]uint32{}
		if c.input != nil {
			c.input.ReleaseInput()
		}
	}
}

func (m *Mirror) key(code uint32, down bool) error {
	c := &m.control
	if m.win.Closed() {
		return nil
	}
	if code == controlKey {
		if !down || !c.focused {
			return nil
		}
		if c.lease != nil {
			return m.handback()
		}
		m.takeover()
	} else if m.forwarding() {
		c.input.Key(code, down)
	}
	return nil
}

func (m *Mirror) modifiers(mods [4]uint32) {
	c := &m.control
	c.mods = mods
	if c.freshFocus {
		c.blockedMods = mods[0]
		c.freshFocus = false
	}
	if m.forwarding() {
		c.blockedMods &= mods[0]
		mods[0] &^= c.blockedMods
		c.input.Modifiers(mods)
	}
}

func (m *Mirror) takeover() {
	c := &m.control
	if c.keymap == nil || m.shown == 0 {
		return
	}
	c.message = "WAITING FOR AGENT"
	if err := m.updateBanner(); err != nil {
		m.opts.Log("mirror: status banner: %v", err)
		c.message = "CONTROL UNAVAILABLE"
		return
	}
	lease, err := screen.Takeover(m.rec, "mirror", 2*time.Second)
	if err != nil {
		c.message = "CONTROL FAILED   F8 RETRY"
		if l, _ := screen.ReadLease(m.rec.Name); l != nil {
			c.message = "SCREEN PAUSED"
		}
		m.opts.Log("mirror: takeover: %v", err)
		return
	}
	c.lease = lease
	c.input, err = wl.OpenRelayInput(c.display, m.rec.CagePID, c.keymap, c.keymapSize)
	if err != nil {
		m.opts.Log("mirror: open control: %v", err)
		if err := m.handback(); err != nil {
			m.opts.Log("mirror: handback: %v", err)
			c.message = "SCREEN PAUSED"
			return
		}
		c.message = "CONTROL FAILED   F8 RETRY"
		return
	}
	c.blockedMods = c.mods[0]
	c.input.Modifiers([4]uint32{0, 0, c.mods[2], c.mods[3]})
	c.message = ""
	m.movePointer()
}

func (m *Mirror) handback() error {
	c := &m.control
	if err := c.stopInput(); err != nil {
		return err
	}
	if ok, err := screen.Handback(m.rec.Name, c.lease.Token); err != nil {
		return err
	} else if !ok {
		return errors.New("mirror: the screen lease disappeared")
	}
	c.lease, c.message = nil, ""
	return nil
}

func (c *control) stopInput() error {
	if c.input == nil {
		return nil
	}
	in := c.input
	c.input = nil
	return in.Finish()
}

func (m *Mirror) forwarding() bool {
	c := &m.control
	return c.input != nil && c.focused && c.lease != nil && !m.win.Closed()
}

func (m *Mirror) pointer(at image.Point, present bool) {
	m.control.pointer, m.control.pointerPresent = at, present
	m.movePointer()
}

func (m *Mirror) movePointer() bool {
	if !m.forwarding() {
		return false
	}
	c := &m.control
	point, extent, inside := m.win.ImagePoint(c.pointer)
	if !c.pointerPresent || !inside {
		c.input.ReleaseButtons()
		return false
	}
	c.input.Motion(point, extent)
	return true
}

func (m *Mirror) button(code uint32, down bool) {
	if m.movePointer() {
		m.control.input.Button(code, down)
	}
}

func (m *Mirror) scroll(frame wl.ScrollFrame) {
	if frame != (wl.ScrollFrame{}) && m.movePointer() {
		m.control.input.ScrollFrame(frame)
	}
}

func (m *Mirror) updateBanner() error {
	c := &m.control
	label := c.message
	held := c.input != nil
	if label == "" {
		switch {
		case held && c.focused:
			label = "CONTROL ON   F8 RETURN"
		case held:
			label = "CONTROL PAUSED"
		case c.keymap == nil:
			label = "VIEW ONLY"
		default:
			label = "VIEW ONLY   F8 CONTROL"
		}
	}
	width := max(1, m.winW)
	if label == c.banner && width == c.bannerWidth {
		return nil
	}
	if label != c.banner {
		m.win.SetTitle("offstage mirror: " + m.rec.Name + " · " + label)
	}
	if err := m.win.ShowBanner(bannerPixels(label, width, held), width, bannerHeight); err != nil {
		return err
	}
	c.banner, c.bannerWidth = label, width
	return nil
}
