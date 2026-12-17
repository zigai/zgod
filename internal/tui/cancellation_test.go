package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zigai/zgod/internal/config"
)

func TestInterruptBypassesTransientViews(t *testing.T) {
	for _, overlay := range []string{"help", "preview", "none"} {
		t.Run(overlay, func(t *testing.T) {
			m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
			m.showHelp = overlay == "help"
			m.showPreview = overlay == "preview"

			_, command := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
			if command == nil || !m.Interrupted() || !m.Canceled() || m.View() != "" {
				t.Fatalf("Ctrl-C did not terminate %s: %+v", overlay, m)
			}

			if _, ok := command().(tea.QuitMsg); !ok {
				t.Fatal("Ctrl-C did not issue quit")
			}
		})
	}
}

func TestRebindingGlobalInterruptChangesInterruptKey(t *testing.T) {
	cfg := config.Default()
	cfg.Keys.Global["interrupt"] = []string{"ctrl+x"}

	m := NewModel(cfg, nil, ModelOptions{Height: 10})

	_, command := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
	if command != nil || m.quitting || m.Interrupted() || m.Canceled() {
		t.Fatal("old interrupt key must no longer interrupt")
	}

	m.showHelp = true

	_, command = m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlC})
	if command != nil || !m.showHelp || m.Interrupted() {
		t.Fatal("old interrupt key must not affect help overlay")
	}

	_, command = m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlX})
	if command == nil || !m.Interrupted() || !m.Canceled() || m.View() != "" {
		t.Fatal("rebound interrupt key did not interrupt")
	}

	if _, ok := command().(tea.QuitMsg); !ok {
		t.Fatal("rebound interrupt did not issue quit")
	}
}

func TestNarrowTerminalShowsResizeNotice(t *testing.T) {
	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	_, _ = m.Update(tea.WindowSizeMsg{Width: 30, Height: 22})

	view := m.View()
	if !strings.Contains(view, "Widen terminal") || lipgloss.Width(view) > 30 {
		t.Fatalf("narrow viewport=%q", view)
	}

	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	if strings.Contains(m.View(), "Widen terminal") {
		t.Fatal("resize notice remained after widening")
	}
}

func TestEOFAndViewerQuitPreserveSearchTyping(t *testing.T) {
	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})

	_, command := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlD})
	if command == nil || !m.Canceled() || m.Interrupted() {
		t.Fatal("empty Ctrl-D must cancel without SIGINT")
	}

	m = NewModel(config.Default(), nil, ModelOptions{Height: 10})

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if m.quitting || m.input.Value() != "q" {
		t.Fatal("q must remain searchable text")
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if m.showHelp || m.input.Value() != "q?" {
		t.Fatalf(
			"question mark must remain searchable text: showHelp=%v value=%q",
			m.showHelp,
			m.input.Value(),
		)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyF1})
	if !m.showHelp {
		t.Fatal("f1 must open help overlay")
	}
}

func TestHelpOverlayDismissalKeys(t *testing.T) {
	keys := []tea.KeyMsg{
		{Type: tea.KeyEsc},
		{Type: tea.KeyRunes, Runes: []rune{'q'}},
		{Type: tea.KeyF1},
	}

	for _, key := range keys {
		m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
		m.showHelp = true

		_, command := m.handleKey(key)
		if command != nil || m.quitting || m.Canceled() || m.showHelp {
			t.Fatalf("key %s must close help without canceling", key.String())
		}
	}
}

func TestHelpOverlayIgnoresUnboundKey(t *testing.T) {
	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	m.showHelp = true

	_, command := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	if command != nil || m.quitting || m.Canceled() || !m.showHelp {
		t.Fatal("unbound key must not dismiss help overlay")
	}
}

func TestPreviewOverlayDismissalKeys(t *testing.T) {
	keys := []tea.KeyMsg{
		{Type: tea.KeyEsc},
		{Type: tea.KeyRunes, Runes: []rune{'q'}},
		{Type: tea.KeyRunes, Runes: []rune{'p'}, Alt: true},
	}

	for _, key := range keys {
		m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
		m.showPreview = true
		m.previewCommand = "echo a\necho b"

		_, command := m.handleKey(key)
		if command != nil || m.quitting || m.Canceled() || m.showPreview {
			t.Fatalf("key %s must close preview without canceling", key.String())
		}

		if m.previewCommand != "" {
			t.Fatalf("previewCommand after close = %q, want empty", m.previewCommand)
		}
	}
}

func TestPreviewOverlayIgnoresUnboundKey(t *testing.T) {
	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	m.showPreview = true
	m.previewCommand = "echo a\necho b"

	_, command := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'z'}})
	if command != nil || m.quitting || m.Canceled() || !m.showPreview {
		t.Fatal("unbound key must not dismiss preview overlay")
	}
}
