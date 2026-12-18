package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"pgregory.net/rapid"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/paths"
)

func TestConfigShowRejectsInvalidConfig(t *testing.T) {
	setCLITestHomes(t)

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("ConfigFile() error: %v", err)
	}

	if err = os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}

	const brokenConfig = "not = [valid\n"
	if err = os.WriteFile(configPath, []byte(brokenConfig), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	cmd := &cobra.Command{}

	var stdout bytes.Buffer
	cmd.SetOut(&stdout)

	if err = runConfigShow(cmd, nil); err == nil {
		t.Fatal("config show error = nil, want invalid config error")
	}

	if stdout.String() != "" {
		t.Fatalf("config show output = %q, want empty output", stdout.String())
	}
}

func TestConfigShowRawPrintsInvalidConfig(t *testing.T) {
	setCLITestHomes(t)

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("ConfigFile() error: %v", err)
	}

	if err = os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}

	const brokenConfig = "not = [valid\n"
	if err = os.WriteFile(configPath, []byte(brokenConfig), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	cmd := &cobra.Command{}
	cmd.Flags().Bool("raw", false, "")

	if err = cmd.Flags().Set("raw", "true"); err != nil {
		t.Fatalf("setting raw flag: %v", err)
	}

	var stdout bytes.Buffer
	cmd.SetOut(&stdout)

	if err = runConfigShow(cmd, nil); err != nil {
		t.Fatalf("config show --raw error: %v", err)
	}

	if stdout.String() != brokenConfig {
		t.Fatalf("config show --raw output = %q, want %q", stdout.String(), brokenConfig)
	}
}

func TestConfigEditAllowsInvalidConfigAndParsesEditorArgs(t *testing.T) {
	setCLITestHomes(t)

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("ConfigFile() error: %v", err)
	}

	if err = os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}

	if err = os.WriteFile(configPath, []byte("not = [valid\n"), 0o600); err != nil {
		t.Fatalf("WriteFile() error: %v", err)
	}

	t.Setenv("EDITOR", "code -w")
	t.Setenv("VISUAL", "")

	var (
		gotName       string
		gotArgs       []string
		gotTempData   []byte
		gotTempStat   os.FileInfo
		gotEditedPath string
	)

	oldRunner := runEditorProcess
	runEditorProcess = func(name string, args []string) error {
		gotName = name

		gotArgs = append([]string(nil), args...)
		gotEditedPath = args[len(args)-1]

		var readErr error

		gotTempData, readErr = os.ReadFile(gotEditedPath)
		if readErr != nil {
			return readErr
		}

		gotTempStat, readErr = os.Stat(gotEditedPath)

		return readErr
	}

	t.Cleanup(func() {
		runEditorProcess = oldRunner
	})

	cmd := &cobra.Command{}

	var diagnostics bytes.Buffer
	cmd.SetErr(&diagnostics)

	if err = runConfigEdit(cmd, nil); err != nil {
		t.Fatalf("config edit error: %v", err)
	}

	if gotName != "code" {
		t.Fatalf("editor name = %q, want %q", gotName, "code")
	}

	if len(gotArgs) != 2 || gotArgs[0] != "-w" {
		t.Fatalf("editor args = %q, want -w and temp path", gotArgs)
	}

	if gotEditedPath == configPath || filepath.Dir(gotEditedPath) != filepath.Dir(configPath) {
		t.Fatalf("edited path = %q, want temp path beside %q", gotEditedPath, configPath)
	}

	if string(gotTempData) != "not = [valid\n" {
		t.Fatalf("seeded temp data = %q, want existing config", gotTempData)
	}

	if runtime.GOOS != "windows" && gotTempStat.Mode().Perm() != 0o600 {
		t.Fatalf("temp mode = %o, want 600", gotTempStat.Mode().Perm())
	}

	if _, err = os.Stat(gotEditedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file still exists after edit: %v", err)
	}

	if diagnostics.Len() == 0 || !strings.Contains(diagnostics.String(), "No changes saved.") {
		t.Fatalf("diagnostics = %q, want no-changes notice", diagnostics.String())
	}
}

func TestSplitCommandLine(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{
			name:  "single executable",
			input: "vim",
			want:  []string{"vim"},
		},
		{
			name:  "editor flags",
			input: "code -w",
			want:  []string{"code", "-w"},
		},
		{
			name:  "quoted executable path",
			input: "\"C:/Program Files/VS Code/Code.exe\" -w",
			want:  []string{"C:/Program Files/VS Code/Code.exe", "-w"},
		},
		{
			name:    "unterminated quote",
			input:   "\"code -w",
			wantErr: true,
		},
		{
			name:  "preserves empty quoted argument",
			input: `code --profile ""`,
			want:  []string{"code", "--profile", ""},
		},
		{
			name:    "rejects empty quoted executable",
			input:   `"" code`,
			wantErr: true,
		},
		{
			name:    "rejects lone empty quotes",
			input:   `""`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := splitCommandLine(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("splitCommandLine(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}

			if tt.wantErr {
				return
			}

			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("splitCommandLine(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestEditorArgumentProcess(t *testing.T) {
	capture := os.Getenv("ZGOD_TEST_EDITOR_CAPTURE")
	if capture == "" {
		return
	}

	var arguments []string

	for index, argument := range os.Args {
		if argument == "--" {
			arguments = os.Args[index+1:]
			break
		}
	}

	data, err := json.Marshal(arguments)
	if err != nil {
		os.Exit(90)
	}

	if err = os.WriteFile(capture, data, 0o600); err != nil {
		os.Exit(91)
	}

	os.Exit(0)
}

func TestEditorArgumentRoundTripProperty(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	rapid.Check(t, func(check *rapid.T) {
		dir := t.TempDir()
		capture := filepath.Join(dir, "arguments.json")
		t.Setenv("ZGOD_TEST_EDITOR_CAPTURE", capture)
		t.Setenv("GORACE", "atexit_sleep_ms=0")

		text := rapid.StringOfN(rapid.RuneFrom(historyTextRunes(check)), 0, 32, -1)
		arguments := rapid.SliceOfN(text, 0, 8).Draw(check, "arguments")
		arguments = append(arguments, "")
		path := filepath.Join(dir, "config-"+text.Draw(check, "config"))

		words := append([]string{binary, "-test.run=TestEditorArgumentProcess", "--"}, arguments...)

		escaping := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
		for index := range words {
			words[index] = `"` + escaping.Replace(words[index]) + `"`
		}

		if err := runEditor(strings.Join(words, " "), path); err != nil {
			check.Fatal(err)
		}

		data, err := os.ReadFile(capture)
		if err != nil {
			check.Fatal(err)
		}

		var got []string
		if err = json.Unmarshal(data, &got); err != nil {
			check.Fatal(err)
		}

		want := append(append([]string(nil), arguments...), path)
		if !reflect.DeepEqual(got, want) {
			check.Fatalf("editor arguments = %#v, want %#v", got, want)
		}
	})
}

func TestConfigEditPreservesEmptyQuotedEditorArgument(t *testing.T) {
	setCLITestHomes(t)

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("ConfigFile() error: %v", err)
	}

	if err = os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}

	t.Setenv("EDITOR", `code --profile ""`)
	t.Setenv("VISUAL", "")

	var (
		gotName string
		gotArgs []string
	)

	oldRunner := runEditorProcess
	runEditorProcess = func(name string, args []string) error {
		gotName = name

		gotArgs = append([]string(nil), args...)

		return nil
	}

	t.Cleanup(func() {
		runEditorProcess = oldRunner
	})

	cmd := &cobra.Command{}
	cmd.SetErr(&bytes.Buffer{})

	if err = runConfigEdit(cmd, nil); err != nil {
		t.Fatalf("config edit error: %v", err)
	}

	if gotName != "code" {
		t.Fatalf("editor name = %q, want %q", gotName, "code")
	}

	if len(gotArgs) != 3 || gotArgs[0] != "--profile" || gotArgs[1] != "" {
		t.Fatalf("editor args = %q, want --profile and empty argument", gotArgs)
	}

	if gotArgs[2] == configPath || filepath.Dir(gotArgs[2]) != filepath.Dir(configPath) {
		t.Fatalf("editor path = %q, want temp path beside %q", gotArgs[2], configPath)
	}
}

func TestCLITestHomesIsolatesFromInheritedOverride(t *testing.T) {
	t.Setenv("ZGOD_CONFIG", "/sentinel/inherited/override/config.toml")
	baseDir := setCLITestHomes(t)

	configPath, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("paths.ConfigFile() error: %v", err)
	}

	rel, err := filepath.Rel(baseDir, configPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("paths.ConfigFile() = %q, want path within %q", configPath, baseDir)
	}
}

func setCLITestHomes(t *testing.T) string {
	t.Helper()

	baseDir := t.TempDir()

	t.Setenv("HOME", baseDir)
	t.Setenv("USERPROFILE", baseDir)

	configDir := filepath.Join(baseDir, "config")
	dataDir := filepath.Join(baseDir, "data")

	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", configDir)
		t.Setenv("LOCALAPPDATA", dataDir)
	} else {
		t.Setenv("XDG_CONFIG_HOME", configDir)
		t.Setenv("XDG_DATA_HOME", dataDir)
	}

	t.Setenv("ZGOD_CONFIG", "")

	resolved, err := paths.ConfigFile()
	if err != nil {
		t.Fatalf("resolving isolated ConfigFile: %v", err)
	}

	rel, err := filepath.Rel(baseDir, resolved)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("ConfigFile %q is not within isolated test root %q", resolved, baseDir)
	}

	return baseDir
}

func executeConfigCLI(t *testing.T, args []string) string {
	t.Helper()

	output, diagnostics := executeConfigCLIStreams(t, args)
	if diagnostics != "" {
		t.Fatalf("%v stderr=%q", args, diagnostics)
	}

	return output
}

func executeConfigCLIStreams(t *testing.T, args []string) (string, string) {
	t.Helper()

	var out, diagnostics bytes.Buffer
	if code := execute(args, strings.NewReader(""), &out, &diagnostics); code != 0 {
		t.Fatalf("%v exit=%d: %s", args, code, diagnostics.String())
	}

	return out.String(), diagnostics.String()
}

func searchTableRowFor(t *testing.T, output string, action string) string {
	t.Helper()

	for line := range strings.SplitSeq(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "search" && fields[1] == action {
			return line
		}
	}

	t.Fatalf("row search.%s not found in output:\n%s", action, output)

	return ""
}

func TestConfigKeysDefaultTable(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	output := executeConfigCLI(t, []string{"config", "keys", "--no-truncate"})
	lines := strings.Split(output, "\n")
	header := strings.Fields(lines[0])

	wantHeader := []string{"SCOPE", "ACTION", "KEYS", "DEFAULT", "DESCRIPTION"}
	if !reflect.DeepEqual(header, wantHeader) {
		t.Fatalf("header = %q, want %q", header, wantHeader)
	}

	if strings.Trim(lines[1], "─") != "" || strings.ContainsAny(output, "│┼") {
		t.Fatalf("output lacks borderless thin-rule table:\n%s", output)
	}

	moveRow := searchTableRowFor(t, output, "move_up")
	if !strings.Contains(moveRow, "up, ctrl+p") ||
		!strings.Contains(moveRow, "Move selection up one result") {
		t.Fatalf("move_up row = %q", moveRow)
	}

	halfRow := searchTableRowFor(t, output, "half_page_down")
	if strings.Count(halfRow, "(unbound)") != 2 {
		t.Fatalf("half_page_down row = %q, want effective and default unbound", halfRow)
	}
}

func TestConfigKeysScopeFilter(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	output := executeConfigCLI(t, []string{"config", "keys", "-s", "help"})

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 3 {
		t.Fatalf("scope-filtered output too short: %q", output)
	}

	for _, line := range lines[2:] {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}

		if fields[0] != "help" {
			t.Fatalf("scope-filtered row = %q, want help scope", line)
		}

		if fields[1] == "move_up" {
			t.Fatalf("scope-filtered output leaked search action: %q", line)
		}
	}

	if !strings.Contains(output, "half_page_down") {
		t.Fatalf("help scope output missing half_page_down:\n%s", output)
	}
}

func TestConfigKeysBoundAndUnboundFilters(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	unbound := executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--unbound"})
	if !strings.Contains(unbound, "half_page_down") {
		t.Fatalf("default unbound output missing half_page_down:\n%s", unbound)
	}

	bound := executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--bound"})
	if strings.Contains(bound, "half_page_down") {
		t.Fatalf("default bound output contains half_page_down:\n%s", bound)
	}

	if !strings.Contains(bound, "move_up") {
		t.Fatalf("default bound output missing move_up:\n%s", bound)
	}

	initOut, initErr := executeConfigCLIStreams(t, []string{"config", "init"})
	if initOut != "" || !strings.Contains(initErr, "Created configuration file at ") {
		t.Fatalf("config init stdout=%q stderr=%q", initOut, initErr)
	}

	setOut, setErr := executeConfigCLIStreams(
		t,
		[]string{"config", "set", `keys.search.half_page_down=["ctrl+y"]`},
	)
	if setOut != "" || !strings.Contains(setErr, ": set keys.search.half_page_down") {
		t.Fatalf("config set stdout=%q stderr=%q", setOut, setErr)
	}

	unboundAfterSet := executeConfigCLI(
		t,
		[]string{"config", "keys", "--scope", "search", "--unbound"},
	)
	if strings.Contains(unboundAfterSet, "half_page_down") {
		t.Fatalf("unbound output after set contains half_page_down:\n%s", unboundAfterSet)
	}

	boundAfterSet := executeConfigCLI(
		t,
		[]string{"config", "keys", "--scope", "search", "--bound", "--no-truncate"},
	)

	halfRow := searchTableRowFor(t, boundAfterSet, "half_page_down")
	if !strings.Contains(halfRow, "ctrl+y") ||
		!strings.Contains(halfRow, "Move selection down half a page") {
		t.Fatalf("bound half_page_down row = %q", halfRow)
	}
}

func TestConfigKeysJSON(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	output := executeConfigCLI(t, []string{"config", "keys", "--format", "json"})
	for _, field := range []string{
		`"scope":`,
		`"action":`,
		`"fullName":`,
		`"category":`,
		`"keys":`,
		`"defaultKeys":`,
		`"bound":`,
		`"description":`,
	} {
		if !strings.Contains(output, field) {
			t.Fatalf("JSON output missing %s:\n%s", field, output)
		}
	}

	if strings.Contains(output, `"keys": null`) ||
		strings.Contains(output, `"defaultKeys": null`) {
		t.Fatalf("JSON output contains null key lists:\n%s", output)
	}

	if !strings.Contains(output, `"keys": []`) {
		t.Fatalf("JSON output missing empty keys array:\n%s", output)
	}

	var entries []configKeyEntry
	if err := json.Unmarshal([]byte(output), &entries); err != nil {
		t.Fatalf("unmarshaling JSON output: %v", err)
	}

	byName := make(map[string]configKeyEntry, len(entries))
	for _, entry := range entries {
		byName[entry.FullName] = entry
	}

	half, ok := byName["search.half_page_down"]
	if !ok {
		t.Fatal("JSON output missing search.half_page_down")
	}

	if half.Bound || half.Keys == nil || len(half.Keys) != 0 ||
		half.DefaultKeys == nil || len(half.DefaultKeys) != 0 ||
		half.Scope != "search" || half.Action != "half_page_down" ||
		half.Category == "" || half.Description == "" {
		t.Fatalf("half_page_down entry = %+v", half)
	}

	move, ok := byName["search.move_up"]
	if !ok {
		t.Fatal("JSON output missing search.move_up")
	}

	if !move.Bound || !reflect.DeepEqual(move.Keys, []string{"up", "ctrl+p"}) ||
		!reflect.DeepEqual(move.DefaultKeys, []string{"up", "ctrl+p"}) {
		t.Fatalf("move_up entry = %+v", move)
	}
}

func TestConfigKeysTOMLIsValidConfig(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	output := executeConfigCLI(t, []string{"config", "keys", "--format", "toml"})
	if !strings.Contains(output, "[keys.search]") {
		t.Fatalf("TOML output missing [keys.search]:\n%s", output)
	}

	if !strings.Contains(output, `move_up = ["up", "ctrl+p"] # Move selection up one result`) {
		t.Fatalf("TOML output missing bound move_up:\n%s", output)
	}

	if !strings.Contains(output, "# half_page_down = []") {
		t.Fatalf("TOML output missing commented unbound half_page_down:\n%s", output)
	}

	path := filepath.Join(t.TempDir(), "keys.toml")
	if err := os.WriteFile(path, []byte(output), 0o600); err != nil {
		t.Fatalf("writing generated TOML: %v", err)
	}

	cfg, err := config.LoadWithOptions(config.LoadOptions{
		Path:          path,
		NoConfig:      false,
		NoLocalConfig: false,
		Overrides:     nil,
	})
	if err != nil {
		t.Fatalf("loading generated TOML: %v\n%s", err, output)
	}

	if !reflect.DeepEqual(cfg.Keys.Search["move_up"], []string{"up", "ctrl+p"}) {
		t.Fatalf("loaded move_up keys = %q", cfg.Keys.Search["move_up"])
	}

	if _, exists := cfg.Keys.Search["half_page_down"]; exists {
		t.Fatal("loaded config unexpectedly contains unbound half_page_down")
	}
}

func TestConfigKeysRejectsInvalidUsage(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	tests := []struct {
		name      string
		args      []string
		wantError string
	}{
		{
			name:      "invalid scope",
			args:      []string{"config", "keys", "--scope", "bogus"},
			wantError: "global, search, help, preview",
		},
		{
			name:      "bound and unbound",
			args:      []string{"config", "keys", "--bound", "--unbound"},
			wantError: "--bound and --unbound",
		},
		{
			name:      "invalid format",
			args:      []string{"config", "keys", "--format", "yaml"},
			wantError: "table, json, toml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer

			code := execute(tt.args, strings.NewReader(""), &out, &diagnostics)
			if code != 2 {
				t.Fatalf("%v exit=%d, want 2 (stderr=%q)", tt.args, code, diagnostics.String())
			}

			if out.Len() != 0 || !strings.Contains(diagnostics.String(), "Usage:") ||
				!strings.Contains(diagnostics.String(), "--help") ||
				!strings.Contains(diagnostics.String(), tt.wantError) {
				t.Fatalf(
					"%v stdout=%q stderr=%q",
					tt.args,
					out.String(),
					diagnostics.String(),
				)
			}
		})
	}
}

func TestConfigKeysSetUnsetRoundTrip(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	initOutput, initDiagnostics := executeConfigCLIStreams(t, []string{"config", "init"})
	if initOutput != "" ||
		!strings.Contains(initDiagnostics, "Created configuration file at ") {
		t.Fatalf("config init stdout=%q stderr=%q", initOutput, initDiagnostics)
	}

	if !strings.Contains(
		executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--unbound"}),
		"half_page_down",
	) {
		t.Fatal("initial unbound output missing half_page_down")
	}

	setOutput, setDiagnostics := executeConfigCLIStreams(
		t,
		[]string{"config", "set", `keys.search.half_page_down=["ctrl+y"]`},
	)
	if setOutput != "" || !strings.Contains(setDiagnostics, ": set keys.search.half_page_down") {
		t.Fatalf("config set stdout=%q stderr=%q", setOutput, setDiagnostics)
	}

	if strings.Contains(
		executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--unbound"}),
		"half_page_down",
	) {
		t.Fatal("unbound output after set contains half_page_down")
	}

	boundOutput := executeConfigCLI(
		t,
		[]string{"config", "keys", "--scope", "search", "--bound"},
	)
	if !strings.Contains(searchTableRowFor(t, boundOutput, "half_page_down"), "ctrl+y") {
		t.Fatalf("bound output after set missing ctrl+y:\n%s", boundOutput)
	}

	unsetOutput, unsetDiagnostics := executeConfigCLIStreams(
		t,
		[]string{"config", "unset", "keys.search.half_page_down"},
	)
	if unsetOutput != "" ||
		!strings.Contains(unsetDiagnostics, ": unset keys.search.half_page_down") {
		t.Fatalf("config unset stdout=%q stderr=%q", unsetOutput, unsetDiagnostics)
	}

	if !strings.Contains(
		executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--unbound"}),
		"half_page_down",
	) {
		t.Fatal("unbound output after unset missing half_page_down")
	}

	boundAfterUnset := executeConfigCLI(
		t,
		[]string{"config", "keys", "--scope", "search", "--bound"},
	)
	if strings.Contains(boundAfterUnset, "half_page_down") {
		t.Fatalf("bound output after unset contains half_page_down:\n%s", boundAfterUnset)
	}
}

func TestConfigKeysTableTruncatesLongDescriptions(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	output := executeConfigCLI(t, []string{"config", "keys"})
	lines := strings.Split(output, "\n")

	if strings.Trim(lines[1], "─") != "" || strings.ContainsAny(output, "│┼") {
		t.Fatalf("output lacks borderless thin-rule table:\n%s", output)
	}

	if !strings.Contains(output, "…") {
		t.Fatalf("default table output did not truncate descriptions:\n%s", output)
	}

	if strings.Contains(output, "Move selection up one result") {
		t.Fatalf("default table output kept full long description:\n%s", output)
	}
}

func TestConfigKeysCompletions(t *testing.T) {
	root := newRootCommand()

	cmd, _, err := root.Find([]string{"config", "keys"})
	if err != nil {
		t.Fatalf("Find(config keys) error: %v", err)
	}

	if cmd.Name() != "keys" {
		t.Fatalf("command = %q, want keys", cmd.Name())
	}

	tests := []struct {
		name   string
		values []string
	}{
		{name: "format", values: []string{"table", "json", "toml"}},
		{name: "scope", values: []string{"global", "search", "help", "preview"}},
	}

	for _, test := range tests {
		complete, ok := cmd.GetFlagCompletionFunc(test.name)
		if !ok {
			t.Fatalf("missing --%s completion", test.name)
		}

		values, directive := complete(cmd, nil, "")
		if !reflect.DeepEqual(values, test.values) {
			t.Fatalf("--%s completions = %q, want %q", test.name, values, test.values)
		}

		if directive != cobra.ShellCompDirectiveNoFileComp {
			t.Fatalf("--%s completion directive = %v, want NoFileComp", test.name, directive)
		}
	}

	if cmd.Flags().ShorthandLookup("s") == nil {
		t.Fatal("--scope missing -s shorthand")
	}

	if usage := cmd.Flags().Lookup("format").Usage; !strings.Contains(usage, "`table|json|toml`") {
		t.Fatalf("--format usage = %q, want backtick placeholder", usage)
	}

	if usage := cmd.Flags().Lookup("scope").Usage; !strings.Contains(
		usage,
		"`global|search|help|preview`",
	) {
		t.Fatalf("--scope usage = %q, want backtick placeholder", usage)
	}
}

func TestConfigSetKeyValueValidationAndStreams(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	configPath := configFilePath(t)

	for _, test := range []struct {
		name      string
		args      []string
		wantError string
	}{
		{
			name:      "missing assignment",
			args:      []string{"config", "set"},
			wantError: "<key=value>",
		},
		{
			name:      "extra argument",
			args:      []string{"config", "set", "theme.prompt=1", "extra"},
			wantError: "unexpected argument",
		},
		{
			name:      "missing equals",
			args:      []string{"config", "set", "theme.prompt"},
			wantError: "key=TOML-value",
		},
		{
			name:      "unknown key",
			args:      []string{"config", "set", "display.unknown=true"},
			wantError: "unknown key",
		},
		{
			name:      "malformed value",
			args:      []string{"config", "set", "theme.prompt=\"unterminated"},
			wantError: "theme.prompt",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			assertConfigUsageError(t, test.args, test.wantError)
		})
	}

	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid config set created config file: %v", err)
	}

	initOut, initErr := executeConfigCLIStreams(t, []string{"config", "init"})
	if initOut != "" || !strings.Contains(initErr, "Created configuration file at ") {
		t.Fatalf("config init stdout=%q stderr=%q", initOut, initErr)
	}

	setOut, setErr := executeConfigCLIStreams(
		t,
		[]string{"config", "set", "display.show_hints=false"},
	)
	if setOut != "" || !strings.Contains(setErr, ": set display.show_hints") {
		t.Fatalf("config set stdout=%q stderr=%q", setOut, setErr)
	}

	var cfg config.Config
	if err := json.Unmarshal(
		[]byte(executeConfigCLI(t, []string{"config", "show", "--json"})),
		&cfg,
	); err != nil {
		t.Fatalf("unmarshaling config show --json: %v", err)
	}

	if cfg.Display.ShowHints {
		t.Fatal("config set did not update display.show_hints")
	}
}

func TestConfigUnsetArgumentValidation(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	assertConfigUsageError(t, []string{"config", "unset"}, "<key>")
	assertConfigUsageError(
		t,
		[]string{"config", "unset", "theme.prompt", "extra"},
		"unexpected argument",
	)
}

func TestConfigInitForceAndRefuseOverwrite(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	configPath := configFilePath(t)

	out, diagnostics := executeConfigCLIStreams(t, []string{"config", "init"})
	if out != "" || !strings.Contains(diagnostics, "Created configuration file at "+configPath) {
		t.Fatalf("config init stdout=%q stderr=%q", out, diagnostics)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", configPath, err)
	}

	if string(data) != config.DefaultTemplate() {
		t.Fatal("config init did not write DefaultTemplate()")
	}

	var duplicateOut, duplicateDiagnostics bytes.Buffer

	code := execute(
		[]string{"config", "init"},
		strings.NewReader(""),
		&duplicateOut,
		&duplicateDiagnostics,
	)
	if code != 1 {
		t.Fatalf("duplicate config init exit=%d, want 1", code)
	}

	if duplicateOut.Len() != 0 ||
		!strings.Contains(duplicateDiagnostics.String(), "already exists") {
		t.Fatalf(
			"duplicate config init stdout=%q stderr=%q",
			duplicateOut.String(),
			duplicateDiagnostics.String(),
		)
	}

	if err = os.WriteFile(configPath, []byte("custom = true\n"), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", configPath, err)
	}

	forceOut, forceDiagnostics := executeConfigCLIStreams(t, []string{"config", "init", "-f"})
	if forceOut != "" || !strings.Contains(forceDiagnostics, "Created configuration file at ") {
		t.Fatalf("config init -f stdout=%q stderr=%q", forceOut, forceDiagnostics)
	}

	data, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", configPath, err)
	}

	if string(data) != config.DefaultTemplate() {
		t.Fatal("config init -f did not restore DefaultTemplate()")
	}
}

func TestConfigShowHistoryTableAndNoTruncate(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	configPath := configFilePath(t)
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatalf("MkdirAll() error: %v", err)
	}

	longValue := strings.Repeat("v", 500)
	content := "[theme]\nprompt = \"" + longValue + "\"\n"

	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", configPath, err)
	}

	output := executeConfigCLI(t, []string{"config", "show", "--history"})
	lines := strings.Split(output, "\n")

	if len(lines) < 3 || strings.Fields(lines[0])[0] != "KEY" ||
		strings.Trim(lines[1], "─") != "" || strings.ContainsAny(output, "│┼") {
		t.Fatalf("history output lacks borderless thin-rule table:\n%s", output)
	}

	var promptRow string

	for _, line := range lines {
		if strings.HasPrefix(line, "theme.prompt") {
			promptRow = line

			break
		}
	}

	if promptRow == "" {
		t.Fatalf("history output missing theme.prompt row:\n%s", output)
	}

	if !strings.Contains(promptRow, "…") || strings.Contains(promptRow, longValue) {
		t.Fatalf("theme.prompt row = %q, want truncated value", promptRow)
	}

	if len(promptRow) > 300 {
		t.Fatalf("theme.prompt row too wide (%d bytes): %q", len(promptRow), promptRow)
	}

	fullOutput := executeConfigCLI(
		t,
		[]string{"config", "show", "--history", "--no-truncate"},
	)
	if !strings.Contains(fullOutput, longValue) {
		t.Fatal("--no-truncate history output missing full value")
	}

	if strings.Contains(fullOutput, "…") {
		t.Fatal("--no-truncate history output contains ellipsis")
	}
}

func TestConfigShowNoTruncateRequiresHistory(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	assertConfigUsageError(
		t,
		[]string{"config", "show", "--no-truncate"},
		"--no-truncate requires --history",
	)
}

func TestConfigEditRequiresTerminalStreams(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	configPath := configFilePath(t)
	assertConfigUsageError(
		t,
		[]string{"config", "edit"},
		"interactive stdin and stdout",
	)

	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config edit created config file: %v", err)
	}
}

func TestConfigEditResolvesVisualThenEditorThenFallback(t *testing.T) {
	fallback := "vi"
	if runtime.GOOS == "windows" {
		fallback = "notepad"
	}

	tests := []struct {
		name   string
		visual string
		editor string
		want   string
	}{
		{name: "visual wins", visual: "visual-ed", editor: "editor-ed", want: "visual-ed"},
		{name: "editor fallback", visual: "", editor: "editor-ed", want: "editor-ed"},
		{name: "os fallback", visual: "", editor: "", want: fallback},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setCLITestHomes(t)
			t.Chdir(t.TempDir())
			t.Setenv("VISUAL", test.visual)
			t.Setenv("EDITOR", test.editor)

			var gotName string

			stubEditorProcess(t, func(name string, _ []string) error {
				gotName = name

				return nil
			})

			cmd := &cobra.Command{}
			cmd.SetErr(&bytes.Buffer{})

			if err := runConfigEdit(cmd, nil); err != nil {
				t.Fatalf("config edit error: %v", err)
			}

			if gotName != test.want {
				t.Fatalf("editor = %q, want %q", gotName, test.want)
			}
		})
	}
}

func TestConfigEditCreatesTargetOnlyAfterSave(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	configPath := configFilePath(t)
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config already exists: %v", err)
	}

	const editedContent = "[theme]\nprompt = \"λ \"\n"

	var (
		editedPath       string
		targetWasMissing bool
		seed             []byte
		tempMode         os.FileMode
	)

	stubEditorProcess(t, func(_ string, args []string) error {
		editedPath = args[len(args)-1]

		_, statErr := os.Stat(configPath)
		targetWasMissing = errors.Is(statErr, os.ErrNotExist)

		var readErr error

		seed, readErr = os.ReadFile(editedPath)
		if readErr != nil {
			return readErr
		}

		info, statErr := os.Stat(editedPath)
		if statErr != nil {
			return statErr
		}

		tempMode = info.Mode().Perm()

		return os.WriteFile(editedPath, []byte(editedContent), 0o600)
	})

	cmd := &cobra.Command{}
	cmd.SetErr(&bytes.Buffer{})

	if err := runConfigEdit(cmd, nil); err != nil {
		t.Fatalf("config edit error: %v", err)
	}

	if !targetWasMissing {
		t.Fatal("config edit created target before editor ran")
	}

	if string(seed) != config.DefaultTemplate() {
		t.Fatal("new config edit did not seed DefaultTemplate()")
	}

	if runtime.GOOS != "windows" && tempMode != 0o600 {
		t.Fatalf("edit temp mode = %o, want 600", tempMode)
	}

	if _, err := os.Stat(editedPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("edit temp file still exists: %v", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", configPath, err)
	}

	if string(data) != editedContent {
		t.Fatalf("saved config = %q, want %q", data, editedContent)
	}

	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(configPath)
		if statErr != nil {
			t.Fatalf("Stat(%q) error: %v", configPath, statErr)
		}

		if info.Mode().Perm() != 0o600 {
			t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
		}

		dirInfo, statErr := os.Stat(filepath.Dir(configPath))
		if statErr != nil {
			t.Fatalf("Stat(config dir) error: %v", statErr)
		}

		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("config dir mode = %o, want 700", dirInfo.Mode().Perm())
		}
	}

	entries, err := os.ReadDir(filepath.Dir(configPath))
	if err != nil {
		t.Fatalf("ReadDir() error: %v", err)
	}

	for _, entry := range entries {
		if entry.Name() != filepath.Base(configPath) {
			t.Fatalf("unexpected file left in config dir: %q", entry.Name())
		}
	}
}

func TestConfigEditAbortsOnEditorFailure(t *testing.T) {
	t.Run("missing target", func(t *testing.T) {
		setCLITestHomes(t)
		t.Chdir(t.TempDir())

		configPath := configFilePath(t)

		var editedPath string

		stubEditorProcess(t, func(_ string, args []string) error {
			editedPath = args[len(args)-1]

			return errors.New("editor failed")
		})

		cmd := &cobra.Command{}
		cmd.SetErr(&bytes.Buffer{})

		err := runConfigEdit(cmd, nil)
		if err == nil || !strings.Contains(err.Error(), "editor failed") {
			t.Fatalf("config edit error = %v, want editor failure", err)
		}

		if _, statErr := os.Stat(configPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("editor failure created config file: %v", statErr)
		}

		if _, statErr := os.Stat(editedPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("editor failure left temp file: %v", statErr)
		}
	})

	t.Run("existing target", func(t *testing.T) {
		setCLITestHomes(t)
		t.Chdir(t.TempDir())

		configPath := configFilePath(t)
		if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
			t.Fatalf("MkdirAll() error: %v", err)
		}

		const original = "theme.prompt = '> '\n"
		if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
			t.Fatalf("WriteFile(%q) error: %v", configPath, err)
		}

		var editedPath string

		stubEditorProcess(t, func(_ string, args []string) error {
			editedPath = args[len(args)-1]

			if err := os.WriteFile(editedPath, []byte("changed = true\n"), 0o600); err != nil {
				return err
			}

			return errors.New("editor failed")
		})

		cmd := &cobra.Command{}
		cmd.SetErr(&bytes.Buffer{})

		if err := runConfigEdit(cmd, nil); err == nil {
			t.Fatal("config edit error = nil, want editor failure")
		}

		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("ReadFile(%q) error: %v", configPath, err)
		}

		if string(data) != original {
			t.Fatalf("editor failure modified config: %q", data)
		}

		if _, statErr := os.Stat(editedPath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("editor failure left temp file: %v", statErr)
		}
	})
}

func TestConfigEditAbortsOnEmptyOrUnchanged(t *testing.T) {
	t.Run("new target unchanged", func(t *testing.T) {
		setCLITestHomes(t)
		t.Chdir(t.TempDir())

		configPath := configFilePath(t)
		stubEditorProcess(t, func(_ string, _ []string) error { return nil })

		cmd := &cobra.Command{}

		var diagnostics bytes.Buffer
		cmd.SetErr(&diagnostics)

		if err := runConfigEdit(cmd, nil); err != nil {
			t.Fatalf("config edit error: %v", err)
		}

		if !strings.Contains(diagnostics.String(), "No changes saved.") {
			t.Fatalf("diagnostics = %q, want no-changes notice", diagnostics.String())
		}

		if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unchanged edit created config file: %v", err)
		}
	})

	t.Run("existing target emptied", func(t *testing.T) {
		setCLITestHomes(t)
		t.Chdir(t.TempDir())

		configPath := configFilePath(t)
		if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
			t.Fatalf("MkdirAll() error: %v", err)
		}

		const original = "theme.prompt = '> '\n"
		if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
			t.Fatalf("WriteFile(%q) error: %v", configPath, err)
		}

		stubEditorProcess(t, func(_ string, args []string) error {
			return os.WriteFile(args[len(args)-1], []byte("  \n"), 0o600)
		})

		cmd := &cobra.Command{}

		var diagnostics bytes.Buffer
		cmd.SetErr(&diagnostics)

		if err := runConfigEdit(cmd, nil); err != nil {
			t.Fatalf("config edit error: %v", err)
		}

		if !strings.Contains(diagnostics.String(), "No changes saved.") {
			t.Fatalf("diagnostics = %q, want no-changes notice", diagnostics.String())
		}

		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("ReadFile(%q) error: %v", configPath, err)
		}

		if string(data) != original {
			t.Fatalf("emptied edit modified config: %q", data)
		}
	})

	t.Run("existing target unchanged", func(t *testing.T) {
		setCLITestHomes(t)
		t.Chdir(t.TempDir())

		configPath := configFilePath(t)
		if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
			t.Fatalf("MkdirAll() error: %v", err)
		}

		const original = "theme.prompt = '> '\n"
		if err := os.WriteFile(configPath, []byte(original), 0o600); err != nil {
			t.Fatalf("WriteFile(%q) error: %v", configPath, err)
		}

		stubEditorProcess(t, func(_ string, args []string) error {
			return os.WriteFile(args[len(args)-1], []byte(original), 0o600)
		})

		cmd := &cobra.Command{}

		var diagnostics bytes.Buffer
		cmd.SetErr(&diagnostics)

		if err := runConfigEdit(cmd, nil); err != nil {
			t.Fatalf("config edit error: %v", err)
		}

		if !strings.Contains(diagnostics.String(), "No changes saved.") {
			t.Fatalf("diagnostics = %q, want no-changes notice", diagnostics.String())
		}

		data, err := os.ReadFile(configPath)
		if err != nil {
			t.Fatalf("ReadFile(%q) error: %v", configPath, err)
		}

		if string(data) != original {
			t.Fatalf("unchanged edit modified config: %q", data)
		}
	})
}

func configFilePath(t *testing.T) string {
	t.Helper()

	path, err := config.EditPath(config.LoadOptions{})
	if err != nil {
		t.Fatalf("config.EditPath() error: %v", err)
	}

	return path
}

func stubEditorProcess(t *testing.T, runner func(string, []string) error) {
	t.Helper()

	previous := runEditorProcess
	runEditorProcess = runner

	t.Cleanup(func() {
		runEditorProcess = previous
	})
}

func assertConfigUsageError(t *testing.T, args []string, wantError string) {
	t.Helper()

	var out, diagnostics bytes.Buffer

	code := execute(args, strings.NewReader(""), &out, &diagnostics)
	if code != 2 {
		t.Fatalf("%v exit=%d, want 2 (stderr=%q)", args, code, diagnostics.String())
	}

	if out.Len() != 0 || !strings.Contains(diagnostics.String(), "Usage:") ||
		!strings.Contains(diagnostics.String(), "--help") ||
		!strings.Contains(diagnostics.String(), wantError) {
		t.Fatalf(
			"%v stdout=%q stderr=%q",
			args,
			out.String(),
			diagnostics.String(),
		)
	}
}
