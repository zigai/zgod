package cli

import (
	"bytes"
	"encoding/json"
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

	if err = runConfigEdit(&cobra.Command{}, nil); err != nil {
		t.Fatalf("config edit error: %v", err)
	}

	if gotName != "code" {
		t.Fatalf("editor name = %q, want %q", gotName, "code")
	}

	wantArgs := []string{"-w", configPath}
	if strings.Join(gotArgs, "\n") != strings.Join(wantArgs, "\n") {
		t.Fatalf("editor args = %q, want %q", gotArgs, wantArgs)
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

	if err = runConfigEdit(&cobra.Command{}, nil); err != nil {
		t.Fatalf("config edit error: %v", err)
	}

	if gotName != "code" {
		t.Fatalf("editor name = %q, want %q", gotName, "code")
	}

	wantArgs := []string{"--profile", "", configPath}
	if strings.Join(gotArgs, "\n") != strings.Join(wantArgs, "\n") {
		t.Fatalf("editor args = %q, want %q", gotArgs, wantArgs)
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

	var out, diagnostics bytes.Buffer
	if code := execute(args, strings.NewReader(""), &out, &diagnostics); code != 0 {
		t.Fatalf("%v exit=%d: %s", args, code, diagnostics.String())
	}

	if diagnostics.Len() != 0 {
		t.Fatalf("%v stderr=%q", args, diagnostics.String())
	}

	return out.String()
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

	output := executeConfigCLI(t, []string{"config", "keys"})
	lines := strings.Split(output, "\n")
	header := strings.Fields(lines[0])

	wantHeader := []string{"SCOPE", "ACTION", "KEYS", "DEFAULT", "DESCRIPTION"}
	if !reflect.DeepEqual(header, wantHeader) {
		t.Fatalf("header = %q, want %q", header, wantHeader)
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

	output := executeConfigCLI(t, []string{"config", "keys", "--scope", "help"})

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		t.Fatalf("scope-filtered output too short: %q", output)
	}

	for _, line := range lines[1:] {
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

	executeConfigCLI(t, []string{"config", "init"})
	executeConfigCLI(t, []string{"config", "set", "keys.search.half_page_down", `["ctrl+y"]`})

	unboundAfterSet := executeConfigCLI(
		t,
		[]string{"config", "keys", "--scope", "search", "--unbound"},
	)
	if strings.Contains(unboundAfterSet, "half_page_down") {
		t.Fatalf("unbound output after set contains half_page_down:\n%s", unboundAfterSet)
	}

	boundAfterSet := executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--bound"})

	halfRow := searchTableRowFor(t, boundAfterSet, "half_page_down")
	if !strings.Contains(halfRow, "ctrl+y") ||
		!strings.Contains(halfRow, "Move selection down half a page") {
		t.Fatalf("bound half_page_down row = %q", halfRow)
	}
}

func TestConfigKeysJSON(t *testing.T) {
	setCLITestHomes(t)
	t.Chdir(t.TempDir())

	output := executeConfigCLI(t, []string{"config", "keys", "--json"})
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

	output := executeConfigCLI(t, []string{"config", "keys", "--toml"})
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
			name:      "json and toml",
			args:      []string{"config", "keys", "--json", "--toml"},
			wantError: "--json and --toml",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer

			code := execute(tt.args, strings.NewReader(""), &out, &diagnostics)
			if code != 2 {
				t.Fatalf("%v exit=%d, want 2 (stderr=%q)", tt.args, code, diagnostics.String())
			}

			if out.Len() != 0 || !strings.Contains(diagnostics.String(), documentationURL) ||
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

	initOutput := executeConfigCLI(t, []string{"config", "init"})
	if !strings.HasPrefix(initOutput, "wrote ") {
		t.Fatalf("config init output = %q", initOutput)
	}

	if !strings.Contains(
		executeConfigCLI(t, []string{"config", "keys", "--scope", "search", "--unbound"}),
		"half_page_down",
	) {
		t.Fatal("initial unbound output missing half_page_down")
	}

	setOutput := executeConfigCLI(
		t,
		[]string{"config", "set", "keys.search.half_page_down", `["ctrl+y"]`},
	)
	if !strings.Contains(setOutput, "set keys.search.half_page_down") {
		t.Fatalf("config set output = %q", setOutput)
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

	unsetOutput := executeConfigCLI(
		t,
		[]string{"config", "unset", "keys.search.half_page_down"},
	)
	if !strings.Contains(unsetOutput, "unset keys.search.half_page_down") {
		t.Fatalf("config unset output = %q", unsetOutput)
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
