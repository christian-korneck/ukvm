package xkb

import "testing"

const (
	kGrave      = 41
	kComma      = 51
	kK          = 37
	kLeftShift  = 42
	kRightAlt   = 100
	kRightBrace = 27 // "+" key on German layouts
	kEnter      = 28
)

func newKeymap(t *testing.T, layout, variant string) *Keymap {
	t.Helper()
	k, err := New(Names{Layout: layout, Variant: variant})
	if err != nil {
		if k != nil && k.Fallback() {
			t.Skipf("libxkbcommon unavailable: %v", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	return k
}

// press returns the info for code with the given modifiers held.
func press(k *Keymap, code uint16, mods ...uint16) (r rune, enter, modifier bool) {
	for _, m := range mods {
		k.Update(m, true)
	}
	info := k.Info(code)
	k.Update(code, true)
	k.Update(code, false)
	for _, m := range mods {
		k.Update(m, false)
	}
	return info.Char, info.Enter, info.Modifier
}

func TestUS(t *testing.T) {
	k := newKeymap(t, "us", "")
	if r, _, _ := press(k, kGrave, kLeftShift); r != '~' {
		t.Fatalf("Shift+grave = %q, want ~", r)
	}
	if r, _, _ := press(k, kComma); r != ',' {
		t.Fatalf("comma = %q", r)
	}
	if r, _, _ := press(k, kK); r != 'k' {
		t.Fatalf("k = %q", r)
	}
	if _, enter, _ := press(k, kEnter); !enter {
		t.Fatal("Enter not detected")
	}
	if _, _, mod := press(k, kLeftShift); !mod {
		t.Fatal("Shift not a modifier")
	}
}

func TestUSIntlDeadTilde(t *testing.T) {
	k := newKeymap(t, "us", "intl")
	if r, _, _ := press(k, kGrave, kLeftShift); r != '~' {
		t.Fatalf("us(intl) Shift+grave = %q, want ~ (dead_tilde)", r)
	}
}

func TestGermanTildeIsAltGrPlus(t *testing.T) {
	k := newKeymap(t, "de", "")
	if r, _, _ := press(k, kRightBrace, kRightAlt); r != '~' {
		t.Fatalf("de AltGr+plus = %q, want ~", r)
	}
	if _, _, mod := press(k, kRightAlt); !mod {
		t.Fatal("AltGr not a modifier")
	}
}

func TestFallback(t *testing.T) {
	k := &Keymap{fallback: &usFallback{}}
	if r, _, _ := press(k, kGrave, kLeftShift); r != '~' {
		t.Fatalf("fallback Shift+grave = %q", r)
	}
	if r, _, _ := press(k, kComma); r != ',' {
		t.Fatalf("fallback comma = %q", r)
	}
}
