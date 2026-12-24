package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zigai/zgod/internal/keymap"
)

type mouseInputBounds struct {
	x     int
	y     int
	width int
}

type footerShortcut struct {
	key    string
	desc   string
	action keymap.Action
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	m.statusMsg = ""
	m.ensureKeymap()

	if m.showPreview || m.showHelp {
		cmd := m.handleOverlayMouse(msg)

		return m, cmd
	}

	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		m.handleMouseWheel(msg.Mouse())

		return m, nil
	case tea.MouseMotionMsg:
		m.handleMouseHover(msg.Mouse())

		return m, nil
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return m, nil
		}

		return m.handleMouseLeftPress(msg.Mouse())
	default:
		return m, nil
	}
}

func (m *Model) handleOverlayMouse(msg tea.MouseMsg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		if msg.Button == tea.MouseWheelUp {
			if m.showPreview {
				return m.dispatch(keymap.ActionPreviewScrollUp)
			}

			return m.dispatch(keymap.ActionHelpScrollUp)
		}

		if msg.Button == tea.MouseWheelDown {
			if m.showPreview {
				return m.dispatch(keymap.ActionPreviewScrollDown)
			}

			return m.dispatch(keymap.ActionHelpScrollDown)
		}
	case tea.MouseClickMsg:
		if msg.Button == tea.MouseLeft {
			if m.showPreview {
				return m.dispatch(keymap.ActionPreviewClose)
			}

			return m.dispatch(keymap.ActionHelpClose)
		}
	}

	return nil
}

func (m *Model) handleMouseWheel(ev tea.Mouse) {
	if _, _, ok := m.mouseBodyPosition(ev); !ok {
		return
	}

	if ev.Button == tea.MouseWheelUp {
		m.dispatch(keymap.ActionSearchMoveUp)
	}

	if ev.Button == tea.MouseWheelDown {
		m.dispatch(keymap.ActionSearchMoveDown)
	}
}

func (m *Model) handleMouseHover(ev tea.Mouse) {
	bodyX, bodyY, ok := m.mouseBodyPosition(ev)
	if !ok {
		m.setHoveredFooterAction(keymap.ActionNone)

		return
	}

	if resultIdx, resultOK := m.resultIndexAtBodyY(bodyY); resultOK {
		m.cursor = resultIdx
	}

	if action, actionOK := m.footerShortcutAt(bodyX, bodyY); actionOK {
		m.setHoveredFooterAction(action)
	} else {
		m.setHoveredFooterAction(keymap.ActionNone)
	}
}

func (m *Model) handleMouseLeftPress(ev tea.Mouse) (tea.Model, tea.Cmd) {
	bodyX, bodyY, ok := m.mouseBodyPosition(ev)
	if !ok {
		return m, nil
	}

	if m.handleMouseInputClick(bodyX, bodyY) {
		return m, nil
	}

	if action, actionOK := m.indicatorAt(bodyX, bodyY); actionOK {
		cmd := m.dispatch(action)

		return m, cmd
	}

	if resultIdx, resultOK := m.resultIndexAtBodyY(bodyY); resultOK {
		m.cursor = resultIdx
		if !m.acceptCurrentSelection() {
			return m, nil
		}

		m.quitting = true

		return m, tea.Quit
	}

	if action, actionOK := m.footerShortcutAt(bodyX, bodyY); actionOK {
		cmd := m.dispatch(action)

		return m, cmd
	}

	return m, nil
}

func (m *Model) moveCursor(delta int) {
	if len(m.displayEntries) == 0 {
		return
	}

	m.cursor = min(max(m.cursor+delta, 0), len(m.displayEntries)-1)
}

func (m *Model) mouseBodyPosition(ev tea.Mouse) (int, int, bool) {
	layout := m.panelLayout()
	viewY := ev.Y - layout.originY
	bodyY := viewY - layout.bodyOriginY
	bodyX := ev.X - layout.bodyOriginX

	if bodyX < 0 || bodyX >= layout.width || bodyY < 0 || bodyY >= layout.bodyHeight() {
		return 0, 0, false
	}

	return bodyX, bodyY, true
}

func (m *Model) resultIndexAtBodyY(bodyY int) (int, bool) {
	layout := m.panelLayout()
	resultY := bodyY - layout.resultsStartY

	if resultY < 0 || resultY >= layout.resultsRows {
		return 0, false
	}

	headerRows := resultsHeaderRows
	if layout.resultsRows <= resultsHeaderRows {
		headerRows = 0
	}

	if resultY < headerRows {
		return 0, false
	}

	start, end := m.visibleResultRange()
	if start == end {
		return 0, false
	}

	row := headerRows

	for idx := start; idx < end && row < layout.resultsRows; idx++ {
		rowCount := 1
		if m.expandsResult(idx) {
			rowCount = m.expandedResultRowCount(idx, layout.resultsRows-row)
		}

		if resultY >= row && resultY < row+rowCount {
			return idx, true
		}

		row += rowCount
	}

	return 0, false
}

func (m *Model) expandedResultRowCount(idx int, remaining int) int {
	if idx < 0 || idx >= len(m.displayEntries) || remaining <= 0 {
		return 0
	}

	rows := strings.Count(m.displayEntries[idx].Entry.Command, "\n") + 1

	return min(max(rows, 1), remaining)
}

func (m *Model) handleMouseInputClick(bodyX int, bodyY int) bool {
	bounds, ok := m.mouseInputBounds()
	if !ok || bodyY != bounds.y || bodyX < bounds.x || bodyX >= bounds.x+bounds.width {
		return false
	}

	m.input.SetCursor(m.inputCursorPositionAtCell(bodyX-bounds.x, bounds.width))

	return true
}

func (m *Model) mouseInputBounds() (mouseInputBounds, bool) {
	promptWidth := lipgloss.Width(m.styles.Prompt.Render(m.cfg.Theme.Prompt))

	if m.isMerged() {
		indicatorWidth := lipgloss.Width(m.renderIndicators())
		width := m.width - promptWidth - indicatorWidth - 2

		return mouseInputBounds{x: promptWidth, y: 0, width: max(width, 0)}, width > 0
	}

	width := min(m.input.Width(), max(m.width-promptWidth, 0))

	return mouseInputBounds{x: promptWidth, y: 1, width: width}, width > 0
}

func (m *Model) inputCursorPositionAtCell(cell int, width int) int {
	value := []rune(m.input.Value())
	if len(value) == 0 || cell <= 0 {
		return m.inputVisibleStart(width)
	}

	start := m.inputVisibleStart(width)
	pos := start
	cells := 0

	for pos < len(value) {
		runeWidth := lipgloss.Width(string(value[pos]))
		next := cells + runeWidth

		if cell < next {
			return pos
		}

		if cell == next {
			return pos + 1
		}

		cells = next
		pos++

		if width > 0 && cells >= width {
			break
		}
	}

	return pos
}

func (m *Model) inputVisibleStart(width int) int {
	value := []rune(m.input.Value())
	if width <= 0 || lipgloss.Width(string(value)) <= width {
		return 0
	}

	pos := min(m.input.Position(), len(value))
	if pos <= 0 {
		return 0
	}

	start := pos
	cells := 0

	for start > 0 {
		runeWidth := lipgloss.Width(string(value[start-1]))
		if cells+runeWidth >= width {
			break
		}

		cells += runeWidth
		start--
	}

	return start
}

func (m *Model) navKeyLabel() string {
	m.ensureKeymap()

	upKey := m.keymap.PrimaryKey(keymap.ActionSearchMoveUp)
	downKey := m.keymap.PrimaryKey(keymap.ActionSearchMoveDown)

	switch {
	case upKey == "" && downKey == "":
		return ""
	case upKey == "":
		return downKey
	case downKey == "":
		return upKey
	case m.cfg.Display.NerdFont &&
		m.keymap.HasKey(keymap.ActionSearchMoveUp, "up") &&
		m.keymap.HasKey(keymap.ActionSearchMoveDown, "down"):
		return "↑↓"
	default:
		return upKey + "/" + downKey
	}
}

func (m *Model) footerShortcuts() []footerShortcut {
	var shortcuts []footerShortcut

	if label := m.navKeyLabel(); label != "" {
		shortcuts = append(shortcuts, footerShortcut{
			key:    label,
			desc:   "nav",
			action: keymap.ActionNone,
		})
	}

	for _, action := range []keymap.Action{
		keymap.ActionSearchAccept,
		keymap.ActionSearchCancel,
		keymap.ActionSearchModeNext,
		keymap.ActionSearchCWDToggle,
		keymap.ActionSearchDedupeToggle,
		keymap.ActionSearchSortNext,
		keymap.ActionSearchHelpOpen,
	} {
		shortcut, ok := m.footerShortcutForAction(action)
		if ok {
			shortcuts = append(shortcuts, shortcut)
		}
	}

	if m.cfg.Display.MultilinePreview == "popup" && m.selectedIsMultiline() {
		if shortcut, ok := m.footerShortcutForAction(keymap.ActionSearchPreviewOpen); ok {
			shortcuts = append(shortcuts, shortcut)
		}
	}

	return shortcuts
}

func (m *Model) footerShortcutForAction(action keymap.Action) (footerShortcut, bool) {
	key := m.keymap.PrimaryKey(action)
	if key == "" {
		return footerShortcut{key: "", desc: "", action: keymap.ActionNone}, false
	}

	spec, ok := keymap.Spec(action)
	if !ok {
		return footerShortcut{key: "", desc: "", action: keymap.ActionNone}, false
	}

	desc := spec.FooterLabel
	if desc == "" {
		desc = spec.Name
	}

	return footerShortcut{key: key, desc: desc, action: action}, true
}

func (m *Model) footerShortcutAt(bodyX int, bodyY int) (keymap.Action, bool) {
	if bodyY != m.footerBodyY() {
		return keymap.ActionNone, false
	}

	contentWidth := max(m.width-lipgloss.Width(m.styles.Footer.Render("")), 0)
	rightWidth := lipgloss.Width(m.styles.HelpDesc.Render(m.matchCountLabel()))
	maxLeftWidth := max(contentWidth-rightWidth-footerMinGap, 0)

	shortcuts := m.visibleFooterShortcuts(maxLeftWidth)
	if len(shortcuts) == 0 {
		return keymap.ActionNone, false
	}

	contentX := bodyX - 1
	if contentX < 0 || contentX >= contentWidth {
		return keymap.ActionNone, false
	}

	x := 0

	for _, shortcut := range shortcuts {
		partWidth := m.footerShortcutWidth(shortcut)
		if contentX >= x && contentX < x+partWidth {
			return shortcut.action, shortcut.action != keymap.ActionNone
		}

		x += partWidth + 2
	}

	return keymap.ActionNone, false
}

func (m *Model) indicatorAt(bodyX int, bodyY int) (keymap.Action, bool) {
	if bodyY != 0 {
		return keymap.ActionNone, false
	}

	pills := m.visibleIndicatorPills(m.width)
	if len(pills) == 0 {
		return keymap.ActionNone, false
	}

	indicatorWidth := m.indicatorPillsWidth(pills)
	indicatorX := m.indicatorStartX(indicatorWidth)

	if bodyX < indicatorX || bodyX >= indicatorX+indicatorWidth {
		return keymap.ActionNone, false
	}

	x := indicatorX

	for _, pill := range pills {
		pillWidth := indicatorPillWidth(pill)
		if bodyX >= x && bodyX < x+pillWidth {
			return pill.action, pill.action != keymap.ActionNone
		}

		x += pillWidth + 1
	}

	return keymap.ActionNone, false
}

func (m *Model) indicatorStartX(indicatorWidth int) int {
	if m.isMerged() {
		return max(m.width-indicatorWidth, 0)
	}

	return 1
}

func (m *Model) setHoveredFooterAction(action keymap.Action) {
	m.hoveredFooterAction = action
}

func (m *Model) footerBodyY() int {
	layout := m.panelLayout()
	if layout.footerRows == 0 {
		return -1
	}

	return layout.footerStartY
}

func (m *Model) visibleFooterShortcuts(maxWidth int) []footerShortcut {
	if maxWidth <= 0 {
		return nil
	}

	shortcuts := m.footerShortcuts()
	for len(shortcuts) > 0 && m.footerShortcutsWidth(shortcuts) > maxWidth {
		shortcuts = shortcuts[:len(shortcuts)-1]
	}

	return shortcuts
}

func (m *Model) footerShortcutsWidth(shortcuts []footerShortcut) int {
	if len(shortcuts) == 0 {
		return 0
	}

	width := 0

	for i, shortcut := range shortcuts {
		if i > 0 {
			width += 2
		}

		width += m.footerShortcutWidth(shortcut)
	}

	return width
}

func (m *Model) footerShortcutWidth(shortcut footerShortcut) int {
	return lipgloss.Width(m.styles.HelpKey.Render(shortcut.key)) +
		1 +
		lipgloss.Width(m.styles.HelpDesc.Render(shortcut.desc))
}
