package keymap

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

const maxFunctionKey = 20

var (
	ErrBlankBinding = errors.New("blank key binding")
	ErrInvalidKey   = errors.New("invalid key")
)

type KeyStroke string

type Sequence []KeyStroke

func (s Sequence) String() string {
	if len(s) == 0 {
		return ""
	}

	var b strings.Builder

	for i, stroke := range s {
		if i > 0 {
			b.WriteByte(' ')
		}

		b.WriteString(string(stroke))
	}

	return b.String()
}

func ParseSequence(spec string) (Sequence, error) {
	tokens := strings.Fields(spec)
	if len(tokens) == 0 {
		return nil, ErrBlankBinding
	}

	seq := make(Sequence, 0, len(tokens))
	for _, token := range tokens {
		stroke, err := ParseKeyStroke(token)
		if err != nil {
			return nil, err
		}

		seq = append(seq, stroke)
	}

	return seq, nil
}

func ParseKeyStroke(token string) (KeyStroke, error) {
	if token == "" {
		return "", ErrBlankBinding
	}

	mods, base, err := splitModifiers(token)
	if err != nil {
		return "", err
	}

	lower := strings.ToLower(base)
	if alias, ok := keyAliases[lower]; ok {
		base = alias
		lower = alias
	}

	if r, size := utf8.DecodeRuneInString(base); size == len(base) && r != utf8.RuneError {
		return parseRuneKey(token, mods, r)
	}

	return parseNamedKey(token, mods, lower)
}

func FromBubbleTeaKey(msg tea.KeyPressMsg) (KeyStroke, bool) {
	if msg.Code == 0 && msg.Text == "" {
		return "", false
	}

	if msg.Mod&(tea.ModMeta|tea.ModHyper|tea.ModSuper) != 0 {
		return "", false
	}

	if msg.Text != "" {
		if utf8.RuneCountInString(msg.Text) != 1 {
			return "", false
		}

		if msg.Mod&tea.ModCtrl == 0 {
			return textKeyStroke(msg.Text, msg.Mod)
		}
	}

	if msg.Code == tea.KeySpace {
		return spaceKeyStroke(msg.Mod)
	}

	stroke := msg.Keystroke()
	if stroke == "" {
		return "", false
	}

	if msg.Mod&tea.ModCtrl != 0 && msg.Mod&tea.ModAlt != 0 {
		// Bubble Tea v2 orders ctrl before alt; zgod's canonical form orders alt before ctrl.
		stroke = strings.Replace(stroke, "ctrl+alt+", "alt+ctrl+", 1)
	}

	parsed, err := ParseKeyStroke(stroke)
	if err != nil {
		return "", false
	}

	return parsed, true
}

func textKeyStroke(text string, mod tea.KeyMod) (KeyStroke, bool) {
	if text == " " {
		return spaceKeyStroke(mod)
	}

	stroke := text
	if mod&tea.ModAlt != 0 {
		stroke = "alt+" + stroke
	}

	parsed, err := ParseKeyStroke(stroke)
	if err != nil {
		return "", false
	}

	return parsed, true
}

func spaceKeyStroke(mod tea.KeyMod) (KeyStroke, bool) {
	if mod == 0 {
		return "space", true
	}

	if mod == tea.ModAlt {
		return "alt+space", true
	}

	return "", false
}

func IsPrintableText(msg tea.KeyPressMsg) bool {
	if msg.Mod&(tea.ModAlt|tea.ModCtrl|tea.ModMeta|tea.ModHyper|tea.ModSuper) != 0 {
		return false
	}

	return msg.Text != "" || msg.Code == tea.KeySpace
}

type modifier uint8

const (
	modifierCtrl modifier = 1 << iota
	modifierAlt
	modifierShift
)

var keyAliases = map[string]string{
	"escape":   "esc",
	"return":   "enter",
	"del":      "delete",
	"bs":       "backspace",
	"pageup":   "pgup",
	"pagedown": "pgdown",
}

func splitModifiers(token string) (modifier, string, error) {
	var mods modifier

	rest := token

	for {
		idx := strings.IndexByte(rest, '+')
		if idx <= 0 {
			break
		}

		name := rest[:idx]

		var mod modifier

		switch strings.ToLower(name) {
		case "ctrl":
			mod = modifierCtrl
		case "alt":
			mod = modifierAlt
		case "shift":
			mod = modifierShift
		default:
			return 0, "", invalidKeyError(token, "unknown modifier "+strconv.Quote(name))
		}

		if mods&mod != 0 {
			return 0, "", invalidKeyError(token, "duplicate modifier "+strconv.Quote(name))
		}

		mods |= mod
		rest = rest[idx+1:]
	}

	if rest == "" {
		return 0, "", invalidKeyError(token, "missing key")
	}

	return mods, rest, nil
}

func parseRuneKey(token string, mods modifier, r rune) (KeyStroke, error) {
	if !unicode.IsPrint(r) || unicode.IsSpace(r) {
		return "", invalidKeyError(token, "unsupported character")
	}

	switch {
	case mods&modifierCtrl != 0:
		if mods&modifierShift != 0 {
			return "", invalidKeyError(token, "ctrl+shift is not supported on letters")
		}

		name, err := controlRuneName(token, r)
		if err != nil {
			return "", err
		}

		if mods&modifierAlt != 0 {
			return KeyStroke("alt+ctrl+" + name), nil
		}

		return KeyStroke("ctrl+" + name), nil
	case mods&modifierShift != 0:
		if !unicode.IsLetter(r) {
			return "", invalidKeyError(token, "shift requires a letter or named key")
		}

		upper := string(unicode.ToUpper(r))
		if mods&modifierAlt != 0 {
			return KeyStroke("alt+" + upper), nil
		}

		return KeyStroke(upper), nil
	case mods&modifierAlt != 0:
		return KeyStroke("alt+" + string(r)), nil
	default:
		return KeyStroke(string(r)), nil
	}
}

func controlRuneName(token string, r rune) (string, error) {
	lower := unicode.ToLower(r)

	switch lower {
	case 'i':
		return "", invalidKeyError(token, "use tab instead of ctrl+i")
	case 'm':
		return "", invalidKeyError(token, "use enter instead of ctrl+m")
	case '[':
		return "", invalidKeyError(token, "use esc instead of ctrl+[")
	}

	if lower >= 'a' && lower <= 'z' {
		return string(lower), nil
	}

	switch lower {
	case '@', '\\', ']', '^', '_':
		return string(lower), nil
	}

	return "", invalidKeyError(token, "unsupported control key")
}

func parseNamedKey(token string, mods modifier, name string) (KeyStroke, error) {
	switch {
	case name == "space":
		return namedKeyResult(token, mods, name, modifierAlt)
	case name == "tab":
		return namedKeyResult(token, mods, name, modifierAlt|modifierShift)
	case isSimpleNamedKey(name):
		return namedKeyResult(token, mods, name, modifierAlt)
	case isDirectionalKey(name):
		return namedKeyResult(token, mods, name, modifierAlt|modifierCtrl|modifierShift)
	case name == "pgup" || name == "pgdown":
		return namedKeyResult(token, mods, name, modifierAlt|modifierCtrl)
	case isFunctionKey(name):
		return namedKeyResult(token, mods, name, modifierAlt)
	default:
		return "", invalidKeyError(token, fmt.Sprintf("unknown key %q", name))
	}
}

func namedKeyResult(
	token string,
	mods modifier,
	name string,
	allowed modifier,
) (KeyStroke, error) {
	if mods&^allowed != 0 {
		return "", invalidKeyError(token, "unsupported modifier combination")
	}

	return KeyStroke(modifierPrefix(mods) + name), nil
}

func modifierPrefix(mods modifier) string {
	var b strings.Builder

	if mods&modifierAlt != 0 {
		b.WriteString("alt+")
	}

	if mods&modifierCtrl != 0 {
		b.WriteString("ctrl+")
	}

	if mods&modifierShift != 0 {
		b.WriteString("shift+")
	}

	return b.String()
}

func isSimpleNamedKey(name string) bool {
	switch name {
	case "enter", "esc", "backspace", "delete", "insert":
		return true
	default:
		return false
	}
}

func isDirectionalKey(name string) bool {
	switch name {
	case "up", "down", "left", "right", "home", "end":
		return true
	default:
		return false
	}
}

func isFunctionKey(name string) bool {
	digits, ok := strings.CutPrefix(name, "f")
	if !ok {
		return false
	}

	n, err := strconv.Atoi(digits)
	if err != nil {
		return false
	}

	return n >= 1 && n <= maxFunctionKey && strconv.Itoa(n) == digits
}

func invalidKeyError(token string, reason string) error {
	return fmt.Errorf("%w %q: %s", ErrInvalidKey, token, reason)
}
