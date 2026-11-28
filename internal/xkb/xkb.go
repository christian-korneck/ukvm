// Package xkb maps local key codes to the characters they produce on the
// local keyboard layout, so the escape sequence works with any layout. It
// loads libxkbcommon at runtime (no cgo); if the library is missing it
// falls back to a built-in US layout.
package xkb

import (
	"fmt"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"

	"ukvm/internal/escape"
)

// Names are the XKB rule names (RMLVO) describing a layout.
type Names struct {
	Rules, Model, Layout, Variant, Options string
	Source                                 string // where the names came from
}

func (n Names) String() string {
	s := n.Layout
	if n.Variant != "" {
		s += "(" + n.Variant + ")"
	}
	return s
}

const evdevOffset = 8 // xkb keycode = evdev keycode + 8

const (
	keyDirUp   = 0
	keyDirDown = 1
)

var (
	loadOnce sync.Once
	loadErr  error

	xkbContextNew         func(flags int32) uintptr
	xkbContextUnref       func(ctx uintptr)
	xkbKeymapNewFromNames func(ctx uintptr, names *ruleNames, flags int32) uintptr
	xkbKeymapUnref        func(km uintptr)
	xkbStateNew           func(km uintptr) uintptr
	xkbStateUnref         func(st uintptr)
	xkbStateUpdateKey     func(st uintptr, key uint32, dir int32) int32
	xkbStateKeyGetOneSym  func(st uintptr, key uint32) uint32
	xkbKeysymToUTF32      func(sym uint32) uint32
)

// ruleNames mirrors struct xkb_rule_names (five const char*).
type ruleNames struct {
	rules, model, layout, variant, options *byte
}

func load() error {
	loadOnce.Do(func() {
		var lib uintptr
		for _, name := range []string{"libxkbcommon.so.0", "libxkbcommon.so"} {
			lib, loadErr = purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if loadErr == nil {
				break
			}
		}
		if loadErr != nil {
			return
		}
		defer func() {
			if r := recover(); r != nil {
				loadErr = fmt.Errorf("libxkbcommon: %v", r)
			}
		}()
		purego.RegisterLibFunc(&xkbContextNew, lib, "xkb_context_new")
		purego.RegisterLibFunc(&xkbContextUnref, lib, "xkb_context_unref")
		purego.RegisterLibFunc(&xkbKeymapNewFromNames, lib, "xkb_keymap_new_from_names")
		purego.RegisterLibFunc(&xkbKeymapUnref, lib, "xkb_keymap_unref")
		purego.RegisterLibFunc(&xkbStateNew, lib, "xkb_state_new")
		purego.RegisterLibFunc(&xkbStateUnref, lib, "xkb_state_unref")
		purego.RegisterLibFunc(&xkbStateUpdateKey, lib, "xkb_state_update_key")
		purego.RegisterLibFunc(&xkbStateKeyGetOneSym, lib, "xkb_state_key_get_one_sym")
		purego.RegisterLibFunc(&xkbKeysymToUTF32, lib, "xkb_keysym_to_utf32")
	})
	return loadErr
}

// Keymap tracks the local keyboard state and answers what a key produces.
type Keymap struct {
	ctx, km, st uintptr
	fallback    *usFallback
}

func cstr(s string) *byte {
	if s == "" {
		return nil
	}
	b := append([]byte(s), 0)
	return &b[0]
}

// New compiles a keymap for the given names. If libxkbcommon is not
// available or the keymap cannot be compiled, it returns a keymap backed
// by a built-in US layout together with a non-nil error describing why.
func New(n Names) (*Keymap, error) {
	if err := load(); err != nil {
		return &Keymap{fallback: &usFallback{}}, fmt.Errorf("libxkbcommon not available (%v); assuming a US layout for the escape sequence", err)
	}
	ctx := xkbContextNew(0)
	if ctx == 0 {
		return &Keymap{fallback: &usFallback{}}, fmt.Errorf("xkb_context_new failed; assuming a US layout for the escape sequence")
	}
	rn := &ruleNames{
		rules: cstr(n.Rules), model: cstr(n.Model), layout: cstr(n.Layout),
		variant: cstr(n.Variant), options: cstr(n.Options),
	}
	km := xkbKeymapNewFromNames(ctx, rn, 0)
	runtime.KeepAlive(rn)
	if km == 0 {
		xkbContextUnref(ctx)
		return &Keymap{fallback: &usFallback{}}, fmt.Errorf("cannot compile XKB keymap for layout %q; assuming a US layout for the escape sequence", n.String())
	}
	st := xkbStateNew(km)
	if st == 0 {
		xkbKeymapUnref(km)
		xkbContextUnref(ctx)
		return &Keymap{fallback: &usFallback{}}, fmt.Errorf("xkb_state_new failed; assuming a US layout for the escape sequence")
	}
	return &Keymap{ctx: ctx, km: km, st: st}, nil
}

// Info returns what pressing code produces in the current state. Call it
// before Update for the same event.
func (k *Keymap) Info(code uint16) escape.KeyInfo {
	if k.fallback != nil {
		return k.fallback.info(code)
	}
	sym := xkbStateKeyGetOneSym(k.st, uint32(code)+evdevOffset)
	return infoFromSym(sym, xkbKeysymToUTF32(sym))
}

// Update feeds a key event into the keyboard state (modifiers, groups).
func (k *Keymap) Update(code uint16, pressed bool) {
	if k.fallback != nil {
		k.fallback.update(code, pressed)
		return
	}
	dir := int32(keyDirUp)
	if pressed {
		dir = keyDirDown
	}
	xkbStateUpdateKey(k.st, uint32(code)+evdevOffset, dir)
}

// Fallback reports whether the built-in US layout is used.
func (k *Keymap) Fallback() bool { return k.fallback != nil }

// Close releases the keymap.
func (k *Keymap) Close() {
	if k.fallback != nil {
		return
	}
	xkbStateUnref(k.st)
	xkbKeymapUnref(k.km)
	xkbContextUnref(k.ctx)
}

// Keysyms (xkbcommon-keysyms.h).
const (
	symReturn          = 0xff0d
	symKPEnter         = 0xff8d
	symISOEnter        = 0xfe34
	symModeSwitch      = 0xff7e
	symNumLock         = 0xff7f
	symDeadGrave       = 0xfe50
	symDeadAcute       = 0xfe51
	symDeadCircumflex  = 0xfe52
	symDeadTilde       = 0xfe53
	symDeadDiaeresis   = 0xfe57
	symDeadCedilla     = 0xfe5b
	symDeadAbovering   = 0xfe58
	symDeadDoubleacute = 0xfe59
	symDeadCaron       = 0xfe5a
)

// deadKeyChars maps dead keys to the spacing character they stand for, so
// that e.g. "~" on a layout where it is a dead key still counts.
var deadKeyChars = map[uint32]rune{
	symDeadGrave:       '`',
	symDeadAcute:       '\'',
	symDeadCircumflex:  '^',
	symDeadTilde:       '~',
	symDeadDiaeresis:   '"',
	symDeadCedilla:     '¸',
	symDeadAbovering:   '°',
	symDeadDoubleacute: '˝',
	symDeadCaron:       'ˇ',
}

func isModifierSym(sym uint32) bool {
	switch {
	case sym >= 0xffe1 && sym <= 0xffee: // Shift_L .. Hyper_R
		return true
	case sym >= 0xfe01 && sym <= 0xfe13: // ISO_Lock .. ISO_Level5_Lock, group shifts/locks
		return true
	case sym == symModeSwitch, sym == symNumLock:
		return true
	}
	return false
}

func infoFromSym(sym, utf32 uint32) escape.KeyInfo {
	switch sym {
	case symReturn, symKPEnter, symISOEnter:
		return escape.KeyInfo{Char: '\r', Enter: true}
	}
	if isModifierSym(sym) {
		return escape.KeyInfo{Modifier: true}
	}
	if r, ok := deadKeyChars[sym]; ok {
		return escape.KeyInfo{Char: r}
	}
	return escape.KeyInfo{Char: rune(utf32)}
}
