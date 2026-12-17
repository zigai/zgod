package tui

import (
	"errors"
	"unicode"
	"unicode/utf8"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

var (
	writeClipboard    = clipboard.WriteAll
	errClipboardWrite = errors.New("clipboard write failed")
)

func copyToClipboard(text string) error {
	if err := writeClipboard(text); err != nil {
		return errors.Join(errClipboardWrite, err)
	}

	return nil
}

func sanitizeQueryRunes(runes []rune) []rune {
	out := make([]rune, 0, len(runes))

	for _, r := range runes {
		switch {
		case r == utf8.RuneError:
			continue
		case r == '\r' || r == '\n' || r == '\t':
			out = append(out, ' ')
		case unicode.IsControl(r):
			continue
		default:
			out = append(out, r)
		}
	}

	return out
}

func (m *Model) queryRunes() []rune {
	return []rune(m.input.Value())
}

func (m *Model) setQueryRunes(runes []rune, cursor int) {
	cursor = min(max(cursor, 0), len(runes))
	value := string(runes)
	changed := value != m.input.Value()
	m.input.SetValue(value)
	m.input.SetCursor(cursor)

	if changed {
		m.updateMatches()
	}
}

func (m *Model) insertQueryRunes(runes []rune) {
	insert := sanitizeQueryRunes(runes)
	if len(insert) == 0 {
		return
	}

	current := m.queryRunes()
	pos := min(max(m.input.Position(), 0), len(current))

	if m.input.CharLimit > 0 {
		available := m.input.CharLimit - len(current)
		if available <= 0 {
			return
		}

		if len(insert) > available {
			insert = insert[:available]
		}
	}

	next := make([]rune, 0, len(current)+len(insert))
	next = append(next, current[:pos]...)
	next = append(next, insert...)
	next = append(next, current[pos:]...)
	m.setQueryRunes(next, pos+len(insert))
}

func (m *Model) inputCursorLeft() {
	pos := m.input.Position()
	if pos > 0 {
		m.input.SetCursor(pos - 1)
	}
}

func (m *Model) inputCursorRight() {
	if m.input.Position() < len(m.queryRunes()) {
		m.input.SetCursor(m.input.Position() + 1)
	}
}

func (m *Model) inputWordLeft() {
	runes := m.queryRunes()
	i := min(max(m.input.Position(), 0), len(runes))

	for i > 0 && unicode.IsSpace(runes[i-1]) {
		i--
	}

	for i > 0 && !unicode.IsSpace(runes[i-1]) {
		i--
	}

	m.input.SetCursor(i)
}

func (m *Model) inputWordRight() {
	runes := m.queryRunes()
	i := min(max(m.input.Position(), 0), len(runes))

	for i < len(runes) && unicode.IsSpace(runes[i]) {
		i++
	}

	for i < len(runes) && !unicode.IsSpace(runes[i]) {
		i++
	}

	m.input.SetCursor(i)
}

func (m *Model) inputLineStart() {
	m.input.SetCursor(0)
}

func (m *Model) inputLineEnd() {
	m.input.SetCursor(len(m.queryRunes()))
}

func spliceRunes(runes []rune, start int, end int) []rune {
	out := make([]rune, 0, len(runes)-(end-start))
	out = append(out, runes[:start]...)
	out = append(out, runes[end:]...)

	return out
}

func (m *Model) inputDeleteCharBackward() {
	runes := m.queryRunes()

	pos := min(max(m.input.Position(), 0), len(runes))
	if pos == 0 {
		return
	}

	m.setQueryRunes(spliceRunes(runes, pos-1, pos), pos-1)
}

func (m *Model) inputDeleteCharForward() {
	runes := m.queryRunes()

	pos := min(max(m.input.Position(), 0), len(runes))
	if pos >= len(runes) {
		return
	}

	m.setQueryRunes(spliceRunes(runes, pos, pos+1), pos)
}

func (m *Model) inputDeleteWordBackward() {
	runes := m.queryRunes()

	pos := min(max(m.input.Position(), 0), len(runes))
	if pos == 0 {
		return
	}

	i := pos
	for i > 0 && unicode.IsSpace(runes[i-1]) {
		i--
	}

	for i > 0 && !unicode.IsSpace(runes[i-1]) {
		i--
	}

	m.setQueryRunes(spliceRunes(runes, i, pos), i)
}

func (m *Model) inputDeleteWordForward() {
	runes := m.queryRunes()

	pos := min(max(m.input.Position(), 0), len(runes))
	if pos >= len(runes) {
		return
	}

	i := pos
	for i < len(runes) && unicode.IsSpace(runes[i]) {
		i++
	}

	for i < len(runes) && !unicode.IsSpace(runes[i]) {
		i++
	}

	m.setQueryRunes(spliceRunes(runes, pos, i), pos)
}

func (m *Model) inputDeleteToStart() {
	runes := m.queryRunes()

	pos := min(max(m.input.Position(), 0), len(runes))
	if pos == 0 {
		return
	}

	m.setQueryRunes(runes[pos:], 0)
}

func (m *Model) inputDeleteToEnd() {
	runes := m.queryRunes()

	pos := min(max(m.input.Position(), 0), len(runes))
	if pos >= len(runes) {
		return
	}

	m.setQueryRunes(runes[:pos], pos)
}

func (m *Model) inputClear() {
	if m.input.Value() == "" {
		return
	}

	m.setQueryRunes(nil, 0)
}

func (m *Model) inputPaste() tea.Cmd {
	return textinput.Paste
}
