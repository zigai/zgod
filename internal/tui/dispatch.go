package tui

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/match"
)

var helpScopeCycle = []keymap.Scope{
	"",
	keymap.ScopeSearch,
	keymap.ScopeGlobal,
	keymap.ScopeHelp,
	keymap.ScopePreview,
}

const previewHorizontalStep = 4

//nolint:maintidx // exhaustive action dispatch table
func (m *Model) dispatch(action keymap.Action) tea.Cmd {
	m.ensureKeymap()

	switch action {
	case keymap.ActionNone:
		return nil
	case keymap.ActionGlobalInterrupt:
		m.quitting = true
		m.canceled = true
		m.interrupted = true

		return tea.Quit
	case keymap.ActionGlobalQuit:
		m.quitting = true
		m.canceled = true

		return tea.Quit
	case keymap.ActionGlobalRedraw:
		m.invalidateAllCaches()

		return tea.ClearScreen
	case keymap.ActionSearchMoveUp:
		m.moveNavigationCursor(-1)

		return nil
	case keymap.ActionSearchMoveDown:
		m.moveNavigationCursor(1)

		return nil
	case keymap.ActionSearchMoveUpWrap:
		m.moveNavigationCursorWrap(-1)

		return nil
	case keymap.ActionSearchMoveDownWrap:
		m.moveNavigationCursorWrap(1)

		return nil
	case keymap.ActionSearchPageUp:
		m.moveNavigationCursor(-m.pageSize())

		return nil
	case keymap.ActionSearchPageDown:
		m.moveNavigationCursor(m.pageSize())

		return nil
	case keymap.ActionSearchHalfPageUp:
		m.moveNavigationCursor(-max(m.pageSize()/2, 1))

		return nil
	case keymap.ActionSearchHalfPageDown:
		m.moveNavigationCursor(max(m.pageSize()/2, 1))

		return nil
	case keymap.ActionSearchJumpTop:
		m.cursor = 0

		return nil
	case keymap.ActionSearchJumpBottom:
		if len(m.displayEntries) > 0 {
			m.cursor = len(m.displayEntries) - 1
		}

		return nil
	case keymap.ActionSearchJumpVisibleTop:
		start, _ := m.visibleResultRange()
		m.cursor = start

		return nil
	case keymap.ActionSearchJumpVisibleMiddle:
		m.jumpVisibleMiddle()

		return nil
	case keymap.ActionSearchJumpVisibleBottom:
		m.jumpVisibleBottom()

		return nil
	case keymap.ActionSearchAccept:
		return m.acceptSelection(nil)
	case keymap.ActionSearchAcceptInsert:
		return m.acceptSelection(new(false))
	case keymap.ActionSearchAcceptExecute:
		return m.acceptSelection(new(true))
	case keymap.ActionSearchAcceptQuery:
		m.executeOverride = nil
		m.selected = m.input.Value()
		m.quitting = true

		return tea.Quit
	case keymap.ActionSearchCancel:
		return m.cancelAndQuit()
	case keymap.ActionSearchCancelIfEmpty:
		if m.input.Value() == "" {
			return m.cancelAndQuit()
		}

		return nil
	case keymap.ActionSearchDeleteCharOrCancel:
		if m.input.Value() == "" {
			return m.cancelAndQuit()
		}

		m.inputDeleteCharForward()

		return nil
	case keymap.ActionSearchSelect1:
		return m.selectVisibleSlot(0)
	case keymap.ActionSearchSelect2:
		return m.selectVisibleSlot(1)
	case keymap.ActionSearchSelect3:
		return m.selectVisibleSlot(2)
	case keymap.ActionSearchSelect4:
		return m.selectVisibleSlot(3)
	case keymap.ActionSearchSelect5:
		return m.selectVisibleSlot(4)
	case keymap.ActionSearchSelect6:
		return m.selectVisibleSlot(5)
	case keymap.ActionSearchSelect7:
		return m.selectVisibleSlot(6)
	case keymap.ActionSearchSelect8:
		return m.selectVisibleSlot(7)
	case keymap.ActionSearchSelect9:
		return m.selectVisibleSlot(8)
	case keymap.ActionSearchSelect0:
		return m.selectVisibleSlot(9)
	case keymap.ActionSearchFocusSlot1:
		m.focusVisibleSlot(0)
	case keymap.ActionSearchFocusSlot2:
		m.focusVisibleSlot(1)
	case keymap.ActionSearchFocusSlot3:
		m.focusVisibleSlot(2)
	case keymap.ActionSearchFocusSlot4:
		m.focusVisibleSlot(3)
	case keymap.ActionSearchFocusSlot5:
		m.focusVisibleSlot(4)
	case keymap.ActionSearchFocusSlot6:
		m.focusVisibleSlot(5)
	case keymap.ActionSearchFocusSlot7:
		m.focusVisibleSlot(6)
	case keymap.ActionSearchFocusSlot8:
		m.focusVisibleSlot(7)
	case keymap.ActionSearchFocusSlot9:
		m.focusVisibleSlot(8)
	case keymap.ActionSearchFocusSlot0:
		m.focusVisibleSlot(9)
	case keymap.ActionSearchLoadSelectedIntoQuery:
		if cmd, ok := m.currentResultCommand(); ok {
			m.input.SetValue(cmd)
			m.input.CursorEnd()
			m.updateMatches()
		}
	case keymap.ActionSearchCopySelected:
		if cmd, ok := m.currentResultCommand(); ok {
			m.copyStatus("Copied command", cmd)
		}
	case keymap.ActionSearchCopySelectedAndQuit:
		if cmd, ok := m.currentResultCommand(); ok {
			m.copyStatus("Copied command", cmd)
		}

		return m.cancelAndQuit()
	case keymap.ActionSearchCopyQuery:
		m.copyStatus("Copied query", m.input.Value())
	case keymap.ActionSearchCopySelectedDirectory:
		m.copySelectedDirectory()
	case keymap.ActionSearchModeNext:
		m.cycleMode(1)
	case keymap.ActionSearchModePrev:
		m.cycleMode(-1)
	case keymap.ActionSearchModeFuzzy:
		m.switchMode(match.ModeFuzzy, m.cfg.Display.EnableFuzzy)
	case keymap.ActionSearchModeRegex:
		m.switchMode(match.ModeRegex, m.cfg.Display.EnableRegex)
	case keymap.ActionSearchModeGlob:
		m.switchMode(match.ModeGlob, m.cfg.Display.EnableGlob)
	case keymap.ActionSearchCWDToggle:
		return m.setCWD(!m.cwdMode)
	case keymap.ActionSearchCWDEnable:
		return m.setCWD(true)
	case keymap.ActionSearchCWDDisable:
		return m.setCWD(false)
	case keymap.ActionSearchDedupeToggle:
		return m.setDedupe(!m.dedupe)
	case keymap.ActionSearchDedupeEnable:
		return m.setDedupe(true)
	case keymap.ActionSearchDedupeDisable:
		return m.setDedupe(false)
	case keymap.ActionSearchFailsNext:
		return m.setFailFilter(m.failFilter.Next())
	case keymap.ActionSearchFailsPrev:
		return m.setFailFilter(prevFailFilter(m.failFilter))
	case keymap.ActionSearchFailsInclude:
		return m.setFailFilter(db.FailFilterInclude)
	case keymap.ActionSearchFailsExclude:
		return m.setFailFilter(db.FailFilterExclude)
	case keymap.ActionSearchFailsOnly:
		return m.setFailFilter(db.FailFilterOnly)
	case keymap.ActionSearchSortNext:
		m.cycleHistorySort()
	case keymap.ActionSearchSortPrev:
		m.setHistorySort(m.historySort.Prev())
	case keymap.ActionSearchSortRelevance:
		m.setHistorySort(historySortOff)
	case keymap.ActionSearchSortNewest:
		m.setHistorySort(historySortNewest)
	case keymap.ActionSearchSortOldest:
		m.setHistorySort(historySortOldest)
	case keymap.ActionSearchFiltersReset:
		return m.filtersReset()
	case keymap.ActionSearchResetAll:
		m.input.SetValue("")
		m.input.SetCursor(0)
		cmd := m.filtersReset()
		m.cursor = 0

		return cmd
	case keymap.ActionSearchReloadHistory:
		m.statusMsg = "Reloading history..."

		return m.startLoadingEntries()
	case keymap.ActionSearchHelpOpen:
		m.showHelp = true
		m.helpScroll = 0
		m.resolver.Reset()
	case keymap.ActionSearchPreviewOpen:
		m.showCurrentPreview()
	case keymap.ActionSearchToggleDirectoryColumn:
		m.cfg.Display.ShowDirectory = !m.cfg.Display.ShowDirectory
		m.invalidateAllCaches()
	case keymap.ActionSearchToggleHints:
		m.cfg.Display.ShowHints = !m.cfg.Display.ShowHints
		m.recomputeHeight()
		m.invalidateAllCaches()
	case keymap.ActionSearchToggleTimeFormat:
		if m.cfg.Display.TimeFormat == "absolute" {
			m.cfg.Display.TimeFormat = "relative"
		} else {
			m.cfg.Display.TimeFormat = "absolute"
		}

		m.invalidateAllCaches()
	case keymap.ActionSearchCycleDurationFormat:
		m.cfg.Display.DurationFormat = nextDurationFormat(m.cfg.Display.DurationFormat)
		m.invalidateAllCaches()
	case keymap.ActionSearchCycleMultilinePreview:
		m.cfg.Display.MultilinePreview = nextMultilinePreview(m.cfg.Display.MultilinePreview)
		m.recomputeHeight()
		m.invalidateAllCaches()
	case keymap.ActionSearchToggleHideMultiline:
		m.cfg.Display.HideMultiline = !m.cfg.Display.HideMultiline

		return m.startLoadingEntries()
	case keymap.ActionSearchInputCursorLeft:
		m.inputCursorLeft()
	case keymap.ActionSearchInputCursorRight:
		m.inputCursorRight()
	case keymap.ActionSearchInputWordLeft:
		m.inputWordLeft()
	case keymap.ActionSearchInputWordRight:
		m.inputWordRight()
	case keymap.ActionSearchInputLineStart:
		m.inputLineStart()
	case keymap.ActionSearchInputLineEnd:
		m.inputLineEnd()
	case keymap.ActionSearchInputDeleteCharBackward:
		m.inputDeleteCharBackward()
	case keymap.ActionSearchInputDeleteCharForward:
		m.inputDeleteCharForward()
	case keymap.ActionSearchInputDeleteWordBackward:
		m.inputDeleteWordBackward()
	case keymap.ActionSearchInputDeleteWordForward:
		m.inputDeleteWordForward()
	case keymap.ActionSearchInputDeleteToStart:
		m.inputDeleteToStart()
	case keymap.ActionSearchInputDeleteToEnd:
		m.inputDeleteToEnd()
	case keymap.ActionSearchInputPaste:
		return m.inputPaste()
	case keymap.ActionSearchInputClear:
		m.inputClear()
	case keymap.ActionHelpClose:
		m.showHelp = false
		m.resolver.Reset()
	case keymap.ActionHelpScrollUp:
		m.scrollHelp(-1)
	case keymap.ActionHelpScrollDown:
		m.scrollHelp(1)
	case keymap.ActionHelpPageUp:
		m.scrollHelp(-m.helpPageSize())
	case keymap.ActionHelpPageDown:
		m.scrollHelp(m.helpPageSize())
	case keymap.ActionHelpHalfPageUp:
		m.scrollHelp(-max(m.helpPageSize()/2, 1))
	case keymap.ActionHelpHalfPageDown:
		m.scrollHelp(max(m.helpPageSize()/2, 1))
	case keymap.ActionHelpScrollTop:
		m.helpScroll = 0
	case keymap.ActionHelpScrollBottom:
		m.helpScroll = m.helpMaxScroll()
	case keymap.ActionHelpToggleUnbound:
		m.helpShowUnbound = !m.helpShowUnbound
		m.clampHelpScroll()
	case keymap.ActionHelpShowUnbound:
		m.helpShowUnbound = true
		m.clampHelpScroll()
	case keymap.ActionHelpHideUnbound:
		m.helpShowUnbound = false
		m.clampHelpScroll()
	case keymap.ActionHelpCycleScopeFilter:
		m.cycleHelpScope(1)
	case keymap.ActionHelpPrevScopeFilter:
		m.cycleHelpScope(-1)
	case keymap.ActionHelpToggleActionNames:
		m.helpShowActionNames = !m.helpShowActionNames
		m.clampHelpScroll()
	case keymap.ActionPreviewClose:
		m.closePreview()
	case keymap.ActionPreviewScrollUp:
		m.scrollPreview(-1)
	case keymap.ActionPreviewScrollDown:
		m.scrollPreview(1)
	case keymap.ActionPreviewPageUp:
		m.scrollPreview(-m.previewPageSize())
	case keymap.ActionPreviewPageDown:
		m.scrollPreview(m.previewPageSize())
	case keymap.ActionPreviewHalfPageUp:
		m.scrollPreview(-max(m.previewPageSize()/2, 1))
	case keymap.ActionPreviewHalfPageDown:
		m.scrollPreview(max(m.previewPageSize()/2, 1))
	case keymap.ActionPreviewScrollTop:
		m.previewScroll = 0
	case keymap.ActionPreviewScrollBottom:
		m.previewScroll = m.previewMaxScroll()
	case keymap.ActionPreviewAccept:
		return m.acceptPreview(nil)
	case keymap.ActionPreviewAcceptInsert:
		return m.acceptPreview(new(false))
	case keymap.ActionPreviewAcceptExecute:
		return m.acceptPreview(new(true))
	case keymap.ActionPreviewCopy:
		m.copyStatus("Copied command", m.previewCommand)
	case keymap.ActionPreviewCopyAndClose:
		m.copyStatus("Copied command", m.previewCommand)
		m.closePreview()
	case keymap.ActionPreviewCopyAndQuit:
		m.copyStatus("Copied command", m.previewCommand)

		return m.cancelAndQuit()
	case keymap.ActionPreviewToggleWrap:
		m.previewNoWrap = !m.previewNoWrap
		m.previewScrollX = 0
		m.clampPreviewScroll()
	case keymap.ActionPreviewScrollLeft:
		if m.previewNoWrap {
			m.previewScrollX = max(m.previewScrollX-previewHorizontalStep, 0)
		}
	case keymap.ActionPreviewScrollRight:
		if m.previewNoWrap {
			m.previewScrollX += previewHorizontalStep
		}
	case keymap.ActionPreviewHelpOpen:
		m.showPreview = false
		m.showHelp = true
		m.helpScroll = 0
		m.resolver.Reset()
	}

	return nil
}

func (m *Model) moveNavigationCursorWrap(delta int) {
	if len(m.displayEntries) == 0 {
		return
	}

	switch {
	case delta < 0:
		if m.cursor <= 0 {
			m.cursor = len(m.displayEntries) - 1

			return
		}

		m.cursor--
	case delta > 0:
		if m.cursor >= len(m.displayEntries)-1 {
			m.cursor = 0

			return
		}

		m.cursor++
	}
}

func (m *Model) jumpVisibleMiddle() {
	start, end := m.visibleResultRange()
	if end > start {
		m.cursor = start + (end-start-1)/2
	}
}

func (m *Model) jumpVisibleBottom() {
	start, end := m.visibleResultRange()
	if end > start {
		m.cursor = end - 1
	}
}

func (m *Model) acceptSelection(execute *bool) tea.Cmd {
	if !m.acceptCurrentSelection() {
		return nil
	}

	m.executeOverride = execute
	m.quitting = true

	return tea.Quit
}

func (m *Model) acceptPreview(execute *bool) tea.Cmd {
	m.executeOverride = execute
	m.selected = m.previewCommand
	m.quitting = true

	return tea.Quit
}

func (m *Model) cancelAndQuit() tea.Cmd {
	m.quitting = true
	m.canceled = true

	return tea.Quit
}

func (m *Model) selectVisibleSlot(slot int) tea.Cmd {
	start, end := m.visibleResultRange()
	target := start + slot

	if target >= end {
		return nil
	}

	m.cursor = target
	if !m.acceptCurrentSelection() {
		return nil
	}

	m.quitting = true

	return tea.Quit
}

func (m *Model) focusVisibleSlot(slot int) {
	start, end := m.visibleResultRange()

	target := start + slot
	if target < end {
		m.cursor = target
	}
}

func (m *Model) copyStatus(label string, text string) {
	if err := copyToClipboard(text); err != nil {
		m.statusMsg = "Clipboard unavailable: " + err.Error()

		return
	}

	m.statusMsg = label
}

func (m *Model) copySelectedDirectory() {
	if len(m.displayEntries) == 0 || m.cursor < 0 || m.cursor >= len(m.displayEntries) {
		return
	}

	m.copyStatus("Copied directory", m.displayEntries[m.cursor].Entry.Directory)
}

func (m *Model) cycleMode(delta int) {
	if len(m.enabledModes) == 0 {
		return
	}

	idx := max(slices.Index(m.enabledModes, m.mode), 0)

	next := (idx + delta + len(m.enabledModes)) % len(m.enabledModes)
	m.mode = m.enabledModes[next]
	m.updateMatches()
}

func (m *Model) switchMode(mode match.Mode, enabled bool) {
	if !enabled {
		return
	}

	m.mode = mode
	m.updateMatches()
}

func (m *Model) setCWD(enabled bool) tea.Cmd {
	if m.cwdMode == enabled {
		return nil
	}

	m.cwdMode = enabled

	return m.startLoadingEntries()
}

func (m *Model) setDedupe(enabled bool) tea.Cmd {
	if m.dedupe == enabled {
		return nil
	}

	m.dedupe = enabled

	return m.startLoadingEntries()
}

func (m *Model) setFailFilter(mode db.FailFilterMode) tea.Cmd {
	if m.failFilter == mode {
		return nil
	}

	m.failFilter = mode

	return m.startLoadingEntries()
}

func (m *Model) setHistorySort(mode historySortMode) {
	if m.historySort == mode {
		return
	}

	m.historySort = mode
	m.updateMatches()
	m.footerCache = footerCache{}
	m.indicatorCache = indicatorCache{}
}

func prevFailFilter(mode db.FailFilterMode) db.FailFilterMode {
	switch mode {
	case db.FailFilterInclude:
		return db.FailFilterOnly
	case db.FailFilterExclude:
		return db.FailFilterInclude
	case db.FailFilterOnly:
		return db.FailFilterExclude
	}

	return db.FailFilterInclude
}

func (s historySortMode) Prev() historySortMode {
	switch s {
	case historySortOff:
		return historySortOldest
	case historySortNewest:
		return historySortOff
	case historySortOldest:
		return historySortNewest
	}

	return historySortOff
}

func (m *Model) defaultMode() match.Mode {
	if len(m.enabledModes) == 0 {
		return m.mode
	}

	if parsed, ok := match.ParseMode(m.cfg.Display.DefaultMode); ok {
		if slices.Contains(m.enabledModes, parsed) {
			return parsed
		}
	}

	return m.enabledModes[0]
}

func (m *Model) filtersReset() tea.Cmd {
	m.mode = m.defaultMode()

	dbChanged := false

	defaultCWD := m.cfg.Display.DefaultScope == "cwd"
	if m.cwdMode != defaultCWD {
		m.cwdMode = defaultCWD
		dbChanged = true
	}

	if !m.dedupe {
		m.dedupe = true
		dbChanged = true
	}

	defaultFail, _ := db.ParseFailFilterMode(m.cfg.Display.DefaultFailFilter)
	if m.failFilter != defaultFail {
		m.failFilter = defaultFail
		dbChanged = true
	}

	m.historySort = historySortOff
	m.footerCache = footerCache{}
	m.indicatorCache = indicatorCache{}
	m.statusMsg = "Filters reset"

	if dbChanged {
		return m.startLoadingEntries()
	}

	m.updateMatches()

	return nil
}

func nextDurationFormat(current string) string {
	switch current {
	case "auto":
		return "ms"
	case "ms":
		return "s"
	case "s":
		return "auto"
	default:
		return "auto"
	}
}

func nextMultilinePreview(current string) string {
	switch current {
	case "popup":
		return "preview_pane"
	case "preview_pane":
		return "expand"
	case "expand":
		return "collapsed"
	case "collapsed":
		return "popup"
	default:
		return "popup"
	}
}

func (m *Model) invalidateAllCaches() {
	m.invalidateHistoryCaches()
	m.headerCache = cachedResultsHeader{}
	m.indicatorCache = indicatorCache{}
}

func (m *Model) recomputeHeight() {
	if m.terminalHeight <= 0 {
		return
	}

	usableHeight := m.usableTerminalHeight()

	available := max(usableHeight-m.chromeHeight()-panelBorderH-(panelPaddingY*2), 1)
	if m.maxHeight < 1 {
		m.maxHeight = 1
	}

	if available > m.maxHeight {
		available = m.maxHeight
	}

	m.height = available
	m.invalidateAllCaches()
	m.clampOriginY(m.panelLayout().panelHeight)
}

func (m *Model) scrollHelp(delta int) {
	m.helpScroll = min(max(m.helpScroll+delta, 0), m.helpMaxScroll())
}

func (m *Model) clampHelpScroll() {
	m.helpScroll = min(max(m.helpScroll, 0), m.helpMaxScroll())
}

func (m *Model) cycleHelpScope(delta int) {
	idx := max(slices.Index(helpScopeCycle, m.helpScopeFilter), 0)

	next := (idx + delta + len(helpScopeCycle)) % len(helpScopeCycle)
	m.helpScopeFilter = helpScopeCycle[next]
	m.helpScroll = 0
}

func (m *Model) scrollPreview(delta int) {
	m.previewScroll = min(max(m.previewScroll+delta, 0), m.previewMaxScroll())
}

func (m *Model) clampPreviewScroll() {
	m.previewScroll = min(max(m.previewScroll, 0), m.previewMaxScroll())
}

func (m *Model) closePreview() {
	m.showPreview = false
	m.previewCommand = ""
	m.previewScroll = 0
	m.previewScrollX = 0
	m.resolver.Reset()
}
