package hid

import (
	"math"
	"slices"
)

// Keyboard tracks the pressed keys of the boot keyboard and builds its
// 8-byte input report (modifiers, reserved, 6 key slots).
type Keyboard struct {
	mods byte
	keys []byte // in press order
}

func isModifierUsage(u byte) bool { return u >= 0xE0 && u <= 0xE7 }

// Press marks a usage as pressed. It reports whether the state changed.
func (k *Keyboard) Press(u byte) bool {
	if isModifierUsage(u) {
		bit := byte(1) << (u - 0xE0)
		if k.mods&bit != 0 {
			return false
		}
		k.mods |= bit
		return true
	}
	if slices.Contains(k.keys, u) {
		return false
	}
	k.keys = append(k.keys, u)
	return true
}

// Release marks a usage as released. It reports whether the state changed.
func (k *Keyboard) Release(u byte) bool {
	if isModifierUsage(u) {
		bit := byte(1) << (u - 0xE0)
		if k.mods&bit == 0 {
			return false
		}
		k.mods &^= bit
		return true
	}
	for i, x := range k.keys {
		if x == u {
			k.keys = append(k.keys[:i], k.keys[i+1:]...)
			return true
		}
	}
	return false
}

// Mods returns the current modifier byte.
func (k *Keyboard) Mods() byte { return k.mods }

// Reset releases everything.
func (k *Keyboard) Reset() { k.mods, k.keys = 0, nil }

// Report returns the current input report.
func (k *Keyboard) Report() []byte { return k.ReportWith(k.mods, 0) }

// ReportWith returns a report using the given modifiers and, if extra is
// non-zero, one additional pressed key. It is used to replay a held key
// with the modifiers that were active when it was pressed.
func (k *Keyboard) ReportWith(mods byte, extra byte) []byte {
	r := make([]byte, KeyboardReportLen)
	r[0] = mods
	keys := k.keys
	if extra != 0 {
		keys = append(append([]byte(nil), keys...), extra)
	}
	if len(keys) > 6 {
		// Phantom state: report ErrorRollOver in every slot.
		for i := 2; i < 8; i++ {
			r[i] = 0x01
		}
		return r
	}
	copy(r[2:], keys)
	return r
}

func clampInt8(v int) int8 {
	if v > 127 {
		return 127
	}
	if v < -127 {
		return -127
	}
	return int8(v)
}

// MouseReports encodes a relative movement as one or more boot mouse
// reports, splitting deltas that do not fit into a signed byte.
func MouseReports(buttons byte, dx, dy, wheel, pan int) [][]byte {
	var out [][]byte
	for first := true; first || dx != 0 || dy != 0 || wheel != 0 || pan != 0; first = false {
		x, y, w, p := clampInt8(dx), clampInt8(dy), clampInt8(wheel), clampInt8(pan)
		out = append(out, []byte{buttons, byte(x), byte(y), byte(w), byte(p)})
		dx -= int(x)
		dy -= int(y)
		wheel -= int(w)
		pan -= int(p)
	}
	return out
}

// AbsReport encodes an absolute pointer report. x and y are in 0..AbsMax.
func AbsReport(buttons byte, x, y int, wheel, pan int) []byte {
	x = min(max(x, 0), AbsMax)
	y = min(max(y, 0), AbsMax)
	return []byte{
		buttons,
		byte(x), byte(x >> 8),
		byte(y), byte(y >> 8),
		byte(clampInt8(wheel)), byte(clampInt8(pan)),
	}
}

// ScaleAbs maps a position in [0, size-1] to the absolute range 0..AbsMax.
func ScaleAbs(pos float64, size int) int {
	if size <= 1 {
		return 0
	}
	v := int(math.Round(pos / float64(size-1) * AbsMax))
	return min(max(v, 0), AbsMax)
}

// ConsumerReport encodes a consumer control report (0 = nothing pressed).
func ConsumerReport(usage uint16) []byte {
	return []byte{byte(usage), byte(usage >> 8)}
}
