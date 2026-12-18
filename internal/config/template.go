package config

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

func DefaultTemplate() string {
	cfg := Default()

	var out strings.Builder

	out.WriteString("# zgod configuration\n")
	out.WriteString(
		"# Omitted settings use these defaults. Uncomment or adjust values as needed.\n",
	)
	out.WriteString("# Run `zgod config keys` to inspect every keybinding action.\n\n")

	writeDBTemplate(&out, cfg)
	writeFiltersTemplate(&out, cfg)
	writeThemeTemplate(&out, cfg)
	writeDisplayTemplate(&out, cfg)
	writeKeysTemplate(&out, cfg)
	writeSuggestTemplate(&out, cfg)

	return out.String()
}

func writeDBTemplate(out *strings.Builder, cfg Config) {
	out.WriteString("[db]\n")
	out.WriteString("# History database path; must be absolute or start with ~/\n")
	fmt.Fprintf(out, "path = %s\n\n", strconv.Quote(cfg.DB.Path))
}

func writeFiltersTemplate(out *strings.Builder, cfg Config) {
	out.WriteString("[filters]\n")
	fmt.Fprintf(
		out,
		"ignore_space = %t  # skip commands starting with a space\n",
		cfg.Filters.IgnoreSpace,
	)
	writeIntSliceLine(out, "exit_code", cfg.Filters.ExitCode, "exit codes to skip")
	writeStringSliceLine(
		out,
		"command_glob",
		cfg.Filters.CommandGlob,
		"command glob patterns to skip",
	)
	writeStringSliceLine(
		out,
		"command_regex",
		cfg.Filters.CommandRegex,
		"command regex patterns to skip",
	)
	writeStringSliceLine(
		out,
		"directory_glob",
		cfg.Filters.DirectoryGlob,
		"directory glob patterns to skip",
	)
	writeStringSliceLine(
		out,
		"directory_regex",
		cfg.Filters.DirectoryRegex,
		"directory regex patterns to skip",
	)
	fmt.Fprintf(
		out,
		"max_command_length = %d  # skip longer commands (0 = disabled)\n\n",
		cfg.Filters.MaxCommandLength,
	)
}

func writeThemeTemplate(out *strings.Builder, cfg Config) {
	out.WriteString("[theme]\n")
	fmt.Fprintf(out, "prompt = %s\n", strconv.Quote(cfg.Theme.Prompt))
	fmt.Fprintf(out, "prompt_color = %s\n", strconv.Quote(cfg.Theme.PromptColor))
	fmt.Fprintf(out, "match_color = %s\n", strconv.Quote(cfg.Theme.MatchColor))
	fmt.Fprintf(
		out,
		"match_bold = %t\n",
		BoolDefault(cfg.Theme.MatchBold, false),
	)
	fmt.Fprintf(
		out,
		"match_underline = %t\n",
		BoolDefault(cfg.Theme.MatchUnderline, false),
	)
	fmt.Fprintf(out, "match_bg = %s\n", strconv.Quote(cfg.Theme.MatchBg))
	fmt.Fprintf(out, "selected_bg = %s\n", strconv.Quote(cfg.Theme.SelectedBg))
	fmt.Fprintf(out, "selected_fg = %s\n", strconv.Quote(cfg.Theme.SelectedFg))
	fmt.Fprintf(
		out,
		"selection_bar_show = %t\n",
		BoolDefault(cfg.Theme.SelectionBarShow, false),
	)
	fmt.Fprintf(
		out,
		"selection_bar_char = %s\n",
		strconv.Quote(cfg.Theme.SelectionBarChar),
	)
	fmt.Fprintf(
		out,
		"selection_bar_color = %s\n",
		strconv.Quote(cfg.Theme.SelectionBarColor),
	)
	fmt.Fprintf(
		out,
		"selection_full_line = %t\n",
		BoolDefault(cfg.Theme.SelectionFullLine, false),
	)
	fmt.Fprintf(out, "mode_color = %s\n", strconv.Quote(cfg.Theme.ModeColor))
	fmt.Fprintf(out, "border_color = %s\n\n", strconv.Quote(cfg.Theme.BorderColor))
}

func writeDisplayTemplate(out *strings.Builder, cfg Config) {
	out.WriteString("[display]\n")
	fmt.Fprintf(
		out,
		"time_format = %s  # relative | absolute\n",
		strconv.Quote(cfg.Display.TimeFormat),
	)
	fmt.Fprintf(
		out,
		"duration_format = %s  # auto | ms | s\n",
		strconv.Quote(cfg.Display.DurationFormat),
	)
	fmt.Fprintf(out, "show_hints = %t  # show footer hints\n", cfg.Display.ShowHints)
	fmt.Fprintf(
		out,
		"show_directory = %t  # show directory column in search results\n",
		cfg.Display.ShowDirectory,
	)
	fmt.Fprintf(
		out,
		"instant_execute = %t  # execute accepted command immediately\n",
		cfg.Display.InstantExecute,
	)
	fmt.Fprintf(out, "enable_fuzzy = %t  # enable fuzzy match mode\n", cfg.Display.EnableFuzzy)
	fmt.Fprintf(out, "enable_regex = %t  # enable regex match mode\n", cfg.Display.EnableRegex)
	fmt.Fprintf(out, "enable_glob = %t  # enable glob match mode\n", cfg.Display.EnableGlob)
	fmt.Fprintf(
		out,
		"cwd_boost = %d  # ranking boost for commands from current directory\n",
		cfg.Display.CWDBoost,
	)
	fmt.Fprintf(
		out,
		"default_scope = %s  # normal | cwd\n",
		strconv.Quote(cfg.Display.DefaultScope),
	)
	fmt.Fprintf(
		out,
		"default_mode = %s  # fuzzy | regex | glob\n",
		strconv.Quote(cfg.Display.DefaultMode),
	)
	fmt.Fprintf(
		out,
		"default_fail_filter = %s  # include | exclude | only\n",
		strconv.Quote(cfg.Display.DefaultFailFilter),
	)
	fmt.Fprintf(
		out,
		"startup_limit = %d  # max history entries loaded at startup\n",
		cfg.Display.StartupLimit,
	)
	fmt.Fprintf(
		out,
		"hide_multiline = %t  # hide multiline commands from results\n",
		cfg.Display.HideMultiline,
	)
	fmt.Fprintf(
		out,
		"multiline_preview = %s  # popup | preview_pane | expand | collapsed\n",
		strconv.Quote(cfg.Display.MultilinePreview),
	)
	fmt.Fprintf(
		out,
		"multiline_collapse = %s  # symbol replacing newlines in collapsed view\n",
		strconv.Quote(cfg.Display.MultilineCollapse),
	)
	fmt.Fprintf(
		out,
		"nerd_font = %t  # use nerd font icons by default\n\n",
		cfg.Display.NerdFont,
	)
}

func writeKeysTemplate(out *strings.Builder, cfg Config) {
	out.WriteString("# Arrays list alternative bindings; [] unbinds an action.\n")
	out.WriteString("# Run `zgod config keys --format toml` for every available action.\n\n")

	scopes := []struct {
		name     string
		bindings map[string][]string
	}{
		{name: "global", bindings: cfg.Keys.Global},
		{name: "search", bindings: cfg.Keys.Search},
		{name: "help", bindings: cfg.Keys.Help},
		{name: "preview", bindings: cfg.Keys.Preview},
	}
	for _, scope := range scopes {
		fmt.Fprintf(out, "[keys.%s]\n", scope.name)

		for _, action := range slices.Sorted(maps.Keys(scope.bindings)) {
			writeStringSliceLine(out, action, scope.bindings[action], "")
		}

		out.WriteByte('\n')
	}
}

func writeSuggestTemplate(out *strings.Builder, cfg Config) {
	out.WriteString("[suggest]\n")
	fmt.Fprintf(out, "enable_up_arrow = %t\n", cfg.Suggest.EnableUpArrow)
	fmt.Fprintf(out, "enable_autosuggest = %t\n", cfg.Suggest.EnableAutosuggest)
	fmt.Fprintf(
		out,
		"use_repo_root = %t  # prioritize history from the current git repository\n",
		cfg.Suggest.UseRepoRoot,
	)
	fmt.Fprintf(out, "max_length = %d\n", cfg.Suggest.MaxLength)
	writeStringSliceLine(out, "exclude_global", cfg.Suggest.ExcludeGlobal, "")
}

func writeIntSliceLine(out *strings.Builder, key string, values []int, comment string) {
	out.WriteString(key)
	out.WriteString(" = [")

	for index, value := range values {
		if index > 0 {
			out.WriteString(", ")
		}

		fmt.Fprintf(out, "%d", value)
	}

	out.WriteString("]")
	writeTemplateComment(out, comment)
}

func writeStringSliceLine(
	out *strings.Builder,
	key string,
	values []string,
	comment string,
) {
	out.WriteString(key)
	out.WriteString(" = [")

	for index, value := range values {
		if index > 0 {
			out.WriteString(", ")
		}

		out.WriteString(strconv.Quote(value))
	}

	out.WriteString("]")
	writeTemplateComment(out, comment)
}

func writeTemplateComment(out *strings.Builder, comment string) {
	if comment != "" {
		out.WriteString("  # ")
		out.WriteString(comment)
	}

	out.WriteByte('\n')
}
