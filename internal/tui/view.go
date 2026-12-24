package tui

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/match"
)

const (
	panelBorderW           = 2
	panelBorderH           = 2
	panelPaddingX          = 1
	panelPaddingY          = 0
	footerMinGap           = 2
	resultsHeaderRows      = 1
	minInputWidth          = 20
	minCommandColumnWidth  = 10
	previewPaneHeight      = 4
	defaultSelectionChar   = "▌ "
	searchModeIndicatorFg  = "6"
	toggleIndicatorFg      = ""
	failExcludeIndicatorFg = "3"
	failOnlyIndicatorFg    = "1"
)

type indicatorPill struct {
	label  string
	fg     string
	active bool
	action keymap.Action
}

type resultLayout struct {
	width       int
	prefixWidth int
	exitWidth   int
	durWidth    int
	timeWidth   int
	dirWidth    int
	cmdWidth    int
	sep         string
	barChar     string
	showDir     bool
}

type overlayHint struct {
	keys  string
	label string
}

type overlayBoxConfig struct {
	title        string
	lines        []string
	footer       []overlayHint
	boxWidth     int
	contentWidth int
	padY         int
	padX         int
	sep          string
	budget       int
	scroll       int
}

type panelLayout struct {
	originY       int
	bodyOriginY   int
	bodyOriginX   int
	width         int
	inputRows     int
	resultsRows   int
	previewRows   int
	footerRows    int
	panelHeight   int
	resultsStartY int
	previewStartY int
	footerStartY  int
}

func failToggleIndicator(mode db.FailFilterMode) indicatorPill {
	indicator := indicatorPill{
		label:  "fails",
		fg:     "",
		active: false,
		action: keymap.ActionSearchFailsNext,
	}

	switch mode {
	case db.FailFilterInclude:
	case db.FailFilterExclude:
		indicator.fg = failExcludeIndicatorFg
		indicator.active = true
	case db.FailFilterOnly:
		indicator.fg = failOnlyIndicatorFg
		indicator.active = true
	}

	return indicator
}

func (m *Model) panelLayout() panelLayout {
	inputRows := 2
	if m.isMerged() {
		inputRows = 1
	}

	resultsRows := max(m.height, 1)

	previewRows := 0
	if m.cfg.Display.MultilinePreview == "preview_pane" {
		previewRows = previewPaneHeight
	}

	footerRows := 0
	if m.cfg.Display.ShowHints {
		footerRows = 1
	}

	bodyHeight := inputRows + resultsRows + previewRows + footerRows
	panelHeight := bodyHeight + panelBorderH + (panelPaddingY * 2)

	originY := 0
	if m.hasOriginY {
		originY = m.originY
		if m.terminalHeight > 0 {
			originY = min(originY, max(m.terminalHeight-panelHeight, 0))
		}
	}

	return panelLayout{
		originY:       originY,
		bodyOriginY:   panelBorderH/2 + panelPaddingY,
		bodyOriginX:   panelBorderW/2 + panelPaddingX,
		width:         m.width,
		inputRows:     inputRows,
		resultsRows:   resultsRows,
		previewRows:   previewRows,
		footerRows:    footerRows,
		panelHeight:   panelHeight,
		resultsStartY: inputRows,
		previewStartY: inputRows + resultsRows,
		footerStartY:  inputRows + resultsRows + previewRows,
	}
}

func (l panelLayout) bodyHeight() int {
	return l.inputRows + l.resultsRows + l.previewRows + l.footerRows
}

func (m *Model) usableTerminalHeight() int {
	if m.terminalHeight <= 0 {
		return 0
	}

	if m.reservedTopRows > 0 && m.terminalHeight > m.reservedTopRows {
		return m.terminalHeight - m.reservedTopRows
	}

	return m.terminalHeight
}

func (m *Model) clampOriginY(renderedHeight int) {
	if !m.hasOriginY || m.terminalHeight <= 0 || renderedHeight <= 0 {
		return
	}

	maxOriginY := max(m.terminalHeight-renderedHeight, 0)
	if m.originY > maxOriginY {
		m.originY = maxOriginY
	}
}

func (m *Model) View() tea.View {
	if m.quitting {
		return tea.NewView("")
	}

	view := tea.NewView(m.renderView())
	view.MouseMode = tea.MouseModeAllMotion

	return view
}

func (m *Model) renderView() string {
	m.ensureKeymap()

	if m.resultLayout().cmdWidth < minCommandColumnWidth {
		return m.styles.Dimmed.Width(max(m.width, 1)).Render("Widen terminal to show results.")
	}

	if m.showPreview {
		rendered := m.renderPreviewPopup()
		m.clampOriginY(strings.Count(rendered, "\n") + 1)

		return rendered
	}

	if m.showHelp {
		rendered := m.renderHelp()
		m.clampOriginY(strings.Count(rendered, "\n") + 1)

		return rendered
	}

	layout := m.panelLayout()

	sections := make([]string, 0, 4)
	sections = append(sections, m.renderInputBar())
	sections = append(sections, m.renderResults())

	if layout.previewRows > 0 {
		sections = append(sections, m.renderPreviewPane())
	}

	if layout.footerRows > 0 {
		sections = append(sections, m.renderFooter())
	}

	body := strings.Join(sections, "\n")

	panel := m.styles.Border.
		Width(m.width+panelPaddingX*2+panelBorderW).
		Padding(panelPaddingY, panelPaddingX).
		Render(body)

	m.clampOriginY(layout.panelHeight)

	return panel
}

func (m *Model) renderIndicators() string {
	width := m.width

	key := indicatorCacheKey{
		width:       width,
		mode:        m.mode,
		cwdMode:     m.cwdMode,
		dedupe:      m.dedupe,
		failFilter:  m.failFilter,
		historySort: m.historySort,
	}
	if m.indicatorCache.valid && m.indicatorCache.key == key {
		return m.indicatorCache.value
	}

	pills := m.visibleIndicatorPills(width)
	indicators := make([]string, 0, len(pills))

	for _, pill := range pills {
		indicators = append(indicators, m.renderIndicatorPill(pill))
	}

	value := strings.Join(indicators, " ")
	m.indicatorCache = indicatorCache{
		key:   key,
		value: value,
		valid: true,
	}

	return value
}

func (m *Model) indicatorPills() []indicatorPill {
	pills := make([]indicatorPill, 0, 7)
	modes := []struct {
		mode    match.Mode
		label   string
		action  keymap.Action
		enabled bool
	}{
		{match.ModeFuzzy, "fuzzy", keymap.ActionSearchModeFuzzy, m.cfg.Display.EnableFuzzy},
		{match.ModeGlob, "glob", keymap.ActionSearchModeGlob, m.cfg.Display.EnableGlob},
		{match.ModeRegex, "regex", keymap.ActionSearchModeRegex, m.cfg.Display.EnableRegex},
	}

	for _, mode := range modes {
		if !mode.enabled {
			continue
		}

		pills = append(pills, indicatorPill{
			label:  mode.label,
			fg:     searchModeIndicatorFg,
			active: m.mode == mode.mode,
			action: mode.action,
		})
	}

	pills = append(
		pills,
		indicatorPill{
			label:  "cwd",
			fg:     toggleIndicatorFg,
			active: m.cwdMode,
			action: keymap.ActionSearchCWDToggle,
		},
		failToggleIndicator(m.failFilter),
		indicatorPill{
			label:  "dedup",
			fg:     toggleIndicatorFg,
			active: m.dedupe,
			action: keymap.ActionSearchDedupeToggle,
		},
		dateSortIndicator(m.historySort),
	)

	return pills
}

func dateSortIndicator(mode historySortMode) indicatorPill {
	label, active := "date", false

	switch mode {
	case historySortOff:
	case historySortNewest:
		label, active = "newest", true
	case historySortOldest:
		label, active = "oldest", true
	}

	return indicatorPill{
		label:  label,
		fg:     toggleIndicatorFg,
		active: active,
		action: keymap.ActionSearchSortNext,
	}
}

func (m *Model) visibleIndicatorPills(width int) []indicatorPill {
	pills := m.indicatorPills()

	for len(pills) > 0 && m.indicatorPillsWidth(pills) > width {
		pills = pills[:len(pills)-1]
	}

	return pills
}

func (m *Model) indicatorPillsWidth(pills []indicatorPill) int {
	if len(pills) == 0 {
		return 0
	}

	width := 0

	for i, pill := range pills {
		if i > 0 {
			width++
		}

		width += indicatorPillWidth(pill)
	}

	return width
}

func indicatorPillWidth(pill indicatorPill) int {
	return lipgloss.Width(pill.label) + indicatorPillPaddingX*2
}

func (m *Model) renderIndicatorPill(pill indicatorPill) string {
	if pill.active {
		style := m.styles.IndicatorActive
		if pill.fg != "" {
			style = style.Foreground(lipgloss.Color(pill.fg))
		}

		return style.Render(pill.label)
	}

	return m.styles.IndicatorInactive.Render(pill.label)
}

func (m *Model) renderHeader() string {
	width := m.width
	indicators := m.renderIndicators()

	fillWidth := max(width-lipgloss.Width(indicators), 0)

	line := indicators + strings.Repeat(" ", fillWidth)

	return m.styles.HeaderBar.Width(width).Render(line)
}

func (m *Model) isMerged() bool {
	width := m.width
	prompt := m.cfg.Theme.Prompt
	promptWidth := lipgloss.Width(m.styles.Prompt.Render(prompt))
	indicators := m.renderIndicators()
	indicatorWidth := lipgloss.Width(indicators)
	gap := 2
	remaining := width - promptWidth - indicatorWidth - gap

	return remaining >= minInputWidth
}

func (m *Model) chromeHeight() int {
	chrome := 1
	if !m.cfg.Display.ShowHints {
		chrome = 0
	}

	if m.cfg.Display.MultilinePreview == "preview_pane" {
		chrome += previewPaneHeight
	}

	if m.isMerged() {
		return chrome + 1
	}

	return chrome + 2
}

func (m *Model) renderInputBar() string {
	width := m.width
	prompt := m.styles.Prompt.Render(m.cfg.Theme.Prompt)
	indicators := m.renderIndicators()

	promptWidth := lipgloss.Width(prompt)
	indicatorWidth := lipgloss.Width(indicators)
	gap := 2

	remaining := width - promptWidth - indicatorWidth - gap
	if remaining < minInputWidth {
		return m.renderHeader() + "\n" + m.renderInput()
	}

	// Temporarily narrow the input so its View() doesn't pad to full width
	origWidth := m.input.Width()
	inputWidth := remaining
	m.input.SetWidth(inputWidth)
	input := m.input.View()
	m.input.SetWidth(origWidth)

	leftContent := prompt + input
	leftWidth := lipgloss.Width(leftContent)
	fillWidth := max(width-leftWidth-indicatorWidth, 0)

	line := leftContent + strings.Repeat(" ", fillWidth) + indicators

	return m.styles.Input.Width(width).Render(line)
}

func (m *Model) renderInput() string {
	width := m.width
	prompt := m.styles.Prompt.Render(m.cfg.Theme.Prompt)
	input := m.input.View()

	contentWidth := lipgloss.Width(prompt) + lipgloss.Width(input)
	padding := max(width-contentWidth, 0)

	line := prompt + input + strings.Repeat(" ", padding)

	return m.styles.Input.Width(width).Render(line)
}

func (m *Model) emptyStateMessage() string {
	switch {
	case m.dbErr != nil:
		return m.styles.ExitFail.Render("  Error: " + m.dbErr.Error())
	case m.loadingHistory:
		return m.styles.Dimmed.Render("  loading history...")
	case m.input.Value() == "":
		return m.styles.Dimmed.Render("  No history entries found")
	default:
		return m.styles.Dimmed.Render("  No matches found")
	}
}

func (m *Model) renderEmptyState(headerRows int) string {
	msg := m.emptyStateMessage()
	fill := max(m.height-1-headerRows, 0)

	if headerRows > 0 {
		return m.renderResultsHeader() + "\n" + msg + strings.Repeat("\n", fill)
	}

	return msg + strings.Repeat("\n", fill)
}

func (m *Model) renderResults() string {
	width := m.width
	layout := m.resultLayout()
	now := time.Now()

	headerRows := resultsHeaderRows
	if m.height <= resultsHeaderRows {
		headerRows = 0
	}

	start, end := m.visibleResultRange()
	if start == end {
		return m.renderEmptyState(headerRows)
	}

	cacheKey := m.resultsBlockCacheKey(layout, now)
	if m.resultsCache.valid && m.resultsCache.key == cacheKey {
		return m.resultsCache.value
	}

	lines := make([]string, 0, max(m.height, 0))
	if headerRows > 0 {
		lines = append(lines, m.renderResultsHeaderWithLayout(layout))
	}

	for idx := start; idx < end; idx++ {
		if len(lines) >= m.height {
			break
		}

		selected := idx == m.cursor

		if m.expandsResult(idx) {
			remaining := m.height - len(lines)
			if remaining <= 0 {
				break
			}

			expandedLines := m.renderExpandedResultLinesWithLayout(idx, layout, now, remaining)
			lines = append(lines, expandedLines...)

			continue
		}

		line := m.renderResultLine(idx, selected, layout, now)
		if lineWidth := lipgloss.Width(line); lineWidth < width {
			line += strings.Repeat(" ", width-lineWidth)
		}

		lines = append(lines, line)
	}

	for len(lines) < m.height {
		lines = append(lines, strings.Repeat(" ", width))
	}

	result := strings.Join(lines, "\n")
	m.resultsCache = cachedResultsBlock{
		key:   cacheKey,
		value: result,
		valid: true,
	}

	return result
}

func (m *Model) resultsBlockCacheKey(layout resultLayout, now time.Time) resultsBlockCacheKey {
	return resultsBlockCacheKey{
		width:            layout.width,
		height:           m.height,
		cursor:           m.cursor,
		displayLen:       len(m.displayEntries),
		query:            m.input.Value(),
		mode:             m.mode,
		historySort:      m.historySort,
		showDir:          layout.showDir,
		multilinePreview: m.cfg.Display.MultilinePreview,
		timeFormat:       m.cfg.Display.TimeFormat,
		durationFormat:   m.cfg.Display.DurationFormat,
		timeBucket:       resultLineTimeBucket(m.cfg.Display.TimeFormat, now),
	}
}

func (m *Model) resultLayout() resultLayout {
	width := m.width

	barChar := m.cfg.Theme.SelectionBarChar
	if barChar == "" {
		barChar = defaultSelectionChar
	}

	prefixWidth := lipgloss.Width(barChar)
	exitWidth := 4
	durWidth := 8
	timeWidth := timeColumnWidth(m.cfg.Display.TimeFormat)
	sep := "  "

	var dirWidth int
	if m.cfg.Display.ShowDirectory {
		dirWidth = dirColumnWidth(width)
	}

	columnsWidth := prefixWidth + exitWidth + durWidth + timeWidth + (len(sep) * 3)
	if m.cfg.Display.ShowDirectory {
		columnsWidth += dirWidth + len(sep)
	}

	cmdWidth := width - columnsWidth

	return resultLayout{
		width:       width,
		prefixWidth: prefixWidth,
		exitWidth:   exitWidth,
		durWidth:    durWidth,
		timeWidth:   timeWidth,
		dirWidth:    dirWidth,
		cmdWidth:    cmdWidth,
		sep:         sep,
		barChar:     barChar,
		showDir:     m.cfg.Display.ShowDirectory,
	}
}

func (m *Model) renderSelectionPrefix(layout resultLayout, fullLineBg bool) string {
	if !config.BoolDefault(m.cfg.Theme.SelectionBarShow, true) {
		if fullLineBg {
			return m.styles.FullLineFill.Render(strings.Repeat(" ", layout.prefixWidth))
		}

		return strings.Repeat(" ", layout.prefixWidth)
	}

	if fullLineBg {
		return m.styles.SelectionBarFullLine.Render(layout.barChar)
	}

	return m.styles.SelectionBar.Render(layout.barChar)
}

func (m *Model) renderResultLine(
	entryIdx int,
	selected bool,
	layout resultLayout,
	now time.Time,
) string {
	if entryIdx >= len(m.displayEntries) {
		return strings.Repeat(" ", layout.width)
	}

	entry := m.displayEntries[entryIdx]

	cacheKey := m.resultLineCacheKey(entry, layout, now)
	if cached, ok := m.cachedResultLine(entryIdx, cacheKey, selected); ok {
		return cached
	}

	line := m.renderResultLineContent(entryIdx, entry, selected, layout, now)
	if !selected {
		line = strings.Repeat(" ", layout.prefixWidth) + line
		m.cacheResultLine(entryIdx, cacheKey, line)

		return line
	}

	return m.renderSelectedResultLine(line, layout)
}

func (m *Model) cachedResultLine(
	entryIdx int,
	cacheKey resultLineCacheKey,
	selected bool,
) (string, bool) {
	if selected {
		return "", false
	}

	cached, ok := m.lineCache[entryIdx]
	if ok && cached.key == cacheKey {
		return cached.line, true
	}

	return "", false
}

func (m *Model) renderResultLineContent(
	entryIdx int,
	entry history.ScoredEntry,
	selected bool,
	layout resultLayout,
	now time.Time,
) string {
	cmd, renderedCmd := m.renderResultCommand(entryIdx, entry, selected, layout)
	fullLineBg := selected && config.BoolDefault(m.cfg.Theme.SelectionFullLine, true)
	exitStyle, metaStyle := m.resultMetaStyles(entry.Entry.ExitCode, fullLineBg)

	exitStyled := exitStyle.Render(formatExit(entry.Entry.ExitCode, layout.exitWidth))
	durStyled := metaStyle.Render(
		formatDuration(entry.Entry.DurationMS, m.cfg.Display.DurationFormat, layout.durWidth),
	)
	timeStyled := metaStyle.Render(
		formatWhenAt(entry.Entry.TimestampMS, m.cfg.Display.TimeFormat, layout.timeWidth, now),
	)
	cmdStyled := m.padRenderedCell(renderedCmd, layout.cmdWidth, lipgloss.Width(cmd), fullLineBg)

	styledSep := layout.sep
	if fullLineBg {
		styledSep = m.styles.FullLineFill.Render(layout.sep)
	}

	if !layout.showDir {
		return exitStyled + styledSep + durStyled + styledSep + timeStyled + styledSep + cmdStyled
	}

	dirStyled := metaStyle.Render(
		padLeft(
			formatDirectory(entry.Entry.Directory, layout.dirWidth, m.homeDir),
			layout.dirWidth,
		),
	)

	return exitStyled + styledSep + durStyled + styledSep + timeStyled + styledSep + cmdStyled + styledSep + dirStyled
}

func (m *Model) renderResultCommand(
	entryIdx int,
	entry history.ScoredEntry,
	selected bool,
	layout resultLayout,
) (string, string) {
	cmd := entry.Entry.Command
	matched := m.cachedRenderMatch(entryIdx, cmd)

	fullLineBg := selected && config.BoolDefault(m.cfg.Theme.SelectionFullLine, true)

	cmd, matched = collapseMultiline(cmd, matched, m.cfg.Display.MultilineCollapse)
	matched = m.ensureRenderMatchRanges(cmd, matched)
	cmd, matched = truncateWithRanges(cmd, matched, layout.cmdWidth)

	cmdStyle, matchStyle := m.styles.Cmd, m.styles.Match

	switch {
	case fullLineBg:
		cmdStyle, matchStyle = m.styles.SelectedCmdFullLine, m.styles.MatchFullLine
	case selected:
		cmdStyle = m.styles.SelectedCmd
	}

	return cmd, m.renderHighlightedCommand(cmd, matched, cmdStyle, matchStyle)
}

func (m *Model) renderHighlightedCommand(
	cmd string,
	matched *match.Match,
	cmdStyle lipgloss.Style,
	matchStyle lipgloss.Style,
) string {
	if matched != nil && len(matched.MatchedRanges) > 0 && m.input.Value() != "" {
		return m.highlightMatches(cmd, matched.MatchedRanges, cmdStyle, matchStyle)
	}

	return cmdStyle.Render(cmd)
}

func (m *Model) resultMetaStyles(exitCode int, fullLineBg bool) (lipgloss.Style, lipgloss.Style) {
	switch {
	case fullLineBg && exitCode != 0:
		return m.styles.ExitFailFullLine, m.styles.MetaFullLine
	case fullLineBg:
		return m.styles.ExitOKFullLine, m.styles.MetaFullLine
	case exitCode != 0:
		return m.styles.ExitFail, m.styles.Meta
	default:
		return m.styles.ExitOK, m.styles.Meta
	}
}

func (m *Model) renderSelectedResultLine(line string, layout resultLayout) string {
	fullLineBg := config.BoolDefault(m.cfg.Theme.SelectionFullLine, true)
	prefix := m.renderSelectionPrefix(layout, fullLineBg)

	fullLine := prefix + line
	if fullLineBg {
		if lineWidth := lipgloss.Width(fullLine); lineWidth < layout.width {
			fullLine += m.styles.FullLineFill.Render(strings.Repeat(" ", layout.width-lineWidth))
		}
	}

	return fullLine
}

func (m *Model) resultLineCacheKey(
	entry history.ScoredEntry,
	layout resultLayout,
	now time.Time,
) resultLineCacheKey {
	return resultLineCacheKey{
		width:          layout.width,
		cmdWidth:       layout.cmdWidth,
		entryID:        entry.Entry.ID,
		query:          m.input.Value(),
		mode:           m.mode,
		showDir:        layout.showDir,
		timeFormat:     m.cfg.Display.TimeFormat,
		durationFormat: m.cfg.Display.DurationFormat,
		timeBucket:     resultLineTimeBucket(m.cfg.Display.TimeFormat, now),
	}
}

func resultLineTimeBucket(timeFormat string, now time.Time) int64 {
	if timeFormat == "absolute" {
		return 0
	}

	return now.Unix()
}

func (m *Model) cacheResultLine(entryIdx int, key resultLineCacheKey, line string) {
	if m.lineCache == nil {
		m.lineCache = make(map[int]cachedResultLine, m.pageSize()+1)
	}

	if len(m.lineCache) > max(m.pageSize()*4, 32) {
		clear(m.lineCache)
	}

	m.lineCache[entryIdx] = cachedResultLine{
		key:  key,
		line: line,
	}
}

func (m *Model) expandsResult(idx int) bool {
	return m.cfg.Display.MultilinePreview == "expand" && idx == m.cursor && m.entryIsMultiline(idx)
}

func (m *Model) entryIsMultiline(idx int) bool {
	if idx >= len(m.displayEntries) {
		return false
	}

	return strings.Contains(m.displayEntries[idx].Entry.Command, "\n")
}

func (m *Model) renderExpandedFirstLineAt(
	entry *history.ScoredEntry,
	layout resultLayout,
	fullLineBg bool,
	cmdLine string,
	matched *match.Match,
	now time.Time,
) string {
	cmdStyle, matchStyle := m.styles.SelectedCmd, m.styles.Match
	if fullLineBg {
		cmdStyle, matchStyle = m.styles.SelectedCmdFullLine, m.styles.MatchFullLine
	}

	renderedCmd := m.renderHighlightedCommand(cmdLine, matched, cmdStyle, matchStyle)
	exitStyle, metaStyle := m.resultMetaStyles(entry.Entry.ExitCode, fullLineBg)

	exitStyled := exitStyle.Render(formatExit(entry.Entry.ExitCode, layout.exitWidth))
	durStyled := metaStyle.Render(
		formatDuration(entry.Entry.DurationMS, m.cfg.Display.DurationFormat, layout.durWidth),
	)
	timeStyled := metaStyle.Render(
		formatWhenAt(entry.Entry.TimestampMS, m.cfg.Display.TimeFormat, layout.timeWidth, now),
	)
	cmdStyled := m.padRenderedCell(
		renderedCmd,
		layout.cmdWidth,
		lipgloss.Width(cmdLine),
		fullLineBg,
	)

	styledSep := layout.sep
	if fullLineBg {
		styledSep = m.styles.FullLineFill.Render(layout.sep)
	}

	var line string

	if layout.showDir {
		dirStyled := metaStyle.Render(
			padLeft(
				formatDirectory(entry.Entry.Directory, layout.dirWidth, m.homeDir),
				layout.dirWidth,
			),
		)
		line = exitStyled + styledSep + durStyled + styledSep + timeStyled + styledSep +
			cmdStyled + styledSep + dirStyled
	} else {
		line = exitStyled + styledSep + durStyled + styledSep + timeStyled + styledSep + cmdStyled
	}

	prefix := m.renderSelectionPrefix(layout, fullLineBg)

	return prefix + line
}

func (m *Model) renderExpandedContinuationLine(
	layout resultLayout,
	fullLineBg bool,
	cmdLine string,
	matched *match.Match,
) string {
	cmdStyle, matchStyle := m.styles.SelectedCmd, m.styles.Match
	if fullLineBg {
		cmdStyle, matchStyle = m.styles.SelectedCmdFullLine, m.styles.MatchFullLine
	}

	renderedCmd := m.renderHighlightedCommand(cmdLine, matched, cmdStyle, matchStyle)

	metaWidth := layout.exitWidth + layout.durWidth + layout.timeWidth + (len(layout.sep) * 3)
	if layout.showDir {
		metaWidth += layout.dirWidth + len(layout.sep)
	}

	continuationChar := "│ "
	if !config.BoolDefault(m.cfg.Theme.SelectionBarShow, true) {
		continuationChar = "  "
	}

	padding := strings.Repeat(" ", metaWidth)
	cmdStyled := m.padRenderedCell(
		renderedCmd,
		layout.cmdWidth,
		lipgloss.Width(cmdLine),
		fullLineBg,
	)
	lineContent := continuationChar + padding + cmdStyled

	if fullLineBg {
		return m.styles.FullLineFill.Render(lineContent)
	}

	return lineContent
}

func (m *Model) padLine(line string, width int, fullLineBg bool) string {
	lineWidth := lipgloss.Width(line)
	if lineWidth >= width {
		return line
	}

	padding := strings.Repeat(" ", width-lineWidth)
	if fullLineBg {
		return line + m.styles.FullLineFill.Render(padding)
	}

	return line + padding
}

func (m *Model) padRenderedCell(
	rendered string,
	width int,
	visibleWidth int,
	fullLineBg bool,
) string {
	padding := width - visibleWidth
	if padding <= 0 {
		return rendered
	}

	spaces := strings.Repeat(" ", padding)
	if fullLineBg {
		spaces = m.styles.FullLineFill.Render(spaces)
	}

	return rendered + spaces
}

func padLeft(s string, width int) string {
	padding := width - lipgloss.Width(s)
	if padding <= 0 {
		return s
	}

	return strings.Repeat(" ", padding) + s
}

func (m *Model) renderExpandedResultLines(entryIdx int) []string {
	layout := m.resultLayout()
	return m.renderExpandedResultLinesWithLayout(entryIdx, layout, time.Now(), 0)
}

func (m *Model) renderExpandedResultLinesWithLayout(
	entryIdx int,
	layout resultLayout,
	now time.Time,
	maxLines int,
) []string {
	if entryIdx >= len(m.displayEntries) {
		return nil
	}

	entry := m.displayEntries[entryIdx]
	fullLineBg := config.BoolDefault(m.cfg.Theme.SelectionFullLine, true)

	var cmdLines []string
	if maxLines > 0 {
		cmdLines = strings.SplitN(entry.Entry.Command, "\n", maxLines+1)
		if len(cmdLines) > maxLines {
			cmdLines = cmdLines[:maxLines]
		}
	} else {
		cmdLines = strings.Split(entry.Entry.Command, "\n")
	}

	entryMatch := &entry.Match
	hasEntryRanges := len(entryMatch.MatchedRanges) > 0
	lineStart := 0

	result := make([]string, 0, len(cmdLines))
	for i, cmdLine := range cmdLines {
		lineRunes := len([]rune(cmdLine))
		lineEnd := lineStart + lineRunes

		var lineMatch *match.Match

		if hasEntryRanges {
			ranges := matchRangesInWindow(entryMatch.MatchedRanges, lineStart, lineEnd, 0)
			if len(ranges) > 0 {
				matchCopy := *entryMatch
				matchCopy.MatchedRanges = ranges
				lineMatch = &matchCopy
			}
		}

		lineStart = lineEnd + 1

		cmdLine, lineMatch = expandTabsWithRanges(cmdLine, lineMatch)
		if !hasEntryRanges && m.input.Value() != "" {
			lineMatch = m.ensureRenderMatchRanges(cmdLine, &match.Match{
				Index:         entryMatch.Index,
				Score:         entryMatch.Score,
				MatchedRanges: nil,
			})
		}

		cmdLine, lineMatch = truncateWithRanges(cmdLine, lineMatch, layout.cmdWidth)

		var line string
		if i == 0 {
			line = m.renderExpandedFirstLineAt(&entry, layout, fullLineBg, cmdLine, lineMatch, now)
		} else {
			line = m.renderExpandedContinuationLine(layout, fullLineBg, cmdLine, lineMatch)
		}

		result = append(result, m.padLine(line, layout.width, fullLineBg))
	}

	return result
}

func (m *Model) renderFooter() string {
	m.ensureKeymap()

	width := m.width
	right := m.styles.HelpDesc.Render(m.matchCountLabel())
	contentWidth := max(width-lipgloss.Width(m.styles.Footer.Render("")), 0)
	maxLeftWidth := max(contentWidth-lipgloss.Width(right)-footerMinGap, 0)
	left := m.renderFooterLeft(maxLeftWidth)
	line := layoutFooterLine(left, right, contentWidth)

	return m.styles.Footer.Width(width).Render(line)
}

func (m *Model) matchCountLabel() string {
	label := formatMatchCountLabel(len(m.displayEntries))
	if !m.historyComplete && len(m.allEntries) > 0 {
		return label + "+"
	}

	if m.loadingHistory {
		return "loading more..."
	}

	return label
}

func (m *Model) renderFooterLeft(maxWidth int) string {
	m.ensureKeymap()

	pending := m.pendingKeyLabel()
	status := m.statusMsg

	showPreviewHint := m.cfg.Display.MultilinePreview == "popup" && m.selectedIsMultiline()
	if m.footerCache.valid &&
		m.footerCache.maxWidth == maxWidth &&
		m.footerCache.showPreviewHint == showPreviewHint &&
		m.footerCache.hoveredAction == m.hoveredFooterAction &&
		m.footerCache.pending == pending &&
		m.footerCache.status == status &&
		m.footerCache.keymap == m.keymap {
		return m.footerCache.left
	}

	left := m.renderFooterLeftContent(maxWidth, pending, status)
	m.footerCache = footerCache{
		maxWidth:        maxWidth,
		showPreviewHint: showPreviewHint,
		hoveredAction:   m.hoveredFooterAction,
		pending:         pending,
		status:          status,
		keymap:          m.keymap,
		left:            left,
		valid:           true,
	}

	return left
}

func (m *Model) renderFooterLeftContent(maxWidth int, pending string, status string) string {
	if pending != "" {
		return m.styles.HelpKey.Render("keys:") + " " +
			m.styles.HelpDesc.Render(trimToWidth(pending+" …", max(maxWidth-7, 1)))
	}

	if status != "" {
		return m.styles.Dimmed.Render(trimToWidth(status, maxWidth))
	}

	shortcuts := m.visibleFooterShortcuts(maxWidth)
	parts := make([]string, 0, len(shortcuts))

	for _, shortcut := range shortcuts {
		parts = append(parts, m.renderFooterShortcut(shortcut))
	}

	return strings.Join(parts, "  ")
}

func (m *Model) pendingKeyLabel() string {
	if m.resolver == nil {
		return ""
	}

	return m.resolver.Pending()
}

func (m *Model) renderFooterShortcut(shortcut footerShortcut) string {
	if shortcut.action != keymap.ActionNone && shortcut.action == m.hoveredFooterAction {
		key := m.styles.HelpKeyHover.Render(shortcut.key)
		desc := m.styles.HelpDescHover.Render(shortcut.desc)

		return key + m.styles.FooterHover.Render(" ") + desc
	}

	key := m.styles.HelpKey.Render(shortcut.key)
	desc := m.styles.HelpDesc.Render(shortcut.desc)

	return key + " " + desc
}

func formatMatchCountLabel(count int) string {
	return fmt.Sprintf("matches: %d", count)
}

func layoutFooterLine(left string, right string, width int) string {
	if width <= 0 {
		return ""
	}

	rightWidth := lipgloss.Width(right)
	if rightWidth >= width {
		return right
	}

	leftWidth := lipgloss.Width(left)
	if leftWidth > 0 && leftWidth+footerMinGap+rightWidth <= width {
		return left + strings.Repeat(" ", width-leftWidth-rightWidth) + right
	}

	return strings.Repeat(" ", width-rightWidth) + right
}

func (m *Model) selectedIsMultiline() bool {
	if len(m.displayEntries) == 0 || m.cursor >= len(m.displayEntries) {
		return false
	}

	return strings.Contains(m.displayEntries[m.cursor].Entry.Command, "\n")
}

func (m *Model) renderPreviewPane() string {
	width := m.width

	if len(m.displayEntries) == 0 || m.cursor >= len(m.displayEntries) {
		emptyLine := strings.Repeat(" ", width)

		lines := make([]string, 0, previewPaneHeight)
		for range previewPaneHeight {
			lines = append(lines, emptyLine)
		}

		return strings.Join(lines, "\n")
	}

	cmd := m.displayEntries[m.cursor].Entry.Command

	header := m.styles.PreviewHeader.Render("─ Preview ─")
	headerLine := header + strings.Repeat("─", max(width-lipgloss.Width(header), 0))

	cmd = strings.ReplaceAll(cmd, "\t", "    ")
	cmdLines := strings.Split(cmd, "\n")

	contentHeight := previewPaneHeight - 1

	var displayLines []string

	for i := 0; i < contentHeight && i < len(cmdLines); i++ {
		line := cmdLines[i]
		line = trimToWidth(line, width)

		if lineWidth := lipgloss.Width(line); lineWidth < width {
			line += strings.Repeat(" ", width-lineWidth)
		}

		displayLines = append(displayLines, m.styles.Dimmed.Render(line))
	}

	for len(displayLines) < contentHeight {
		displayLines = append(displayLines, strings.Repeat(" ", width))
	}

	return headerLine + "\n" + strings.Join(displayLines, "\n")
}

func (m *Model) overlayBoxGeometry(title string) overlayBoxConfig {
	width := m.width

	boxWidth := width - 4
	if boxWidth < 10 {
		boxWidth = width
	}

	padY, padX := 1, 2
	sep := "\n\n"
	chromeRows := 8

	usableHeight := m.usableTerminalHeight()
	if usableHeight > 0 && usableHeight < 9 {
		padY = 0
		padX = 1
		sep = "\n"
		chromeRows = 4
	}

	contentWidth := max(boxWidth-(padX*2), 1)

	budget := -1
	if usableHeight > 0 {
		budget = max(usableHeight-chromeRows, 0)
	}

	return overlayBoxConfig{
		title:        title,
		lines:        nil,
		footer:       nil,
		boxWidth:     boxWidth,
		contentWidth: contentWidth,
		padY:         padY,
		padX:         padX,
		sep:          sep,
		budget:       budget,
		scroll:       0,
	}
}

func (m *Model) renderOverlayBox(cfg overlayBoxConfig) string {
	total := len(cfg.lines)
	budget := cfg.budget
	visible := cfg.lines
	start := 0
	end := total

	if budget >= 0 && total > budget {
		maxScroll := total - max(budget, 0)
		start = min(max(cfg.scroll, 0), maxScroll)
		end = min(start+max(budget, 0), total)
		visible = cfg.lines[start:end]
	}

	scrollLabel := ""
	if budget > 0 && total > budget {
		scrollLabel = fmt.Sprintf("%d-%d / %d", start+1, end, total)
	}

	title := cfg.title
	if scrollLabel != "" {
		title = strings.TrimRight(title, " ") + " " + scrollLabel + " "
	}

	titleWidth := max(cfg.contentWidth-4, 1)
	header := m.styles.Title.Render(trimToWidth(title, titleWidth))

	rightStatus := ""

	if m.resolver != nil {
		if pending := m.resolver.Pending(); pending != "" {
			rightStatus = "keys: " + pending + " …"
		}
	}

	footer := m.renderOverlayFooter(cfg.footer, rightStatus, cfg.contentWidth)

	var boxContent string
	if len(visible) == 0 {
		boxContent = header + cfg.sep + footer
	} else {
		boxContent = header + cfg.sep + strings.Join(visible, "\n") + cfg.sep + footer
	}

	return lipgloss.NewStyle().
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("8")).
		Padding(cfg.padY, cfg.padX).
		Width(cfg.boxWidth + panelBorderW).
		Render(boxContent)
}

func (m *Model) actionHint(label string, actions ...keymap.Action) (overlayHint, bool) {
	keys := make([]string, 0, len(actions))

	for _, action := range actions {
		if key := m.keymap.PrimaryKey(action); key != "" {
			keys = append(keys, key)
		}
	}

	if len(keys) == 0 {
		return overlayHint{keys: "", label: ""}, false
	}

	return overlayHint{keys: strings.Join(keys, "/"), label: label}, true
}

func (m *Model) overlayHintForAction(label string, action keymap.Action) (overlayHint, bool) {
	if hint, ok := m.actionHint(label, action); ok {
		return hint, true
	}

	return overlayHint{keys: "", label: ""}, false
}

func (m *Model) renderOverlayFooter(
	hints []overlayHint,
	scrollLabel string,
	width int,
) string {
	if width <= 0 {
		return ""
	}

	right := ""
	rightWidth := 0

	if scrollLabel != "" {
		right = m.styles.HelpKey.Render(scrollLabel)
		rightWidth = lipgloss.Width(right)
	}

	available := width
	if rightWidth > 0 {
		available = max(width-rightWidth-footerMinGap, 0)
	}

	parts := make([]string, 0, len(hints))
	used := 0

	for _, hint := range hints {
		part := m.renderOverlayHint(hint)
		partWidth := lipgloss.Width(part)

		if len(parts) == 0 {
			if partWidth > available {
				break
			}
		} else if used+2+partWidth > available {
			break
		}

		if len(parts) > 0 {
			used += 2
		}

		parts = append(parts, part)
		used += partWidth
	}

	left := strings.Join(parts, "  ")
	if len(parts) == 0 && len(hints) > 0 && available > 0 {
		left = m.styles.Dimmed.Render(
			trimToWidth(hints[0].keys+" "+hints[0].label, available),
		)
		used = lipgloss.Width(left)
	}

	if rightWidth == 0 {
		return left
	}

	if used == 0 {
		return strings.Repeat(" ", max(width-rightWidth, 0)) + right
	}

	gap := max(width-used-rightWidth, footerMinGap)

	return left + strings.Repeat(" ", gap) + right
}

func (m *Model) renderOverlayHint(hint overlayHint) string {
	if hint.keys == "" {
		return m.styles.Dimmed.Render(hint.label)
	}

	return m.styles.HelpKey.Render(hint.keys) + " " + m.styles.HelpDesc.Render(hint.label)
}

func (m *Model) helpTitle() string {
	scopeName := "all"
	if m.helpScopeFilter != "" {
		scopeName = string(m.helpScopeFilter)
	}

	label := scopeName
	if m.helpShowUnbound {
		label += ", +unbound"
	}

	return " Keybindings (" + label + ") "
}

func (m *Model) helpHeightWidths(contentWidth int) (int, int, int) {
	if m.helpShowActionNames && contentWidth >= 60 {
		keyWidth := min(22, max(12, contentWidth/4))
		nameWidth := min(28, max(12, contentWidth/3))

		descWidth := contentWidth - 2 - keyWidth - 2 - nameWidth - 2
		if descWidth >= 10 {
			return keyWidth, nameWidth, descWidth
		}
	}

	keyWidth := min(22, max(10, contentWidth/3))
	descWidth := max(contentWidth-2-keyWidth-2, 4)

	return keyWidth, 0, descWidth
}

func wrapCell(text string, width int) []string {
	if width <= 0 {
		return []string{""}
	}

	lines := wrapToWidth(text, width)
	if len(lines) == 0 {
		return []string{""}
	}

	return lines
}

func wrapWordsCell(text string, width int) []string {
	if width <= 0 {
		return []string{""}
	}

	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}

	var lines []string

	current := ""

	for _, word := range words {
		if lipgloss.Width(word) > width {
			if current != "" {
				lines = append(lines, current)
			}

			parts := wrapToWidth(word, width)
			lines = append(lines, parts[:len(parts)-1]...)
			current = parts[len(parts)-1]

			continue
		}

		if current == "" {
			current = word
			continue
		}

		candidate := current + " " + word
		if lipgloss.Width(candidate) <= width {
			current = candidate
			continue
		}

		lines = append(lines, current)
		current = word
	}

	if current != "" {
		lines = append(lines, current)
	}

	return lines
}

func cellAt(lines []string, idx int) string {
	if idx < len(lines) {
		return lines[idx]
	}

	return ""
}

func padCell(text string, width int) string {
	padding := width - lipgloss.Width(text)
	if padding <= 0 {
		return text
	}

	return text + strings.Repeat(" ", padding)
}

func (m *Model) renderHelpSpecLines(
	spec keymap.ActionSpec,
	keysText string,
	unbound bool,
	keyWidth int,
	nameWidth int,
	descWidth int,
) []string {
	keyStyle := m.styles.HelpKey
	if unbound {
		keyStyle = m.styles.Dimmed
	}

	keyLines := wrapCell(keysText, keyWidth)
	descLines := wrapWordsCell(spec.Summary, descWidth)

	var nameLines []string
	if nameWidth > 0 {
		nameLines = wrapCell(spec.FullName(), nameWidth)
	}

	rows := max(len(keyLines), len(descLines), len(nameLines))
	out := make([]string, 0, rows)

	for i := range rows {
		keyCell := padCell(cellAt(keyLines, i), keyWidth)
		line := "  " + keyStyle.Render(keyCell)

		if nameWidth > 0 {
			nameCell := padCell(cellAt(nameLines, i), nameWidth)
			line += "  " + m.styles.Dimmed.Render(nameCell)
		}

		desc := cellAt(descLines, i)
		if desc != "" || i == 0 {
			line += "  " + m.styles.HelpDesc.Render(desc)
		}

		out = append(out, line)
	}

	return out
}

func (m *Model) helpLines(contentWidth int) []string {
	keyWidth, nameWidth, descWidth := m.helpHeightWidths(contentWidth)

	lines := make([]string, 0, len(keymap.AllSpecs()))
	lastScope := keymap.Scope("")
	lastCategory := ""

	for _, spec := range keymap.AllSpecs() {
		if m.helpScopeFilter != "" && spec.Scope != m.helpScopeFilter {
			continue
		}

		keys := m.keymap.Keys(spec.ID)
		unbound := len(keys) == 0

		if unbound && !m.helpShowUnbound {
			continue
		}

		if m.helpScopeFilter == "" && spec.Scope != lastScope {
			if len(lines) > 0 {
				lines = append(lines, "")
			}

			lines = append(lines, m.styles.HelpKey.Render("["+string(spec.Scope)+"]"))
			lastScope = spec.Scope
			lastCategory = ""
		}

		if spec.Category != lastCategory {
			lines = append(lines, m.styles.Meta.Render("  "+spec.Category))
			lastCategory = spec.Category
		}

		keysText := strings.Join(keys, ", ")
		if unbound {
			keysText = "(unbound)"
		}

		lines = append(
			lines,
			m.renderHelpSpecLines(spec, keysText, unbound, keyWidth, nameWidth, descWidth)...,
		)
	}

	if len(lines) == 0 {
		lines = append(lines, m.styles.Dimmed.Render("  (no actions)"))
	}

	return lines
}

func (m *Model) helpHints() []overlayHint {
	hints := make([]overlayHint, 0, 5)

	if hint, ok := m.actionHint(
		"close",
		keymap.ActionHelpClose,
	); ok {
		hints = append(hints, hint)
	}

	if hint, ok := m.actionHint(
		"scroll",
		keymap.ActionHelpScrollUp,
		keymap.ActionHelpScrollDown,
	); ok {
		hints = append(hints, hint)
	}

	for _, action := range []struct {
		label  string
		action keymap.Action
	}{
		{label: "unbound", action: keymap.ActionHelpToggleUnbound},
		{label: "scope", action: keymap.ActionHelpCycleScopeFilter},
		{label: "names", action: keymap.ActionHelpToggleActionNames},
	} {
		if hint, ok := m.overlayHintForAction(action.label, action.action); ok {
			hints = append(hints, hint)
		}
	}

	return hints
}

func (m *Model) renderHelp() string {
	m.ensureKeymap()

	boxCfg := m.overlayBoxGeometry(m.helpTitle())
	boxCfg.lines = m.helpLines(boxCfg.contentWidth)
	boxCfg.footer = m.helpHints()
	boxCfg.scroll = m.helpScroll

	return m.renderOverlayBox(boxCfg)
}

func (m *Model) previewRawLines() []string {
	lines := strings.Split(m.previewCommand, "\n")
	out := make([]string, len(lines))

	for i, line := range lines {
		out[i] = strings.ReplaceAll(line, "\t", "    ")
	}

	return out
}

func (m *Model) previewLines(contentWidth int) []string {
	raw := m.previewRawLines()
	if m.previewNoWrap {
		return raw
	}

	wrapped := make([]string, 0, len(raw))

	for _, line := range raw {
		wrapped = append(wrapped, wrapToWidth(line, contentWidth)...)
	}

	return wrapped
}

func sliceFromCellWidth(s string, skip int) string {
	if skip <= 0 {
		return s
	}

	runes := []rune(s)
	pos := 0
	cells := 0

	for pos < len(runes) {
		width := lipgloss.Width(string(runes[pos]))
		if cells+width > skip {
			break
		}

		cells += width
		pos++
	}

	return string(runes[pos:])
}

func (m *Model) previewHints() []overlayHint {
	hints := make([]overlayHint, 0, 7)

	if m.statusMsg != "" {
		hints = append(hints, overlayHint{keys: "", label: m.statusMsg})
	}

	for _, action := range []struct {
		label  string
		action keymap.Action
	}{
		{label: "close", action: keymap.ActionPreviewClose},
		{label: "accept", action: keymap.ActionPreviewAccept},
		{label: "copy", action: keymap.ActionPreviewCopy},
		{label: "wrap", action: keymap.ActionPreviewToggleWrap},
	} {
		if hint, ok := m.overlayHintForAction(action.label, action.action); ok {
			hints = append(hints, hint)
		}
	}

	if hint, ok := m.actionHint(
		"scroll",
		keymap.ActionPreviewScrollUp,
		keymap.ActionPreviewScrollDown,
	); ok {
		hints = append(hints, hint)
	}

	return hints
}

func (m *Model) renderPreviewPopup() string {
	m.ensureKeymap()

	boxCfg := m.overlayBoxGeometry(" Command Preview ")
	lines := m.previewLines(boxCfg.contentWidth)

	if m.previewNoWrap {
		for i, line := range lines {
			lines[i] = trimToWidth(sliceFromCellWidth(line, m.previewScrollX), boxCfg.contentWidth)
		}
	}

	boxCfg.lines = lines
	boxCfg.footer = m.previewHints()
	boxCfg.scroll = m.previewScroll

	return m.renderOverlayBox(boxCfg)
}

func (m *Model) overlayBudget() int {
	return m.overlayBoxGeometry("").budget
}

func (m *Model) helpPageSize() int {
	return max(m.overlayBudget(), 1)
}

func (m *Model) helpMaxScroll() int {
	budget := m.overlayBudget()
	if budget < 0 {
		return 0
	}

	geo := m.overlayBoxGeometry("")
	lines := m.helpLines(geo.contentWidth)

	return max(len(lines)-budget, 0)
}

func (m *Model) previewPageSize() int {
	return max(m.overlayBudget(), 1)
}

func (m *Model) previewMaxScroll() int {
	budget := m.overlayBudget()
	if budget < 0 {
		return 0
	}

	geo := m.overlayBoxGeometry("")
	lines := m.previewLines(geo.contentWidth)

	return max(len(lines)-budget, 0)
}

func (m *Model) visibleResultRange() (int, int) {
	count := len(m.displayEntries)
	if count == 0 {
		return 0, 0
	}

	maxVisible := min(m.pageSize(), count)

	// Window scrolling
	start := 0
	if m.cursor >= maxVisible {
		start = m.cursor - maxVisible + 1
	}

	end := start + maxVisible
	if end > count {
		end = count
		start = max(end-maxVisible, 0)
	}

	return start, end
}

func (m *Model) renderResultsHeader() string {
	return m.renderResultsHeaderWithLayout(m.resultLayout())
}

func (m *Model) renderResultsHeaderWithLayout(layout resultLayout) string {
	key := resultsHeaderCacheKey{
		width:       layout.width,
		cmdWidth:    layout.cmdWidth,
		dirWidth:    layout.dirWidth,
		timeWidth:   layout.timeWidth,
		showDir:     layout.showDir,
		barChar:     layout.barChar,
		prefixWidth: layout.prefixWidth,
	}
	if m.headerCache.valid && m.headerCache.key == key {
		return m.headerCache.value
	}

	exit := m.styles.ColumnHeader.Width(layout.exitWidth).Align(lipgloss.Right).Render("exit")
	dur := m.styles.ColumnHeader.Width(layout.durWidth).Align(lipgloss.Right).Render("time")
	when := m.styles.ColumnHeader.Width(layout.timeWidth).Align(lipgloss.Right).Render("when")
	cmd := m.styles.ColumnHeader.Width(layout.cmdWidth).Render("command")

	prefix := strings.Repeat(" ", layout.prefixWidth)

	var line string

	if layout.showDir {
		dir := m.styles.ColumnHeader.Width(layout.dirWidth).Align(lipgloss.Right).Render("dir")
		line = prefix + strings.Join([]string{exit, dur, when, cmd, dir}, layout.sep)
	} else {
		line = prefix + strings.Join([]string{exit, dur, when, cmd}, layout.sep)
	}

	if lipgloss.Width(line) < layout.width {
		line += strings.Repeat(" ", layout.width-lipgloss.Width(line))
	}

	value := m.styles.ColumnHeaderBar.Width(layout.width).Render(line)
	m.headerCache = cachedResultsHeader{
		key:   key,
		value: value,
		valid: true,
	}

	return value
}

func (m *Model) highlightMatches(
	text string,
	ranges []match.Range,
	baseStyle lipgloss.Style,
	matchStyle lipgloss.Style,
) string {
	if len(ranges) == 0 {
		return baseStyle.Render(text)
	}

	if isASCII(text) {
		return highlightASCIIMatches(text, ranges, baseStyle, matchStyle)
	}

	runes := []rune(text)

	var b strings.Builder

	pos := 0

	for _, r := range ranges {
		start := min(max(r.Start, 0), len(runes))

		end := min(max(r.End, start), len(runes))
		if start > pos {
			b.WriteString(baseStyle.Render(string(runes[pos:start])))
			pos = start
		}

		start = max(start, pos)
		if end > start {
			b.WriteString(matchStyle.Render(string(runes[start:end])))
			pos = end
		}
	}

	if pos < len(runes) {
		b.WriteString(baseStyle.Render(string(runes[pos:])))
	}

	return b.String()
}

func highlightASCIIMatches(
	text string,
	ranges []match.Range,
	baseStyle lipgloss.Style,
	matchStyle lipgloss.Style,
) string {
	var b strings.Builder

	pos := 0

	for _, r := range ranges {
		start := min(max(r.Start, 0), len(text))

		end := min(max(r.End, start), len(text))
		if start > pos {
			b.WriteString(baseStyle.Render(text[pos:start]))
			pos = start
		}

		start = max(start, pos)
		if end > start {
			b.WriteString(matchStyle.Render(text[start:end]))
			pos = end
		}
	}

	if pos < len(text) {
		b.WriteString(baseStyle.Render(text[pos:]))
	}

	return b.String()
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}

	return true
}

func (m *Model) cachedRenderMatch(entryIdx int, text string) *match.Match {
	matched := &m.displayEntries[entryIdx].Match
	if len(matched.MatchedRanges) > 0 || m.mode != match.ModeFuzzy ||
		strings.ContainsAny(text, "\n\r\t") {
		return matched
	}

	ranges := fuzzyRenderRanges(m.input.Value(), text)
	if len(ranges) == 0 {
		return matched
	}

	m.displayEntries[entryIdx].Match.MatchedRanges = ranges

	return &m.displayEntries[entryIdx].Match
}

func (m *Model) ensureRenderMatchRanges(text string, matched *match.Match) *match.Match {
	if matched == nil || len(matched.MatchedRanges) > 0 {
		return matched
	}

	var ranges []match.Range

	switch m.mode {
	case match.ModeFuzzy:
		ranges = fuzzyRenderRanges(m.input.Value(), text)
	case match.ModeRegex:
		ranges = m.regexRenderRanges(text)
	case match.ModeGlob:
		return matched
	default:
		return matched
	}

	if len(ranges) == 0 {
		return matched
	}

	matchCopy := *matched
	matchCopy.MatchedRanges = ranges

	return &matchCopy
}

func (m *Model) regexRenderRanges(text string) []match.Range {
	pattern := m.input.Value()
	if pattern == "" || text == "" {
		return nil
	}

	if match.IsLiteralRegex(pattern) {
		if ranges, ok := literalFoldRanges(pattern, text); ok {
			return ranges
		}
	}

	re := m.regexCache.re
	if !m.regexCache.valid || m.regexCache.pattern != pattern {
		compiled, err := regexp.Compile("(?i)" + pattern)
		if err != nil {
			return nil
		}

		m.regexCache = compiledRegexCache{
			pattern: pattern,
			re:      compiled,
			valid:   true,
		}
		re = compiled
	}

	return regexRanges(re, text)
}

func fuzzyRenderRanges(pattern string, text string) []match.Range {
	if pattern == "" || text == "" {
		return nil
	}

	patternRunes := []rune(pattern)
	patternIndex := 0
	rangeStart := -1
	previousMatch := -2
	ranges := make([]match.Range, 0, len(patternRunes))

	runeIndex := 0

	for _, r := range text {
		if equalFoldRune(r, patternRunes[patternIndex]) {
			if rangeStart < 0 {
				rangeStart = runeIndex
			} else if runeIndex != previousMatch+1 {
				ranges = append(ranges, match.Range{Start: rangeStart, End: previousMatch + 1})
				rangeStart = runeIndex
			}

			previousMatch = runeIndex

			patternIndex++
			if patternIndex == len(patternRunes) {
				return append(ranges, match.Range{Start: rangeStart, End: previousMatch + 1})
			}
		}

		runeIndex++
	}

	return nil
}

func literalFoldRanges(pattern string, text string) ([]match.Range, bool) {
	if !isASCII(pattern) || !isASCII(text) {
		return nil, false
	}

	lowerPattern := strings.ToLower(pattern)

	var ranges []match.Range

	for start := 0; start <= len(text)-len(lowerPattern); {
		idx := indexFoldASCII(text[start:], lowerPattern)
		if idx < 0 {
			break
		}

		matchStart := start + idx
		matchEnd := matchStart + len(lowerPattern)
		ranges = append(ranges, match.Range{Start: matchStart, End: matchEnd})
		start = matchEnd
	}

	return ranges, true
}

func indexFoldASCII(text string, lowerPattern string) int {
	if lowerPattern == "" {
		return 0
	}

	first := lowerPattern[0]

	limit := len(text) - len(lowerPattern)
	for i := 0; i <= limit; i++ {
		if toLowerASCII(text[i]) != first {
			continue
		}

		matched := true

		for j := 1; j < len(lowerPattern); j++ {
			if toLowerASCII(text[i+j]) != lowerPattern[j] {
				matched = false
				break
			}
		}

		if matched {
			return i
		}
	}

	return -1
}

func toLowerASCII(b byte) byte {
	if 'A' <= b && b <= 'Z' {
		return b + ('a' - 'A')
	}

	return b
}

func regexRanges(re *regexp.Regexp, text string) []match.Range {
	locs := re.FindAllStringIndex(text, -1)
	if len(locs) == 0 {
		return nil
	}

	ranges := make([]match.Range, len(locs))
	if isASCII(text) {
		for i, loc := range locs {
			ranges[i] = match.Range{Start: loc[0], End: loc[1]}
		}

		return ranges
	}

	runeStarts := buildRuneByteOffsets(text)
	for i, loc := range locs {
		ranges[i] = match.Range{
			Start: byteOffsetToRuneIndex(runeStarts, loc[0]),
			End:   byteOffsetToRuneIndex(runeStarts, loc[1]),
		}
	}

	return ranges
}

func buildRuneByteOffsets(s string) []int {
	offsets := make([]int, 0, len([]rune(s))+1)
	for i := range s {
		offsets = append(offsets, i)
	}

	offsets = append(offsets, len(s))

	return offsets
}

func byteOffsetToRuneIndex(offsets []int, byteOffset int) int {
	return sort.SearchInts(offsets, byteOffset)
}

func equalFoldRune(a rune, b rune) bool {
	if a == b {
		return true
	}

	if a < b {
		a, b = b, a
	}

	if a < utf8.RuneSelf {
		return 'A' <= b && b <= 'Z' && a == b+'a'-'A'
	}

	r := unicode.SimpleFold(b)
	for r != b && r < a {
		r = unicode.SimpleFold(r)
	}

	return r == a
}

func timeColumnWidth(mode string) int {
	switch mode {
	case "absolute":
		return 16
	default:
		return 8
	}
}

func dirColumnWidth(width int) int {
	w := width / 5
	if w < 12 {
		return 12
	}

	if w > 30 {
		return 30
	}

	return w
}

func formatDirectory(dir string, width int, home string) string {
	if isHomeDirectoryPath(dir, home) {
		dir = "~" + dir[len(home):]
	}

	if width <= 0 {
		return ""
	}

	if lipgloss.Width(dir) <= width {
		return dir
	}

	runes := []rune(dir)

	remainingWidth := width - lipgloss.Width("…")
	if remainingWidth <= 0 {
		return "…"
	}

	start := len(runes)
	usedWidth := 0

	for start > 0 {
		runeWidth := lipgloss.Width(string(runes[start-1]))
		if usedWidth+runeWidth > remainingWidth {
			break
		}

		usedWidth += runeWidth
		start--
	}

	return "…" + string(runes[start:])
}

func isHomeDirectoryPath(dir string, home string) bool {
	if home == "" || !strings.HasPrefix(dir, home) {
		return false
	}

	if len(dir) == len(home) {
		return true
	}

	switch dir[len(home)] {
	case '/', '\\':
		return true
	default:
		return false
	}
}

func formatExit(code int, width int) string {
	return padLeftASCII(strconv.Itoa(code), width)
}

func formatDuration(durationMS int64, mode string, width int) string {
	var s string

	switch mode {
	case "ms":
		s = strconv.FormatInt(durationMS, 10) + "ms"
	case "s":
		s = strconv.FormatFloat(float64(durationMS)/1000.0, 'f', 2, 64) + "s"
	default:
		s = humanDuration(durationMS)
	}

	if len(s) > width {
		s = trimToWidth(s, width)
	}

	return padLeftASCII(s, width)
}

func formatWhenAt(timestampMS int64, mode string, width int, now time.Time) string {
	timestampMS = normalizeTimestampMS(timestampMS)
	if timestampMS <= 0 {
		return padLeftASCII("n/a", width)
	}

	t := time.UnixMilli(timestampMS)

	var s string

	switch mode {
	case "absolute":
		s = t.Format("2006-01-02 15:04")
	default:
		s = humanSince(clampedSub(now, t))
	}

	if len(s) > width {
		s = trimToWidth(s, width)
	}

	return padLeftASCII(s, width)
}

func humanDuration(durationMS int64) string {
	if durationMS < 1000 {
		return strconv.FormatInt(durationMS, 10) + "ms"
	}

	seconds := float64(durationMS) / 1000.0
	if seconds < 60 {
		return strconv.FormatFloat(seconds, 'f', 1, 64) + "s"
	}

	minutes := seconds / 60.0
	if minutes < 60 {
		return strconv.FormatFloat(minutes, 'f', 1, 64) + "m"
	}

	hours := minutes / 60.0

	return strconv.FormatFloat(hours, 'f', 1, 64) + "h"
}

func humanSince(d time.Duration) string {
	if d == math.MinInt64 {
		d = math.MaxInt64
	}

	if d < 0 {
		d = -d
	}

	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + "s ago"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + "m ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + "h ago"
	case d < 7*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + "d ago"
	case d < 30*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/(24*7))) + "w ago"
	case d < 365*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/(24*30))) + "mo ago"
	default:
		return strconv.Itoa(int(d.Hours()/(24*365))) + "y ago"
	}
}

func padLeftASCII(s string, width int) string {
	padding := width - len(s)
	if padding <= 0 {
		return s
	}

	return strings.Repeat(" ", padding) + s
}

func clampedSub(a time.Time, b time.Time) time.Duration {
	d := a.Sub(b)
	if d == math.MinInt64 {
		return math.MaxInt64
	}

	return d
}

func normalizeTimestampMS(timestampMS int64) int64 {
	if timestampMS <= 0 {
		return timestampMS
	}

	nowMS := time.Now().UnixMilli()
	if timestampMS > nowMS*1000 {
		if timestampMS > nowMS*1_000_000 {
			timestampMS /= 1_000_000
		} else {
			timestampMS /= 1000
		}
	}

	maxUnixMS := int64(math.MaxInt64) / int64(time.Millisecond)
	if timestampMS > maxUnixMS {
		return nowMS
	}

	return timestampMS
}

func trimToWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}

	if lipgloss.Width(s) <= width {
		return s
	}

	runes := []rune(s)
	end := prefixRuneCountForWidth(runes, width)

	return string(runes[:end])
}

func wrapToWidth(s string, width int) []string {
	if width <= 0 {
		return nil
	}

	runes := []rune(s)
	if len(runes) == 0 {
		return []string{""}
	}

	lines := make([]string, 0, (lipgloss.Width(s)+width-1)/width)
	for len(runes) > 0 {
		end := prefixRuneCountForWidth(runes, width)
		if end == 0 {
			end = 1
		}

		lines = append(lines, string(runes[:end]))
		runes = runes[end:]
	}

	return lines
}

func truncateWithRanges(text string, matched *match.Match, maxWidth int) (string, *match.Match) {
	if maxWidth <= 0 || lipgloss.Width(text) <= maxWidth {
		return text, matched
	}

	runes := []rune(text)

	if matched == nil || len(matched.MatchedRanges) == 0 {
		return truncatePrefixRunes(runes, maxWidth), matched
	}

	return truncateAroundMatch(runes, matched, maxWidth)
}

func truncateAroundMatch(runes []rune, matched *match.Match, maxWidth int) (string, *match.Match) {
	const ellipsis = "..."

	ellipsisWidth := lipgloss.Width(ellipsis)
	if maxWidth <= ellipsisWidth*2 {
		truncated := truncatePrefixRunes(runes, maxWidth)

		matchCopy := *matched
		matchCopy.MatchedRanges = nil

		return truncated, &matchCopy
	}

	firstMatchStart := len(runes)
	for _, r := range matched.MatchedRanges {
		if r.Start < firstMatchStart {
			firstMatchStart = r.Start
		}
	}

	if firstMatchStart == len(runes) {
		truncated := truncatePrefixRunes(runes, maxWidth)

		matchCopy := *matched
		matchCopy.MatchedRanges = nil

		return truncated, &matchCopy
	}

	prefixWidth := 0
	suffixWidth := ellipsisWidth
	windowWidth := maxWidth - suffixWidth
	start := 0

	if lipgloss.Width(string(runes[:firstMatchStart])) >= windowWidth {
		prefixWidth = ellipsisWidth
		windowWidth = maxWidth - prefixWidth - suffixWidth
		start = suffixStartForWidth(runes[:firstMatchStart], windowWidth/3)
	}

	end := start + prefixRuneCountForWidth(runes[start:], windowWidth)
	if end == len(runes) {
		suffixWidth = 0
		windowWidth = maxWidth - prefixWidth
		start = suffixStartForWidth(runes[:end], windowWidth)
	}

	truncatedRunes := make([]rune, 0, maxWidth)
	if prefixWidth > 0 {
		truncatedRunes = append(truncatedRunes, []rune(ellipsis)...)
	}

	truncatedRunes = append(truncatedRunes, runes[start:end]...)
	if suffixWidth > 0 {
		truncatedRunes = append(truncatedRunes, []rune(ellipsis)...)
	}

	matchCopy := *matched
	matchCopy.MatchedRanges = matchRangesInWindow(matched.MatchedRanges, start, end, prefixWidth)

	return string(truncatedRunes), &matchCopy
}

func matchRangesInWindow(ranges []match.Range, start int, end int, prefixWidth int) []match.Range {
	var clipped []match.Range

	for _, r := range ranges {
		if r.End <= start || r.Start >= end {
			continue
		}

		rangeStart := max(r.Start, start) - start + prefixWidth
		rangeEnd := min(r.End, end) - start + prefixWidth

		if rangeEnd > rangeStart {
			clipped = append(clipped, match.Range{Start: rangeStart, End: rangeEnd})
		}
	}

	return clipped
}

func prefixRuneCountForWidth(runes []rune, width int) int {
	if width <= 0 {
		return 0
	}

	for i := range runes {
		if lipgloss.Width(string(runes[:i+1])) > width {
			return i
		}
	}

	return len(runes)
}

func suffixStartForWidth(runes []rune, width int) int {
	if width <= 0 {
		return len(runes)
	}

	for i := range slices.Backward(runes) {
		if lipgloss.Width(string(runes[i:])) > width {
			return i + 1
		}
	}

	return 0
}

func truncatePrefixRunes(runes []rune, maxWidth int) string {
	const ellipsis = "..."

	if maxWidth <= 0 {
		return ""
	}

	tail := trimToWidth(ellipsis, maxWidth)

	availableWidth := maxWidth - lipgloss.Width(tail)
	if availableWidth <= 0 {
		return tail
	}

	end := prefixRuneCountForWidth(runes, availableWidth)

	return string(runes[:end]) + tail
}

func collapseRunes(textRunes []rune, symbolRunes []rune) ([]rune, []int) {
	collapsed := make([]rune, 0, len(textRunes))
	sourceIndexByCollapsed := make([]int, 0, len(textRunes))

	for i, r := range textRunes {
		switch r {
		case '\n', '\r':
			for _, sr := range symbolRunes {
				collapsed = append(collapsed, sr)
				sourceIndexByCollapsed = append(sourceIndexByCollapsed, i)
			}
		case '\t':
			for range 4 {
				collapsed = append(collapsed, ' ')
				sourceIndexByCollapsed = append(sourceIndexByCollapsed, i)
			}
		default:
			collapsed = append(collapsed, r)
			sourceIndexByCollapsed = append(sourceIndexByCollapsed, i)
		}
	}

	return collapsed, sourceIndexByCollapsed
}

func indexCollapsedBySource(sourceIndexByCollapsed []int) map[int]int {
	collapsedIndexBySource := make(map[int]int, len(sourceIndexByCollapsed))
	for newIdx, oldIdx := range sourceIndexByCollapsed {
		collapsedIndexBySource[oldIdx] = newIdx
	}

	return collapsedIndexBySource
}

func findMappedStart(collapsedIndexBySource map[int]int, start int, textLen int) (int, bool) {
	if newStart, ok := collapsedIndexBySource[start]; ok {
		return newStart, true
	}

	for i := start; i < textLen; i++ {
		if ns, ok := collapsedIndexBySource[i]; ok {
			return ns, true
		}
	}

	return 0, false
}

func mappedEnd(
	collapsedIndexBySource map[int]int,
	start int,
	end int,
	textLen int,
	newStart int,
) int {
	newEnd := newStart

	for i := start; i < end && i < textLen; i++ {
		if ne, ok := collapsedIndexBySource[i]; ok {
			newEnd = ne + 1
		}
	}

	return newEnd
}

func remapMatchRanges(
	ranges []match.Range,
	sourceIndexByCollapsed []int,
	textLen int,
) []match.Range {
	collapsedIndexBySource := indexCollapsedBySource(sourceIndexByCollapsed)

	var newRanges []match.Range

	for _, r := range ranges {
		newStart, ok := findMappedStart(collapsedIndexBySource, r.Start, textLen)
		if !ok {
			continue
		}

		newEnd := mappedEnd(collapsedIndexBySource, r.Start, r.End, textLen, newStart)
		if newEnd > newStart {
			newRanges = append(newRanges, match.Range{Start: newStart, End: newEnd})
		}
	}

	return newRanges
}

func expandTabsWithRanges(text string, matched *match.Match) (string, *match.Match) {
	if !strings.ContainsRune(text, '\t') {
		return text, matched
	}

	textRunes := []rune(text)
	expanded := make([]rune, 0, len(textRunes))
	sourceIndexByCollapsed := make([]int, 0, len(textRunes))

	for i, r := range textRunes {
		if r == '\t' {
			for range 4 {
				expanded = append(expanded, ' ')
				sourceIndexByCollapsed = append(sourceIndexByCollapsed, i)
			}

			continue
		}

		expanded = append(expanded, r)
		sourceIndexByCollapsed = append(sourceIndexByCollapsed, i)
	}

	if matched == nil || len(matched.MatchedRanges) == 0 {
		return string(expanded), matched
	}

	matchCopy := *matched
	matchCopy.MatchedRanges = remapMatchRanges(
		matched.MatchedRanges,
		sourceIndexByCollapsed,
		len(textRunes),
	)

	return string(expanded), &matchCopy
}

func collapseMultiline(
	text string,
	matched *match.Match,
	collapseSymbol string,
) (string, *match.Match) {
	if !strings.ContainsAny(text, "\n\r\t") {
		return text, matched
	}

	symbolRunes := []rune(collapseSymbol)
	if len(symbolRunes) == 0 {
		symbolRunes = []rune{' '}
	}

	textRunes := []rune(text)
	collapsed, sourceIndexByCollapsed := collapseRunes(textRunes, symbolRunes)

	if matched == nil || len(matched.MatchedRanges) == 0 {
		return string(collapsed), matched
	}

	matchCopy := *matched
	matchCopy.MatchedRanges = remapMatchRanges(
		matched.MatchedRanges,
		sourceIndexByCollapsed,
		len(textRunes),
	)

	return string(collapsed), &matchCopy
}
