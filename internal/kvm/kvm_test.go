package kvm

import (
	"bytes"
	"testing"

	"ukvm/internal/desktop"
	"ukvm/internal/hid"
	"ukvm/internal/input"
	"ukvm/internal/xkb"
)

type sink struct{ reports [][]byte }

func (s *sink) Send(r []byte) { s.reports = append(s.reports, r) }

func (s *sink) last() []byte {
	if len(s.reports) == 0 {
		return nil
	}
	return s.reports[len(s.reports)-1]
}

type rig struct {
	k                  *KVM
	kbd, mouse, abs, c *sink
}

func newRig(t *testing.T, mode Mode, esc rune) *rig {
	t.Helper()
	km, _ := xkb.New(xkb.Names{Layout: "us"}) // falls back to US if libxkbcommon is missing
	t.Cleanup(km.Close)
	r := &rig{kbd: &sink{}, mouse: &sink{}, abs: &sink{}, c: &sink{}}
	r.k = New(Config{Mode: mode, Desktop: desktop.Size{W: 1001, H: 501}, Escape: esc},
		Devices{Keyboard: r.kbd, Mouse: r.mouse, Abs: r.abs, Consumer: r.c}, km)
	return r
}

func (r *rig) key(code uint16, pressed bool) bool {
	return r.k.Handle(input.Event{Kind: input.KindKey, Code: code, Pressed: pressed})
}

func (r *rig) tap(code uint16) bool {
	if r.key(code, true) {
		return true
	}
	return r.key(code, false)
}

func (r *rig) tilde() bool {
	r.key(hid.KeyLeftShift, true)
	defer r.key(hid.KeyLeftShift, false)
	return r.tap(hid.KeyGrave)
}

func TestTypingForwarded(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.key(30, true) // a
	if got := r.kbd.last(); !bytes.Equal(got, []byte{0, 0, 0x04, 0, 0, 0, 0, 0}) {
		t.Fatalf("got %x", got)
	}
	r.key(30, false)
	if got := r.kbd.last(); !bytes.Equal(got, make([]byte, 8)) {
		t.Fatalf("got %x", got)
	}
}

func TestEscapeSequenceExits(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.tap(30)
	if r.tap(hid.KeyEnter) || r.tilde() {
		t.Fatal("exited too early")
	}
	n := len(r.kbd.reports)
	if !r.tap(hid.KeyComma) {
		t.Fatal("expected exit on Enter ~ ,")
	}
	if len(r.kbd.reports) != n {
		t.Fatal("comma must not be forwarded")
	}
	// No report may contain the grave key (the held ~ is never sent).
	for _, rep := range r.kbd.reports {
		if bytes.IndexByte(rep[2:], 0x35) >= 0 {
			t.Fatalf("~ was forwarded: %x", rep)
		}
	}
}

func TestTildeReplayUsesShift(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.tap(hid.KeyEnter)
	r.tilde()
	r.tap(45) // x
	// Find the replayed ~: shift modifier + grave usage.
	found := false
	for _, rep := range r.kbd.reports {
		if rep[0] == 0x02 && bytes.IndexByte(rep[2:], 0x35) >= 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("replayed Shift+` not found in %x", r.kbd.reports)
	}
	if got := r.kbd.last(); !bytes.Equal(got, make([]byte, 8)) {
		t.Fatalf("expected all keys released at the end, got %x", got)
	}
}

func TestCustomEscape(t *testing.T) {
	r := newRig(t, Absolute, 'k')
	if r.tilde() || r.tap(hid.KeyComma) {
		t.Fatal("',' must not exit with escape 'k'")
	}
	r.tap(hid.KeyEnter)
	r.tilde()
	if !r.tap(37) {
		t.Fatal("expected exit on Enter ~ k")
	}
}

func TestMediaKey(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.key(115, true) // volume up
	if got := r.c.last(); !bytes.Equal(got, []byte{0xE9, 0}) {
		t.Fatalf("got %x", got)
	}
	r.key(115, false)
	if got := r.c.last(); !bytes.Equal(got, []byte{0, 0}) {
		t.Fatalf("got %x", got)
	}
}

func TestAbsoluteMotionClamps(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.k.Handle(input.Event{Kind: input.KindMotion, DX: 100, DY: 0})
	rep := r.abs.last()
	x := int(rep[1]) | int(rep[2])<<8
	y := int(rep[3]) | int(rep[4])<<8
	if want := hid.ScaleAbs(600, 1001); x != want || y != hid.ScaleAbs(250, 501) {
		t.Fatalf("got (%d,%d) want (%d,%d)", x, y, want, hid.ScaleAbs(250, 501))
	}
	r.k.Handle(input.Event{Kind: input.KindMotion, DX: 1e6, DY: -1e6})
	rep = r.abs.last()
	if x, y := int(rep[1])|int(rep[2])<<8, int(rep[3])|int(rep[4])<<8; x != hid.AbsMax || y != 0 {
		t.Fatalf("not clamped: (%d,%d)", x, y)
	}
}

func TestClickBeforeMotionUsesRelativeMouse(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.k.Handle(input.Event{Kind: input.KindButton, Code: hid.BtnLeft, Pressed: true})
	if len(r.abs.reports) != 0 || !bytes.Equal(r.mouse.last(), []byte{1, 0, 0, 0, 0}) {
		t.Fatalf("click before motion must go to the relative mouse: abs=%x rel=%x", r.abs.reports, r.mouse.reports)
	}
	// Moving with the button held moves it to the absolute device.
	r.k.Handle(input.Event{Kind: input.KindMotion, DX: 1})
	if !bytes.Equal(r.mouse.last(), []byte{0, 0, 0, 0, 0}) || r.abs.last()[0] != 1 {
		t.Fatalf("button not handed over: rel=%x abs=%x", r.mouse.last(), r.abs.last())
	}
}

func TestRelativeMode(t *testing.T) {
	r := newRig(t, Relative, ',')
	r.k.Handle(input.Event{Kind: input.KindMotion, DX: 50, DY: 50, UDX: 0.6, UDY: -2.5})
	r.k.Handle(input.Event{Kind: input.KindMotion, UDX: 0.6})
	var sx, sy int
	for _, rep := range r.mouse.reports {
		sx += int(int8(rep[1]))
		sy += int(int8(rep[2]))
	}
	if sx != 1 || sy != -2 || len(r.abs.reports) != 0 {
		t.Fatalf("got (%d,%d), abs reports %d", sx, sy, len(r.abs.reports))
	}
}

func TestScroll(t *testing.T) {
	r := newRig(t, Relative, ',')
	r.k.Handle(input.Event{Kind: input.KindScroll, Source: input.ScrollWheel, V: 120})
	if got := r.mouse.last(); int8(got[3]) != -1 {
		t.Fatalf("wheel down must be -1, got %x", got)
	}
	r.k.Handle(input.Event{Kind: input.KindScroll, Source: input.ScrollFinger, H: scrollUnitsPerNotch * 2.5})
	if got := r.mouse.last(); int8(got[4]) != 2 {
		t.Fatalf("pan right must be 2, got %x", got)
	}
}

func TestReleaseAll(t *testing.T) {
	r := newRig(t, Absolute, ',')
	r.key(30, true)
	r.k.Handle(input.Event{Kind: input.KindButton, Code: hid.BtnLeft, Pressed: true})
	r.k.ReleaseAll()
	if !bytes.Equal(r.kbd.last(), make([]byte, 8)) || r.mouse.last()[0] != 0 || !bytes.Equal(r.c.last(), []byte{0, 0}) {
		t.Fatal("ReleaseAll did not release everything")
	}
}
