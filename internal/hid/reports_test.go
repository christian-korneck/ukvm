package hid

import (
	"bytes"
	"testing"
)

func TestKeyboardReport(t *testing.T) {
	var k Keyboard
	k.Press(0xE1) // left shift
	k.Press(0x35) // grave
	if got, want := k.Report(), []byte{0x02, 0, 0x35, 0, 0, 0, 0, 0}; !bytes.Equal(got, want) {
		t.Fatalf("got %x want %x", got, want)
	}
	if k.Press(0x35) {
		t.Fatal("pressing twice must not change state")
	}
	k.Release(0xE1)
	k.Release(0x35)
	if got := k.Report(); !bytes.Equal(got, make([]byte, 8)) {
		t.Fatalf("expected empty report, got %x", got)
	}
}

func TestKeyboardRollover(t *testing.T) {
	var k Keyboard
	for u := byte(0x04); u < 0x04+7; u++ {
		k.Press(u)
	}
	r := k.Report()
	for i := 2; i < 8; i++ {
		if r[i] != 0x01 {
			t.Fatalf("expected ErrorRollOver, got %x", r)
		}
	}
	k.Release(0x04)
	if r := k.Report(); r[2] != 0x05 || r[7] != 0x0A {
		t.Fatalf("unexpected report after release: %x", r)
	}
}

func TestReportWith(t *testing.T) {
	var k Keyboard
	k.Press(0x04)
	got := k.ReportWith(0x02, 0x35)
	if want := []byte{0x02, 0, 0x04, 0x35, 0, 0, 0, 0}; !bytes.Equal(got, want) {
		t.Fatalf("got %x want %x", got, want)
	}
	if r := k.Report(); r[3] != 0 {
		t.Fatal("ReportWith must not modify state")
	}
}

func TestMouseReportsSplit(t *testing.T) {
	rs := MouseReports(1, 300, -130, 0, 0)
	var sx, sy int
	for _, r := range rs {
		if r[0] != 1 {
			t.Fatal("buttons must be repeated in every report")
		}
		sx += int(int8(r[1]))
		sy += int(int8(r[2]))
	}
	if sx != 300 || sy != -130 || len(rs) != 3 {
		t.Fatalf("sum=(%d,%d) reports=%d", sx, sy, len(rs))
	}
	if rs := MouseReports(2, 0, 0, 0, 0); len(rs) != 1 || !bytes.Equal(rs[0], []byte{2, 0, 0, 0, 0}) {
		t.Fatalf("button-only report: %x", rs)
	}
}

func TestAbsReport(t *testing.T) {
	got := AbsReport(1, 32767, 0x1234, -1, 2)
	if want := []byte{1, 0xFF, 0x7F, 0x34, 0x12, 0xFF, 2}; !bytes.Equal(got, want) {
		t.Fatalf("got %x want %x", got, want)
	}
	if r := AbsReport(0, 99999, -5, 0, 0); r[1] != 0xFF || r[2] != 0x7F || r[3] != 0 || r[4] != 0 {
		t.Fatalf("clamping failed: %x", r)
	}
}

func TestScaleAbs(t *testing.T) {
	cases := []struct {
		pos  float64
		size int
		want int
	}{{0, 1920, 0}, {1919, 1920, AbsMax}, {959.5, 1920, 16384}, {-10, 100, 0}, {500, 100, AbsMax}}
	for _, c := range cases {
		if got := ScaleAbs(c.pos, c.size); got != c.want {
			t.Errorf("ScaleAbs(%v,%d)=%d want %d", c.pos, c.size, got, c.want)
		}
	}
}

func TestKeymapCoverage(t *testing.T) {
	// Every letter, digit and the escape-relevant keys must be mapped.
	for code := uint16(2); code <= 11; code++ {
		if _, ok := KeyboardUsage(code); !ok {
			t.Errorf("digit key %d unmapped", code)
		}
	}
	for _, code := range []uint16{16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 30, 31, 32, 33, 34, 35, 36, 37, 38, 44, 45, 46, 47, 48, 49, 50,
		KeyEnter, KeyKPEnter, KeyGrave, KeyComma, KeyEsc, KeyLeftMeta, KeyRightAlt} {
		if _, ok := KeyboardUsage(code); !ok {
			t.Errorf("key %d unmapped", code)
		}
	}
	// Power/sleep keys must never reach the remote.
	for _, code := range []uint16{116, 142, 143, 205} {
		if _, ok := KeyboardUsage(code); ok {
			t.Errorf("dangerous key %d is mapped", code)
		}
		if _, ok := ConsumerUsage(code); ok {
			t.Errorf("dangerous key %d is mapped (consumer)", code)
		}
	}
	// Usages must be unique, except for the deliberate MENU/COMPOSE alias.
	seen := map[byte]uint16{}
	for code, u := range keyboardUsage {
		if prev, ok := seen[u]; ok && !(u == 0x65) {
			t.Errorf("usage %#x mapped from %d and %d", u, prev, code)
		}
		seen[u] = code
	}
}

func TestDescriptorsBalanced(t *testing.T) {
	for name, d := range map[string][]byte{"kbd": KeyboardDesc, "mouse": MouseDesc, "abs": AbsDesc, "consumer": ConsumerDesc} {
		depth := 0
		for i := 0; i < len(d); {
			prefix := d[i]
			size := int(prefix & 3)
			if size == 3 {
				size = 4
			}
			switch prefix &^ 3 {
			case 0xA0:
				depth++
			case 0xC0:
				depth--
			}
			i += 1 + size
			if i > len(d) {
				t.Fatalf("%s: truncated item", name)
			}
		}
		if depth != 0 {
			t.Errorf("%s: unbalanced collections (%d)", name, depth)
		}
	}
}
