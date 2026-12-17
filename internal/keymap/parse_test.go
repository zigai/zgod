package keymap

import (
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func runeKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: false, Paste: false}
}

func altRuneKey(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: true, Paste: false}
}

func specialKey(keyType tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: keyType, Runes: nil, Alt: false, Paste: false}
}

func altSpecialKey(keyType tea.KeyType) tea.KeyMsg {
	return tea.KeyMsg{Type: keyType, Runes: nil, Alt: true, Paste: false}
}

func TestParseKeyStrokeAcceptsCanonicalForms(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"a":                 "a",
		"A":                 "A",
		"?":                 "?",
		"/":                 "/",
		".":                 ".",
		",":                 ",",
		"+":                 "+",
		"G":                 "G",
		"é":                 "é",
		"ctrl+c":            "ctrl+c",
		"Ctrl+C":            "ctrl+c",
		"ALT+P":             "alt+P",
		"alt+p":             "alt+p",
		"alt+a":             "alt+a",
		"alt+G":             "alt+G",
		"alt+shift+g":       "alt+G",
		"alt+shift+G":       "alt+G",
		"shift+g":           "G",
		"shift+G":           "G",
		"ctrl+h":            "ctrl+h",
		"ctrl+j":            "ctrl+j",
		"ctrl+@":            "ctrl+@",
		"ctrl+\\":           "ctrl+\\",
		"ctrl+]":            "ctrl+]",
		"ctrl+^":            "ctrl+^",
		"ctrl+_":            "ctrl+_",
		"ctrl+alt+x":        "alt+ctrl+x",
		"alt+ctrl+x":        "alt+ctrl+x",
		"alt+ctrl+A":        "alt+ctrl+a",
		"space":             "space",
		"SPACE":             "space",
		"alt+space":         "alt+space",
		"tab":               "tab",
		"shift+tab":         "shift+tab",
		"SHIFT+Tab":         "shift+tab",
		"alt+shift+tab":     "alt+shift+tab",
		"enter":             "enter",
		"esc":               "esc",
		"backspace":         "backspace",
		"delete":            "delete",
		"insert":            "insert",
		"up":                "up",
		"down":              "down",
		"left":              "left",
		"right":             "right",
		"home":              "home",
		"end":               "end",
		"pgup":              "pgup",
		"pgdown":            "pgdown",
		"f1":                "f1",
		"F12":               "f12",
		"f20":               "f20",
		"ctrl+up":           "ctrl+up",
		"ctrl+down":         "ctrl+down",
		"ctrl+left":         "ctrl+left",
		"ctrl+right":        "ctrl+right",
		"ctrl+home":         "ctrl+home",
		"ctrl+end":          "ctrl+end",
		"ctrl+pgup":         "ctrl+pgup",
		"ctrl+pgdown":       "ctrl+pgdown",
		"shift+up":          "shift+up",
		"shift+down":        "shift+down",
		"shift+left":        "shift+left",
		"shift+right":       "shift+right",
		"shift+home":        "shift+home",
		"shift+end":         "shift+end",
		"ctrl+shift+up":     "ctrl+shift+up",
		"ctrl+shift+down":   "ctrl+shift+down",
		"ctrl+shift+left":   "ctrl+shift+left",
		"ctrl+shift+right":  "ctrl+shift+right",
		"ctrl+shift+home":   "ctrl+shift+home",
		"ctrl+shift+end":    "ctrl+shift+end",
		"alt+up":            "alt+up",
		"alt+ctrl+up":       "alt+ctrl+up",
		"alt+ctrl+shift+up": "alt+ctrl+shift+up",
		"alt+shift+up":      "alt+shift+up",
		"alt+pgup":          "alt+pgup",
		"alt+f1":            "alt+f1",
		"alt+backspace":     "alt+backspace",
		"alt+delete":        "alt+delete",
		"escape":            "esc",
		"Esc":               "esc",
		"return":            "enter",
		"del":               "delete",
		"bs":                "backspace",
		"pageup":            "pgup",
		"PageDown":          "pgdown",
	}

	for in, want := range tests {
		got, err := ParseKeyStroke(in)
		if err != nil || string(got) != want {
			t.Errorf("ParseKeyStroke(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestParseKeyStrokeRejectsInvalidForms(t *testing.T) {
	t.Parallel()

	tests := []string{
		"foobar",
		"arrow_up",
		"ctrl+",
		"ctrl+ctrl+a",
		"ctrl+alt+alt+a",
		"hyper+a",
		"meta+a",
		"ctrl+1",
		"ctrl+shift+a",
		"ctrl+shift+A",
		"ctrl+tab",
		"ctrl+shift+tab",
		"ctrl+enter",
		"ctrl+space",
		"shift+space",
		"shift+1",
		"shift+?",
		"shift+pgup",
		"shift+pgdown",
		"ctrl+f1",
		"f0",
		"f21",
		"f01",
		"f1x",
		"a+b",
		"++",
		"\x01",
		"\u200b",
		"ctrl+?",
		"ctrl+é",
		"ctrl+alt+i",
		"ctrl+alt+m",
		"ctrl+alt+[",
	}

	for _, in := range tests {
		if _, err := ParseKeyStroke(in); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ParseKeyStroke(%q) error = %v, want ErrInvalidKey", in, err)
		}
	}

	if _, err := ParseKeyStroke(""); !errors.Is(err, ErrBlankBinding) {
		t.Errorf("ParseKeyStroke(\"\") error = %v, want ErrBlankBinding", err)
	}
}

func TestParseKeyStrokeHintsAtAliasForCollapsedControls(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"ctrl+i":     "tab",
		"ctrl+I":     "tab",
		"ctrl+m":     "enter",
		"ctrl+M":     "enter",
		"ctrl+[":     "esc",
		"alt+ctrl+i": "tab",
		"alt+ctrl+m": "enter",
		"alt+ctrl+[": "esc",
	}

	for in, alias := range tests {
		_, err := ParseKeyStroke(in)
		if !errors.Is(err, ErrInvalidKey) {
			t.Errorf("ParseKeyStroke(%q) error = %v, want ErrInvalidKey", in, err)
			continue
		}

		if !strings.Contains(err.Error(), alias) {
			t.Errorf("ParseKeyStroke(%q) error %q should suggest %q", in, err, alias)
		}
	}
}

func TestParseSequence(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"g":                  "g",
		"g g":                "g g",
		"  ctrl+X   Shift+A": "ctrl+x A",
		"ctrl+k\tctrl+c":     "ctrl+k ctrl+c",
		"g +":                "g +",
		"home g g":           "home g g",
	}

	for in, want := range tests {
		seq, err := ParseSequence(in)
		if err != nil || seq.String() != want {
			t.Errorf("ParseSequence(%q) = %q, %v; want %q", in, seq, err, want)
		}
	}

	for _, blank := range []string{"", "   ", "\t\n"} {
		if _, err := ParseSequence(blank); !errors.Is(err, ErrBlankBinding) {
			t.Errorf("ParseSequence(%q) error = %v, want ErrBlankBinding", blank, err)
		}
	}

	if _, err := ParseSequence("g foobar"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("ParseSequence with bad token error = %v, want ErrInvalidKey", err)
	}
}

func TestSequenceEmptyString(t *testing.T) {
	t.Parallel()

	var seq Sequence
	if got := seq.String(); got != "" {
		t.Errorf("empty Sequence.String() = %q, want empty", got)
	}
}

func TestFromBubbleTeaKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		msg  tea.KeyMsg
		want KeyStroke
		ok   bool
	}{
		{name: "rune", msg: runeKey('a'), want: "a", ok: true},
		{name: "shifted rune", msg: runeKey('A'), want: "A", ok: true},
		{name: "alt rune", msg: altRuneKey('a'), want: "alt+a", ok: true},
		{name: "alt upper rune", msg: altRuneKey('G'), want: "alt+G", ok: true},
		{name: "space", msg: specialKey(tea.KeySpace), want: "space", ok: true},
		{name: "alt space", msg: altSpecialKey(tea.KeySpace), want: "alt+space", ok: true},
		{name: "enter", msg: specialKey(tea.KeyEnter), want: "enter", ok: true},
		{name: "esc", msg: specialKey(tea.KeyEsc), want: "esc", ok: true},
		{name: "tab", msg: specialKey(tea.KeyTab), want: "tab", ok: true},
		{name: "shift tab", msg: specialKey(tea.KeyShiftTab), want: "shift+tab", ok: true},
		{name: "backspace", msg: specialKey(tea.KeyBackspace), want: "backspace", ok: true},
		{name: "delete", msg: specialKey(tea.KeyDelete), want: "delete", ok: true},
		{name: "insert", msg: specialKey(tea.KeyInsert), want: "insert", ok: true},
		{name: "up", msg: specialKey(tea.KeyUp), want: "up", ok: true},
		{name: "alt up", msg: altSpecialKey(tea.KeyUp), want: "alt+up", ok: true},
		{name: "ctrl c", msg: specialKey(tea.KeyCtrlC), want: "ctrl+c", ok: true},
		{name: "alt ctrl a", msg: altSpecialKey(tea.KeyCtrlA), want: "alt+ctrl+a", ok: true},
		{name: "ctrl up", msg: specialKey(tea.KeyCtrlUp), want: "ctrl+up", ok: true},
		{
			name: "ctrl shift up",
			msg:  specialKey(tea.KeyCtrlShiftUp),
			want: "ctrl+shift+up",
			ok:   true,
		},
		{name: "f1", msg: specialKey(tea.KeyF1), want: "f1", ok: true},
		{name: "f20", msg: specialKey(tea.KeyF20), want: "f20", ok: true},
		{
			name: "paste single rune",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}, Alt: false, Paste: true},
			want: "",
			ok:   false,
		},
		{
			name: "paste alt rune",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}, Alt: true, Paste: true},
			want: "",
			ok:   false,
		},
		{
			name: "multi rune ime",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a', 'b'}, Alt: false, Paste: false},
			want: "",
			ok:   false,
		},
		{
			name: "empty runes",
			msg:  tea.KeyMsg{Type: tea.KeyRunes, Runes: nil, Alt: false, Paste: false},
			want: "",
			ok:   false,
		},
		{
			name: "unknown key type",
			msg:  tea.KeyMsg{Type: tea.KeyType(9999), Runes: nil, Alt: false, Paste: false},
			want: "",
			ok:   false,
		},
	}

	for _, tt := range tests {
		got, ok := FromBubbleTeaKey(tt.msg)
		if ok != tt.ok || got != tt.want {
			t.Errorf("%s: FromBubbleTeaKey(%+v) = %q, %v; want %q, %v",
				tt.name, tt.msg, got, ok, tt.want, tt.ok)
		}

		if ok {
			parsed, err := ParseKeyStroke(string(got))
			if err != nil || parsed != got {
				t.Errorf("%s: FromBubbleTeaKey produced non-round-tripping %q: %v",
					tt.name, got, err)
			}
		}
	}
}

func TestIsPrintableText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		msg  tea.KeyMsg
		want bool
	}{
		{name: "rune", msg: runeKey('a'), want: true},
		{name: "space", msg: specialKey(tea.KeySpace), want: true},
		{name: "alt rune", msg: altRuneKey('a'), want: false},
		{name: "alt space", msg: altSpecialKey(tea.KeySpace), want: false},
		{name: "enter", msg: specialKey(tea.KeyEnter), want: false},
		{name: "ctrl c", msg: specialKey(tea.KeyCtrlC), want: false},
	}

	for _, tt := range tests {
		if got := IsPrintableText(tt.msg); got != tt.want {
			t.Errorf("%s: IsPrintableText = %v, want %v", tt.name, got, tt.want)
		}
	}
}
