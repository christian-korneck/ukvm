package hid

// Linux evdev key codes (linux/input-event-codes.h) used by ukvm.
const (
	KeyEsc        = 1
	KeyEnter      = 28
	KeyLeftCtrl   = 29
	KeyLeftShift  = 42
	KeyGrave      = 41
	KeyComma      = 51
	KeyRightShift = 54
	KeyLeftAlt    = 56
	KeyCapsLock   = 58
	KeyKPEnter    = 96
	KeyRightCtrl  = 97
	KeyRightAlt   = 100
	KeyLeftMeta   = 125
	KeyRightMeta  = 126

	BtnLeft    = 0x110
	BtnRight   = 0x111
	BtnMiddle  = 0x112
	BtnSide    = 0x113
	BtnExtra   = 0x114
	BtnForward = 0x115
	BtnBack    = 0x116
)

// keyboardUsage maps evdev key codes to USB HID Keyboard/Keypad page
// usages (the inverse of the kernel's hid-input table). Keys that could
// power off or suspend the remote (KEY_POWER, KEY_SLEEP, ...) are
// deliberately absent.
var keyboardUsage = map[uint16]byte{
	1:   0x29, // ESC
	2:   0x1E, // 1
	3:   0x1F, // 2
	4:   0x20, // 3
	5:   0x21, // 4
	6:   0x22, // 5
	7:   0x23, // 6
	8:   0x24, // 7
	9:   0x25, // 8
	10:  0x26, // 9
	11:  0x27, // 0
	12:  0x2D, // MINUS
	13:  0x2E, // EQUAL
	14:  0x2A, // BACKSPACE
	15:  0x2B, // TAB
	16:  0x14, // Q
	17:  0x1A, // W
	18:  0x08, // E
	19:  0x15, // R
	20:  0x17, // T
	21:  0x1C, // Y
	22:  0x18, // U
	23:  0x0C, // I
	24:  0x12, // O
	25:  0x13, // P
	26:  0x2F, // LEFTBRACE
	27:  0x30, // RIGHTBRACE
	28:  0x28, // ENTER
	29:  0xE0, // LEFTCTRL
	30:  0x04, // A
	31:  0x16, // S
	32:  0x07, // D
	33:  0x09, // F
	34:  0x0A, // G
	35:  0x0B, // H
	36:  0x0D, // J
	37:  0x0E, // K
	38:  0x0F, // L
	39:  0x33, // SEMICOLON
	40:  0x34, // APOSTROPHE
	41:  0x35, // GRAVE
	42:  0xE1, // LEFTSHIFT
	43:  0x31, // BACKSLASH
	44:  0x1D, // Z
	45:  0x1B, // X
	46:  0x06, // C
	47:  0x19, // V
	48:  0x05, // B
	49:  0x11, // N
	50:  0x10, // M
	51:  0x36, // COMMA
	52:  0x37, // DOT
	53:  0x38, // SLASH
	54:  0xE5, // RIGHTSHIFT
	55:  0x55, // KPASTERISK
	56:  0xE2, // LEFTALT
	57:  0x2C, // SPACE
	58:  0x39, // CAPSLOCK
	59:  0x3A, // F1
	60:  0x3B, // F2
	61:  0x3C, // F3
	62:  0x3D, // F4
	63:  0x3E, // F5
	64:  0x3F, // F6
	65:  0x40, // F7
	66:  0x41, // F8
	67:  0x42, // F9
	68:  0x43, // F10
	69:  0x53, // NUMLOCK
	70:  0x47, // SCROLLLOCK
	71:  0x5F, // KP7
	72:  0x60, // KP8
	73:  0x61, // KP9
	74:  0x56, // KPMINUS
	75:  0x5C, // KP4
	76:  0x5D, // KP5
	77:  0x5E, // KP6
	78:  0x57, // KPPLUS
	79:  0x59, // KP1
	80:  0x5A, // KP2
	81:  0x5B, // KP3
	82:  0x62, // KP0
	83:  0x63, // KPDOT
	85:  0x94, // ZENKAKUHANKAKU (LANG5)
	86:  0x64, // 102ND (ISO key next to left shift)
	87:  0x44, // F11
	88:  0x45, // F12
	89:  0x87, // RO (International1)
	90:  0x92, // KATAKANA (LANG3)
	91:  0x93, // HIRAGANA (LANG4)
	92:  0x8A, // HENKAN (International4)
	93:  0x88, // KATAKANAHIRAGANA (International2)
	94:  0x8B, // MUHENKAN (International5)
	95:  0x8C, // KPJPCOMMA (International6)
	96:  0x58, // KPENTER
	97:  0xE4, // RIGHTCTRL
	98:  0x54, // KPSLASH
	99:  0x46, // SYSRQ / PrintScreen
	100: 0xE6, // RIGHTALT
	102: 0x4A, // HOME
	103: 0x52, // UP
	104: 0x4B, // PAGEUP
	105: 0x50, // LEFT
	106: 0x4F, // RIGHT
	107: 0x4D, // END
	108: 0x51, // DOWN
	109: 0x4E, // PAGEDOWN
	110: 0x49, // INSERT
	111: 0x4C, // DELETE
	117: 0x67, // KPEQUAL
	118: 0xD7, // KPPLUSMINUS
	119: 0x48, // PAUSE
	121: 0x85, // KPCOMMA
	122: 0x90, // HANGEUL (LANG1)
	123: 0x91, // HANJA (LANG2)
	124: 0x89, // YEN (International3)
	125: 0xE3, // LEFTMETA
	126: 0xE7, // RIGHTMETA
	127: 0x65, // COMPOSE (Application)
	128: 0x78, // STOP
	129: 0x79, // AGAIN
	130: 0x76, // PROPS (Menu)
	131: 0x7A, // UNDO
	132: 0x77, // FRONT (Select)
	133: 0x7C, // COPY
	134: 0x74, // OPEN (Execute)
	135: 0x7D, // PASTE
	136: 0x7E, // FIND
	137: 0x7B, // CUT
	138: 0x75, // HELP
	139: 0x65, // MENU (Application)
	179: 0xB6, // KPLEFTPAREN
	180: 0xB7, // KPRIGHTPAREN
	183: 0x68, // F13
	184: 0x69, // F14
	185: 0x6A, // F15
	186: 0x6B, // F16
	187: 0x6C, // F17
	188: 0x6D, // F18
	189: 0x6E, // F19
	190: 0x6F, // F20
	191: 0x70, // F21
	192: 0x71, // F22
	193: 0x72, // F23
	194: 0x73, // F24
}

// consumerUsage maps evdev media keys to USB HID Consumer page usages.
var consumerUsage = map[uint16]uint16{
	113: 0x00E2, // MUTE
	114: 0x00EA, // VOLUMEDOWN
	115: 0x00E9, // VOLUMEUP
	161: 0x00B8, // EJECTCD
	163: 0x00B5, // NEXTSONG
	164: 0x00CD, // PLAYPAUSE
	165: 0x00B6, // PREVIOUSSONG
	166: 0x00B7, // STOPCD
	168: 0x00B4, // REWIND
	200: 0x00B0, // PLAYCD
	201: 0x00B1, // PAUSECD
	208: 0x00B3, // FASTFORWARD
	224: 0x0070, // BRIGHTNESSDOWN
	225: 0x006F, // BRIGHTNESSUP
}

// KeyboardUsage returns the HID keyboard usage for an evdev key code.
func KeyboardUsage(code uint16) (byte, bool) {
	u, ok := keyboardUsage[code]
	return u, ok
}

// ConsumerUsage returns the HID consumer usage for an evdev key code.
func ConsumerUsage(code uint16) (uint16, bool) {
	u, ok := consumerUsage[code]
	return u, ok
}

// ButtonBit returns the HID button bit for an evdev button code.
func ButtonBit(code uint16) (byte, bool) {
	switch code {
	case BtnLeft:
		return 1 << 0, true
	case BtnRight:
		return 1 << 1, true
	case BtnMiddle:
		return 1 << 2, true
	case BtnSide, BtnBack:
		return 1 << 3, true
	case BtnExtra, BtnForward:
		return 1 << 4, true
	}
	return 0, false
}
