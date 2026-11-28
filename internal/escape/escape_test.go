package escape

import "testing"

const (
	kEnter   = 28
	kKPEnter = 96
	kGrave   = 41
	kComma   = 51
	kShift   = 42
	kA       = 30
	kK       = 37
	kX       = 45
)

var (
	enter   = KeyInfo{Char: '\r', Enter: true}
	tilde   = KeyInfo{Char: '~'}
	comma   = KeyInfo{Char: ','}
	shift   = KeyInfo{Modifier: true}
	letterA = KeyInfo{Char: 'a'}
	letterK = KeyInfo{Char: 'k'}
	letterX = KeyInfo{Char: 'x'}
)

type ev struct {
	code    uint16
	pressed bool
	info    KeyInfo
}

func tap(code uint16, info KeyInfo) []ev {
	return []ev{{code, true, info}, {code, false, info}}
}

func seq(parts ...[]ev) []ev {
	var out []ev
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// shiftTilde is Shift down, ` down, ` up, Shift up (US layout "~").
func shiftTilde() []ev {
	return []ev{{kShift, true, shift}, {kGrave, true, tilde}, {kGrave, false, tilde}, {kShift, false, shift}}
}

func run(t *testing.T, m *Machine, evs []ev) (forwarded []ev, replays int, exit bool) {
	t.Helper()
	for _, e := range evs {
		r := m.Feed(e.code, e.pressed, e.info)
		if r.Replay {
			replays++
			if r.HeldCode != kGrave {
				t.Fatalf("replay of unexpected key %d", r.HeldCode)
			}
		}
		if r.Forward {
			forwarded = append(forwarded, e)
		}
		if r.Exit {
			return forwarded, replays, true
		}
	}
	return forwarded, replays, false
}

func TestEscapeAfterEnter(t *testing.T) {
	m := New(',')
	fwd, rep, exit := run(t, m, seq(tap(kA, letterA), tap(kEnter, enter), shiftTilde(), tap(kComma, comma)))
	if !exit {
		t.Fatal("expected exit")
	}
	if rep != 0 {
		t.Fatalf("unexpected replay")
	}
	// a, Enter and Shift press/release are forwarded; ~ and , are not.
	for _, e := range fwd {
		if e.code == kGrave || e.code == kComma {
			t.Fatalf("escape key forwarded: %+v", e)
		}
	}
}

func TestEscapeAtSessionStart(t *testing.T) {
	m := New(',')
	if _, _, exit := run(t, m, seq(shiftTilde(), tap(kComma, comma))); !exit {
		t.Fatal("expected exit at session start")
	}
}

func TestEscapeKPEnter(t *testing.T) {
	m := New(',')
	if _, _, exit := run(t, m, seq(tap(kA, letterA), tap(kKPEnter, enter), shiftTilde(), tap(kComma, comma))); !exit {
		t.Fatal("expected exit after keypad Enter")
	}
}

func TestNoEscapeMidLine(t *testing.T) {
	m := New(',')
	fwd, _, exit := run(t, m, seq(tap(kA, letterA), shiftTilde(), tap(kComma, comma)))
	if exit {
		t.Fatal("unexpected exit mid-line")
	}
	if len(fwd) != 8 {
		t.Fatalf("expected all 8 events forwarded, got %d", len(fwd))
	}
}

func TestTildeThenOtherKeyReplays(t *testing.T) {
	m := New(',')
	fwd, rep, exit := run(t, m, seq(tap(kEnter, enter), shiftTilde(), tap(kX, letterX)))
	if exit {
		t.Fatal("unexpected exit")
	}
	if rep != 1 {
		t.Fatalf("expected 1 replay, got %d", rep)
	}
	// The held ~ press and its release are not forwarded directly.
	for _, e := range fwd {
		if e.code == kGrave {
			t.Fatalf("held ~ forwarded directly: %+v", e)
		}
	}
	if fwd[len(fwd)-2].code != kX || fwd[len(fwd)-1].code != kX {
		t.Fatalf("x not forwarded: %+v", fwd)
	}
}

func TestDoubleTildeSendsOne(t *testing.T) {
	m := New(',')
	fwd, rep, exit := run(t, m, seq(tap(kEnter, enter), shiftTilde(), shiftTilde(), tap(kComma, comma)))
	if exit {
		t.Fatal("~~, must not exit")
	}
	if rep != 1 {
		t.Fatalf("expected exactly one replayed ~, got %d", rep)
	}
	for _, e := range fwd {
		if e.code == kGrave {
			t.Fatalf("~ forwarded directly: %+v", e)
		}
	}
	// The comma after "~~" is a normal key.
	if fwd[len(fwd)-1].code != kComma {
		t.Fatalf("comma not forwarded")
	}
}

func TestCustomEscapeChar(t *testing.T) {
	m := New('k')
	_, rep, exit := run(t, m, seq(tap(kEnter, enter), shiftTilde(), tap(kComma, comma)))
	if exit || rep != 1 {
		t.Fatalf("',' must not exit with -e k (exit=%v replays=%d)", exit, rep)
	}
	if _, _, exit := run(t, m, seq(tap(kEnter, enter), shiftTilde(), tap(kK, letterK))); !exit {
		t.Fatal("expected exit with Enter ~ k")
	}
}

func TestEnterAfterTildeStartsNewLine(t *testing.T) {
	m := New(',')
	// Enter ~ Enter ~ , : the second Enter is forwarded (with the replayed ~)
	// and starts a new line, so the following ~ , exits.
	_, rep, exit := run(t, m, seq(tap(kEnter, enter), shiftTilde(), tap(kEnter, enter), shiftTilde(), tap(kComma, comma)))
	if !exit || rep != 1 {
		t.Fatalf("exit=%v replays=%d", exit, rep)
	}
}

func TestReleaseOfSuppressedKeySwallowed(t *testing.T) {
	m := New(',')
	r := m.Feed(kGrave, true, tilde)
	if !r.Hold || r.Forward {
		t.Fatalf("expected hold, got %+v", r)
	}
	if r := m.Feed(kGrave, false, tilde); r.Forward {
		t.Fatal("release of held ~ must be swallowed")
	}
	// A second release (no matching suppressed press) is forwarded.
	if r := m.Feed(kGrave, false, tilde); !r.Forward {
		t.Fatal("unrelated release must be forwarded")
	}
}
