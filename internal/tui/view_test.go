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
	"github.com/zigai/zgod/internal/keymap"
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
	cfg.Keys.Search["move_up"] = []string{"k"}
	cfg.Keys.Search["move_down"] = []string{"j"}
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
	cfg.Keys.Search["cwd_toggle"] = []string{"alt+c"}
	cfg.Keys.Search["dedupe_toggle"] = []string{"alt+d"}
	cfg.Keys.Search["sort_next"] = []string{"alt+h"}
	cfg.Keys.Search["mode_next"] = []string{"alt+m"}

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
	if !strings.Contains(rendered, "Cycle date sort") {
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
	if !strings.Contains(rendered, "Cycle fail filter") {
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

		needles := []string{"esc close", "up/down scroll"}
		if size.width >= 60 {
			needles = append(needles, "u unbound", "tab scope")
		}

		for _, needle := range needles {
			if !strings.Contains(view, needle) {
				t.Fatalf(
					"help view at %dx%d clipped footer hint %q:\n%s",
					size.width,
					size.height,
					needle,
					view,
				)
			}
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

		for _, needle := range []string{"esc close", "enter accept", "y copy"} {
			if !strings.Contains(view, needle) {
				t.Fatalf(
					"preview popup (%d lines cmd) clipped footer hint %q:\n%s",
					repeat,
					needle,
					view,
				)
			}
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

func TestHelpOverlayDynamicRegistryScrollingAndFilters(t *testing.T) {
	t.Parallel()

	m := NewModel(
		config.Default(),
		nil,
		ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 20},
	)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.showHelp = true

	view := m.View()
	for _, needle := range []string{
		"Keybindings (all)",
		"search.move_down",
	} {
		if !strings.Contains(view, needle) {
			t.Fatalf("help view missing %q:\n%s", needle, view)
		}
	}

	if m.helpMaxScroll() == 0 {
		t.Fatal("help content did not overflow 80x24 viewport")
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if got, want := m.helpScroll, 1; got != want {
		t.Fatalf("helpScroll after down = %d, want %d", got, want)
	}

	if scrolled := m.View(); scrolled == view {
		t.Fatal("help view did not change after scrolling")
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.helpScroll <= 1 {
		t.Fatalf("helpScroll after pgdown = %d, want > 1", m.helpScroll)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
	if got, want := m.helpScroll, m.helpMaxScroll(); got != want {
		t.Fatalf("helpScroll after G = %d, want %d", got, want)
	}

	if !strings.Contains(m.View(), "1-16 /") && !strings.Contains(m.View(), "/ ") {
		t.Fatalf("scrolled help view missing scroll indicator:\n%s", m.View())
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}})
	if m.helpScroll != 0 {
		t.Fatalf("helpScroll after chord = %d, want 0", m.helpScroll)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	if !m.helpShowUnbound {
		t.Fatal("u did not enable unbound actions")
	}

	unboundView := m.View()
	if !strings.Contains(unboundView, "+unbound") || !strings.Contains(unboundView, "(unbound)") ||
		!strings.Contains(unboundView, "global.quit") {
		t.Fatalf("unbound help view missing expected content:\n%s", unboundView)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'u'}})
	if m.helpShowUnbound {
		t.Fatal("second u did not hide unbound actions")
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	if m.helpScopeFilter != keymap.ScopeSearch {
		t.Fatalf("helpScopeFilter after tab = %q, want search", m.helpScopeFilter)
	}

	scopedView := m.View()
	if !strings.Contains(scopedView, "Keybindings (search)") ||
		strings.Contains(scopedView, "[global]") {
		t.Fatalf("scoped help view incorrect:\n%s", scopedView)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyTab})
	if m.helpScopeFilter != keymap.ScopeGlobal {
		t.Fatalf("helpScopeFilter after second tab = %q, want global", m.helpScopeFilter)
	}

	m.dispatch(keymap.ActionHelpToggleActionNames)

	if m.helpShowActionNames {
		t.Fatal("toggle_action_names did not hide action names")
	}

	if strings.Contains(m.View(), "global.interrupt") {
		t.Fatalf("action names remained visible after toggle:\n%s", m.View())
	}

	m.dispatch(keymap.ActionHelpToggleActionNames)

	if !m.helpShowActionNames {
		t.Fatal("toggle_action_names did not show action names")
	}
}

func TestPreviewPopupScrollingWrapAndStatus(t *testing.T) {
	t.Parallel()

	m := NewModel(
		config.Default(),
		nil,
		ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 20},
	)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.showPreview = true
	m.previewCommand = strings.Repeat("echo "+strings.Repeat("x", 120)+"\n", 40)

	if m.previewMaxScroll() == 0 {
		t.Fatal("preview content did not overflow 80x24 viewport")
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	if got, want := m.previewScroll, 1; got != want {
		t.Fatalf("previewScroll after down = %d, want %d", got, want)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})
	if m.previewScroll <= 1 {
		t.Fatalf("previewScroll after pgdown = %d, want > 1", m.previewScroll)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEnd})
	if got, want := m.previewScroll, m.previewMaxScroll(); got != want {
		t.Fatalf("previewScroll after end = %d, want %d", got, want)
	}

	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyHome})
	if m.previewScroll != 0 {
		t.Fatalf("previewScroll after home = %d, want 0", m.previewScroll)
	}

	if m.previewNoWrap {
		t.Fatal("preview must wrap by default")
	}

	m.dispatch(keymap.ActionPreviewToggleWrap)

	if !m.previewNoWrap || m.previewScrollX != 0 {
		t.Fatalf("toggle wrap nowrap=%v scrollX=%d", m.previewNoWrap, m.previewScrollX)
	}

	noWrapBefore := m.View()
	m.dispatch(keymap.ActionPreviewScrollRight)

	if got, want := m.previewScrollX, 4; got != want {
		t.Fatalf("previewScrollX after right = %d, want %d", got, want)
	}

	if noWrapAfter := m.View(); noWrapAfter == noWrapBefore {
		t.Fatal("horizontal scroll did not change rendered preview")
	}

	m.dispatch(keymap.ActionPreviewScrollLeft)

	if m.previewScrollX != 0 {
		t.Fatalf("previewScrollX after left = %d, want 0", m.previewScrollX)
	}

	m.dispatch(keymap.ActionPreviewScrollLeft)

	if m.previewScrollX != 0 {
		t.Fatalf("previewScrollX after extra left = %d, want 0", m.previewScrollX)
	}

	m.dispatch(keymap.ActionPreviewToggleWrap)

	if m.previewNoWrap || m.previewScrollX != 0 {
		t.Fatalf("toggle wrap back nowrap=%v scrollX=%d", m.previewNoWrap, m.previewScrollX)
	}

	m.statusMsg = "Copied command"
	if !strings.Contains(m.View(), "Copied command") {
		t.Fatalf("preview footer missing status:\n%s", m.View())
	}
}

func TestHelpTitleShowsScopeFilterAndUnboundMode(t *testing.T) {
	t.Parallel()

	m := NewModel(config.Default(), nil, ModelOptions{Height: 10})
	m.showHelp = true
	m.helpScopeFilter = keymap.ScopeSearch
	m.helpShowUnbound = true
	m.helpScroll = 0

	if title := m.helpTitle(); title != " Keybindings (search, +unbound) " {
		t.Fatalf("helpTitle() = %q", title)
	}
}

func TestDefaultThemeRendersBase16ANSIOnly(t *testing.T) {
	cfg := config.Default()
	m := NewModel(
		cfg,
		nil,
		ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 10},
	)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.loadingHistory = false
	m.input.SetValue("git")
	m.displayEntries = []history.ScoredEntry{{
		Entry: db.HistoryEntry{Command: "git status", TimestampMS: 1000, ExitCode: 0},
		Match: match.Match{MatchedRanges: []match.Range{{Start: 0, End: 3}}},
	}}

	previous := lipgloss.DefaultRenderer()
	renderer := lipgloss.NewRenderer(io.Discard, termenv.WithProfile(termenv.ANSI))
	lipgloss.SetDefaultRenderer(renderer)

	t.Cleanup(func() { lipgloss.SetDefaultRenderer(previous) })

	m.styles = NewStyles(cfg.Theme)

	views := make([]string, 0, 3)
	views = append(views, m.View())
	m.showHelp = true
	views = append(views, m.View())
	m.showHelp = false
	m.showPreview = true
	m.previewCommand = "echo preview"
	views = append(views, m.View())

	rendered := strings.Join(views, "\n")

	for _, sequence := range []string{"38;5;", "48;5;", "38;2;", "48;2;"} {
		if strings.Contains(rendered, sequence) {
			t.Fatalf("rendered TUI contains extended color SGR %q:\n%s", sequence, rendered)
		}
	}
}

func TestReservedTopRowsKeepsPanelAndOverlaysBelowPrompt(t *testing.T) {
	t.Parallel()

	m := NewModel(
		config.Default(),
		nil,
		ModelOptions{CWD: "/tmp", HomeDir: "/home/tester", Height: 15, ReservedTopRows: 1},
	)
	m.loadingHistory = false
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 15})

	if got := len(strings.Split(m.View(), "\n")); got > 14 {
		t.Fatalf("panel View() height = %d, want <= 14", got)
	}

	m.showHelp = true
	if got := len(strings.Split(m.View(), "\n")); got > 14 {
		t.Fatalf("help View() height = %d, want <= 14", got)
	}

	m.showHelp = false
	m.showPreview = true

	m.previewCommand = strings.Repeat("echo line\n", 30)
	if got := len(strings.Split(m.View(), "\n")); got > 14 {
		t.Fatalf("preview View() height = %d, want <= 14", got)
	}
}
