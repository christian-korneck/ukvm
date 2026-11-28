// Package escape implements ssh-style escape sequence detection on key
// events: at the start of a line (initially, and after Enter) a "~"
// followed by the escape character ends the session. "~~" sends a single
// "~"; "~" followed by anything else sends both keys.
package escape

// KeyInfo describes what a key press produces on the local layout.
type KeyInfo struct {
	Char     rune // character produced (0 if none)
	Enter    bool // Return or keypad Enter
	Modifier bool // Shift, Ctrl, Alt, AltGr, Super, Caps Lock, ...
}

// Result tells the caller what to do with a key event.
type Result struct {
	// Hold: the event is a "~" that is held back. The caller should
	// remember the current modifier state for a possible replay.
	Hold bool
	// Replay: before handling this event, send a press and release of the
	// held "~" key (HeldCode) with the remembered modifier state.
	Replay   bool
	HeldCode uint16
	// Forward: send this event to the remote.
	Forward bool
	// Exit: the escape sequence was completed.
	Exit bool
}

type state int

const (
	stNormal state = iota
	stLineStart
	stTilde
)

// Machine is the escape sequence detector. The zero value is not usable;
// use New.
type Machine struct {
	esc        rune
	st         state
	held       uint16
	suppressed map[uint16]bool
}

// New returns a detector for "Enter ~ <esc>".
func New(esc rune) *Machine {
	return &Machine{esc: esc, st: stLineStart, suppressed: map[uint16]bool{}}
}

// Feed processes one key event.
func (m *Machine) Feed(code uint16, pressed bool, info KeyInfo) Result {
	if !pressed {
		if m.suppressed[code] {
			delete(m.suppressed, code)
			return Result{}
		}
		return Result{Forward: true}
	}
	if info.Modifier {
		return Result{Forward: true}
	}
	next := stNormal
	if info.Enter {
		next = stLineStart
	}
	switch m.st {
	case stLineStart:
		if info.Char == '~' {
			m.st = stTilde
			m.held = code
			m.suppressed[code] = true
			return Result{Hold: true}
		}
		m.st = next
		return Result{Forward: true}
	case stTilde:
		if info.Char == m.esc {
			m.suppressed[code] = true
			m.st = stNormal
			return Result{Exit: true}
		}
		if info.Char == '~' {
			// "~~" sends one "~".
			m.suppressed[code] = true
			m.st = stNormal
			return Result{Replay: true, HeldCode: m.held}
		}
		m.st = next
		return Result{Replay: true, HeldCode: m.held, Forward: true}
	default:
		m.st = next
		return Result{Forward: true}
	}
}
