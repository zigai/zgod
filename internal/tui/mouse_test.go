package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/match"
)

func TestHandleMouseWheelMovesCursor(t *testing.T) {
	t.Parallel()

	m := testMouseModel(4, 5)
	m.cursor = 1
	x, y := testMouseBodyCell(m, 2, testMouseFirstResultBodyY(m))

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonWheelUp,
		Action: tea.MouseActionPress,
	})

	if got, want := m.cursor, 0; got != want {
		t.Fatalf("cursor after wheel up = %d, want %d", got, want)
	}

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonWheelDown,
		Action: tea.MouseActionPress,
	})

	if got, want := m.cursor, 1; got != want {
		t.Fatalf("cursor after wheel down = %d, want %d", got, want)
	}
}

func TestHandleMouseClickResultSelectsAndQuits(t *testing.T) {
	t.Parallel()

	m := testMouseModel(4, 5)
	x, y := testMouseBodyCell(m, 2, testMouseFirstResultBodyY(m)+1)

	_, cmd := m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})

	if got, want := m.cursor, 1; got != want {
		t.Fatalf("cursor after result click = %d, want %d", got, want)
	}

	if got, want := m.Selected(), "command 1"; got != want {
		t.Fatalf("Selected() after result click = %q, want %q", got, want)
	}

	if !m.quitting {
		t.Fatal("quitting after result click = false, want true")
	}

	if cmd == nil {
		t.Fatal("mouse result click returned nil command, want tea.Quit")
	}

	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Fatalf("mouse result click command = %T, want tea.QuitMsg", msg)
	}
}

func TestHandleMouseHoverSelectsResult(t *testing.T) {
	t.Parallel()

	m := testMouseModel(5, 6)
	x, y := testMouseBodyCell(m, 2, testMouseFirstResultBodyY(m)+2)

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonNone,
		Action: tea.MouseActionMotion,
	})

	if got, want := m.cursor, 2; got != want {
		t.Fatalf("cursor after result hover = %d, want %d", got, want)
	}

	if m.Selected() != "" {
		t.Fatalf("Selected() after result hover = %q, want empty", m.Selected())
	}
}

func TestHandleMouseFooterShortcutCyclesMode(t *testing.T) {
	t.Parallel()

	m := testMouseModel(2, 4)
	m.width = 200
	m.input.Width = max(m.width-4, 1)
	m.terminalHeight = 24
	x, y := testMouseBodyCell(
		m,
		testMouseFooterShortcutBodyX(t, m, keymap.ActionSearchModeNext),
		m.footerBodyY(),
	)

	_, cmd := m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})

	if cmd != nil {
		t.Fatalf("mode shortcut returned command %T, want nil", cmd)
	}

	if got, want := m.mode, match.ModeGlob; got != want {
		t.Fatalf("mode after footer shortcut click = %v, want %v", got, want)
	}
}

func TestHandleMouseInputClickMovesCursor(t *testing.T) {
	t.Parallel()

	m := testMouseModel(0, 4)
	m.input.SetValue("abcdef")
	m.input.SetCursor(0)

	bounds, ok := m.mouseInputBounds()
	if !ok {
		t.Fatal("mouseInputBounds() = false, want true")
	}

	x, y := testMouseBodyCell(m, bounds.x+3, bounds.y)
	_, cmd := m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})

	if cmd != nil {
		t.Fatalf("input click returned command %T, want nil", cmd)
	}

	if got, want := m.input.Position(), 3; got != want {
		t.Fatalf("input cursor after click = %d, want %d", got, want)
	}
}

func TestHandleMouseHoverHighlightsFooterShortcut(t *testing.T) {
	t.Parallel()

	m := testMouseModel(2, 4)
	m.width = 200
	m.input.Width = max(m.width-4, 1)
	m.terminalHeight = 24
	x, y := testMouseBodyCell(
		m,
		testMouseFooterShortcutBodyX(t, m, keymap.ActionSearchModeNext),
		m.footerBodyY(),
	)

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonNone,
		Action: tea.MouseActionMotion,
	})

	if got, want := m.hoveredFooterAction, keymap.ActionSearchModeNext; got != want {
		t.Fatalf("hoveredFooterAction = %v, want %v", got, want)
	}

	_ = m.renderFooterLeft(m.width)
	if got, want := m.footerCache.hoveredAction, keymap.ActionSearchModeNext; got != want {
		t.Fatalf("footerCache.hoveredAction = %v, want %v", got, want)
	}
}

func TestHandleMouseClickIndicatorSetsMode(t *testing.T) {
	t.Parallel()

	m := testMouseModel(2, 4)
	m.width = 200
	m.input.Width = max(m.width-4, 1)
	m.terminalHeight = 24
	x, y := testMouseBodyCell(m, testMouseIndicatorBodyX(t, m, keymap.ActionSearchModeGlob), 0)

	_, cmd := m.handleMouse(tea.MouseMsg{
		X:      x,
		Y:      y,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})

	if cmd != nil {
		t.Fatalf("indicator click returned command %T, want nil", cmd)
	}

	if got, want := m.mode, match.ModeGlob; got != want {
		t.Fatalf("mode after indicator click = %v, want %v", got, want)
	}
}

func testMouseModel(entryCount int, height int) *Model {
	cfg := config.Default()
	m := NewModel(cfg, nil, ModelOptions{Height: height})
	m.loadingHistory = false
	m.historyComplete = true
	m.terminalHeight = 24

	m.displayEntries = make([]history.ScoredEntry, entryCount)
	for i := range entryCount {
		m.displayEntries[i] = history.ScoredEntry{
			Entry: db.HistoryEntry{
				ID:      int64(i + 1),
				Command: fmt.Sprintf("command %d", i),
			},
		}
	}

	return m
}

func testMouseBodyCell(m *Model, bodyX int, bodyY int) (int, int) {
	layout := m.panelLayout()
	return layout.bodyOriginX + bodyX, layout.originY + layout.bodyOriginY + bodyY
}

func testMouseFirstResultBodyY(m *Model) int {
	layout := m.panelLayout()

	headerRows := resultsHeaderRows
	if layout.resultsRows <= resultsHeaderRows {
		headerRows = 0
	}

	return layout.resultsStartY + headerRows
}

func testMouseFooterShortcutBodyX(t *testing.T, m *Model, action keymap.Action) int {
	t.Helper()

	x := 1

	for _, shortcut := range m.footerShortcuts() {
		if shortcut.action == action {
			return x
		}

		x += m.footerShortcutWidth(shortcut) + 2
	}

	t.Fatalf("footer shortcut action %v not found", action)

	return 0
}

func testMouseIndicatorBodyX(t *testing.T, m *Model, action keymap.Action) int {
	t.Helper()

	pills := m.visibleIndicatorPills(m.width)
	x := m.indicatorStartX(m.indicatorPillsWidth(pills))

	for _, pill := range pills {
		if pill.action == action {
			return x
		}

		x += lipgloss.Width(m.renderIndicatorPill(pill)) + 1
	}

	t.Fatalf("indicator action %v not found", action)

	return 0
}

func TestHandleMouseRenderedViewInlineOriginAndScrollClamp(t *testing.T) {
	t.Parallel()

	t.Run("near top keeps inline start row without blank padding", func(t *testing.T) {
		t.Parallel()

		m := testMouseModel(3, 5)
		m.SetStartRow(3)
		_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

		layout := m.panelLayout()
		if layout.originY != 3 {
			t.Fatalf("originY = %d, want 3", layout.originY)
		}

		lines := strings.Split(m.View(), "\n")
		if got := len(lines); got != layout.panelHeight {
			t.Fatalf("View() line count = %d, want %d", got, layout.panelHeight)
		}

		viewRow := -1

		for i, line := range lines {
			if strings.Contains(line, "command 1") {
				viewRow = i
				break
			}
		}

		if viewRow < 0 {
			t.Fatalf("could not find rendered row for command 1:\n%s", m.View())
		}

		_, cmd := m.handleMouse(tea.MouseMsg{
			X:      layout.bodyOriginX + 2,
			Y:      layout.originY + viewRow,
			Button: tea.MouseButtonLeft,
			Action: tea.MouseActionPress,
		})

		if cmd == nil {
			t.Fatal("click on rendered command 1 row returned nil command")
		}

		if got := m.Selected(); got != "command 1" {
			t.Fatalf("Selected() = %q, want %q", got, "command 1")
		}
	})

	t.Run("near bottom clamps origin after scroll and taller overlay", func(t *testing.T) {
		t.Parallel()

		m := testMouseModel(3, 5)
		m.SetStartRow(20)
		_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})

		layout := m.panelLayout()

		wantOrigin := 24 - layout.panelHeight
		if layout.originY != wantOrigin {
			t.Fatalf("originY after bottom clamp = %d, want %d", layout.originY, wantOrigin)
		}

		m.showHelp = true
		helpLines := len(strings.Split(m.View(), "\n"))
		m.showHelp = false

		wantAfterHelp := min(wantOrigin, max(24-helpLines, 0))

		layout = m.panelLayout()
		if layout.originY != wantAfterHelp {
			t.Fatalf("originY after help overlay = %d, want %d", layout.originY, wantAfterHelp)
		}

		lines := strings.Split(m.View(), "\n")
		viewRow := -1

		for i, line := range lines {
			if strings.Contains(line, "command 1") {
				viewRow = i
				break
			}
		}

		if viewRow < 0 {
			t.Fatalf("could not find rendered row for command 1:\n%s", m.View())
		}

		_, cmd := m.handleMouse(tea.MouseMsg{
			X:      layout.bodyOriginX + 2,
			Y:      layout.originY + viewRow,
			Button: tea.MouseButtonLeft,
			Action: tea.MouseActionPress,
		})

		if cmd == nil || m.Selected() != "command 1" {
			t.Fatalf(
				"click after overlay scroll selected %q (cmd=%v), want command 1",
				m.Selected(),
				cmd,
			)
		}
	})
}

func TestHandleMouseEmptyResultsAlignsWithRenderedFooterAndInput(t *testing.T) {
	t.Parallel()

	m := testMouseModel(0, 6)
	m.SetStartRow(4)
	m.input.SetValue("abcdef")
	m.input.SetCursor(0)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 200, Height: 24})

	layout := m.panelLayout()

	lines := strings.Split(m.View(), "\n")
	if got := len(lines); got != layout.panelHeight {
		t.Fatalf("empty View() line count = %d, want %d", got, layout.panelHeight)
	}

	footerViewRow := -1

	for i, line := range lines {
		if strings.Contains(line, "matches: 0") {
			footerViewRow = i
			break
		}
	}

	if footerViewRow < 0 {
		t.Fatalf("could not find rendered footer row:\n%s", m.View())
	}

	_, _ = m.handleMouse(tea.MouseMsg{
		X: layout.bodyOriginX + testMouseFooterShortcutBodyX(
			t,
			m,
			keymap.ActionSearchModeNext,
		),
		Y:      layout.originY + footerViewRow,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})

	if m.mode != match.ModeGlob {
		t.Fatalf("mode after empty-state footer click = %v, want glob", m.mode)
	}

	bounds, ok := m.mouseInputBounds()
	if !ok {
		t.Fatal("mouseInputBounds() = false, want true")
	}

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      layout.bodyOriginX + bounds.x + 3,
		Y:      layout.originY + layout.bodyOriginY + bounds.y,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})

	if got := m.input.Position(); got != 3 {
		t.Fatalf("input cursor after empty-state click = %d, want 3", got)
	}
}

func TestHandleMouseWheelScrollsOverlaysAndLeftPressCloses(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 20})
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	m.showHelp = true

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonWheelDown,
		Action: tea.MouseActionPress,
	})
	if got, want := m.helpScroll, 1; got != want {
		t.Fatalf("helpScroll after wheel down = %d, want %d", got, want)
	}

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonWheelUp,
		Action: tea.MouseActionPress,
	})
	if m.helpScroll != 0 {
		t.Fatalf("helpScroll after wheel up = %d, want 0", m.helpScroll)
	}

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if m.showHelp {
		t.Fatal("left press did not close help overlay")
	}

	m.showPreview = true
	m.previewCommand = strings.Repeat("echo line\n", 40)
	m.previewScroll = 0

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonWheelDown,
		Action: tea.MouseActionPress,
	})
	if got, want := m.previewScroll, 1; got != want {
		t.Fatalf("previewScroll after wheel down = %d, want %d", got, want)
	}

	if !m.showPreview {
		t.Fatal("wheel scrolling must not close preview overlay")
	}

	_, _ = m.handleMouse(tea.MouseMsg{
		X:      0,
		Y:      0,
		Button: tea.MouseButtonLeft,
		Action: tea.MouseActionPress,
	})
	if m.showPreview {
		t.Fatal("left press did not close preview overlay")
	}
}
