package keymap

import "slices"

type Action uint16

const (
	ActionNone Action = iota

	ActionGlobalInterrupt
	ActionGlobalQuit
	ActionGlobalRedraw

	ActionSearchMoveUp
	ActionSearchMoveDown
	ActionSearchPageUp
	ActionSearchPageDown
	ActionSearchJumpTop
	ActionSearchJumpBottom
	ActionSearchMoveUpWrap
	ActionSearchMoveDownWrap
	ActionSearchHalfPageUp
	ActionSearchHalfPageDown
	ActionSearchJumpVisibleTop
	ActionSearchJumpVisibleMiddle
	ActionSearchJumpVisibleBottom
	ActionSearchAccept
	ActionSearchCancel
	ActionSearchDeleteCharOrCancel
	ActionSearchSelect1
	ActionSearchSelect2
	ActionSearchSelect3
	ActionSearchSelect4
	ActionSearchSelect5
	ActionSearchSelect6
	ActionSearchSelect7
	ActionSearchSelect8
	ActionSearchSelect9
	ActionSearchSelect0
	ActionSearchAcceptInsert
	ActionSearchAcceptExecute
	ActionSearchAcceptQuery
	ActionSearchCancelIfEmpty
	ActionSearchFocusSlot1
	ActionSearchFocusSlot2
	ActionSearchFocusSlot3
	ActionSearchFocusSlot4
	ActionSearchFocusSlot5
	ActionSearchFocusSlot6
	ActionSearchFocusSlot7
	ActionSearchFocusSlot8
	ActionSearchFocusSlot9
	ActionSearchFocusSlot0
	ActionSearchLoadSelectedIntoQuery
	ActionSearchCopySelected
	ActionSearchCopySelectedAndQuit
	ActionSearchCopyQuery
	ActionSearchCopySelectedDirectory
	ActionSearchModeNext
	ActionSearchModeFuzzy
	ActionSearchModeRegex
	ActionSearchModeGlob
	ActionSearchModePrev
	ActionSearchCWDToggle
	ActionSearchDedupeToggle
	ActionSearchFailsNext
	ActionSearchSortNext
	ActionSearchCWDEnable
	ActionSearchCWDDisable
	ActionSearchDedupeEnable
	ActionSearchDedupeDisable
	ActionSearchFailsPrev
	ActionSearchFailsInclude
	ActionSearchFailsExclude
	ActionSearchFailsOnly
	ActionSearchSortPrev
	ActionSearchSortRelevance
	ActionSearchSortNewest
	ActionSearchSortOldest
	ActionSearchFiltersReset
	ActionSearchResetAll
	ActionSearchReloadHistory
	ActionSearchHelpOpen
	ActionSearchPreviewOpen
	ActionSearchToggleDirectoryColumn
	ActionSearchToggleHints
	ActionSearchToggleTimeFormat
	ActionSearchCycleDurationFormat
	ActionSearchCycleMultilinePreview
	ActionSearchToggleHideMultiline
	ActionSearchInputCursorLeft
	ActionSearchInputCursorRight
	ActionSearchInputWordLeft
	ActionSearchInputWordRight
	ActionSearchInputLineStart
	ActionSearchInputLineEnd
	ActionSearchInputDeleteCharBackward
	ActionSearchInputDeleteCharForward
	ActionSearchInputDeleteWordBackward
	ActionSearchInputDeleteWordForward
	ActionSearchInputDeleteToStart
	ActionSearchInputDeleteToEnd
	ActionSearchInputPaste
	ActionSearchInputClear

	ActionHelpClose
	ActionHelpScrollUp
	ActionHelpScrollDown
	ActionHelpPageUp
	ActionHelpPageDown
	ActionHelpHalfPageUp
	ActionHelpHalfPageDown
	ActionHelpScrollTop
	ActionHelpScrollBottom
	ActionHelpToggleUnbound
	ActionHelpCycleScopeFilter
	ActionHelpShowUnbound
	ActionHelpHideUnbound
	ActionHelpPrevScopeFilter
	ActionHelpToggleActionNames

	ActionPreviewClose
	ActionPreviewScrollUp
	ActionPreviewScrollDown
	ActionPreviewPageUp
	ActionPreviewPageDown
	ActionPreviewHalfPageUp
	ActionPreviewHalfPageDown
	ActionPreviewScrollTop
	ActionPreviewScrollBottom
	ActionPreviewAccept
	ActionPreviewCopy
	ActionPreviewAcceptInsert
	ActionPreviewAcceptExecute
	ActionPreviewCopyAndClose
	ActionPreviewCopyAndQuit
	ActionPreviewToggleWrap
	ActionPreviewScrollLeft
	ActionPreviewScrollRight
	ActionPreviewHelpOpen
)

type ActionSpec struct {
	ID          Action
	Scope       Scope
	Name        string
	Category    string
	Summary     string
	FooterLabel string
	DefaultKeys []string
}

func (s ActionSpec) FullName() string {
	return string(s.Scope) + "." + s.Name
}

const (
	categoryApplication     = "Application"
	categoryNavigation      = "Navigation"
	categorySelection       = "Selection"
	categoryMatchModes      = "Match Modes"
	categoryFiltersSort     = "Filters & Sort"
	categoryDisplayOverlays = "Display & Overlays"
	categoryInputEditing    = "Input Editing"
	categoryOverlay         = "Overlay"
)

type scopedName struct {
	scope Scope
	name  string
}

var (
	registry         = buildRegistry()
	specByAction     = indexByAction(registry)
	specByScopedName = indexByScopedName(registry)
)

func AllSpecs() []ActionSpec {
	out := make([]ActionSpec, len(registry))
	for i, spec := range registry {
		out[i] = cloneSpec(spec)
	}

	return out
}

func SpecsForScope(scope Scope) []ActionSpec {
	var out []ActionSpec

	for _, spec := range registry {
		if spec.Scope == scope {
			out = append(out, cloneSpec(spec))
		}
	}

	return out
}

func Spec(action Action) (ActionSpec, bool) {
	idx, ok := specByAction[action]
	if !ok {
		return emptySpec(), false
	}

	return cloneSpec(registry[idx]), true
}

func LookupAction(scope Scope, name string) (ActionSpec, bool) {
	idx, ok := specByScopedName[scopedName{scope: scope, name: name}]
	if !ok {
		return emptySpec(), false
	}

	return cloneSpec(registry[idx]), true
}

func DefaultBindings() map[Scope]map[string][]string {
	out := make(map[Scope]map[string][]string, len(Scopes()))

	for _, scope := range Scopes() {
		actions := map[string][]string{}

		for _, spec := range registry {
			if spec.Scope != scope || len(spec.DefaultKeys) == 0 {
				continue
			}

			actions[spec.Name] = slices.Clone(spec.DefaultKeys)
		}

		out[scope] = actions
	}

	return out
}

func buildRegistry() []ActionSpec {
	return slices.Concat(
		globalSpecs(),
		searchNavigationSpecs(),
		searchSelectionSpecs(),
		searchMatchSpecs(),
		searchFilterSpecs(),
		searchDisplaySpecs(),
		searchInputSpecs(),
		helpSpecs(),
		previewSpecs(),
	)
}

func globalSpecs() []ActionSpec {
	return []ActionSpec{
		globalSpec(
			ActionGlobalInterrupt,
			"interrupt",
			"Abort immediately with interrupted exit status",
			"ctrl+c",
		),
		globalSpec(
			ActionGlobalQuit,
			"quit",
			"Cancel and exit cleanly from any view",
		),
		globalSpec(
			ActionGlobalRedraw,
			"redraw",
			"Clear screen and force full UI redraw",
		),
	}
}

func searchNavigationSpecs() []ActionSpec {
	return []ActionSpec{
		searchFooterSpec(
			ActionSearchMoveUp,
			"move_up",
			categoryNavigation,
			"Move selection up one result",
			"nav",
			"up",
			"ctrl+p",
		),
		searchFooterSpec(
			ActionSearchMoveDown,
			"move_down",
			categoryNavigation,
			"Move selection down one result",
			"nav",
			"down",
			"ctrl+n",
			"ctrl+r",
		),
		searchSpec(
			ActionSearchPageUp,
			"page_up",
			categoryNavigation,
			"Move selection up one page",
			"pgup",
		),
		searchSpec(
			ActionSearchPageDown,
			"page_down",
			categoryNavigation,
			"Move selection down one page",
			"pgdown",
		),
		searchSpec(
			ActionSearchJumpTop,
			"jump_top",
			categoryNavigation,
			"Jump to first result",
			"home",
		),
		searchSpec(
			ActionSearchJumpBottom,
			"jump_bottom",
			categoryNavigation,
			"Jump to last result",
			"end",
		),
		searchSpec(
			ActionSearchMoveUpWrap,
			"move_up_wrap",
			categoryNavigation,
			"Move selection up one result, wrapping to bottom",
		),
		searchSpec(
			ActionSearchMoveDownWrap,
			"move_down_wrap",
			categoryNavigation,
			"Move selection down one result, wrapping to top",
		),
		searchSpec(
			ActionSearchHalfPageUp,
			"half_page_up",
			categoryNavigation,
			"Move selection up half a page",
		),
		searchSpec(
			ActionSearchHalfPageDown,
			"half_page_down",
			categoryNavigation,
			"Move selection down half a page",
		),
		searchSpec(
			ActionSearchJumpVisibleTop,
			"jump_visible_top",
			categoryNavigation,
			"Jump to first visible result on current page",
		),
		searchSpec(
			ActionSearchJumpVisibleMiddle,
			"jump_visible_middle",
			categoryNavigation,
			"Jump to middle visible result on current page",
		),
		searchSpec(
			ActionSearchJumpVisibleBottom,
			"jump_visible_bottom",
			categoryNavigation,
			"Jump to last visible result on current page",
		),
	}
}

func searchSelectionSpecs() []ActionSpec {
	specs := []ActionSpec{
		searchFooterSpec(
			ActionSearchAccept,
			"accept",
			categorySelection,
			"Accept selection (or typed query if no matches)",
			"select",
			"enter",
		),
		searchFooterSpec(
			ActionSearchCancel,
			"cancel",
			categorySelection,
			"Cancel search and exit",
			"cancel",
			"esc",
		),
		searchSpec(
			ActionSearchDeleteCharOrCancel,
			"delete_char_or_cancel",
			categorySelection,
			"Cancel when query is empty, else delete char after cursor",
			"ctrl+d",
		),
		searchSpec(
			ActionSearchSelect1,
			"select_1",
			categorySelection,
			"Accept visible result 1",
			"alt+1",
		),
		searchSpec(
			ActionSearchSelect2,
			"select_2",
			categorySelection,
			"Accept visible result 2",
			"alt+2",
		),
		searchSpec(
			ActionSearchSelect3,
			"select_3",
			categorySelection,
			"Accept visible result 3",
			"alt+3",
		),
		searchSpec(
			ActionSearchSelect4,
			"select_4",
			categorySelection,
			"Accept visible result 4",
			"alt+4",
		),
		searchSpec(
			ActionSearchSelect5,
			"select_5",
			categorySelection,
			"Accept visible result 5",
			"alt+5",
		),
		searchSpec(
			ActionSearchSelect6,
			"select_6",
			categorySelection,
			"Accept visible result 6",
			"alt+6",
		),
		searchSpec(
			ActionSearchSelect7,
			"select_7",
			categorySelection,
			"Accept visible result 7",
			"alt+7",
		),
		searchSpec(
			ActionSearchSelect8,
			"select_8",
			categorySelection,
			"Accept visible result 8",
			"alt+8",
		),
		searchSpec(
			ActionSearchSelect9,
			"select_9",
			categorySelection,
			"Accept visible result 9",
			"alt+9",
		),
		searchSpec(
			ActionSearchSelect0,
			"select_0",
			categorySelection,
			"Accept visible result 10",
			"alt+0",
		),
		searchSpec(
			ActionSearchAcceptInsert,
			"accept_insert",
			categorySelection,
			"Accept selection into shell buffer without executing",
		),
		searchSpec(
			ActionSearchAcceptExecute,
			"accept_execute",
			categorySelection,
			"Accept selection and execute immediately",
		),
		searchSpec(
			ActionSearchAcceptQuery,
			"accept_query",
			categorySelection,
			"Accept raw typed query instead of highlighted entry",
		),
		searchSpec(
			ActionSearchCancelIfEmpty,
			"cancel_if_empty",
			categorySelection,
			"Cancel only when query is empty",
		),
		searchSpec(
			ActionSearchFocusSlot1,
			"focus_slot_1",
			categorySelection,
			"Move cursor to visible result 1",
		),
		searchSpec(
			ActionSearchFocusSlot2,
			"focus_slot_2",
			categorySelection,
			"Move cursor to visible result 2",
		),
		searchSpec(
			ActionSearchFocusSlot3,
			"focus_slot_3",
			categorySelection,
			"Move cursor to visible result 3",
		),
		searchSpec(
			ActionSearchFocusSlot4,
			"focus_slot_4",
			categorySelection,
			"Move cursor to visible result 4",
		),
		searchSpec(
			ActionSearchFocusSlot5,
			"focus_slot_5",
			categorySelection,
			"Move cursor to visible result 5",
		),
		searchSpec(
			ActionSearchFocusSlot6,
			"focus_slot_6",
			categorySelection,
			"Move cursor to visible result 6",
		),
		searchSpec(
			ActionSearchFocusSlot7,
			"focus_slot_7",
			categorySelection,
			"Move cursor to visible result 7",
		),
		searchSpec(
			ActionSearchFocusSlot8,
			"focus_slot_8",
			categorySelection,
			"Move cursor to visible result 8",
		),
		searchSpec(
			ActionSearchFocusSlot9,
			"focus_slot_9",
			categorySelection,
			"Move cursor to visible result 9",
		),
		searchSpec(
			ActionSearchFocusSlot0,
			"focus_slot_0",
			categorySelection,
			"Move cursor to visible result 10",
		),
		searchSpec(
			ActionSearchLoadSelectedIntoQuery,
			"load_selected_into_query",
			categorySelection,
			"Replace search query with highlighted command",
		),
		searchSpec(
			ActionSearchCopySelected,
			"copy_selected",
			categorySelection,
			"Copy highlighted command to clipboard",
		),
		searchSpec(
			ActionSearchCopySelectedAndQuit,
			"copy_selected_and_quit",
			categorySelection,
			"Copy highlighted command to clipboard and exit",
		),
		searchSpec(
			ActionSearchCopyQuery,
			"copy_query",
			categorySelection,
			"Copy current search query to clipboard",
		),
		searchSpec(
			ActionSearchCopySelectedDirectory,
			"copy_selected_directory",
			categorySelection,
			"Copy highlighted entry directory to clipboard",
		),
	}

	return specs
}

func searchMatchSpecs() []ActionSpec {
	return []ActionSpec{
		searchFooterSpec(
			ActionSearchModeNext,
			"mode_next",
			categoryMatchModes,
			"Cycle to next enabled match mode",
			"mode",
			"ctrl+s",
		),
		searchSpec(
			ActionSearchModeFuzzy,
			"mode_fuzzy",
			categoryMatchModes,
			"Switch to fuzzy match mode",
			"alt+f",
		),
		searchSpec(
			ActionSearchModeRegex,
			"mode_regex",
			categoryMatchModes,
			"Switch to regex match mode",
			"alt+r",
		),
		searchSpec(
			ActionSearchModeGlob,
			"mode_glob",
			categoryMatchModes,
			"Switch to glob match mode",
			"alt+g",
		),
		searchSpec(
			ActionSearchModePrev,
			"mode_prev",
			categoryMatchModes,
			"Cycle to previous enabled match mode",
		),
	}
}

func searchFilterSpecs() []ActionSpec {
	return []ActionSpec{
		searchFooterSpec(
			ActionSearchCWDToggle,
			"cwd_toggle",
			categoryFiltersSort,
			"Toggle current directory filter",
			"cwd",
			"alt+d",
		),
		searchFooterSpec(
			ActionSearchDedupeToggle,
			"dedupe_toggle",
			categoryFiltersSort,
			"Toggle command deduplication",
			"dedup",
			"ctrl+g",
		),
		searchSpec(
			ActionSearchFailsNext,
			"fails_next",
			categoryFiltersSort,
			"Cycle fail filter (include/exclude/only)",
			"ctrl+f",
		),
		searchFooterSpec(
			ActionSearchSortNext,
			"sort_next",
			categoryFiltersSort,
			"Cycle date sort (off/newest/oldest)",
			"date",
			"alt+t",
		),
		searchSpec(
			ActionSearchCWDEnable,
			"cwd_enable",
			categoryFiltersSort,
			"Enable current directory filter",
		),
		searchSpec(
			ActionSearchCWDDisable,
			"cwd_disable",
			categoryFiltersSort,
			"Disable current directory filter",
		),
		searchSpec(
			ActionSearchDedupeEnable,
			"dedupe_enable",
			categoryFiltersSort,
			"Enable command deduplication",
		),
		searchSpec(
			ActionSearchDedupeDisable,
			"dedupe_disable",
			categoryFiltersSort,
			"Disable command deduplication",
		),
		searchSpec(
			ActionSearchFailsPrev,
			"fails_prev",
			categoryFiltersSort,
			"Cycle fail filter backward",
		),
		searchSpec(
			ActionSearchFailsInclude,
			"fails_include",
			categoryFiltersSort,
			"Show all commands regardless of exit code",
		),
		searchSpec(
			ActionSearchFailsExclude,
			"fails_exclude",
			categoryFiltersSort,
			"Hide failed commands",
		),
		searchSpec(
			ActionSearchFailsOnly,
			"fails_only",
			categoryFiltersSort,
			"Show only failed commands",
		),
		searchSpec(
			ActionSearchSortPrev,
			"sort_prev",
			categoryFiltersSort,
			"Cycle date sort backward",
		),
		searchSpec(
			ActionSearchSortRelevance,
			"sort_relevance",
			categoryFiltersSort,
			"Sort by match relevance",
		),
		searchSpec(
			ActionSearchSortNewest,
			"sort_newest",
			categoryFiltersSort,
			"Sort by newest first",
		),
		searchSpec(
			ActionSearchSortOldest,
			"sort_oldest",
			categoryFiltersSort,
			"Sort by oldest first",
		),
		searchSpec(
			ActionSearchFiltersReset,
			"filters_reset",
			categoryFiltersSort,
			"Reset match mode, filters, and sort to defaults",
		),
		searchSpec(
			ActionSearchResetAll,
			"reset_all",
			categoryFiltersSort,
			"Clear query, reset filters and sort, jump to top",
		),
		searchSpec(
			ActionSearchReloadHistory,
			"reload_history",
			categoryFiltersSort,
			"Reload history entries from database",
		),
	}
}

func searchDisplaySpecs() []ActionSpec {
	return []ActionSpec{
		searchFooterSpec(
			ActionSearchHelpOpen,
			"help_open",
			categoryDisplayOverlays,
			"Open keybindings help overlay",
			"help",
			"f1",
		),
		searchFooterSpec(
			ActionSearchPreviewOpen,
			"preview_open",
			categoryDisplayOverlays,
			"Open multiline command preview popup",
			"preview",
			"alt+p",
		),
		searchSpec(
			ActionSearchToggleDirectoryColumn,
			"toggle_directory_column",
			categoryDisplayOverlays,
			"Toggle directory column visibility",
		),
		searchSpec(
			ActionSearchToggleHints,
			"toggle_hints",
			categoryDisplayOverlays,
			"Toggle footer hints visibility",
		),
		searchSpec(
			ActionSearchToggleTimeFormat,
			"toggle_time_format",
			categoryDisplayOverlays,
			"Toggle relative/absolute timestamp format",
		),
		searchSpec(
			ActionSearchCycleDurationFormat,
			"cycle_duration_format",
			categoryDisplayOverlays,
			"Cycle duration format (auto/ms/s)",
		),
		searchSpec(
			ActionSearchCycleMultilinePreview,
			"cycle_multiline_preview",
			categoryDisplayOverlays,
			"Cycle multiline preview mode",
		),
		searchSpec(
			ActionSearchToggleHideMultiline,
			"toggle_hide_multiline",
			categoryDisplayOverlays,
			"Toggle hiding multiline commands",
		),
	}
}

func searchInputSpecs() []ActionSpec {
	return []ActionSpec{
		searchSpec(
			ActionSearchInputCursorLeft,
			"input_cursor_left",
			categoryInputEditing,
			"Move query cursor left one character",
			"left",
			"ctrl+b",
		),
		searchSpec(
			ActionSearchInputCursorRight,
			"input_cursor_right",
			categoryInputEditing,
			"Move query cursor right one character",
			"right",
		),
		searchSpec(
			ActionSearchInputWordLeft,
			"input_word_left",
			categoryInputEditing,
			"Move query cursor left one word",
			"alt+left",
			"ctrl+left",
			"alt+b",
		),
		searchSpec(
			ActionSearchInputWordRight,
			"input_word_right",
			categoryInputEditing,
			"Move query cursor right one word",
			"alt+right",
			"ctrl+right",
		),
		searchSpec(
			ActionSearchInputLineStart,
			"input_line_start",
			categoryInputEditing,
			"Move query cursor to start of query",
			"ctrl+a",
		),
		searchSpec(
			ActionSearchInputLineEnd,
			"input_line_end",
			categoryInputEditing,
			"Move query cursor to end of query",
			"ctrl+e",
		),
		searchSpec(
			ActionSearchInputDeleteCharBackward,
			"input_delete_char_backward",
			categoryInputEditing,
			"Delete character before cursor",
			"backspace",
			"ctrl+h",
		),
		searchSpec(
			ActionSearchInputDeleteCharForward,
			"input_delete_char_forward",
			categoryInputEditing,
			"Delete character after cursor",
			"delete",
		),
		searchSpec(
			ActionSearchInputDeleteWordBackward,
			"input_delete_word_backward",
			categoryInputEditing,
			"Delete word before cursor",
			"ctrl+w",
			"alt+backspace",
		),
		searchSpec(
			ActionSearchInputDeleteWordForward,
			"input_delete_word_forward",
			categoryInputEditing,
			"Delete word after cursor",
			"alt+delete",
		),
		searchSpec(
			ActionSearchInputDeleteToStart,
			"input_delete_to_start",
			categoryInputEditing,
			"Delete from cursor to start of query",
			"ctrl+u",
		),
		searchSpec(
			ActionSearchInputDeleteToEnd,
			"input_delete_to_end",
			categoryInputEditing,
			"Delete from cursor to end of query",
			"ctrl+k",
		),
		searchSpec(
			ActionSearchInputPaste,
			"input_paste",
			categoryInputEditing,
			"Paste clipboard text into query",
			"ctrl+v",
		),
		searchSpec(
			ActionSearchInputClear,
			"input_clear",
			categoryInputEditing,
			"Clear entire query input",
		),
	}
}

func helpSpecs() []ActionSpec {
	return []ActionSpec{
		helpFooterSpec(
			ActionHelpClose,
			"close",
			"Close help overlay",
			"close",
			"esc",
			"q",
			"f1",
		),
		helpFooterSpec(
			ActionHelpScrollUp,
			"scroll_up",
			"Scroll help up one line",
			"scroll",
			"up",
			"k",
			"ctrl+p",
		),
		helpFooterSpec(
			ActionHelpScrollDown,
			"scroll_down",
			"Scroll help down one line",
			"scroll",
			"down",
			"j",
			"ctrl+n",
		),
		helpSpec(
			ActionHelpPageUp,
			"page_up",
			"Scroll help up one page",
			"pgup",
			"ctrl+b",
		),
		helpSpec(
			ActionHelpPageDown,
			"page_down",
			"Scroll help down one page",
			"pgdown",
			"ctrl+f",
			"space",
		),
		helpSpec(
			ActionHelpHalfPageUp,
			"half_page_up",
			"Scroll help up half a page",
			"ctrl+u",
		),
		helpSpec(
			ActionHelpHalfPageDown,
			"half_page_down",
			"Scroll help down half a page",
			"ctrl+d",
		),
		helpSpec(
			ActionHelpScrollTop,
			"scroll_top",
			"Jump to top of help",
			"home",
			"g g",
		),
		helpSpec(
			ActionHelpScrollBottom,
			"scroll_bottom",
			"Jump to bottom of help",
			"end",
			"G",
		),
		helpFooterSpec(
			ActionHelpToggleUnbound,
			"toggle_unbound",
			"Toggle showing unbound actions",
			"unbound",
			"u",
		),
		helpFooterSpec(
			ActionHelpCycleScopeFilter,
			"cycle_scope_filter",
			"Cycle scope filter",
			"scope",
			"tab",
		),
		helpSpec(
			ActionHelpShowUnbound,
			"show_unbound",
			"Show unbound actions",
		),
		helpSpec(
			ActionHelpHideUnbound,
			"hide_unbound",
			"Hide unbound actions",
		),
		helpSpec(
			ActionHelpPrevScopeFilter,
			"prev_scope_filter",
			"Cycle scope filter backward",
		),
		helpSpec(
			ActionHelpToggleActionNames,
			"toggle_action_names",
			"Toggle displaying config action names",
		),
	}
}

func previewSpecs() []ActionSpec {
	return []ActionSpec{
		previewFooterSpec(
			ActionPreviewClose,
			"close",
			"Close preview popup",
			"close",
			"esc",
			"q",
			"alt+p",
		),
		previewFooterSpec(
			ActionPreviewScrollUp,
			"scroll_up",
			"Scroll preview up one line",
			"scroll",
			"up",
			"k",
			"ctrl+p",
		),
		previewFooterSpec(
			ActionPreviewScrollDown,
			"scroll_down",
			"Scroll preview down one line",
			"scroll",
			"down",
			"j",
			"ctrl+n",
		),
		previewSpec(
			ActionPreviewPageUp,
			"page_up",
			"Scroll preview up one page",
			"pgup",
			"ctrl+b",
		),
		previewSpec(
			ActionPreviewPageDown,
			"page_down",
			"Scroll preview down one page",
			"pgdown",
			"ctrl+f",
			"space",
		),
		previewSpec(
			ActionPreviewHalfPageUp,
			"half_page_up",
			"Scroll preview up half a page",
			"ctrl+u",
		),
		previewSpec(
			ActionPreviewHalfPageDown,
			"half_page_down",
			"Scroll preview down half a page",
			"ctrl+d",
		),
		previewSpec(
			ActionPreviewScrollTop,
			"scroll_top",
			"Jump to top of preview",
			"home",
			"g g",
		),
		previewSpec(
			ActionPreviewScrollBottom,
			"scroll_bottom",
			"Jump to bottom of preview",
			"end",
			"G",
		),
		previewFooterSpec(
			ActionPreviewAccept,
			"accept",
			"Accept previewed command and exit",
			"accept",
			"enter",
		),
		previewFooterSpec(
			ActionPreviewCopy,
			"copy",
			"Copy previewed command to clipboard",
			"copy",
			"y",
		),
		previewSpec(
			ActionPreviewAcceptInsert,
			"accept_insert",
			"Accept previewed command into shell buffer",
		),
		previewSpec(
			ActionPreviewAcceptExecute,
			"accept_execute",
			"Accept previewed command and execute immediately",
		),
		previewSpec(
			ActionPreviewCopyAndClose,
			"copy_and_close",
			"Copy previewed command and close popup",
		),
		previewSpec(
			ActionPreviewCopyAndQuit,
			"copy_and_quit",
			"Copy previewed command and exit",
		),
		previewSpec(
			ActionPreviewToggleWrap,
			"toggle_wrap",
			"Toggle line wrapping in preview",
		),
		previewSpec(
			ActionPreviewScrollLeft,
			"scroll_left",
			"Scroll preview left when wrapping is off",
		),
		previewSpec(
			ActionPreviewScrollRight,
			"scroll_right",
			"Scroll preview right when wrapping is off",
		),
		previewSpec(
			ActionPreviewHelpOpen,
			"help_open",
			"Open help overlay from preview",
		),
	}
}

func globalSpec(action Action, name string, summary string, keys ...string) ActionSpec {
	return scopedSpec(
		ScopeGlobal,
		action,
		name,
		categoryApplication,
		summary,
		"",
		keys...,
	)
}

func searchSpec(
	action Action,
	name string,
	category string,
	summary string,
	keys ...string,
) ActionSpec {
	return scopedSpec(ScopeSearch, action, name, category, summary, "", keys...)
}

func searchFooterSpec(
	action Action,
	name string,
	category string,
	summary string,
	footer string,
	keys ...string,
) ActionSpec {
	return scopedSpec(ScopeSearch, action, name, category, summary, footer, keys...)
}

func helpSpec(action Action, name string, summary string, keys ...string) ActionSpec {
	return scopedSpec(ScopeHelp, action, name, categoryOverlay, summary, "", keys...)
}

func helpFooterSpec(
	action Action,
	name string,
	summary string,
	footer string,
	keys ...string,
) ActionSpec {
	return scopedSpec(ScopeHelp, action, name, categoryOverlay, summary, footer, keys...)
}

func previewSpec(action Action, name string, summary string, keys ...string) ActionSpec {
	return scopedSpec(ScopePreview, action, name, categoryOverlay, summary, "", keys...)
}

func previewFooterSpec(
	action Action,
	name string,
	summary string,
	footer string,
	keys ...string,
) ActionSpec {
	return scopedSpec(ScopePreview, action, name, categoryOverlay, summary, footer, keys...)
}

func scopedSpec(
	scope Scope,
	action Action,
	name string,
	category string,
	summary string,
	footer string,
	keys ...string,
) ActionSpec {
	return ActionSpec{
		ID:          action,
		Scope:       scope,
		Name:        name,
		Category:    category,
		Summary:     summary,
		FooterLabel: footer,
		DefaultKeys: cloneKeys(keys),
	}
}

func cloneKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}

	return slices.Clone(keys)
}

func emptySpec() ActionSpec {
	return ActionSpec{
		ID:          ActionNone,
		Scope:       "",
		Name:        "",
		Category:    "",
		Summary:     "",
		FooterLabel: "",
		DefaultKeys: nil,
	}
}

func cloneSpec(spec ActionSpec) ActionSpec {
	return ActionSpec{
		ID:          spec.ID,
		Scope:       spec.Scope,
		Name:        spec.Name,
		Category:    spec.Category,
		Summary:     spec.Summary,
		FooterLabel: spec.FooterLabel,
		DefaultKeys: slices.Clone(spec.DefaultKeys),
	}
}

func indexByAction(specs []ActionSpec) map[Action]int {
	out := make(map[Action]int, len(specs))
	for i, spec := range specs {
		out[spec.ID] = i
	}

	return out
}

func indexByScopedName(specs []ActionSpec) map[scopedName]int {
	out := make(map[scopedName]int, len(specs))
	for i, spec := range specs {
		out[scopedName{scope: spec.Scope, name: spec.Name}] = i
	}

	return out
}
