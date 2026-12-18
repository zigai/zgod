package config

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/zigai/strata"
	"github.com/zigai/strata/codec"
	"pgregory.net/rapid"

	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/paths"
)

func setTestHomes(t *testing.T, dir string) string {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("LOCALAPPDATA", dir)

	t.Setenv("ZGOD_CONFIG", "")

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatal(err)
	}

	if err = os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}

	return configPath
}

func TestDefault(t *testing.T) {
	cfg := Default()
	if !cfg.Filters.IgnoreSpace {
		t.Error("default IgnoreSpace should be true")
	}

	if cfg.Theme.Prompt != "> " {
		t.Errorf("default prompt = %q, want '> '", cfg.Theme.Prompt)
	}

	if got := cfg.Keys.Search["mode_next"]; !slices.Equal(got, []string{"ctrl+s"}) {
		t.Errorf("default search.mode_next = %v, want [ctrl+s]", got)
	}

	if got := cfg.Keys.Search["select_1"]; !slices.Equal(got, []string{"alt+1"}) {
		t.Errorf("default search.select_1 = %v, want [alt+1]", got)
	}

	if got := cfg.Keys.Search["select_0"]; !slices.Equal(got, []string{"alt+0"}) {
		t.Errorf("default search.select_0 = %v, want [alt+0]", got)
	}

	if got := cfg.Keys.Search["help_open"]; !slices.Equal(got, []string{"f1"}) {
		t.Errorf("default search.help_open = %v, want [f1]", got)
	}

	if got := cfg.Keys.Search["sort_next"]; !slices.Equal(got, []string{"alt+t"}) {
		t.Errorf("default search.sort_next = %v, want [alt+t]", got)
	}

	wantBindings := keymap.DefaultBindings()

	for scope, bindings := range cfg.Keys.Bindings() {
		if len(bindings) == 0 {
			t.Errorf("default %s keys are empty", scope)
		}

		if !reflect.DeepEqual(bindings, wantBindings[scope]) {
			t.Errorf("default %s keys = %v, want %v", scope, bindings, wantBindings[scope])
		}
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		t.Fatalf("default keys Compile() error: %v", err)
	}

	if !km.HasKey(keymap.ActionGlobalInterrupt, "ctrl+c") {
		t.Error("default global.interrupt should include ctrl+c")
	}

	if cfg.Display.DefaultFailFilter != "include" {
		t.Errorf("default DefaultFailFilter = %q, want 'include'", cfg.Display.DefaultFailFilter)
	}

	if !cfg.Display.NerdFont {
		t.Error("default NerdFont should be true")
	}
}

func TestDefaultTemplateMatchesDefault(t *testing.T) {
	template := DefaultTemplate()
	if !strings.Contains(template, "# zgod configuration") {
		t.Fatalf("DefaultTemplate() is not commented:\n%s", template)
	}

	var decoded Config
	if err := codec.NewTOML().Decode([]byte(template), &decoded); err != nil {
		t.Fatalf("DefaultTemplate() is not valid TOML: %v\n%s", err, template)
	}

	if !reflect.DeepEqual(decoded, Default()) {
		t.Fatalf(
			"decoded template differs from Default():\ngot:  %+v\nwant: %+v",
			decoded,
			Default(),
		)
	}
}

func TestDefaultJSONSuggestKeysAreCamelCase(t *testing.T) {
	data, err := json.Marshal(Default())
	if err != nil {
		t.Fatalf("json.Marshal(Default()) error: %v", err)
	}

	var sections map[string]map[string]any
	if err := json.Unmarshal(data, &sections); err != nil {
		t.Fatalf("json.Unmarshal error: %v", err)
	}

	got := make([]string, 0, len(sections["suggest"]))
	for key := range sections["suggest"] {
		got = append(got, key)
	}

	slices.Sort(got)

	want := []string{
		"enableAutosuggest",
		"enableUpArrow",
		"excludeGlobal",
		"maxLength",
		"useRepoRoot",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("suggest JSON keys = %v, want %v", got, want)
	}
}

func TestLoadMissingFile(t *testing.T) {
	dir := t.TempDir()
	configPath := setTestHomes(t, dir)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if !cfg.Filters.IgnoreSpace {
		t.Error("missing file should return defaults")
	}

	if _, err = os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load() created missing config file at %q: %v", configPath, err)
	}
}

func TestLoadMissingExplicitFileDoesNotCreateIt(t *testing.T) {
	dir := t.TempDir()
	setTestHomes(t, dir)

	configPath := filepath.Join(dir, "custom", "nested", "zgod.toml")
	t.Setenv("ZGOD_CONFIG", configPath)

	_, err := Load()
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load() = %v, want missing explicit config error", err)
	}

	if _, err = os.Stat(filepath.Dir(configPath)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("explicit config parent should not be created: %v", err)
	}
}

func TestLoadTOML(t *testing.T) {
	dir := t.TempDir()
	configPath := setTestHomes(t, dir)

	tomlContent := `
[filters]
ignore_space = false
exit_code = [1, 2]

[theme]
prompt = "$ "

[display]
default_fail_filter = "exclude"
nerd_font = false

[suggest]
enable_autosuggest = false
`
	// #nosec G306 -- test file doesn't need restricted permissions
	if err := os.WriteFile(configPath, []byte(tomlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if cfg.Filters.IgnoreSpace {
		t.Error("IgnoreSpace should be false from config")
	}

	if len(cfg.Filters.ExitCode) != 2 {
		t.Errorf("ExitCode length = %d, want 2", len(cfg.Filters.ExitCode))
	}

	if cfg.Theme.Prompt != "$ " {
		t.Errorf("Prompt = %q, want '$ '", cfg.Theme.Prompt)
	}

	if cfg.Display.DefaultFailFilter != "exclude" {
		t.Errorf("DefaultFailFilter = %q, want 'exclude'", cfg.Display.DefaultFailFilter)
	}

	if cfg.Display.NerdFont {
		t.Error("NerdFont should be false from config")
	}

	if cfg.Suggest.EnableAutosuggest {
		t.Error("EnableAutosuggest should be false from config")
	}

	if !cfg.Suggest.EnableUpArrow {
		t.Error("EnableUpArrow should keep its default when only enable_autosuggest is set")
	}
}

func TestLoadPlatformDefaultPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZGOD_CONFIG", "")
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("APPDATA", dir)
	t.Setenv("LOCALAPPDATA", dir)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error: %v", err)
	}

	if !cfg.Filters.IgnoreSpace {
		t.Error("missing file should return defaults")
	}

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("paths.ConfigFile() error: %v", err)
	}

	if _, err = os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Load() created platform default config file at %q: %v", configPath, err)
	}
}

func TestValidateDefaultFailFilter(t *testing.T) {
	cfg := Default()
	cfg.Display.DefaultFailFilter = "bad"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want invalid default_fail_filter")
	}

	if !errors.Is(err, errInvalidDefaultFailFilter) {
		t.Fatalf("Validate() error = %v, want errInvalidDefaultFailFilter", err)
	}
}

func TestValidateRejectsRelativeDatabasePath(t *testing.T) {
	cfg := Default()
	cfg.DB.Path = "relative/history.db"

	err := cfg.Validate()
	if err == nil {
		t.Fatal("Validate() error = nil, want invalid db.path")
	}

	if !errors.Is(err, errInvalidDBPath) {
		t.Fatalf("Validate() error = %v, want errInvalidDBPath", err)
	}
}

func TestDatabasePath(t *testing.T) {
	cfg := Default()
	cfg.DB.Path = ""

	path, err := cfg.DatabasePath()
	if err != nil {
		t.Fatalf("DatabasePath() error: %v", err)
	}

	if path == "" {
		t.Error("DatabasePath() should not be empty with default config")
	}

	customPath := filepath.Join(t.TempDir(), "custom", "path.db")
	cfg.DB.Path = customPath

	path, err = cfg.DatabasePath()
	if err != nil {
		t.Fatalf("DatabasePath() error: %v", err)
	}

	if path != customPath {
		t.Errorf("DatabasePath() = %q, want %q", path, customPath)
	}
}

func TestDatabasePathRejectsRelativePath(t *testing.T) {
	cfg := Default()
	cfg.DB.Path = "relative/history.db"

	_, err := cfg.DatabasePath()
	if err == nil {
		t.Fatal("DatabasePath() error = nil, want invalid db.path")
	}

	if !errors.Is(err, errInvalidDBPath) {
		t.Fatalf("DatabasePath() error = %v, want errInvalidDBPath", err)
	}
}

//go:embed testdata/characters.txt
var configurationFixtureFS embed.FS

func configurationTextRunes(check *rapid.T) []rune {
	check.Helper()

	data, err := configurationFixtureFS.ReadFile("testdata/characters.txt")
	if err != nil {
		check.Fatal(err)
	}

	return []rune(string(data))
}

func generatedKeys(check *rapid.T) KeysConfig {
	check.Helper()

	keys := DefaultKeys()
	bindings := keys.Bindings()
	overrides := []struct {
		scope  keymap.Scope
		action string
		key    string
	}{
		{keymap.ScopeGlobal, "interrupt", "f13"},
		{keymap.ScopeGlobal, "quit", "f14"},
		{keymap.ScopeSearch, "move_up", "f15"},
		{keymap.ScopeSearch, "accept", "f16"},
		{keymap.ScopeSearch, "half_page_down", "f17"},
		{keymap.ScopeSearch, "copy_selected", "ctrl+x"},
		{keymap.ScopeHelp, "scroll_top", "f18"},
		{keymap.ScopeHelp, "close", "f19"},
		{keymap.ScopePreview, "accept", "f20"},
		{keymap.ScopePreview, "copy", "ctrl+y"},
	}

	for _, override := range overrides {
		label := string(override.scope) + "." + override.action
		scopeBindings := bindings[override.scope]

		if _, hasDefault := scopeBindings[override.action]; hasDefault {
			mode := rapid.SampledFrom([]string{"keep", "unbind", "rebind"}).Draw(check, label)
			if mode == "unbind" {
				scopeBindings[override.action] = []string{}
			}

			if mode == "rebind" {
				scopeBindings[override.action] = []string{override.key}
			}

			continue
		}

		mode := rapid.SampledFrom([]string{"omit", "empty", "bind"}).Draw(check, label)
		if mode == "empty" {
			scopeBindings[override.action] = []string{}
		}

		if mode == "bind" {
			scopeBindings[override.action] = []string{override.key}
		}
	}

	return keys
}

func configurationGenerator() *rapid.Generator[Config] {
	return rapid.Custom(func(check *rapid.T) Config {
		cfg := Default()
		text := rapid.StringOfN(rapid.RuneFrom(configurationTextRunes(check)), 0, 24, -1)
		cfg.Filters.IgnoreSpace = rapid.Bool().Draw(check, "ignore-space")
		cfg.Filters.ExitCode = rapid.SliceOfN(rapid.IntRange(0, 255), 0, 8).
			Draw(check, "exit-codes")
		cfg.Filters.CommandGlob = rapid.SliceOfN(text, 0, 4).Draw(check, "command-globs")
		literalRegex := rapid.Map(text, regexp.QuoteMeta)
		cfg.Filters.CommandRegex = rapid.SliceOfN(literalRegex, 0, 4).Draw(check, "command-regexes")
		cfg.Filters.DirectoryRegex = rapid.SliceOfN(literalRegex, 0, 4).
			Draw(check, "directory-regexes")
		cfg.Filters.DirectoryGlob = rapid.SliceOfN(rapid.StringMatching("[a-z]{0,12}"), 0, 4).
			Draw(check, "directory-globs")

		cfg.Filters.MaxCommandLength = rapid.IntRange(0, 1024).Draw(check, "max-command-length")

		themeVal := reflect.ValueOf(&cfg.Theme).Elem()
		for index := range themeVal.NumField() {
			field := themeVal.Field(index)

			label := themeVal.Type().Field(index).Name
			if field.Kind() == reflect.String {
				field.SetString(text.Draw(check, label))
			}

			if field.Kind() == reflect.Pointer {
				field.Set(reflect.ValueOf(rapid.Ptr(rapid.Bool(), true).Draw(check, label)))
			}
		}

		cfg.Keys = generatedKeys(check)

		cfg.Display.TimeFormat = rapid.SampledFrom([]string{"", "relative", "absolute"}).
			Draw(check, "time-format")
		cfg.Display.DurationFormat = rapid.SampledFrom([]string{"", "auto", "ms", "s"}).
			Draw(check, "duration-format")
		cfg.Display.DefaultScope = rapid.SampledFrom([]string{"", "normal", "cwd"}).
			Draw(check, "scope")
		cfg.Display.DefaultMode = rapid.SampledFrom([]string{"", "fuzzy", "regex", "glob"}).
			Draw(check, "mode")
		cfg.Display.DefaultFailFilter = rapid.SampledFrom([]string{"include", "exclude", "only"}).
			Draw(check, "fail-filter")
		cfg.Display.MultilinePreview = rapid.SampledFrom([]string{"", "popup", "preview_pane", "expand", "collapsed"}).
			Draw(check, "preview")
		cfg.Display.MultilineCollapse = text.Draw(check, "collapse")
		cfg.Display.StartupLimit = rapid.IntRange(0, 100_000).Draw(check, "startup-limit")
		cfg.Display.CWDBoost = rapid.IntRange(-100, 100).Draw(check, "cwd-boost")
		cfg.Display.ShowHints = rapid.Bool().Draw(check, "hints")
		cfg.Display.ShowDirectory = rapid.Bool().Draw(check, "directories")
		cfg.Display.InstantExecute = rapid.Bool().Draw(check, "instant")
		cfg.Display.HideMultiline = rapid.Bool().Draw(check, "hide-multiline")
		cfg.Display.NerdFont = rapid.Bool().Draw(check, "nerd-font")
		cfg.Suggest.EnableUpArrow = rapid.Bool().Draw(check, "up-arrow")
		cfg.Suggest.EnableAutosuggest = rapid.Bool().Draw(check, "autosuggest")
		cfg.Suggest.UseRepoRoot = rapid.Bool().Draw(check, "repo-root")

		return cfg
	})
}

func canonicalConfiguration(cfg Config) Config {
	for _, scope := range []*map[string][]string{
		&cfg.Keys.Global,
		&cfg.Keys.Search,
		&cfg.Keys.Help,
		&cfg.Keys.Preview,
	} {
		if *scope == nil {
			*scope = map[string][]string{}
		}

		for action, keys := range *scope {
			if len(keys) == 0 {
				(*scope)[action] = []string{}
			}
		}
	}

	for _, field := range []**bool{
		&cfg.Theme.MatchBold,
		&cfg.Theme.MatchUnderline,
		&cfg.Theme.SelectionBarShow,
		&cfg.Theme.SelectionFullLine,
	} {
		if *field == nil {
			enabled := true
			*field = &enabled
		}
	}

	if cfg.Filters.ExitCode == nil {
		cfg.Filters.ExitCode = []int{}
	}

	if cfg.Filters.CommandGlob == nil {
		cfg.Filters.CommandGlob = []string{}
	}

	if cfg.Filters.CommandRegex == nil {
		cfg.Filters.CommandRegex = []string{}
	}

	if cfg.Filters.DirectoryGlob == nil {
		cfg.Filters.DirectoryGlob = []string{}
	}

	if cfg.Filters.DirectoryRegex == nil {
		cfg.Filters.DirectoryRegex = []string{}
	}

	return cfg
}

func TestConfigurationSaveLoadProperty(t *testing.T) {
	path := setTestHomes(t, t.TempDir())
	rapid.Check(t, func(check *rapid.T) {
		cfg := configurationGenerator().Draw(check, "configuration")
		if err := cfg.Save(); err != nil {
			check.Fatal(err)
		}

		got, err := LoadWithOptions(LoadOptions{Path: path})
		if err != nil {
			check.Fatal(err)
		}

		want := canonicalConfiguration(cfg)

		got = canonicalConfiguration(got)
		if !reflect.DeepEqual(got, want) {
			check.Fatalf("loaded=%+v, want=%+v", got, want)
		}
	})
}

func TestEnvironmentStringPreservationProperty(t *testing.T) {
	setTestHomes(t, t.TempDir())
	rapid.Check(t, func(check *rapid.T) {
		value := rapid.StringOfN(rapid.RuneFrom(configurationTextRunes(check)), 0, 48, -1).
			Draw(check, "value")
		t.Setenv("ZGOD_THEME_PROMPT", value)

		got, err := LoadWithOptions(LoadOptions{NoConfig: true})
		if err != nil {
			check.Fatal(err)
		}

		if got.Theme.Prompt != value {
			check.Fatalf("environment decoded=%q, want=%q", got.Theme.Prompt, value)
		}
	})
}

func TestConfigurationUnknownKeysHaveNoEffectsProperty(t *testing.T) {
	dir := t.TempDir()
	defaultPath := setTestHomes(t, dir)
	rapid.Check(t, func(check *rapid.T) {
		key := "unknown_" + rapid.StringMatching("[a-z]{1,24}").Draw(check, "key")
		section := rapid.SampledFrom([]string{"db", "filters", "theme", "display", "keys"}).
			Draw(check, "section")
		value := rapid.Int().Draw(check, "value")
		path := filepath.Join(t.TempDir(), "invalid.toml")

		content := []byte("[" + section + "]\n" + key + "=" + strconv.Itoa(value) + "\n")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			check.Fatal(err)
		}

		_, err := LoadWithOptions(LoadOptions{Path: path})
		if !errors.Is(err, strata.ErrUnknownKey) {
			check.Fatalf("category=%v, want unknown key", err)
		}

		after, err := os.ReadFile(path)
		if err != nil {
			check.Fatal(err)
		}

		if !bytes.Equal(after, content) {
			check.Fatal("validation modified input file")
		}

		if _, err = os.Stat(defaultPath); !errors.Is(err, os.ErrNotExist) {
			check.Fatalf("validation created defaults: %v", err)
		}
	})
}

func TestConfigurationInputSizeProperty(t *testing.T) {
	rapid.Check(t, func(check *rapid.T) {
		size := rapid.OneOf(rapid.IntRange(0, 1<<20), rapid.IntRange((1<<20)-4096, (1<<20)+4096)).
			Draw(check, "size")
		path := filepath.Join(t.TempDir(), "config.toml")

		content := strings.Repeat(" ", size)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			check.Fatal(err)
		}

		_, err := LoadWithOptions(LoadOptions{Path: path})
		if size > 1<<20 {
			if !errors.Is(err, strata.ErrFileTooLarge) {
				check.Fatalf("oversized config category=%v", err)
			}
		} else if err != nil {
			check.Fatalf("bounded config rejected: %v", err)
		}

		after, err := os.ReadFile(path)
		if err != nil {
			check.Fatal(err)
		}

		if string(after) != content {
			check.Fatal("loading altered config")
		}
	})
}

func TestConfigurationValidationProperty(t *testing.T) {
	rapid.Check(t, func(check *rapid.T) {
		cfg := configurationGenerator().Draw(check, "valid-configuration")
		if err := cfg.Validate(); err != nil {
			check.Fatalf("valid config rejected: %v", err)
		}

		bad := cfg
		field := rapid.IntRange(0, 5).Draw(check, "invalid-field")
		invalid := "invalid-" + rapid.StringMatching("[a-z]{1,12}").Draw(check, "invalid-enum")

		var category error

		switch field {
		case 0:
			bad.Display.DefaultScope = invalid
			category = errInvalidDefaultScope
		case 1:
			bad.Display.DefaultMode = invalid
			category = errInvalidDefaultMode
		case 2:
			bad.Display.DefaultFailFilter = invalid
			category = errInvalidDefaultFailFilter
		case 3:
			bad.Display.MultilinePreview = invalid
			category = errInvalidMultilinePreview
		case 4:
			bad.Filters.MaxCommandLength = rapid.IntRange(-1000, -1).Draw(check, "negative-length")
			category = errInvalidSetting
		case 5:
			bad.Display.StartupLimit = rapid.IntRange(-1000, -1).Draw(check, "negative-startup")
			category = errInvalidSetting
		}

		if err := bad.Validate(); !errors.Is(err, category) {
			check.Fatalf("invalid field=%d category=%v, want=%v", field, err, category)
		}
	})
}

func setupTestConfig(t *testing.T, content string) string {
	t.Helper()

	configPath := setTestHomes(t, t.TempDir())
	if content == "" {
		return configPath
	}

	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", configPath, err)
	}

	return configPath
}

func TestLoadKeysConfigurations(t *testing.T) {
	tests := []struct {
		name    string
		content string
		check   func(*testing.T, *keymap.Keymap)
	}{
		{
			name:    "rebind single key",
			content: "[keys.search]\naccept = [\"ctrl+y\"]\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				if !km.HasKey(keymap.ActionSearchAccept, "ctrl+y") {
					t.Error("search.accept should be bound to ctrl+y")
				}

				if km.HasKey(keymap.ActionSearchAccept, "enter") {
					t.Error("search.accept should no longer be bound to enter")
				}
			},
		},
		{
			name: "rebind multiple keys",
			content: "[keys.search]\nmove_up = [\"up\", \"ctrl+k\"]\n" +
				"input_delete_to_end = []\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				for _, key := range []string{"up", "ctrl+k"} {
					if !km.HasKey(keymap.ActionSearchMoveUp, key) {
						t.Errorf("search.move_up should be bound to %q", key)
					}
				}

				if km.HasKey(keymap.ActionSearchMoveUp, "ctrl+p") {
					t.Error("search.move_up should no longer be bound to ctrl+p")
				}
			},
		},
		{
			name: "rebind to multi-key sequences",
			content: "[keys.search]\ncopy_selected = [\"ctrl+x ctrl+c\"]\n" +
				"[keys.help]\nscroll_top = [\"g g\"]\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				if !km.HasKey(keymap.ActionSearchCopySelected, "ctrl+x ctrl+c") {
					t.Error("search.copy_selected should be bound to ctrl+x ctrl+c")
				}

				if !km.HasKey(keymap.ActionHelpScrollTop, "g g") {
					t.Error("help.scroll_top should be bound to g g")
				}

				if km.HasKey(keymap.ActionHelpScrollTop, "home") {
					t.Error("help.scroll_top should no longer be bound to home")
				}
			},
		},
		{
			name: "unbind defaults and trim alternatives",
			content: "[keys.global]\ninterrupt = []\n\n" +
				"[keys.search]\ndelete_char_or_cancel = []\nmove_down = [\"down\"]\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				if km.HasBindings(keymap.ActionGlobalInterrupt) {
					t.Error("global.interrupt should be unbound")
				}

				if km.HasBindings(keymap.ActionSearchDeleteCharOrCancel) {
					t.Error("search.delete_char_or_cancel should be unbound")
				}

				if !km.HasKey(keymap.ActionSearchMoveDown, "down") {
					t.Error("search.move_down should remain bound to down")
				}

				for _, key := range []string{"ctrl+n", "ctrl+r"} {
					if km.HasKey(keymap.ActionSearchMoveDown, key) {
						t.Errorf("search.move_down should no longer be bound to %q", key)
					}
				}
			},
		},
		{
			name: "rebind previously forbidden ctrl+d",
			content: "[keys.search]\ndelete_char_or_cancel = []\n" +
				"half_page_down = [\"ctrl+d\"]\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				if km.HasBindings(keymap.ActionSearchDeleteCharOrCancel) {
					t.Error("search.delete_char_or_cancel should be unbound")
				}

				if !km.HasKey(keymap.ActionSearchHalfPageDown, "ctrl+d") {
					t.Error("search.half_page_down should be bound to ctrl+d")
				}
			},
		},
		{
			name: "bind unmodified printable keys",
			content: "[keys.search]\nhelp_open = [\"?\"]\n" +
				"[keys.help]\nclose = [\"q\", \"esc\"]\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				if !km.HasKey(keymap.ActionSearchHelpOpen, "?") {
					t.Error("search.help_open should be bound to ?")
				}

				for _, key := range []string{"q", "esc"} {
					if !km.HasKey(keymap.ActionHelpClose, key) {
						t.Errorf("help.close should be bound to %q", key)
					}
				}

				if km.HasKey(keymap.ActionHelpClose, "f1") {
					t.Error("help.close should no longer be bound to f1")
				}
			},
		},
		{
			name: "allow identical keys across scopes",
			content: "[keys.search]\ncancel = [\"esc\"]\n\n" +
				"[keys.help]\nclose = [\"esc\"]\n\n" +
				"[keys.preview]\nclose = [\"esc\"]\n",
			check: func(t *testing.T, km *keymap.Keymap) {
				t.Helper()

				for _, action := range []keymap.Action{
					keymap.ActionSearchCancel,
					keymap.ActionHelpClose,
					keymap.ActionPreviewClose,
				} {
					if !km.HasKey(action, "esc") {
						t.Errorf("action %v should be bound to esc", action)
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := setupTestConfig(t, tt.content)

			cfg, err := LoadWithOptions(LoadOptions{Path: configPath})
			if err != nil {
				t.Fatalf("LoadWithOptions() error: %v", err)
			}

			km, err := cfg.Keys.Compile()
			if err != nil {
				t.Fatalf("Keys.Compile() error: %v", err)
			}

			tt.check(t, km)
		})
	}
}

func TestLoadKeysSparseOverridePreservesDefaults(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		overrides []string
	}{
		{
			name:    "user config file",
			content: "[keys.search]\nmove_up = [\"up\", \"ctrl+y\"]\n",
		},
		{
			name:      "set override",
			overrides: []string{`keys.search.move_up = ["up", "ctrl+y"]`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTestConfig(t, tt.content)

			cfg, err := LoadWithOptions(LoadOptions{Overrides: tt.overrides})
			if err != nil {
				t.Fatalf("LoadWithOptions() error: %v", err)
			}

			want := Default()
			want.Keys.Search["move_up"] = []string{"up", "ctrl+y"}

			if !reflect.DeepEqual(cfg.Keys, want.Keys) {
				t.Fatalf("Keys = %+v, want %+v", cfg.Keys, want.Keys)
			}
		})
	}
}

func TestLoadKeysConflictAttributesUserOrigin(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantKey string
	}{
		{
			name:    "later action conflicts with default",
			content: "[keys.search]\nhalf_page_down = [\"ctrl+p\"]\n",
			wantKey: "keys.search.half_page_down",
		},
		{
			name:    "earlier action flips attribution",
			content: "[keys.search]\nmove_up = [\"ctrl+n\"]\n",
			wantKey: "keys.search.move_up",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configPath := setupTestConfig(t, tt.content)

			_, err := LoadWithOptions(LoadOptions{})
			if err == nil {
				t.Fatal("LoadWithOptions() error = nil, want keymap conflict")
			}

			if strings.Contains(err.Error(), "set by struct defaults") {
				t.Fatalf("conflict blamed defaults: %v", err)
			}

			var configErr *strata.ConfigError
			if !errors.As(err, &configErr) {
				t.Fatalf("error = %T (%v), want *strata.ConfigError", err, err)
			}

			if configErr.Key != tt.wantKey {
				t.Errorf("ConfigError.Key = %q, want %q", configErr.Key, tt.wantKey)
			}

			if configErr.Origin.Source != strata.SourceUser {
				t.Errorf("Origin.Source = %q, want %q", configErr.Origin.Source, strata.SourceUser)
			}

			if configErr.Origin.Path != configPath {
				t.Errorf("Origin.Path = %q, want %q", configErr.Origin.Path, configPath)
			}

			if configErr.Origin.Line != 2 {
				t.Errorf("Origin.Line = %d, want 2", configErr.Origin.Line)
			}

			if !strings.Contains(err.Error(), tt.wantKey) {
				t.Errorf("error = %q, want key %q", err.Error(), tt.wantKey)
			}

			if !strings.Contains(err.Error(), configPath+":2") {
				t.Errorf("error = %q, want file and line %q", err.Error(), configPath+":2")
			}
		})
	}
}

func TestLoadKeysRejectsUnknownScopeAndAction(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		overrides []string
		wantErr   error
	}{
		{
			name:    "toml unknown scope",
			content: "[keys.bogus]\nquit = [\"f2\"]\n",
			wantErr: strata.ErrUnknownKey,
		},
		{
			name:    "toml unknown action",
			content: "[keys.search]\nbogus = [\"f2\"]\n",
			wantErr: keymap.ErrUnknownAction,
		},
		{
			name:      "override unknown scope",
			overrides: []string{`keys.bogus.quit = ["f2"]`},
			wantErr:   errInvalidSetting,
		},
		{
			name:      "override unknown action",
			overrides: []string{`keys.search.bogus = ["f2"]`},
			wantErr:   errInvalidSetting,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupTestConfig(t, tt.content)

			_, err := LoadWithOptions(LoadOptions{Overrides: tt.overrides})
			if err == nil {
				t.Fatal("LoadWithOptions() error = nil, want unknown scope or action")
			}

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}

			if !strings.Contains(err.Error(), "bogus") {
				t.Fatalf("error = %q, want it to name bogus", err.Error())
			}
		})
	}
}

func TestREADMESampleMatchesDefault(t *testing.T) {
	readmePath := filepath.Join("..", "..", "README.md")

	data, err := os.ReadFile(readmePath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", readmePath, err)
	}

	const startFence = "```toml\n"

	_, afterFence, ok := strings.Cut(string(data), startFence)
	if !ok {
		t.Fatal("README.md has no toml sample block")
	}

	snippet, _, ok := strings.Cut(afterFence, "\n```")
	if !ok {
		t.Fatal("README.md toml sample block is unterminated")
	}

	got, _, err := strata.LoadWithMetadata[Config](
		strata.WithoutFileDiscovery(),
		strata.WithPath("-"),
		strata.WithFormats("toml"),
		strata.WithStdin(strings.NewReader(snippet)),
		strata.WithStrict(),
	)
	if err != nil {
		t.Fatalf("loading README TOML sample error: %v", err)
	}

	want := canonicalConfiguration(Default())
	got = canonicalConfiguration(got)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("README sample differs from Default():\ngot:  %+v\nwant: %+v", got, want)
	}
}
