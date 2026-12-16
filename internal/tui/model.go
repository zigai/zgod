package tui

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
	"github.com/zigai/zgod/internal/match"
)

const (
	historySortOff historySortMode = iota
	historySortNewest
	historySortOldest
)

const historyBatchGrowthFactor = 2

type historySortMode int

type historyBatchLoadedMsg struct {
	generation uint64
	entries    []db.HistoryEntry
	done       bool
	err        error
}

type Model struct {
	input  textinput.Model
	cfg    config.Config
	styles Styles
	//exhaustruct:optional
	allEntries []db.HistoryEntry
	//exhaustruct:optional
	candidates []string
	//exhaustruct:optional
	displayEntries []history.ScoredEntry
	//exhaustruct:optional
	cursor    int
	width     int
	height    int
	maxHeight int
	//exhaustruct:optional
	terminalHeight int
	//exhaustruct:optional
	selected     string
	mode         match.Mode
	enabledModes []match.Mode
	cwdMode      bool
	dedupe       bool
	failFilter   db.FailFilterMode
	//exhaustruct:optional
	historySort historySortMode
	cwd         string
	homeDir     string
	//exhaustruct:optional
	quitting bool
	//exhaustruct:optional
	canceled bool
	//exhaustruct:optional
	interrupted bool
	//exhaustruct:optional
	showHelp bool
	//exhaustruct:optional
	showPreview bool
	//exhaustruct:optional
	previewCommand string
	//exhaustruct:optional
	hoveredFooterAction footerAction
	store               *db.HistoryStore
	//exhaustruct:optional
	dbErr          error
	loadingHistory bool
	//exhaustruct:optional
	historyComplete bool
	historyLoadGen  uint64
	//exhaustruct:optional
	indicatorCache indicatorCache
	//exhaustruct:optional
	footerCache footerCache
	//exhaustruct:optional
	lastQuery string
	//exhaustruct:optional
	lastMode match.Mode
	//exhaustruct:optional
	lastEntryCount int
	//exhaustruct:optional
	matchBuf []match.Match
	//exhaustruct:optional
	indexBuf []int
	//exhaustruct:optional
	lineCache map[int]cachedResultLine
	//exhaustruct:optional
	resultsCache cachedResultsBlock
	//exhaustruct:optional
	headerCache cachedResultsHeader
	//exhaustruct:optional
	regexCache compiledRegexCache
	//exhaustruct:optional
	searchRegex compiledRegexCache
}

//exhaustruct:optional
type indicatorCache struct {
	key   indicatorCacheKey
	value string
	valid bool
}

type indicatorCacheKey struct {
	width       int
	mode        match.Mode
	cwdMode     bool
	dedupe      bool
	failFilter  db.FailFilterMode
	historySort historySortMode
}

//exhaustruct:optional
type footerCache struct {
	maxWidth        int
	showPreviewHint bool
	hoveredAction   footerAction
	left            string
	valid           bool
}

type cachedResultLine struct {
	key  resultLineCacheKey
	line string
}

type resultLineCacheKey struct {
	width          int
	cmdWidth       int
	entryID        int64
	query          string
	mode           match.Mode
	showDir        bool
	timeFormat     string
	durationFormat string
	timeBucket     int64
}

//exhaustruct:optional
type cachedResultsBlock struct {
	key   resultsBlockCacheKey
	value string
	valid bool
}

type resultsBlockCacheKey struct {
	width            int
	height           int
	cursor           int
	displayLen       int
	query            string
	mode             match.Mode
	historySort      historySortMode
	showDir          bool
	multilinePreview string
	timeFormat       string
	durationFormat   string
	timeBucket       int64
}

type cachedResultsHeader struct {
	key   resultsHeaderCacheKey
	value string
	valid bool
}

type resultsHeaderCacheKey struct {
	width       int
	cmdWidth    int
	dirWidth    int
	timeWidth   int
	showDir     bool
	barChar     string
	prefixWidth int
}

//exhaustruct:optional
type compiledRegexCache struct {
	pattern string
	re      *regexp.Regexp
	valid   bool
}

//exhaustruct:optional
type ModelOptions struct {
	CWD          string
	HomeDir      string
	Height       int
	CWDMode      bool
	InitialQuery string
}

func NewModel(cfg config.Config, store *db.HistoryStore, opts ModelOptions) *Model {
	width := 80

	height := max(opts.Height, 1)

	ti := textinput.New()
	ti.Focus()
	ti.CharLimit = 256
	ti.Width = width - 4
	ti.Prompt = ""
	ti.SetValue(opts.InitialQuery)

	var enabledModes []match.Mode
	if cfg.Display.EnableFuzzy {
		enabledModes = append(enabledModes, match.ModeFuzzy)
	}

	if cfg.Display.EnableGlob {
		enabledModes = append(enabledModes, match.ModeGlob)
	}

	if cfg.Display.EnableRegex {
		enabledModes = append(enabledModes, match.ModeRegex)
	}

	initialMode := enabledModes[0]
	if parsed, ok := match.ParseMode(cfg.Display.DefaultMode); ok {
		if slices.Contains(enabledModes, parsed) {
			initialMode = parsed
		}
	}

	cwdMode := opts.CWDMode
	if cfg.Display.DefaultScope == "cwd" {
		cwdMode = true
	}

	failFilter, _ := db.ParseFailFilterMode(cfg.Display.DefaultFailFilter)

	m := Model{
		input:          ti,
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          width,
		height:         height,
		maxHeight:      height,
		mode:           initialMode,
		enabledModes:   enabledModes,
		cwdMode:        cwdMode,
		dedupe:         true,
		failFilter:     failFilter,
		cwd:            opts.CWD,
		homeDir:        opts.HomeDir,
		store:          store,
		loadingHistory: true,
		historyLoadGen: 1,
	}

	return &m
}

func (m *Model) Selected() string {
	return m.selected
}

func (m *Model) Interrupted() bool {
	return m.interrupted
}

func (m *Model) Canceled() bool {
	return m.canceled
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(
		textinput.Blink,
		tea.EnableMouseAllMotion,
		m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen),
	)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	case tea.WindowSizeMsg:
		m.terminalHeight = msg.Height

		innerWidth := max(msg.Width-panelBorderW-(panelPaddingX*2), 1)
		m.width = innerWidth

		available := max(msg.Height-m.chromeHeight()-panelBorderH-(panelPaddingY*2), 1)
		if m.maxHeight < 1 {
			m.maxHeight = 1
		}

		if available > m.maxHeight {
			available = m.maxHeight
		}

		m.height = available
		m.input.Width = max(m.width-4, 1)

		return m, nil
	case historyBatchLoadedMsg:
		return m.handleHistoryBatchLoaded(msg)
	}

	var cmd tea.Cmd

	m.input, cmd = m.input.Update(msg)

	return m, cmd
}

func (m *Model) startupLimit() int {
	if m.cfg.Display.StartupLimit < 0 {
		return 0
	}

	return m.cfg.Display.StartupLimit
}

func (m *Model) loadEntriesCmd(limit int, done bool, generation uint64) tea.Cmd {
	candidateCWD := ""
	if m.cwdMode {
		candidateCWD = m.cwd
	}

	opts := db.CandidateOptions{
		Limit:      limit,
		Dedupe:     m.dedupe,
		FailFilter: m.failFilter,
		CWD:        candidateCWD,
	}

	return func() tea.Msg {
		entries, err := history.FetchCandidates(m.store, opts)
		batchDone := done || limit <= 0 || (err == nil && limit > 0 && len(entries) < limit)

		return historyBatchLoadedMsg{
			generation: generation,
			entries:    entries,
			done:       batchDone,
			err:        err,
		}
	}
}

func (m *Model) startLoadingEntries() tea.Cmd {
	m.historyLoadGen++
	m.loadingHistory = true
	m.historyComplete = false
	m.dbErr = nil
	m.allEntries = nil
	m.candidates = nil
	m.displayEntries = nil
	m.cursor = 0
	m.invalidateHistoryCaches()

	return m.loadEntriesCmd(m.startupLimit(), false, m.historyLoadGen)
}

func (m *Model) handleHistoryBatchLoaded(msg historyBatchLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.generation != m.historyLoadGen {
		return m, nil
	}

	m.applyLoadedEntries(msg.entries, msg.err, msg.done)

	if msg.err != nil || msg.done {
		return m, nil
	}

	nextLimit, done := m.nextHistoryBatchLimit(len(msg.entries))
	cmd := m.loadEntriesCmd(nextLimit, done, msg.generation)

	return m, cmd
}

func (m *Model) nextHistoryBatchLimit(loaded int) (int, bool) {
	step := max(m.startupLimit(), 1)
	if loaded <= step {
		return loaded + step, false
	}

	if loaded > math.MaxInt/historyBatchGrowthFactor {
		return 0, true
	}

	return loaded * historyBatchGrowthFactor, false
}

func (m *Model) applyLoadedEntries(entries []db.HistoryEntry, err error, done bool) {
	m.historyComplete = done

	m.dbErr = err
	if err != nil {
		m.loadingHistory = false
		m.allEntries = nil
		m.candidates = nil
		m.displayEntries = nil
		m.invalidateHistoryCaches()

		return
	}

	var prevSelected db.HistoryEntry

	hasSelection := m.cursor >= 0 && m.cursor < len(m.displayEntries)
	if hasSelection {
		prevSelected = m.displayEntries[m.cursor].Entry
	}

	m.loadingHistory = !done

	entries = m.prepareEntries(entries)
	m.allEntries = entries

	m.candidates = make([]string, len(entries))
	for i, e := range entries {
		m.candidates[i] = m.searchCandidate(e.Command)
	}

	m.lastQuery = ""
	m.lastEntryCount = len(m.candidates)
	m.updateMatches()

	if hasSelection {
		m.restoreSelectedEntry(prevSelected)
	}
}

func (m *Model) restoreSelectedEntry(target db.HistoryEntry) {
	for i, entry := range m.displayEntries {
		if sameHistoryEntry(entry.Entry, target) {
			m.cursor = i
			return
		}
	}
}

func sameHistoryEntry(a db.HistoryEntry, b db.HistoryEntry) bool {
	if a.ID != 0 || b.ID != 0 {
		return a.ID == b.ID
	}

	return a.TimestampMS == b.TimestampMS && a.Command == b.Command && a.Directory == b.Directory
}

func (m *Model) loadEntries() {
	candidateCWD := ""
	if m.cwdMode {
		candidateCWD = m.cwd
	}

	entries, err := history.FetchCandidates(m.store, db.CandidateOptions{
		Dedupe:     m.dedupe,
		FailFilter: m.failFilter,
		CWD:        candidateCWD,
	})

	m.applyLoadedEntries(entries, err, true)
}

func (m *Model) searchCandidate(command string) string {
	if !strings.ContainsAny(command, "\n\r\t") {
		return command
	}

	collapsed, _ := collapseMultiline(command, nil, m.cfg.Display.MultilineCollapse)

	return collapsed
}

func (m *Model) prepareEntries(entries []db.HistoryEntry) []db.HistoryEntry {
	if m.cfg.Display.HideMultiline {
		filtered := entries[:0:0]
		for _, e := range entries {
			if !strings.Contains(e.Command, "\n") {
				filtered = append(filtered, e)
			}
		}

		entries = filtered
	}

	return entries
}

func (m *Model) invalidateHistoryCaches() {
	m.lineCache = nil
	m.resultsCache = cachedResultsBlock{}
	m.regexCache = compiledRegexCache{}
	m.searchRegex = compiledRegexCache{}
	m.footerCache = footerCache{}
}

func (m *Model) updateMatches() {
	query := m.input.Value()

	cwdBonus := m.cfg.Display.CWDBoost
	if m.cwdMode {
		cwdBonus = 0
	}

	if query == "" {
		m.updateEmptyQueryMatches(query, cwdBonus)
		return
	}

	matches := m.matchCandidates(query)

	opts := history.DefaultScoringOptions(m.cwd)
	opts.CWDBonus = cwdBonus

	m.displayEntries = history.ScoreAndSortInto(m.displayEntries, m.allEntries, matches, opts)
	m.applyHistorySort()
	m.cursor = 0
	m.lineCache = nil

	m.resultsCache = cachedResultsBlock{}
	if m.mode != match.ModeRegex || query != m.regexCache.pattern {
		m.regexCache = compiledRegexCache{}
	}

	if m.mode != match.ModeRegex || query != m.searchRegex.pattern {
		m.searchRegex = compiledRegexCache{}
	}

	m.lastQuery = query
	m.lastMode = m.mode
	m.lastEntryCount = len(m.candidates)
}

func (m *Model) updateEmptyQueryMatches(query string, cwdBonus int) {
	opts := history.DefaultScoringOptions(m.cwd)
	opts.CWDBonus = cwdBonus

	matches := m.matchBuf[:0]
	if cap(matches) < len(m.allEntries) {
		matches = make([]match.Match, 0, len(m.allEntries))
	}

	for i := range m.allEntries {
		matches = append(matches, match.Match{Index: i, Score: 0, MatchedRanges: nil})
	}

	m.matchBuf = matches

	m.displayEntries = history.ScoreAndSortInto(m.displayEntries, m.allEntries, matches, opts)
	m.applyHistorySort()
	m.cursor = 0
	m.lineCache = nil
	m.resultsCache = cachedResultsBlock{}
	m.regexCache = compiledRegexCache{}
	m.searchRegex = compiledRegexCache{}
	m.lastQuery = query
	m.lastMode = m.mode
	m.lastEntryCount = len(m.candidates)
}

func (m *Model) cycleHistorySort() {
	m.historySort = m.historySort.Next()
	m.updateMatches()
	m.footerCache = footerCache{}
	m.indicatorCache = indicatorCache{}
}

func (s historySortMode) Next() historySortMode {
	switch s {
	case historySortOff:
		return historySortNewest
	case historySortNewest:
		return historySortOldest
	case historySortOldest:
		return historySortOff
	default:
		return historySortOff
	}
}

func (m *Model) applyHistorySort() {
	sortScoredEntriesByHistoryDate(m.displayEntries, m.historySort)
}

func sortScoredEntriesByHistoryDate(entries []history.ScoredEntry, mode historySortMode) {
	switch mode {
	case historySortOff:
		return
	case historySortNewest:
		slices.SortStableFunc(entries, func(a history.ScoredEntry, b history.ScoredEntry) int {
			return compareHistoryDate(b.Entry, a.Entry)
		})
	case historySortOldest:
		slices.SortStableFunc(entries, func(a history.ScoredEntry, b history.ScoredEntry) int {
			return compareHistoryDate(a.Entry, b.Entry)
		})
	default:
		return
	}
}

func compareHistoryDate(a db.HistoryEntry, b db.HistoryEntry) int {
	return cmp.Or(cmp.Compare(a.TimestampMS, b.TimestampMS), cmp.Compare(a.ID, b.ID))
}

func (m *Model) matchCandidates(query string) []match.Match {
	if m.canIncrementalFuzzyMatch(query) {
		indexes := m.indexBuf[:0]
		if cap(indexes) < len(m.displayEntries) {
			indexes = make([]int, 0, len(m.displayEntries))
		}

		for _, entry := range m.displayEntries {
			indexes = append(indexes, entry.Match.Index)
		}

		m.indexBuf = indexes

		m.matchBuf = (&match.FuzzyMatcher{}).MatchIndexedInto(
			query,
			m.candidates,
			indexes,
			m.matchBuf,
		)

		return m.matchBuf
	}

	if m.mode == match.ModeFuzzy {
		m.matchBuf = (&match.FuzzyMatcher{}).MatchInto(query, m.candidates, m.matchBuf)

		return m.matchBuf
	}

	if m.mode == match.ModeRegex {
		if match.IsLiteralRegex(query) {
			m.matchBuf = match.MatchLiteralFoldInto(query, m.candidates, m.matchBuf)

			return m.matchBuf
		}

		re := m.searchRegex.re
		if !m.searchRegex.valid || m.searchRegex.pattern != query {
			compiled, err := regexp.Compile("(?i)" + query)
			if err != nil {
				return nil
			}

			m.searchRegex = compiledRegexCache{
				pattern: query,
				re:      compiled,
				valid:   true,
			}
			re = compiled
		}

		m.matchBuf = match.MatchRegexpInto(re, m.candidates, m.matchBuf)

		return m.matchBuf
	}

	if m.mode == match.ModeGlob {
		m.matchBuf = (&match.GlobMatcher{}).MatchInto(query, m.candidates, m.matchBuf)

		return m.matchBuf
	}

	matcher := match.New(m.mode)

	return matcher.Match(query, m.candidates)
}

func (m *Model) canIncrementalFuzzyMatch(query string) bool {
	return m.mode == match.ModeFuzzy &&
		m.lastMode == m.mode &&
		m.lastQuery != "" &&
		strings.HasPrefix(query, m.lastQuery) &&
		len(m.candidates) == m.lastEntryCount &&
		len(m.displayEntries) < len(m.candidates)
}

func (m *Model) handleNavigation(msg tea.KeyMsg) bool {
	switch {
	case matchKey(msg, m.cfg.Keys.Up) || matchKey(msg, "ctrl+p"):
		m.moveNavigationCursor(-1)
	case matchKey(msg, m.cfg.Keys.Down) || matchKey(msg, "ctrl+n") || matchKey(msg, "ctrl+r"):
		m.moveNavigationCursor(1)
	case matchKey(msg, m.cfg.Keys.PageUp):
		m.moveNavigationCursor(-m.pageSize())
	case matchKey(msg, m.cfg.Keys.PageDown):
		m.moveNavigationCursor(m.pageSize())
	case matchKey(msg, m.cfg.Keys.Top):
		m.cursor = 0
	case matchKey(msg, m.cfg.Keys.Bottom):
		if len(m.displayEntries) > 0 {
			m.cursor = len(m.displayEntries) - 1
		}
	default:
		return false
	}

	return true
}

func (m *Model) moveNavigationCursor(delta int) {
	if delta < 0 && m.cursor > 0 {
		m.cursor = max(m.cursor+delta, 0)
	} else if delta > 0 && m.cursor < len(m.displayEntries)-1 {
		m.cursor = min(m.cursor+delta, len(m.displayEntries)-1)
	}
}

func (m *Model) pageSize() int {
	headerRows := resultsHeaderRows
	if m.height <= resultsHeaderRows {
		headerRows = 0
	}

	size := m.height - headerRows
	if size < 1 {
		return 1
	}

	return size
}

func (m *Model) handleModeSwitch(msg tea.KeyMsg) bool {
	switch {
	case matchKey(msg, m.cfg.Keys.ModeNext):
		m.mode = m.mode.Next(m.enabledModes)
	case matchKey(msg, m.cfg.Keys.ModeFuzzy) && m.cfg.Display.EnableFuzzy:
		m.mode = match.ModeFuzzy
	case matchKey(msg, m.cfg.Keys.ModeRegex) && m.cfg.Display.EnableRegex:
		m.mode = match.ModeRegex
	case matchKey(msg, m.cfg.Keys.ModeGlob) && m.cfg.Display.EnableGlob:
		m.mode = match.ModeGlob
	default:
		return false
	}

	m.updateMatches()

	return true
}

func (m *Model) handleToggle(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch {
	case matchKey(msg, m.cfg.Keys.ToggleCWD):
		m.cwdMode = !m.cwdMode
	case matchKey(msg, m.cfg.Keys.ToggleDedupe):
		m.dedupe = !m.dedupe
	case matchKey(msg, m.cfg.Keys.ToggleFails):
		m.failFilter = m.failFilter.Next()
	case matchKey(msg, m.cfg.Keys.SortHistory):
		m.cycleHistorySort()
		return nil, true
	default:
		return nil, false
	}

	return m.startLoadingEntries(), true
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if matchKey(msg, "ctrl+c") {
		m.quitting = true
		m.canceled = true
		m.interrupted = true

		return m, tea.Quit
	}

	if m.dismissTransientViews() {
		return m, nil
	}

	if matchKey(msg, "ctrl+d") && m.input.Value() == "" {
		m.quitting = true
		m.canceled = true

		return m, tea.Quit
	}

	if cmd, handled := m.handleControlKeys(msg); handled {
		return m, cmd
	}

	prevValue := m.input.Value()

	var cmd tea.Cmd

	m.input, cmd = m.input.Update(msg)
	if m.input.Value() != prevValue {
		m.updateMatches()
	}

	return m, cmd
}

func (m *Model) dismissTransientViews() bool {
	if m.showPreview {
		m.showPreview = false
		m.previewCommand = ""

		return true
	}

	if m.showHelp {
		m.showHelp = false
		return true
	}

	return false
}

func (m *Model) handleControlKeys(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch {
	case matchKey(msg, m.cfg.Keys.Help):
		m.showHelp = true
		return nil, true
	case matchKey(msg, m.cfg.Keys.Cancel) || matchKey(msg, "ctrl+c"):
		m.quitting = true
		m.canceled = true

		return tea.Quit, true
	case matchKey(msg, m.cfg.Keys.Accept):
		if !m.acceptCurrentSelection() {
			return nil, true
		}

		m.quitting = true

		return tea.Quit, true
	}

	if cmd, handled := m.handleVisibleResultShortcut(msg); handled {
		return cmd, true
	}

	switch {
	case m.handleNavigation(msg):
		return nil, true
	case m.handleModeSwitch(msg):
		return nil, true
	case m.handlePreview(msg):
		return nil, true
	default:
		return m.handleToggle(msg)
	}
}

func (m *Model) handleVisibleResultShortcut(msg tea.KeyMsg) (tea.Cmd, bool) {
	slot, ok := m.visibleResultShortcutSlot(msg)
	if !ok {
		return nil, false
	}

	start, end := m.visibleResultRange()
	target := start + slot

	if target >= end {
		return nil, true
	}

	m.cursor = target
	if !m.acceptCurrentSelection() {
		return nil, true
	}

	m.quitting = true

	return tea.Quit, true
}

func (m *Model) visibleResultShortcutSlot(msg tea.KeyMsg) (int, bool) {
	for slot, key := range m.visibleResultShortcutKeys() {
		if key != "" && matchKey(msg, key) {
			return slot, true
		}
	}

	return 0, false
}

func (m *Model) visibleResultShortcutKeys() []string {
	return []string{
		m.cfg.Keys.Select1,
		m.cfg.Keys.Select2,
		m.cfg.Keys.Select3,
		m.cfg.Keys.Select4,
		m.cfg.Keys.Select5,
		m.cfg.Keys.Select6,
		m.cfg.Keys.Select7,
		m.cfg.Keys.Select8,
		m.cfg.Keys.Select9,
		m.cfg.Keys.Select0,
	}
}

func (m *Model) acceptCurrentSelection() bool {
	if cmd, ok := m.currentResultCommand(); ok {
		m.selected = cmd
		return true
	}

	if m.loadingHistory || !m.historyComplete {
		return false
	}

	// If nothing is selected from history, accept the currently typed command.
	m.selected = m.input.Value()

	return true
}

func (m *Model) handlePreview(msg tea.KeyMsg) bool {
	if !matchKey(msg, m.cfg.Keys.PreviewCommand) {
		return false
	}

	m.showCurrentPreview()

	return true
}

func (m *Model) currentResultCommand() (string, bool) {
	if len(m.displayEntries) == 0 {
		return "", false
	}

	if m.cursor < 0 || m.cursor >= len(m.displayEntries) {
		return "", false
	}

	return m.displayEntries[m.cursor].Entry.Command, true
}

func matchKey(msg tea.KeyMsg, spec string) bool {
	return msg.String() == spec
}
