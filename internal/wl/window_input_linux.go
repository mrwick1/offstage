package wl

import (
	"errors"
	"image"
	"os"
)

// WindowInput receives events for the window surface. Coordinates are in
// surface-local logical pixels, with eight fractional bits.
type WindowInput struct {
	Focus     func(bool)
	Keymap    func(*os.File, uint32) error
	Key       func(uint32, bool) error
	Modifiers func([4]uint32)
	Pointer   func(image.Point, bool)
	Button    func(uint32, bool)
	Scroll    func(ScrollFrame)
}

type ScrollFrame struct {
	Source uint32
	Axes   [2]ScrollAxis
}

type ScrollAxis struct {
	Distance int32 // Wayland fixed point
	Steps    int32 // wheel detents
	Value120 int32 // high-resolution wheel travel
	Stop     bool
}

// Listen takes input from the first seat only. It binds neither a clipboard
// interface nor a virtual device on this compositor.
func (w *Window) Listen(in WindowInput) error {
	c := w.c
	c.privateInput = true
	var seat, keyboard, pointer uint32
	var keyFocus, pointerFocus bool
	var scroll ScrollFrame
	seat, version := c.bind(ifaceWlSeat, func(op int, args []any) error {
		if op != evtWlSeatCapabilities {
			return nil
		}
		caps := args[0].(uint32)
		if caps&1 != 0 && pointer == 0 {
			version := c.objects[seat].version
			pointer = c.allocID()
			c.register(pointer, ifaceWlPointer, version, func(op int, args []any) error {
				switch op {
				case evtWlPointerEnter:
					pointerFocus = args[1].(uint32) == w.surface
					if pointerFocus {
						in.Pointer(fixedPoint(args[2], args[3]), true)
					}
				case evtWlPointerLeave:
					pointerFocus = false
					scroll = ScrollFrame{}
					in.Pointer(image.Point{}, false)
				case evtWlPointerMotion:
					if pointerFocus {
						in.Pointer(fixedPoint(args[1], args[2]), true)
					}
				case evtWlPointerButton:
					if pointerFocus {
						in.Button(args[2].(uint32), args[3].(uint32) == 1)
					}
				case evtWlPointerAxis, evtWlPointerAxisDiscrete, evtWlPointerAxisValue120, evtWlPointerAxisStop:
					if !pointerFocus {
						break
					}
					switch op {
					case evtWlPointerAxis:
						a := args[1].(uint32)
						if a < 2 {
							scroll.Axes[a].Distance += int32(args[2].(fixed))
						}
						if version < 5 {
							in.Scroll(scroll)
							scroll = ScrollFrame{}
						}
					case evtWlPointerAxisDiscrete, evtWlPointerAxisValue120:
						a := args[0].(uint32)
						if a < 2 {
							if op == evtWlPointerAxisDiscrete {
								scroll.Axes[a].Steps += args[1].(int32)
							} else {
								scroll.Axes[a].Value120 += args[1].(int32)
							}
						}
					case evtWlPointerAxisStop:
						a := args[1].(uint32)
						if a < 2 {
							scroll.Axes[a].Stop = true
						}
					}
				case evtWlPointerAxisSource:
					scroll.Source = args[0].(uint32)
				case evtWlPointerFrame:
					if pointerFocus {
						in.Scroll(scroll)
					}
					scroll = ScrollFrame{}
				}
				return nil
			})
			c.send(seat, reqWlSeatGetPointer, pointer)
		} else if caps&1 == 0 && pointer != 0 {
			pointerFocus = false
			scroll = ScrollFrame{}
			in.Pointer(image.Point{}, false)
			if c.objects[pointer].version >= 3 {
				c.destroyObject(pointer, reqWlPointerRelease)
			}
			pointer = 0
		}
		if caps&2 != 0 && keyboard == 0 {
			keyboard = c.allocID()
			c.register(keyboard, ifaceWlKeyboard, c.objects[seat].version, func(op int, args []any) error {
				switch op {
				case evtWlKeyboardKeymap:
					f := os.NewFile(uintptr(args[1].(int)), "wayland-keymap")
					size := args[2].(uint32)
					if args[0].(uint32) != keymapFormatXKBV1 || size == 0 || size > 1<<20 {
						f.Close()
						return in.Keymap(nil, 0)
					}
					return in.Keymap(f, size)
				case evtWlKeyboardEnter:
					keyFocus = args[1].(uint32) == w.surface
					in.Focus(keyFocus)
				case evtWlKeyboardLeave:
					keyFocus = false
					in.Focus(false)
				case evtWlKeyboardKey:
					if keyFocus {
						return in.Key(args[2].(uint32), args[3].(uint32) == 1)
					}
				case evtWlKeyboardModifiers:
					if keyFocus {
						in.Modifiers([4]uint32{args[1].(uint32), args[2].(uint32), args[3].(uint32), args[4].(uint32)})
					}
				}
				return nil
			})
			c.send(seat, reqWlSeatGetKeyboard, keyboard)
		} else if caps&2 == 0 && keyboard != 0 {
			keyFocus = false
			in.Focus(false)
			if c.objects[keyboard].version >= 3 {
				c.destroyObject(keyboard, reqWlKeyboardRelease)
			}
			keyboard = 0
			return in.Keymap(nil, 0)
		}
		return nil
	})
	if version == 0 {
		return errors.New("wl: the mirror compositor has no seat")
	}
	return c.Roundtrip()
}

func fixedPoint(x, y any) image.Point {
	return image.Pt(int(x.(fixed)), int(y.(fixed)))
}

// ImagePoint maps backdrop coordinates to the frame actually committed to
// the compositor. The virtual pointer uses this extent to normalize the point
// to the cage output, regardless of either compositor's output scale.
func (w *Window) ImagePoint(p image.Point) (point, extent image.Point, inside bool) {
	extent = image.Pt(w.layout.fitW*256, w.layout.fitH*256)
	point = p.Sub(w.layout.origin.Mul(256))
	return point, extent, point.In(image.Rectangle{Max: extent})
}
