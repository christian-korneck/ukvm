// Package kvm translates local input events into HID reports for the
// remote host and watches for the escape sequence.
package kvm

import (
	"math"

	"ukvm/internal/desktop"
	"ukvm/internal/escape"
	"ukvm/internal/hid"
	"ukvm/internal/input"
	"ukvm/internal/xkb"
)

// Mode selects how pointer motion is sent.
type Mode int

const (
	// Absolute maps the local desktop onto the remote screen (absolute
	// pointer device).
	Absolute Mode = iota
	// Relative sends relative motion on the boot mouse (works in BIOS).
	Relative
)

func (m Mode) String() string {
	if m == Relative {
		return "relative"
	}
	return "absolute"
}

// scrollUnitsPerNotch converts touchpad/continuous scrolling (libinput
// units, roughly pixels) into wheel notches.
const scrollUnitsPerNotch = 15.0

// Sink receives HID reports for one device.
type Sink interface{ Send(report []byte) }

// Devices are the report sinks of the gadget's HID functions.
type Devices struct {
	Keyboard, Mouse, Abs, Consumer Sink
}

// Config configures a KVM.
type Config struct {
	Mode    Mode
	Desktop desktop.Size
	Escape  rune
	Debugf  func(format string, args ...any)
}

// KVM holds the forwarding state.
type KVM struct {
	cfg Config
	dev Devices
	km  *xkb.Keymap
	esc *escape.Machine

	kbd      hid.Keyboard
	heldMods byte
	consumer []uint16

	buttons      byte
	cx, cy       float64 // virtual cursor on the local desktop
	absSynced    bool    // the remote pointer was positioned at least once
	fracX, fracY float64 // sub-unit remainders for relative motion
	wheel, pan   float64 // sub-notch scroll remainders
}

// New returns a KVM. km maps local keys to characters for the escape
// sequence.
func New(cfg Config, dev Devices, km *xkb.Keymap) *KVM {
	if cfg.Debugf == nil {
		cfg.Debugf = func(string, ...any) {}
	}
	return &KVM{
		cfg: cfg, dev: dev, km: km,
		esc: escape.New(cfg.Escape),
		cx:  float64(cfg.Desktop.W-1) / 2,
		cy:  float64(cfg.Desktop.H-1) / 2,
	}
}

// Handle processes one input event. It returns true when the escape
// sequence was entered.
func (k *KVM) Handle(ev input.Event) bool {
	switch ev.Kind {
	case input.KindKey:
		return k.key(ev.Code, ev.Pressed)
	case input.KindMotion:
		k.motion(ev)
	case input.KindMotionAbs:
		k.motionAbs(ev.AbsX, ev.AbsY)
	case input.KindButton:
		k.button(ev.Code, ev.Pressed)
	case input.KindScroll:
		k.scroll(ev)
	}
	return false
}

func (k *KVM) key(code uint16, pressed bool) bool {
	var info escape.KeyInfo
	if pressed {
		info = k.km.Info(code)
	}
	k.km.Update(code, pressed)
	r := k.esc.Feed(code, pressed, info)
	if r.Hold {
		k.heldMods = k.kbd.Mods()
		return false
	}
	if r.Replay {
		if u, ok := hid.KeyboardUsage(r.HeldCode); ok {
			k.dev.Keyboard.Send(k.kbd.ReportWith(k.heldMods, u))
			k.dev.Keyboard.Send(k.kbd.ReportWith(k.heldMods, 0))
			k.dev.Keyboard.Send(k.kbd.Report())
		}
	}
	if r.Exit {
		return true
	}
	if r.Forward {
		k.forwardKey(code, pressed)
	}
	return false
}

func (k *KVM) forwardKey(code uint16, pressed bool) {
	if u, ok := hid.KeyboardUsage(code); ok {
		changed := false
		if pressed {
			changed = k.kbd.Press(u)
		} else {
			changed = k.kbd.Release(u)
		}
		if changed {
			k.dev.Keyboard.Send(k.kbd.Report())
		}
		return
	}
	if u, ok := hid.ConsumerUsage(code); ok {
		k.consumer = remove(k.consumer, u)
		if pressed {
			k.consumer = append(k.consumer, u)
		}
		var cur uint16
		if len(k.consumer) > 0 {
			cur = k.consumer[len(k.consumer)-1]
		}
		k.dev.Consumer.Send(hid.ConsumerReport(cur))
		return
	}
	if pressed {
		k.cfg.Debugf("key %d has no USB HID equivalent; ignored", code)
	}
}

func remove(s []uint16, v uint16) []uint16 {
	out := s[:0]
	for _, x := range s {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func (k *KVM) motion(ev input.Event) {
	if k.cfg.Mode == Relative {
		// Mice: raw motion, so the remote applies its own acceleration
		// like for any mouse. Touchpads: raw units are device specific,
		// use libinput's (accelerated) pointer motion instead.
		dx, dy := ev.UDX, ev.UDY
		if ev.Touchpad {
			dx, dy = ev.DX, ev.DY
		}
		k.fracX += dx
		k.fracY += dy
		ix, iy := math.Trunc(k.fracX), math.Trunc(k.fracY)
		k.fracX -= ix
		k.fracY -= iy
		if ix != 0 || iy != 0 {
			k.sendRel(int(ix), int(iy), 0, 0)
		}
		return
	}
	k.moveTo(k.cx+ev.DX, k.cy+ev.DY)
}

func (k *KVM) motionAbs(nx, ny float64) {
	if k.cfg.Mode == Relative {
		return
	}
	k.moveTo(nx*float64(k.cfg.Desktop.W-1), ny*float64(k.cfg.Desktop.H-1))
}

func (k *KVM) moveTo(x, y float64) {
	k.cx = min(max(x, 0), float64(k.cfg.Desktop.W-1))
	k.cy = min(max(y, 0), float64(k.cfg.Desktop.H-1))
	if !k.absSynced {
		// Until the first motion, buttons and scrolling went to the
		// relative mouse so they act at the remote pointer's current
		// position. Move held buttons over to the absolute device.
		k.absSynced = true
		if k.buttons != 0 {
			k.dev.Mouse.Send(hid.MouseReports(0, 0, 0, 0, 0)[0])
		}
	}
	k.sendAbs(0, 0)
}

func (k *KVM) usesAbs() bool { return k.cfg.Mode == Absolute && k.absSynced }

func (k *KVM) button(code uint16, pressed bool) {
	bit, ok := hid.ButtonBit(code)
	if !ok {
		return
	}
	if pressed {
		k.buttons |= bit
	} else {
		k.buttons &^= bit
	}
	if k.usesAbs() {
		k.sendAbs(0, 0)
	} else {
		k.sendRel(0, 0, 0, 0)
	}
}

func (k *KVM) scroll(ev input.Event) {
	div := scrollUnitsPerNotch
	if ev.Source == input.ScrollWheel {
		div = 120
	}
	// libinput: positive = down/right. HID wheel: positive = up.
	k.wheel += -ev.V / div
	k.pan += ev.H / div
	w, p := math.Trunc(k.wheel), math.Trunc(k.pan)
	k.wheel -= w
	k.pan -= p
	if w == 0 && p == 0 {
		return
	}
	if k.usesAbs() {
		k.sendAbs(int(w), int(p))
	} else {
		k.sendRel(0, 0, int(w), int(p))
	}
}

func (k *KVM) sendRel(dx, dy, wheel, pan int) {
	for _, r := range hid.MouseReports(k.buttons, dx, dy, wheel, pan) {
		k.dev.Mouse.Send(r)
	}
}

func (k *KVM) sendAbs(wheel, pan int) {
	x := hid.ScaleAbs(k.cx, k.cfg.Desktop.W)
	y := hid.ScaleAbs(k.cy, k.cfg.Desktop.H)
	k.dev.Abs.Send(hid.AbsReport(k.buttons, x, y, wheel, pan))
}

// ReleaseAll tells the remote that no key or button is pressed.
func (k *KVM) ReleaseAll() {
	k.kbd.Reset()
	k.dev.Keyboard.Send(k.kbd.Report())
	k.consumer = nil
	k.dev.Consumer.Send(hid.ConsumerReport(0))
	k.buttons = 0
	k.dev.Mouse.Send(hid.MouseReports(0, 0, 0, 0, 0)[0])
	if k.absSynced {
		k.sendAbs(0, 0)
	}
}
