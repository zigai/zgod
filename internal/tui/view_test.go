package tui

import (
	"io"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/history"
	"github.com/zigai/zgod/internal/match"
)

const wideTestRune = "\u754c"

func TestFormatMatchCountLabel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		count int
		want  string
	}{
		{name: "zero", count: 0, want: "matches: 0"},
		{name: "one", count: 1, want: "matches: 1"},
		{name: "many", count: 2, want: "matches: 2"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := formatMatchCountLabel(tc.count)
			if got != tc.want {
				t.Fatalf("formatMatchCountLabel(%d) = %q, want %q", tc.count, got, tc.want)
			}
		})
	}
}

func TestLayoutFooterLineFitsBoth(t *testing.T) {
	t.Parallel()

	got := layoutFooterLine("left", "right", 12)

	want := "left   right"
	if got != want {
		t.Fatalf("layoutFooterLine fit = %q, want %q", got, want)
	}
}

func TestLayoutFooterLineFallsBackToRightOnly(t *testing.T) {
	t.Parallel()

	got := layoutFooterLine("left-side", "count", 7)

	want := "  count"
	if got != want {
		t.Fatalf("layoutFooterLine fallback = %q, want %q", got, want)
	}
}

func TestLayoutFooterLineRequiresMinimumGap(t *testing.T) {
	t.Parallel()

	got := layoutFooterLine("left", "right", 9)

	want := "    right"
	if got != want {
		t.Fatalf("layoutFooterLine tight = %q, want %q", got, want)
	}
}

func TestRenderFooterTrimsShortcutsBeforeCollidingWithMatchCount(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          104,
		displayEntries: make([]history.ScoredEntry, 14),
	}

	rendered := m.renderFooter()
	if strings.Contains(rendered, "helpmatches:") {
		t.Fatalf("renderFooter() = %q, footer hint collided with match count", rendered)
	}

	if !strings.Contains(rendered, "alt+t") || !strings.Contains(rendered, "matches: 14") {
		t.Fatalf("renderFooter() = %q, expected trimmed shortcuts and match count", rendered)
	}
}

func TestRenderFooterShowsMatchCountAtNarrowWidth(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          12,
		displayEntries: make([]history.ScoredEntry, 3),
	}

	rendered := m.renderFooter()
	if !strings.Contains(rendered, "matches: 3") {
		t.Fatalf("renderFooter() = %q, expected to contain %q", rendered, "matches: 3")
	}
}

func TestRenderFooterUsesDefaultConfiguredKeys(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          200,
		displayEntries: make([]history.ScoredEntry, 1),
	}

	rendered := m.renderFooter()
	for _, needle := range []string{
		"↑↓",
		"nav",
		"alt+d",
		"cwd",
		"ctrl+g",
		"dedup",
		"alt+t",
		"date",
		"ctrl+s",
		"mode",
	} {
		if !strings.Contains(rendered, needle) {
			t.Fatalf("renderFooter() = %q, expected to contain %q", rendered, needle)
		}
	}
}

func TestRenderFooterNerdFontDisabled(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Display.NerdFont = false
	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          200,
		displayEntries: make([]history.ScoredEntry, 1),
	}

	rendered := m.renderFooter()
	if !strings.Contains(rendered, "up/down") {
		t.Fatalf("renderFooter() = %q, expected to contain %q", rendered, "up/down")
	}

	if strings.Contains(rendered, "↑↓") {
		t.Fatalf(
			"renderFooter() = %q, should not contain %q when NerdFont is disabled",
			rendered,
			"↑↓",
		)
	}
}

func TestRenderFooterRemappedNavigationKeys(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Keys.Up = "k"
	cfg.Keys.Down = "j"
	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          200,
		displayEntries: make([]history.ScoredEntry, 1),
	}

	rendered := m.renderFooter()
	if !strings.Contains(rendered, "k/j") {
		t.Fatalf("renderFooter() = %q, expected to contain %q", rendered, "k/j")
	}

	if strings.Contains(rendered, "↑↓") {
		t.Fatalf(
			"renderFooter() = %q, should not contain %q when keys are remapped",
			rendered,
			"↑↓",
		)
	}
}

func TestRenderFooterUsesRemappedKeys(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Keys.ToggleCWD = "alt+c"
	cfg.Keys.ToggleDedupe = "alt+d"
	cfg.Keys.SortHistory = "alt+h"
	cfg.Keys.ModeNext = "alt+m"

	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          200,
		displayEntries: make([]history.ScoredEntry, 1),
	}

	rendered := m.renderFooter()
	for _, needle := range []string{"alt+c", "alt+d", "alt+h", "alt+m"} {
		if !strings.Contains(rendered, needle) {
			t.Fatalf("renderFooter() = %q, expected to contain %q", rendered, needle)
		}
	}

	for _, needle := range []string{"ctrl+d cwd", "ctrl+g dedup", "alt+t date", "ctrl+s mode"} {
		if strings.Contains(rendered, needle) {
			t.Fatalf(
				"renderFooter() = %q, should not contain stale footer hint %q",
				rendered,
				needle,
			)
		}
	}
}

func TestDateSortIndicator(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		mode       historySortMode
		wantLabel  string
		wantActive bool
	}{
		{name: "off", mode: historySortOff, wantLabel: "date"},
		{name: "newest", mode: historySortNewest, wantLabel: "newest", wantActive: true},
		{name: "oldest", mode: historySortOldest, wantLabel: "oldest", wantActive: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := dateSortIndicator(tc.mode)
			if got.label != tc.wantLabel {
				t.Fatalf(
					"dateSortIndicator(%v).label = %q, want %q",
					tc.mode,
					got.label,
					tc.wantLabel,
				)
			}

			if got.active != tc.wantActive {
				t.Fatalf(
					"dateSortIndicator(%v).active = %t, want %t",
					tc.mode,
					got.active,
					tc.wantActive,
				)
			}
		})
	}
}

func TestFailToggleIndicator(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		mode       db.FailFilterMode
		wantFG     string
		wantActive bool
	}{
		{name: "include", mode: db.FailFilterInclude},
		{
			name:       "exclude",
			mode:       db.FailFilterExclude,
			wantFG:     failExcludeIndicatorFg,
			wantActive: true,
		},
		{
			name:       "only",
			mode:       db.FailFilterOnly,
			wantFG:     failOnlyIndicatorFg,
			wantActive: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got := failToggleIndicator(tc.mode)
			if got.label != "fails" {
				t.Fatalf("failToggleIndicator(%v).label = %q, want %q", tc.mode, got.label, "fails")
			}

			if got.fg != tc.wantFG {
				t.Fatalf("failToggleIndicator(%v).fg = %q, want %q", tc.mode, got.fg, tc.wantFG)
			}

			if got.active != tc.wantActive {
				t.Fatalf(
					"failToggleIndicator(%v).active = %t, want %t",
					tc.mode,
					got.active,
					tc.wantActive,
				)
			}
		})
	}
}

func TestRenderHelpShowsDateSortCycle(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  80,
	}

	rendered := m.renderHelp()
	if !strings.Contains(rendered, "Cycle date sort (newest/oldest/off)") {
		t.Fatalf("renderHelp() = %q, expected date sort help text", rendered)
	}
}

func TestRenderHelpShowsFailFilterCycle(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  80,
	}

	rendered := m.renderHelp()
	if !strings.Contains(rendered, "Cycle fail filter (include/exclude/only)") {
		t.Fatalf("renderHelp() = %q, expected fail filter help text", rendered)
	}
}

func TestRenderPreviewPanePreservesUTF8(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  1,
		cursor: 0,
		displayEntries: []history.ScoredEntry{
			{Entry: db.HistoryEntry{Command: "ž"}},
		},
	}

	rendered := m.renderPreviewPane()
	if !utf8.ValidString(rendered) {
		t.Fatalf("renderPreviewPane() produced invalid UTF-8: %q", rendered)
	}
}

func TestRenderExpandedResultLinesPreservesUTF8(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  1,
		displayEntries: []history.ScoredEntry{
			{Entry: db.HistoryEntry{Command: "ž"}},
		},
	}

	rendered := strings.Join(m.renderExpandedResultLines(0), "\n")
	if !utf8.ValidString(rendered) {
		t.Fatalf("renderExpandedResultLines() produced invalid UTF-8: %q", rendered)
	}
}

func TestRenderResultsBoundsExpandedRowsByRemainingViewport(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Display.MultilinePreview = "expand"

	multilineCmd := "line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7\nline 8"
	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  80,
		height: 4,
		cursor: 0,
		displayEntries: []history.ScoredEntry{
			{Entry: db.HistoryEntry{Command: multilineCmd}},
		},
	}

	rendered := m.renderResults()

	lines := strings.Split(rendered, "\n")
	if len(lines) != 4 {
		t.Fatalf("rendered viewport height = %d, want 4", len(lines))
	}
}

func TestRenderResultLineFitsWideUnicodeCommand(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  40,
		displayEntries: []history.ScoredEntry{
			{Entry: db.HistoryEntry{Command: strings.Repeat(wideTestRune, 10)}},
		},
	}

	layout := m.resultLayout()

	rendered := m.renderResultLine(0, false, layout, time.Unix(0, 0))
	if got := lipgloss.Width(rendered); got > layout.width {
		t.Fatalf(
			"renderResultLine() width = %d, want <= %d: %q",
			got,
			layout.width,
			rendered,
		)
	}
}

func TestTrimToWidthUsesCellWidth(t *testing.T) {
	t.Parallel()

	want := strings.Repeat(wideTestRune, 2)

	got := trimToWidth(want+"a", 4)
	if got != want {
		t.Fatalf("trimToWidth() = %q, want %q", got, want)
	}

	if width := lipgloss.Width(got); width > 4 {
		t.Fatalf("trimToWidth() width = %d, want <= 4", width)
	}
}

func TestWrapToWidthUsesCellWidth(t *testing.T) {
	t.Parallel()

	wide := strings.Repeat(wideTestRune, 2)
	got := wrapToWidth(wide+"ab", 4)

	want := []string{wide, "ab"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("wrapToWidth() = %q, want %q", got, want)
	}

	for _, line := range got {
		if width := lipgloss.Width(line); width > 4 {
			t.Fatalf("wrapToWidth() line width = %d, want <= 4: %q", width, line)
		}
	}
}

func TestFormatDirectoryTruncatesUnicodeWithoutPanic(t *testing.T) {
	t.Parallel()

	input := strings.Repeat("é", 10)

	got := formatDirectory(input, 6, "")
	if !utf8.ValidString(got) {
		t.Fatalf("formatDirectory() produced invalid UTF-8: %q", got)
	}

	want := "…" + strings.Repeat("é", 5)
	if got != want {
		t.Fatalf("formatDirectory() = %q, want %q", got, want)
	}

	if w := lipgloss.Width(got); w > 6 {
		t.Fatalf("formatDirectory() display width = %d, want <= 6", w)
	}

	if got == input {
		t.Fatalf("formatDirectory() returned input unchanged, want truncation")
	}
}

func TestFormatDirectoryOnlyAbbreviatesActualHome(t *testing.T) {
	t.Parallel()

	got := formatDirectory("/home/me2/project", 80, "/home/me")
	if got != "/home/me2/project" {
		t.Fatalf("formatDirectory() = %q, want original path", got)
	}

	got = formatDirectory("/home/me/project", 80, "/home/me")
	if got != "~/project" {
		t.Fatalf("formatDirectory() = %q, want home abbreviation", got)
	}

	got = formatDirectory(`C:\Users\me2\project`, 80, `C:\Users\me`)
	if got != `C:\Users\me2\project` {
		t.Fatalf("formatDirectory() = %q, want original Windows path", got)
	}

	got = formatDirectory(`C:\Users\me\project`, 80, `C:\Users\me`)
	if got != `~\project` {
		t.Fatalf("formatDirectory() = %q, want Windows home abbreviation", got)
	}
}

func TestRenderPreviewPopupPreservesUTF8(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := &Model{
		cfg:            cfg,
		styles:         NewStyles(cfg.Theme),
		width:          5,
		showPreview:    true,
		previewCommand: "žž",
	}

	rendered := m.renderPreviewPopup()
	if !utf8.ValidString(rendered) {
		t.Fatalf("renderPreviewPopup() produced invalid UTF-8: %q", rendered)
	}
}

func TestRenderResultsClipsExpandedMultilineToHeight(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Display.MultilinePreview = "expand"

	m := &Model{
		cfg:    cfg,
		styles: NewStyles(cfg.Theme),
		width:  80,
		height: 3,
		cursor: 0,
		displayEntries: []history.ScoredEntry{
			{Entry: db.HistoryEntry{Command: "one\ntwo\nthree\nfour"}},
			{Entry: db.HistoryEntry{Command: "tail"}},
		},
	}

	rendered := m.renderResults()
	if got := len(strings.Split(rendered, "\n")); got != m.height {
		t.Fatalf("renderResults() returned %d lines, want %d", got, m.height)
	}
}

func TestFuzzyRenderRanges(t *testing.T) {
	t.Parallel()

	got := fuzzyRenderRanges("gch", "git checkout")
	want := []match.Range{
		{Start: 0, End: 1},
		{Start: 4, End: 6},
	}

	if len(got) != len(want) {
		t.Fatalf("len(fuzzyRenderRanges()) = %d, want %d: %+v", len(got), len(want), got)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("fuzzyRenderRanges()[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRegexRenderRangesUsesRuneRanges(t *testing.T) {
	t.Parallel()

	m := Model{}
	m.input.SetValue("é")
	got := m.regexRenderRanges("héllo")
	want := []match.Range{{Start: 1, End: 2}}

	if len(got) != len(want) {
		t.Fatalf("len(regexRenderRanges()) = %d, want %d: %+v", len(got), len(want), got)
	}

	if got[0] != want[0] {
		t.Fatalf("regexRenderRanges()[0] = %+v, want %+v", got[0], want[0])
	}
}

func TestRegexRenderRangesLiteralFastPath(t *testing.T) {
	t.Parallel()

	m := Model{}
	m.input.SetValue("git")
	got := m.regexRenderRanges("Git git")
	want := []match.Range{
		{Start: 0, End: 3},
		{Start: 4, End: 7},
	}

	if len(got) != len(want) {
		t.Fatalf("len(regexRenderRanges()) = %d, want %d: %+v", len(got), len(want), got)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("regexRenderRanges()[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestRegexRenderRangesReplacesCachedPattern(t *testing.T) {
	t.Parallel()

	m := Model{}
	m.input.SetValue(`g.t`)
	got := m.regexRenderRanges("got git")
	want := []match.Range{
		{Start: 0, End: 3},
		{Start: 4, End: 7},
	}

	if len(got) != len(want) {
		t.Fatalf("initial regexRenderRanges len = %d, want %d", len(got), len(want))
	}

	m.input.SetValue(`^g.t`)
	got = m.regexRenderRanges("got git")
	want = []match.Range{
		{Start: 0, End: 3},
	}

	if len(got) != len(want) {
		t.Fatalf("after pattern change regexRenderRanges len = %d, want %d", len(got), len(want))
	}

	if got[0] != want[0] {
		t.Fatalf("regexRenderRanges()[0] = %+v, want %+v", got[0], want[0])
	}
}

func TestTruncateWithRangesCentersHiddenMatch(t *testing.T) {
	t.Parallel()

	matched := match.Match{
		MatchedRanges: []match.Range{{Start: 29, End: 35}},
	}

	got, gotMatch := truncateWithRanges("prefix text that is too long needle suffix", &matched, 20)

	if !strings.Contains(got, "needle") {
		t.Fatalf("truncateWithRanges() text = %q, expected to contain hidden match", got)
	}

	if !strings.HasPrefix(got, "...") {
		t.Fatalf("truncateWithRanges() text = %q, expected prefix ellipsis", got)
	}

	if gotMatch == nil || len(gotMatch.MatchedRanges) != 1 {
		t.Fatalf("truncateWithRanges() ranges = %+v, want one remapped range", gotMatch)
	}

	r := gotMatch.MatchedRanges[0]
	if got[r.Start:r.End] != "needle" {
		t.Fatalf("remapped range points to %q, want needle in %q", got[r.Start:r.End], got)
	}
}

func TestTruncateWithRangesUsesCellWidth(t *testing.T) {
	t.Parallel()

	want := wideTestRune + "..."

	got, gotMatch := truncateWithRanges(strings.Repeat(wideTestRune, 3)+"a", nil, 5)
	if got != want {
		t.Fatalf("truncateWithRanges() text = %q, want %q", got, want)
	}

	if gotMatch != nil {
		t.Fatalf("truncateWithRanges() match info = %+v, want nil", gotMatch)
	}

	if width := lipgloss.Width(got); width > 5 {
		t.Fatalf("truncateWithRanges() width = %d, want <= 5", width)
	}
}

func TestMatchCountLabelShowsPartialZeroMatchesWhenFullHistoryPending(t *testing.T) {
	t.Parallel()

	m := &Model{
		allEntries: []db.HistoryEntry{
			{Command: "recent command"},
		},
		historyComplete: false,
	}

	if got, want := m.matchCountLabel(), "matches: 0+"; got != want {
		t.Fatalf("matchCountLabel() = %q, want %q", got, want)
	}
}

func TestHelpViewFitsTerminalWithFooterVisible(t *testing.T) {
	t.Parallel()

	for _, size := range []struct {
		width  int
		height int
	}{
		{80, 24},
		{60, 20},
		{44, 20},
	} {
		m := NewModel(
			config.Default(),
			nil,
			ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 20},
		)
		_, _ = m.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
		m.showHelp = true

		view := m.View()
		if got := len(strings.Split(view, "\n")); got > size.height {
			t.Fatalf(
				"help view at %dx%d has %d lines, want <= %d\n%s",
				size.width,
				size.height,
				got,
				size.height,
				view,
			)
		}

		if !strings.Contains(view, "Press any key to dismiss") {
			t.Fatalf(
				"help view at %dx%d clipped dismiss footer:\n%s",
				size.width,
				size.height,
				view,
			)
		}
	}
}

func TestPreviewPopupFits80x24WithFooterVisible(t *testing.T) {
	t.Parallel()

	for _, repeat := range []int{10, 40} {
		m := NewModel(
			config.Default(),
			nil,
			ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 20},
		)
		_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		m.showPreview = true
		m.previewCommand = strings.Repeat("echo "+strings.Repeat("x", 64)+"\n", repeat)

		view := m.View()
		if got := len(strings.Split(view, "\n")); got > 24 {
			t.Fatalf(
				"preview popup (%d lines cmd) at 80x24 has %d lines, want <= 24\n%s",
				repeat,
				got,
				view,
			)
		}

		if !strings.Contains(view, "Press any key to dismiss") {
			t.Fatalf("preview popup (%d lines cmd) clipped dismiss footer:\n%s", repeat, view)
		}
	}
}

func TestExpandedMultilineLaterLineMatchDoesNotDuplicateFirstLine(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	cfg.Display.MultilinePreview = "expand"

	m := NewModel(
		cfg,
		nil,
		ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 20, InitialQuery: "ZZMARKER"},
	)
	m.loadingHistory = false
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})

	renderer := lipgloss.NewRenderer(io.Discard)
	renderer.SetColorProfile(termenv.TrueColor)
	m.styles.Match = renderer.NewStyle().Foreground(lipgloss.Color("196"))
	m.styles.MatchFullLine = renderer.NewStyle().Foreground(lipgloss.Color("196"))

	m.displayEntries = []history.ScoredEntry{{
		Entry: db.HistoryEntry{Command: "echo hello\nZZMARKER second line"},
		Match: match.Match{MatchedRanges: []match.Range{{Start: 11, End: 19}}},
	}}

	lines := m.renderExpandedResultLines(0)
	if len(lines) != 2 {
		t.Fatalf("len(lines) = %d, want 2", len(lines))
	}

	if got := strings.Count(lines[0], "echo hello"); got != 1 {
		t.Fatalf(
			"first line contains %q %d times (width %d): %q",
			"echo hello",
			got,
			lipgloss.Width(lines[0]),
			lines[0],
		)
	}

	if got := lipgloss.Width(lines[0]); got > m.width {
		t.Fatalf("first line width = %d, want <= %d", got, m.width)
	}

	m.displayEntries[0].Match.MatchedRanges = nil
	plainInput := m.input.Value()
	m.input.SetValue("")
	unhighlighted := m.renderExpandedResultLines(0)
	m.input.SetValue(plainInput)

	if lines[1] == unhighlighted[1] || !strings.Contains(lines[1], "38;5;196") {
		t.Fatalf(
			"second line did not highlight ZZMARKER: %q (unhighlighted=%q)",
			lines[1],
			unhighlighted[1],
		)
	}
}

func TestHighlightMatchesOutOfBoundsRangeDoesNotDuplicateText(t *testing.T) {
	t.Parallel()

	cfg := config.Default()
	m := NewModel(cfg, nil, ModelOptions{Height: 10})
	base := lipgloss.NewStyle()
	hit := lipgloss.NewStyle()

	for _, text := range []string{"echo hello", "echo héllo"} {
		got := m.highlightMatches(text, []match.Range{{Start: 50, End: 60}}, base, hit)
		if got != text {
			t.Fatalf("highlightMatches(%q) = %q, want %q", text, got, text)
		}
	}
}
