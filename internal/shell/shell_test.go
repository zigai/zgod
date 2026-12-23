package shell

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
	"pgregory.net/rapid"
)

var (
	errBashNotAvailable       = errors.New("bash not available")
	errPowerShellNotAvailable = errors.New("powershell not available")
)

func captureShellArguments(arguments []string) {
	file, err := os.OpenFile(
		os.Getenv("ZGOD_TEST_CAPTURE"),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY,
		0o600,
	)
	if err != nil {
		os.Exit(94)
	}

	if err = json.NewEncoder(file).Encode(arguments); err != nil {
		os.Exit(95)
	}

	if err = file.Close(); err != nil {
		os.Exit(96)
	}
}

func emitShellSearchResult() {
	result, err := os.ReadFile(os.Getenv("ZGOD_TEST_RESULT_FILE"))
	if err != nil {
		os.Exit(91)
	}

	if _, err = os.Stdout.Write(result); err != nil {
		os.Exit(92)
	}

	code, err := strconv.Atoi(os.Getenv("ZGOD_TEST_CODE"))
	if err != nil {
		os.Exit(93)
	}

	os.Exit(code)
}

func TestShellBoundaryProcess(t *testing.T) {
	if os.Getenv("ZGOD_TEST_BOUNDARY") != "1" {
		return
	}

	separator := 0

	for index, argument := range os.Args {
		if argument == "--" {
			separator = index + 1
			break
		}
	}

	arguments := os.Args[separator:]
	if len(arguments) == 0 {
		os.Exit(90)
	}

	switch arguments[0] {
	case "search":
		emitShellSearchResult()
	case "record":
		os.Exit(0)
	}

	captureShellArguments(arguments)

	if arguments[0] == "init" {
		script, err := os.ReadFile(os.Getenv("ZGOD_TEST_INIT_FILE"))
		if err != nil {
			os.Exit(97)
		}

		if _, err = os.Stdout.Write(script); err != nil {
			os.Exit(98)
		}
	}

	os.Exit(0)
}

func shellBoundaryCommand(
	t *testing.T,
	check *rapid.T,
	shell Shell,
	dir string,
	program string,
	fixture string,
	script string,
) *exec.Cmd {
	t.Helper()

	binary, err := os.Executable()
	if err != nil {
		check.Fatal(err)
	}

	wrapper, err := os.ReadFile("testdata/capture.sh")
	if err != nil {
		check.Fatal(err)
	}

	if err = os.WriteFile(program, wrapper, 0o700); err != nil {
		check.Fatal(err)
	}

	if err = os.WriteFile(filepath.Join(dir, "init-script"), []byte(script), 0o600); err != nil {
		check.Fatal(err)
	}

	extension := map[Shell]string{
		ShellBash:       "sh",
		ShellZsh:        "zsh",
		ShellFish:       "fish",
		ShellPowerShell: "ps1",
		ShellPwsh:       "ps1",
	}[shell]

	body, err := os.ReadFile(filepath.Join("testdata", shell.String(), fixture+"."+extension))
	if err != nil {
		check.Fatal(err)
	}

	shellBin, err := findShellBinary(shell)
	if err != nil {
		check.Fatal(err)
	}

	command := exec.CommandContext(t.Context(), shellBin)
	command.Stdin = strings.NewReader(
		strings.ReplaceAll(script, "</dev/tty", "</dev/null") + "\n" + string(body),
	)
	command.Dir = dir
	command.Env = append(os.Environ(),
		"HOME="+dir, "ZDOTDIR="+dir, "XDG_CONFIG_HOME="+dir,
		"ZGOD_TEST_BOUNDARY=1", "ZGOD_TEST_BINARY="+binary, "GORACE=atexit_sleep_ms=0",
		"ZGOD_TEST_CAPTURE="+filepath.Join(dir, "capture.jsonl"),
		"ZGOD_TEST_INIT_FILE="+filepath.Join(dir, "init-script"),
		"ZGOD_TEST_EXECUTIONS="+filepath.Join(dir, "executions"),
	)

	return command
}

func readShellBoundaryCapture(check *rapid.T, dir string) [][]string {
	data, err := os.ReadFile(filepath.Join(dir, "capture.jsonl"))
	if err != nil {
		check.Fatal(err)
	}

	var calls [][]string

	decoder := json.NewDecoder(strings.NewReader(string(data)))
	for decoder.More() {
		var arguments []string
		if err = decoder.Decode(&arguments); err != nil {
			check.Fatal(err)
		}

		calls = append(calls, arguments)
	}

	return calls
}

//go:embed testdata/characters.txt
var shellFixtureFS embed.FS

func shellTextRunes(check *rapid.T) []rune {
	check.Helper()

	data, err := shellFixtureFS.ReadFile("testdata/characters.txt")
	if err != nil {
		check.Fatal(err)
	}

	return []rune(string(data))
}

func TestShellPathsRoundTripProperty(t *testing.T) {
	for _, shell := range []Shell{ShellBash, ShellZsh, ShellFish} {
		t.Run(shell.String(), func(t *testing.T) {
			if _, err := findShellBinary(shell); err != nil {
				t.Skipf("%s not available", shell)
			}

			rapid.Check(t, func(check *rapid.T) {
				dir := t.TempDir()

				runes := shellTextRunes(check)
				if runtime.GOOS == "windows" {
					runes = slices.DeleteFunc(runes, func(r rune) bool {
						return strings.ContainsRune(`<>:"/\|?*`, r) || r < 32
					})
				}

				text := rapid.StringOfN(rapid.RuneFrom(runes), 0, 32, -1)
				program := filepath.Join(dir, "program-"+text.Draw(check, "executable")+"-end")
				configPath := filepath.Join(dir, "config-"+text.Draw(check, "config")+"-end")

				script, err := InitScript(
					shell,
					InitOptions{BinPath: program, ConfigPath: configPath},
				)
				if err != nil {
					check.Fatal(err)
				}

				command := shellBoundaryCommand(t, check, shell, dir, program, "quote", script)
				want := [][]string{{"probe", configPath, "", program}}

				if rapid.Bool().Draw(check, "setup-line") {
					input, readErr := io.ReadAll(command.Stdin)
					if readErr != nil {
						check.Fatal(readErr)
					}

					body := strings.TrimPrefix(
						string(input),
						strings.ReplaceAll(script, "</dev/tty", "</dev/null")+"\n",
					)
					command.Stdin = strings.NewReader(setupLine(
						shell,
						configPath,
						program,
					) + "\n" + body)
					want = append(
						[][]string{{"init", shell.String(), "--config", configPath}},
						want...,
					)
				}

				if output, err := command.CombinedOutput(); err != nil {
					check.Fatalf("shell failed: %v: %s", err, output)
				}

				if got := readShellBoundaryCapture(check, dir); !reflect.DeepEqual(got, want) {
					check.Fatalf("arguments = %#v, want %#v", got, want)
				}
			})
		})
	}
}

func assertShellSearchOutcome(
	check *rapid.T,
	dir string,
	shell Shell,
	action string,
	code int,
	selected string,
) {
	check.Helper()

	wantLine, wantExecutions := "original", ""
	if code == 0 && action == "select" {
		wantLine = selected
	}

	if code == 0 && action == "execute" {
		wantLine, wantExecutions = selected, "x"
		if shell == ShellBash {
			wantLine = ""
		}
	}

	if got := readShellBoundaryCapture(
		check,
		dir,
	); !reflect.DeepEqual(
		got,
		[][]string{{"observed", wantLine}},
	) {
		check.Fatalf("buffer = %#v, want %q", got, wantLine)
	}

	executions, err := os.ReadFile(filepath.Join(dir, "executions"))
	if err != nil && !os.IsNotExist(err) {
		check.Fatal(err)
	}

	if string(executions) != wantExecutions {
		check.Fatalf("execution effects = %q, want %q", executions, wantExecutions)
	}
}

func TestShellSearchTransportProperty(t *testing.T) {
	for _, shell := range []Shell{ShellBash, ShellZsh, ShellFish} {
		t.Run(shell.String(), func(t *testing.T) {
			if _, err := findShellBinary(shell); err != nil {
				t.Skipf("%s not available", shell)
			}

			rapid.Check(t, func(check *rapid.T) {
				dir := t.TempDir()
				program := filepath.Join(dir, "program")
				action := rapid.SampledFrom([]string{"select", "execute", "invalid"}).
					Draw(check, "action")
				code := rapid.IntRange(0, 2).Draw(check, "status")

				selected := "command " + rapid.StringOfN(rapid.RuneFrom(shellTextRunes(check)), 0, 48, -1).
					Draw(check, "command") +
					strings.Repeat(
						"\n",
						rapid.IntRange(0, 5).Draw(check, "selection-newlines"),
					)
				if action == "execute" {
					selected = "printf x >> \"$ZGOD_TEST_EXECUTIONS\"" + strings.Repeat(
						"\n",
						rapid.IntRange(0, 5).Draw(check, "trailing-newlines"),
					)
				}

				script, err := InitScript(shell, InitOptions{BinPath: program})
				if err != nil {
					check.Fatal(err)
				}

				command := shellBoundaryCommand(t, check, shell, dir, program, "search", script)

				resultPath := filepath.Join(dir, "result")
				if err = os.WriteFile(resultPath, []byte(action+"\n"+selected), 0o600); err != nil {
					check.Fatal(err)
				}

				command.Env = append(
					command.Env,
					"ZGOD_TEST_RESULT_FILE="+resultPath,
					"ZGOD_TEST_CODE="+strconv.Itoa(code),
				)
				if output, err := command.CombinedOutput(); err != nil {
					check.Fatalf("shell failed: %v: %s", err, output)
				}

				assertShellSearchOutcome(check, dir, shell, action, code, selected)
			})
		})
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		input string
		want  Shell
		err   bool
	}{
		{"zsh", ShellZsh, false},
		{"bash", ShellBash, false},
		{"fish", ShellFish, false},
		{shellNamePowerShell, ShellPowerShell, false},
		{"pwsh", ShellPwsh, false},
		{"nushell", 0, true},
	}
	for _, tt := range tests {
		got, err := Parse(tt.input)
		if (err != nil) != tt.err {
			t.Errorf("Parse(%q) error = %v, wantErr %v", tt.input, err, tt.err)
			continue
		}

		if !tt.err && got != tt.want {
			t.Errorf("Parse(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestLegacySetupLine(t *testing.T) {
	tests := []struct {
		name       string
		shell      Shell
		configPath string
		want       string
	}{
		{
			name:       "bash without config",
			shell:      ShellBash,
			configPath: "",
			want:       `if command -v zgod >/dev/null 2>&1; then eval "$(zgod init bash)"; fi`,
		},
		{
			name:       "bash with config",
			shell:      ShellBash,
			configPath: "/custom/config.toml",
			want: `if command -v zgod >/dev/null 2>&1; ` +
				`then eval "$(zgod init bash --config '/custom/config.toml')"; fi`,
		},
		{
			name:       "zsh without config",
			shell:      ShellZsh,
			configPath: "",
			want:       `if command -v zgod >/dev/null 2>&1; then eval "$(zgod init zsh)"; fi`,
		},
		{
			name:       "zsh with config",
			shell:      ShellZsh,
			configPath: "/custom/config.toml",
			want: `if command -v zgod >/dev/null 2>&1; ` +
				`then eval "$(zgod init zsh --config '/custom/config.toml')"; fi`,
		},
		{
			name:       "fish without config",
			shell:      ShellFish,
			configPath: "",
			want:       `type -q zgod; and zgod init fish | source`,
		},
		{
			name:       "fish with config",
			shell:      ShellFish,
			configPath: "/custom/config.toml",
			want:       `type -q zgod; and zgod init fish --config "/custom/config.toml" | source`,
		},
		{
			name:       "powershell without config",
			shell:      ShellPowerShell,
			configPath: "",
			want: `if (Get-Command zgod -ErrorAction SilentlyContinue) ` +
				`{ Invoke-Expression (& zgod init powershell) }`,
		},
		{
			name:       "powershell with config",
			shell:      ShellPowerShell,
			configPath: "/custom/config.toml",
			want: `if (Get-Command zgod -ErrorAction SilentlyContinue) ` +
				`{ Invoke-Expression (& zgod init powershell --config '/custom/config.toml') }`,
		},
		{
			name:       "pwsh without config",
			shell:      ShellPwsh,
			configPath: "",
			want:       `if (Get-Command zgod -ErrorAction SilentlyContinue) { Invoke-Expression (& zgod init pwsh) }`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := legacySetupLine(tt.shell, tt.configPath)
			if got != tt.want {
				t.Errorf(
					"legacySetupLine(%v, %q) = %q, want %q",
					tt.shell,
					tt.configPath,
					got,
					tt.want,
				)
			}
		})
	}
}

func TestLegacySetupLineEscapesConfigPath(t *testing.T) {
	tests := []struct {
		name       string
		shell      Shell
		configPath string
		want       string
	}{
		{
			name:       "bash",
			shell:      ShellBash,
			configPath: `/tmp/o'hare$cfg`,
			want: `if command -v zgod >/dev/null 2>&1; ` +
				`then eval "$(zgod init bash --config '/tmp/o'\''hare$cfg')"; fi`,
		},
		{
			name:       "zsh",
			shell:      ShellZsh,
			configPath: `/tmp/o'hare$cfg`,
			want: `if command -v zgod >/dev/null 2>&1; ` +
				`then eval "$(zgod init zsh --config '/tmp/o'\''hare$cfg')"; fi`,
		},
		{
			name:       "fish",
			shell:      ShellFish,
			configPath: `/tmp/$HOME"cfg`,
			want:       `type -q zgod; and zgod init fish --config "/tmp/\$HOME\"cfg" | source`,
		},
		{
			name:       shellNamePowerShell,
			shell:      ShellPowerShell,
			configPath: `C:\tmp\o'hare`,
			want: `if (Get-Command zgod -ErrorAction SilentlyContinue) ` +
				`{ Invoke-Expression (& zgod init powershell --config 'C:\tmp\o''hare') }`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := legacySetupLine(tt.shell, tt.configPath)
			if got != tt.want {
				t.Fatalf(
					"legacySetupLine(%v, %q) = %q, want %q",
					tt.shell,
					tt.configPath,
					got,
					tt.want,
				)
			}
		})
	}
}

func TestInitScript(t *testing.T) {
	for _, s := range []Shell{ShellZsh, ShellBash, ShellFish, ShellPowerShell, ShellPwsh} {
		script, err := InitScript(s, InitOptions{})
		if err != nil {
			t.Errorf("InitScript(%v) error: %v", s, err)
			continue
		}

		if !strings.Contains(script, "zgod") {
			t.Errorf("InitScript(%v) output doesn't contain 'zgod'", s)
		}
	}
}

func findShellBinary(shell Shell) (string, error) {
	if shell == ShellBash {
		return findBash()
	}

	return exec.LookPath(shell.String())
}

func findBash() (string, error) {
	if runtime.GOOS != "windows" {
		return exec.LookPath("bash")
	}

	if path, err := exec.LookPath("bash"); err == nil && !isWSLBash(path) {
		return path, nil
	}

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}

		candidate := filepath.Join(dir, "bash.exe")
		if isWSLBash(candidate) {
			continue
		}

		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}

	return "", errBashNotAvailable
}

// isWSLBash reports whether path is a Windows WSL bash launcher shim, which
// executes Linux bash inside a VM and cannot use Windows paths or env vars.
func isWSLBash(path string) bool {
	if runtime.GOOS != "windows" {
		return false
	}

	cleaned := strings.ToLower(filepath.Clean(path))
	if strings.HasSuffix(cleaned, `\microsoft\windowsapps\bash.exe`) {
		return true
	}

	systemRoot := cmp.Or(os.Getenv("SystemRoot"), os.Getenv("WINDIR"), `C:\Windows`)
	wslSystemBash := filepath.Join(systemRoot, "System32", "bash.exe")

	return cleaned == strings.ToLower(filepath.Clean(wslSystemBash))
}

func findPowerShell() (string, error) {
	if p, err := exec.LookPath("pwsh"); err == nil {
		return p, nil
	}

	if p, err := exec.LookPath("powershell"); err == nil {
		return p, nil
	}

	return "", errPowerShellNotAvailable
}

func runPowerShellScript(t *testing.T, scriptContent string) string {
	t.Helper()

	psBin, err := findPowerShell()
	if err != nil {
		t.Skip("powershell not available")
	}

	tempDir := t.TempDir()

	psScriptPath := filepath.Join(tempDir, "test.ps1")
	if err := os.WriteFile(psScriptPath, []byte(scriptContent), 0o644); err != nil {
		t.Fatalf("WriteFile(test.ps1) error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, psBin, "-NoProfile", "-NonInteractive", "-File", psScriptPath)
	cmd.Dir = tempDir

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("running powershell failed: %v (context: %v)\n%s", err, ctx.Err(), output)
	}

	return string(output)
}

func installFakeZgod(t *testing.T, targetDir string) {
	t.Helper()

	binName := "zgod"
	if runtime.GOOS == "windows" {
		binName = "zgod.exe"
	}

	binPath := filepath.Join(targetDir, binName)
	srcPath := filepath.Join(t.TempDir(), "fake_zgod.go")

	src := `package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "search" {
		selected := os.Getenv("ZGOD_TEST_SELECTED")
		if selected == "" {
			selected = "Write-Output instant_ps_ran"
		}
		fmt.Println("execute")
		fmt.Println(selected)
		os.Exit(0)
	}

	if len(os.Args) > 1 && os.Args[1] == "record" {
		command, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(80)
		}
		dir, err := os.MkdirTemp(os.Getenv("ZGOD_CAPTURE_DIR"), "tmp.")
		if err != nil {
			os.Exit(81)
		}
		args := strings.Join(os.Args[1:], "\x00") + "\x00"
		if os.WriteFile(filepath.Join(dir, "args"), []byte(args), 0o644) != nil ||
			os.WriteFile(filepath.Join(dir, "command"), command, 0o644) != nil {
			os.Exit(82)
		}
		if os.Rename(dir, filepath.Join(filepath.Dir(dir), "record."+filepath.Base(dir))) != nil {
			os.Exit(83)
		}
	}
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0o644); err != nil {
		t.Fatalf("WriteFile(fake_zgod.go) error: %v", err)
	}

	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", binPath, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building fake zgod binary: %v\n%s", err, out)
	}
}

// recordCaptureScript stores each record call as its own directory so concurrent background
// records never interleave.
const recordCaptureScript = `#!/bin/sh
[ "$1" = record ] || exit 0
tmp=$(mktemp -d "$ZGOD_CAPTURE_DIR/tmp.XXXXXX") || exit 97
for arg do printf '%s\0' "$arg"; done > "$tmp/args"
cat > "$tmp/command"
mv "$tmp" "$ZGOD_CAPTURE_DIR/record.${tmp##*/tmp.}"
`

type capturedRecord struct {
	flags   map[string]string
	command string
}

func installRecordCaptureScript(t *testing.T, dir string) {
	t.Helper()

	if err := os.WriteFile(
		filepath.Join(dir, "zgod"),
		[]byte(recordCaptureScript),
		0o755,
	); err != nil {
		t.Fatalf("WriteFile(zgod) error: %v", err)
	}
}

func readCapturedRecords(t *testing.T, dir string) []capturedRecord {
	t.Helper()

	paths, err := filepath.Glob(filepath.Join(dir, "record.*"))
	if err != nil {
		t.Fatal(err)
	}

	records := make([]capturedRecord, 0, len(paths))

	for _, path := range paths {
		args, err := os.ReadFile(filepath.Join(path, "args"))
		if err != nil {
			t.Fatal(err)
		}

		command, err := os.ReadFile(filepath.Join(path, "command"))
		if err != nil {
			t.Fatal(err)
		}

		fields := strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
		if len(fields) == 0 || fields[0] != "record" {
			t.Fatalf("record arguments = %q", fields)
		}

		flags := map[string]string{}

		for index := 1; index < len(fields); index++ {
			if fields[index] == "--command-stdin" {
				flags[fields[index]] = "true"
				continue
			}

			if index+1 >= len(fields) {
				t.Fatalf("flag %q has no value in %q", fields[index], fields)
			}

			flags[fields[index]] = fields[index+1]
			index++
		}

		records = append(records, capturedRecord{flags: flags, command: string(command)})
	}

	return records
}

func waitForCapturedRecords(t *testing.T, dir string, count int) []capturedRecord {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		records := readCapturedRecords(t, dir)
		if len(records) >= count || time.Now().After(deadline) {
			if len(records) != count {
				t.Fatalf("captured %d records, want %d: %+v", len(records), count, records)
			}

			return records
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func capturedRecordByCommand(
	t *testing.T,
	records []capturedRecord,
	command string,
) capturedRecord {
	t.Helper()

	for _, record := range records {
		if record.command == command {
			return record
		}
	}

	t.Fatalf("no record for command %q in %+v", command, records)

	return capturedRecord{}
}

func capturedInt(t *testing.T, record capturedRecord, flag string) int64 {
	t.Helper()

	value, err := strconv.ParseInt(record.flags[flag], 10, 64)
	if err != nil {
		t.Fatalf("record %q flag %s = %q: %v", record.command, flag, record.flags[flag], err)
	}

	return value
}

func TestInitScriptCommandGuardsPreventLaunchWhenExecutableMissing(t *testing.T) {
	t.Run("bash", testInitScriptGuardsBash)
	t.Run("zsh", testInitScriptGuardsZsh)
	t.Run("fish", testInitScriptGuardsFish)
	t.Run(shellNamePowerShell, testInitScriptGuardsPowerShell)
}

func testInitScriptGuardsBash(t *testing.T) {
	bashBin, err := findBash()
	if err != nil {
		t.Skip("bash not available")
	}

	tempDir := t.TempDir()
	capturePath := filepath.Join(tempDir, "capture.log")
	rcPath := filepath.Join(tempDir, "bashrc")

	initScript, err := InitScript(ShellBash, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(Bash) error: %v", err)
	}

	if err := os.WriteFile(rcPath, []byte("PS1=''\n"+initScript), 0o644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bashBin, "--noprofile", "--rcfile", rcPath, "-i")
	cmd.Dir = tempDir
	cmd.Env = []string{
		"HOME=" + tempDir,
		"PATH=" + tempDir,
		"TERM=dumb",
		"ZGOD_CAPTURE_FILE=" + capturePath,
	}
	cmd.Stdin = strings.NewReader("echo hi\nexit 0\n")

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bash failed without zgod executable: %v\n%s", err, output)
	}

	if _, err := os.Stat(capturePath); !os.IsNotExist(err) {
		t.Fatal("capture file should not be created when zgod is missing")
	}
}

func testInitScriptGuardsZsh(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	tempDir := t.TempDir()
	capturePath := filepath.Join(tempDir, "capture.log")
	rcPath := filepath.Join(tempDir, ".zshrc")

	initScript, err := InitScript(ShellZsh, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(Zsh) error: %v", err)
	}

	if err := os.WriteFile(rcPath, []byte(initScript), 0o644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		"zsh",
		"-c",
		"source $ZDOTDIR/.zshrc; for hook in $preexec_functions; do $hook 'echo hi'; done; "+
			"for hook in $precmd_functions; do $hook; done",
	)
	cmd.Dir = tempDir
	cmd.Env = []string{
		"HOME=" + tempDir,
		"ZDOTDIR=" + tempDir,
		"PATH=" + tempDir,
		"TERM=dumb",
		"ZGOD_CAPTURE_FILE=" + capturePath,
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("zsh failed without zgod executable: %v\n%s", err, output)
	}

	if _, err := os.Stat(capturePath); !os.IsNotExist(err) {
		t.Fatal("capture file should not be created when zgod is missing")
	}
}

func testInitScriptGuardsFish(t *testing.T) {
	if _, err := exec.LookPath("fish"); err != nil {
		t.Skip("fish not available")
	}

	tempDir := t.TempDir()
	capturePath := filepath.Join(tempDir, "capture.log")
	initPath := filepath.Join(tempDir, "init.fish")

	initScript, err := InitScript(ShellFish, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(Fish) error: %v", err)
	}

	if err := os.WriteFile(initPath, []byte(initScript), 0o644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		ctx,
		"fish",
		"-c",
		"source "+initPath+"; __zgod_preexec 'echo hi'; __zgod_postexec",
	)
	cmd.Dir = tempDir
	cmd.Env = []string{
		"HOME=" + tempDir,
		"PATH=" + tempDir,
		"TERM=dumb",
		"ZGOD_CAPTURE_FILE=" + capturePath,
	}

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fish failed without zgod executable: %v\n%s", err, output)
	}

	if _, err := os.Stat(capturePath); !os.IsNotExist(err) {
		t.Fatal("capture file should not be created when zgod is missing")
	}
}

func testInitScriptGuardsPowerShell(t *testing.T) {
	psBin, err := findPowerShell()
	if err != nil {
		t.Skip("powershell not available")
	}

	tempDir := t.TempDir()
	modulesDir := filepath.Join(tempDir, "modules")

	moduleDir := filepath.Join(modulesDir, "zgod")
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatalf("MkdirAll error: %v", err)
	}

	markerPath := filepath.Join(tempDir, "module-loaded.txt")

	moduleBody := fmt.Sprintf(
		"Set-Content -LiteralPath %s -Value 'loaded'\nfunction zgod {}\n",
		powerShellQuote(markerPath),
	)
	if err := os.WriteFile(
		filepath.Join(moduleDir, "zgod.psm1"),
		[]byte(moduleBody),
		0o644,
	); err != nil {
		t.Fatalf("WriteFile(zgod.psm1) error: %v", err)
	}

	initScript, err := InitScript(ShellPowerShell, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(PowerShell) error: %v", err)
	}

	scriptContent := fmt.Sprintf(`
$env:PATH = %s
$env:PSModulePath = %s + [System.IO.Path]::PathSeparator + $env:PSModulePath
%s
Remove-Variable -Name PSModuleAutoLoadingPreference -Scope Global -ErrorAction Ignore
__zgod_preexec "echo hi"
__zgod_postexec
if (Get-Variable -Name PSModuleAutoLoadingPreference -Scope Global -ErrorAction Ignore) {
    throw "PSModuleAutoLoadingPreference leaked into global scope"
}
$global:PSModuleAutoLoadingPreference = 'ModuleQualified'
__zgod_preexec "echo bye"
__zgod_postexec
if ($global:PSModuleAutoLoadingPreference -ne 'ModuleQualified') {
    throw "PSModuleAutoLoadingPreference changed to '$global:PSModuleAutoLoadingPreference'"
}
`, powerShellQuote(tempDir), powerShellQuote(modulesDir), initScript)

	psScriptPath := filepath.Join(tempDir, "test.ps1")
	if err := os.WriteFile(psScriptPath, []byte(scriptContent), 0o644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, psBin, "-NoProfile", "-NonInteractive", "-File", psScriptPath)

	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("powershell failed without zgod executable: %v\n%s", err, output)
	}

	if _, err := os.Stat(markerPath); !os.IsNotExist(err) {
		t.Fatal("zgod module on PSModulePath should not be auto-loaded when binary is missing")
	}
}

type zshSessionResult struct {
	records []capturedRecord
	userLog string
}

func runZshSession(t *testing.T, rc string, input string, records int) zshSessionResult {
	t.Helper()

	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	tempDir := t.TempDir()
	captureDir := filepath.Join(tempDir, "captures")
	installRecordCaptureScript(t, tempDir)

	if err := os.Mkdir(captureDir, 0o755); err != nil {
		t.Fatal(err)
	}

	initScript, err := InitScript(ShellZsh, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(Zsh) error: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(tempDir, "zgod-init.zsh"),
		[]byte(initScript),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(
		filepath.Join(tempDir, "rc.zsh"),
		[]byte("PS1=''\n"+rc),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// An interactive zsh runs the real preexec and precmd hook dispatch for each line.
	// +Z disables ZLE so piped stdin is read even when the test runner has a controlling tty.
	cmd := exec.CommandContext(ctx, "zsh", "-f", "-i", "+Z")
	cmd.Dir = tempDir
	cmd.Env = append(
		os.Environ(),
		"HOME="+tempDir,
		"ZDOTDIR="+tempDir,
		"PATH="+tempDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TERM=dumb",
		"ZGOD_CAPTURE_DIR="+captureDir,
	)
	cmd.Stdin = strings.NewReader("source rc.zsh\n" + input + "\nexit 0\n")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("zsh execution failed: %v\n%s", err, out)
	}

	result := zshSessionResult{records: waitForCapturedRecords(t, captureDir, records)}

	if data, err := os.ReadFile(filepath.Join(tempDir, "user.log")); err == nil {
		result.userLog = string(data)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}

	return result
}

func TestZshInitScriptPreservesExistingHooksAndRecordsCommands(t *testing.T) {
	rc := `precmd() { true; print -r -- "early_precmd" >> user.log; }
early_hook() { print -r -- "early_hook:$1" >> user.log; }
preexec_functions+=(early_hook)
source ./zgod-init.zsh
preexec() { print -r -- "late_preexec:$1" >> user.log; }
late_hook() { print -r -- "late_hook:$?" >> user.log; }
precmd_functions+=(late_hook)
`

	result := runZshSession(t, rc, "git commit -m test 2>/dev/null\n(exit 7)", 2)

	for _, want := range []string{
		"early_precmd",
		"early_hook:git commit -m test 2>/dev/null",
		"late_preexec:(exit 7)",
		"late_hook:7",
	} {
		if !strings.Contains(result.userLog, want) {
			t.Fatalf("user hooks log = %q, want %q", result.userLog, want)
		}
	}

	if got := capturedRecordByCommand(t, result.records, "(exit 7)").flags["--exit-code"]; got != "7" {
		t.Fatalf("exit code = %q, want 7", got)
	}

	git := capturedRecordByCommand(t, result.records, "git commit -m test 2>/dev/null")
	if git.flags["--exit-code"] == "0" {
		t.Fatalf("failed git command recorded with exit code 0")
	}
}

func TestZshInitScriptRecordsExactCommandThroughStdin(t *testing.T) {
	large := ": " + strings.Repeat("x", 200_000)
	multiline := "if true; then\n  print -r -- '$HOME \\n'\nfi"

	result := runZshSession(
		t,
		"source ./zgod-init.zsh\n",
		" -leading-space 2>/dev/null\n"+large+"\n"+multiline,
		3,
	)

	for _, command := range []string{" -leading-space 2>/dev/null", large, multiline} {
		record := capturedRecordByCommand(t, result.records, command)
		if record.flags["--command-stdin"] != "true" || record.flags["--command"] != "" {
			t.Fatalf("record flags = %v, want command passed through stdin", record.flags)
		}
	}
}

func TestZshInitScriptRecordsShellMeasuredDuration(t *testing.T) {
	before := time.Now().UnixMilli()
	result := runZshSession(t, "source ./zgod-init.zsh\n", "sleep 0.3", 1)
	after := time.Now().UnixMilli()

	record := result.records[0]

	start := capturedInt(t, record, "--ts")
	if start < before || start > after {
		t.Fatalf("start = %d, want within [%d, %d]", start, before, after)
	}

	if durationMS := capturedInt(
		t,
		record,
		"--duration",
	); durationMS < 300 ||
		durationMS > after-start {
		t.Fatalf("duration = %d, want between 300 and %d", durationMS, after-start)
	}
}

func TestZshInitScriptReSourcingKeepsSessionAndSingleHooks(t *testing.T) {
	result := runZshSession(
		t,
		"source ./zgod-init.zsh\n",
		"echo one\nsource ./zgod-init.zsh\necho two",
		3,
	)

	session := capturedRecordByCommand(t, result.records, "echo one").flags["--session"]
	if session == "" {
		t.Fatal("first command has no session")
	}

	for _, command := range []string{"source ./zgod-init.zsh", "echo two"} {
		if got := capturedRecordByCommand(t, result.records, command).flags["--session"]; got != session {
			t.Fatalf("%q session = %q, want %q", command, got, session)
		}
	}
}

func TestZshInitScriptSyntax(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	for _, opts := range []InitOptions{
		{BinPath: "zgod"},
		{BinPath: "zgod", DisableAutosuggest: true},
		{BinPath: "zgod", DisableUpArrow: true, DisableAutosuggest: true},
	} {
		script, err := InitScript(ShellZsh, opts)
		if err != nil {
			t.Fatalf("InitScript(Zsh, %+v) error: %v", opts, err)
		}

		cmd := exec.CommandContext(t.Context(), "zsh", "-f", "-n")
		cmd.Stdin = strings.NewReader(script)

		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("zsh -n rejected script for %+v: %v\n%s", opts, err, out)
		}
	}
}

func TestZshTimeHelperHandlesLocaleDecimalSeparators(t *testing.T) {
	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	script, err := InitScript(ShellZsh, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(Zsh) error: %v", err)
	}

	scriptPath := filepath.Join(t.TempDir(), "zgod-init.zsh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}

	// local -h hides the zsh/datetime special so a synthetic EPOCHREALTIME can be set.
	probe := `source "$1"
synthetic() { local -h EPOCHREALTIME=$1; __zgod_get_time_ms; print -r -- "$REPLY"; }
synthetic 1700000000,123456
synthetic 1700000000.987654
synthetic 1700000000,5
REPLY=; __zgod_get_time_ms; print -r -- "$REPLY"
`

	for _, locale := range []string{"C", "sl_SI.UTF-8"} {
		before := time.Now().UnixMilli()

		cmd := exec.CommandContext(t.Context(), "zsh", "-f", "-c", probe, "zsh", scriptPath)

		cmd.Env = append(os.Environ(), "LC_ALL="+locale)

		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("LC_ALL=%s: zsh failed: %v\n%s", locale, err, out)
		}

		after := time.Now().UnixMilli()

		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		if len(lines) != 4 {
			t.Fatalf("LC_ALL=%s: output = %q, want 4 lines", locale, out)
		}

		if want := []string{
			"1700000000123",
			"1700000000987",
			"1700000000500",
		}; !slices.Equal(
			lines[:3],
			want,
		) {
			t.Fatalf("LC_ALL=%s: synthetic times = %q, want %q", locale, lines[:3], want)
		}

		now, err := strconv.ParseInt(lines[3], 10, 64)
		if err != nil || now < before || now > after {
			t.Fatalf(
				"LC_ALL=%s: live time = %q, want ms within [%d, %d]",
				locale,
				lines[3],
				before,
				after,
			)
		}
	}
}

// zshSuggestFakeZgod answers suggest calls from $ZGOD_TEST_HISTORY in file order. Its --serve
// server logs its pid to serve.pids and ignores SIGHUP. $ZGOD_TEST_SLOW_PREFIX stalls until
// $ZDOTDIR/release exists, then answers $ZGOD_TEST_SLOW_REPLY if set. $ZGOD_TEST_PARTIAL_PREFIX
// writes half a reply, stalls the same way, then writes $ZGOD_TEST_PARTIAL_TAIL and exits
// unless it ends the line. $ZGOD_TEST_CRASH_PREFIX exits; $ZGOD_TEST_DEAF_PREFIX closes stdin
// and answers, so the next write fails before EOF arrives.
const zshSuggestFakeZgod = `#!/bin/sh
[ "$1" = suggest ] || exit 0
shift

lookup() {
    idx=${2:-0}
    n=0
    while IFS= read -r candidate; do
        case $candidate in
            "$1"?*)
                if [ "$n" -eq "$idx" ]; then
                    printf '%s\n' "$candidate"
                    return
                fi
                n=$(( n + 1 ))
                ;;
        esac
    done < "$ZGOD_TEST_HISTORY"
}

wait_for_release() {
    printf '%s\n' "$$" > "$ZDOTDIR/$1.pid"
    while [ ! -e "$ZDOTDIR/release" ]; do sleep 0.02; done
}

serve() {
    trap '' HUP
    printf '%s\n' "$$" >> "$ZDOTDIR/serve.pids"
    while IFS= read -r header; do
        [ -n "$header" ] || continue
        [ "$header" = Q ] && { : > "$ZDOTDIR/quit"; exit 0; }
        set -- $header
        [ "$1" = S ] || exit 1
        seq=$2
        dd bs=1 count="$3" of=/dev/null 2>/dev/null
        prefix=$(dd bs=1 count="$4" 2>/dev/null)
        dd bs=1 count="$5" of=/dev/null 2>/dev/null
        dd bs=1 count="$6" of=/dev/null 2>/dev/null
        idx=$7
        printf '%s\n' "$prefix" >> "$ZGOD_TEST_SUGGEST_LOG"
        if [ "$prefix" = "$ZGOD_TEST_CRASH_PREFIX" ]; then
            exit 3
        fi
        if [ "$prefix" = "$ZGOD_TEST_PARTIAL_PREFIX" ]; then
            printf 'R %s %s' "$seq" "$ZGOD_TEST_PARTIAL_HEAD"
            wait_for_release partial
            printf '%s' "$ZGOD_TEST_PARTIAL_TAIL"
            case $ZGOD_TEST_PARTIAL_TAIL in
                *"
") continue ;;
            esac
            exit 0
        fi
        suggestion=$(lookup "$prefix" "$idx")
        if [ "$prefix" = "$ZGOD_TEST_SLOW_PREFIX" ]; then
            wait_for_release slow
            suggestion=${ZGOD_TEST_SLOW_REPLY:-$suggestion}
        fi
        if [ "$prefix" = "$ZGOD_TEST_DEAF_PREFIX" ]; then
            exec 0<&-
            printf '%s\n' "$$" > "$ZDOTDIR/deaf.pid"
            printf 'R %s %s\n' "$seq" "$suggestion"
            exec sleep 30
        fi
        if [ -n "$suggestion" ]; then
            printf 'R %s %s\n' "$seq" "$suggestion"
        else
            printf 'R %s\n' "$seq"
        fi
    done
}

case " $* " in
    *" --serve "*) serve; exit 0 ;;
esac

prefix=
while [ $# -gt 0 ]; do
    [ "$1" = --prefix ] && { prefix=$2; shift; }
    shift
done
printf '%s\n' "$prefix" >> "$ZGOD_TEST_SUGGEST_LOG"
while IFS= read -r candidate; do
    case $candidate in
        "$prefix"?*) printf '%s\0' "$candidate" ;;
    esac
done < "$ZGOD_TEST_HISTORY"
`

// zshLineDumpWidget appends the line editor state as unit-separated fields.
const zshLineDumpWidget = `__test_dump() {
    local f=$'\x1f' h=$'\x1d'
    local state="$BUFFER$f$CURSOR$f$POSTDISPLAY$f$LASTWIDGET$f$KEYMAP$f${(pj:$h:)region_highlight}"
    print -rn -- "$state"$'\x1e' >> "$ZDOTDIR/dump"
}
zle -N __test_dump
bindkey '^Xd' __test_dump
bindkey -M vicmd '^Xd' __test_dump
`

const (
	keyUp        = "\x1b[A"
	keyDown      = "\x1b[B"
	keyRight     = "\x1b[C"
	keyLeft      = "\x1b[D"
	keyCtrlC     = "\x03"
	keyCtrlU     = "\x15"
	keyCtrlW     = "\x17"
	keyCtrlY     = "\x19"
	keyAltY      = "\x1by"
	keyEnter     = "\r"
	keyDumpState = "\x18d"
)

type zshLineState struct {
	buffer      string
	cursor      int
	postDisplay string
	lastWidget  string
	keymap      string
	highlights  []string
}

func (s zshLineState) String() string {
	return fmt.Sprintf(
		"BUFFER=%q CURSOR=%d POSTDISPLAY=%q LASTWIDGET=%q KEYMAP=%q region_highlight=%q",
		s.buffer, s.cursor, s.postDisplay, s.lastWidget, s.keymap, s.highlights,
	)
}

func (s zshLineState) highlightsWithMemo(memo string) []string {
	var matches []string

	for _, entry := range s.highlights {
		if strings.HasSuffix(entry, "memo="+memo) {
			matches = append(matches, entry)
		}
	}

	return matches
}

type zshPTYOptions struct {
	init          InitOptions
	history       []string
	rcBefore      string
	rcAfter       string
	slowPrefix    string
	slowReply     string
	partialPrefix string
	partialHead   string
	partialTail   string
	crashPrefix   string
	deafPrefix    string
	realZgod      string
}

type zshPTY struct {
	t      *testing.T
	dir    string
	cmd    *exec.Cmd
	exited chan struct{}
	pty    *os.File
	mu     sync.Mutex
	output bytes.Buffer
	dumps  int
}

func startZshPTY(t *testing.T, opts zshPTYOptions) *zshPTY {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("pty tests need a Unix terminal")
	}

	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "zgod")

	files := map[string]string{
		"zgod":    zshSuggestFakeZgod,
		"history": strings.Join(opts.history, "\n") + "\n",
	}

	env := os.Environ()

	if opts.realZgod != "" {
		bin = opts.realZgod
		opts.init.ConfigPath = filepath.Join(dir, "zgod.toml")
		files["zgod.toml"] = fmt.Sprintf("[db]\npath = %q\n", filepath.Join(dir, "history.db"))
		env = slices.DeleteFunc(env, func(entry string) bool {
			return strings.HasPrefix(entry, "ZGOD_") || strings.HasPrefix(entry, "XDG_")
		})
		env = append(env, "XDG_CONFIG_HOME="+dir, "XDG_DATA_HOME="+dir)
	}

	opts.init.BinPath = bin

	initScript, err := InitScript(ShellZsh, opts.init)
	if err != nil {
		t.Fatalf("InitScript(Zsh) error: %v", err)
	}

	files["zgod-init.zsh"] = initScript
	files["rc.zsh"] = strings.Join(
		[]string{
			"PS1='> '",
			opts.rcBefore,
			"source ./zgod-init.zsh",
			zshLineDumpWidget,
			opts.rcAfter,
		},
		"\n",
	)

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.CommandContext(t.Context(), "zsh", "-f", "-i")
	cmd.Dir = dir
	env = append(
		env,
		"HOME="+dir,
		"ZDOTDIR="+dir,
		"TERM=xterm-256color",
		"LC_ALL=C.UTF-8",
		"ZGOD_TEST_HISTORY="+filepath.Join(dir, "history"),
		"ZGOD_TEST_SUGGEST_LOG="+filepath.Join(dir, "suggest.log"),
		"ZGOD_TEST_SLOW_PREFIX="+opts.slowPrefix,
		"ZGOD_TEST_SLOW_REPLY="+opts.slowReply,
		"ZGOD_TEST_PARTIAL_PREFIX="+opts.partialPrefix,
		"ZGOD_TEST_PARTIAL_HEAD="+opts.partialHead,
		"ZGOD_TEST_PARTIAL_TAIL="+opts.partialTail,
		"ZGOD_TEST_CRASH_PREFIX="+opts.crashPrefix,
		"ZGOD_TEST_DEAF_PREFIX="+opts.deafPrefix,
	)
	cmd.Env = env

	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 160})
	if err != nil {
		t.Fatalf("starting zsh in a pty: %v", err)
	}

	session := &zshPTY{t: t, dir: dir, cmd: cmd, exited: make(chan struct{}), pty: terminal}
	readerDone := make(chan struct{})

	go func() {
		defer close(session.exited)

		_ = cmd.Wait()
	}()

	go func() {
		defer close(readerDone)

		buf := make([]byte, 4096)
		for {
			n, err := terminal.Read(buf)

			session.mu.Lock()
			session.output.Write(buf[:n])
			session.mu.Unlock()

			if err != nil {
				return
			}
		}
	}()

	t.Cleanup(func() {
		_ = cmd.Process.Kill()

		<-session.exited

		_ = terminal.Close()

		<-readerDone
	})

	session.send("source rc.zsh" + keyEnter)
	session.waitFor("an empty prompt after loading the init script", func(s zshLineState) bool {
		return s.buffer == ""
	})

	return session
}

func (z *zshPTY) send(keys string) {
	z.t.Helper()

	if _, err := z.pty.WriteString(keys); err != nil {
		z.t.Fatalf("writing %q to pty: %v", keys, err)
	}
}

func (z *zshPTY) transcript() string {
	z.mu.Lock()
	defer z.mu.Unlock()

	return z.output.String()
}

// state presses the dump key and returns the line editor state it recorded.
func (z *zshPTY) state() zshLineState {
	z.t.Helper()

	z.send(keyDumpState)

	deadline := time.Now().Add(5 * time.Second)

	for {
		data, err := os.ReadFile(filepath.Join(z.dir, "dump"))
		if err != nil && !os.IsNotExist(err) {
			z.t.Fatal(err)
		}

		records := strings.Split(string(data), "\x1e")
		records = records[:len(records)-1]

		if len(records) > z.dumps {
			z.dumps = len(records)

			return z.parseState(records[len(records)-1])
		}

		if time.Now().After(deadline) {
			z.t.Fatalf("zsh did not dump its line state\ntranscript:\n%q", z.transcript())
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func (z *zshPTY) parseState(record string) zshLineState {
	z.t.Helper()

	fields := strings.Split(record, "\x1f")
	if len(fields) != 6 {
		z.t.Fatalf("malformed line state %q", record)
	}

	cursor, err := strconv.Atoi(fields[1])
	if err != nil {
		z.t.Fatalf("malformed cursor in %q: %v", record, err)
	}

	state := zshLineState{
		buffer:      fields[0],
		cursor:      cursor,
		postDisplay: fields[2],
		lastWidget:  fields[3],
		keymap:      fields[4],
	}

	if fields[5] != "" {
		state.highlights = strings.Split(fields[5], "\x1d")
	}

	// A fetch result is applied with -f nolast, so it must never become LASTWIDGET.
	if state.lastWidget == "__zgod_suggest_async_apply" {
		z.t.Fatalf("async suggestion replaced LASTWIDGET: %v", state)
	}

	return state
}

func (z *zshPTY) waitFor(description string, ready func(zshLineState) bool) zshLineState {
	z.t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		state := z.state()
		if ready(state) {
			return state
		}

		if time.Now().After(deadline) {
			z.t.Fatalf(
				"timed out waiting for %s; last state: %v\ntranscript:\n%q",
				description,
				state,
				z.transcript(),
			)
		}

		time.Sleep(20 * time.Millisecond)
	}
}

func (z *zshPTY) waitForGhost(buffer string, ghost string) zshLineState {
	z.t.Helper()

	state := z.waitFor(fmt.Sprintf("ghost %q after %q", ghost, buffer), func(s zshLineState) bool {
		return s.buffer == buffer && s.postDisplay == ghost
	})
	z.assertGhostHighlight(state)

	return state
}

// assertGhostHighlight checks the single zgod highlight spans exactly POSTDISPLAY, which zsh
// places after BUFFER in character (not byte) offsets.
func (z *zshPTY) assertGhostHighlight(state zshLineState) {
	z.t.Helper()

	entries := state.highlightsWithMemo("zgod-suggest")
	if state.postDisplay == "" {
		if len(entries) != 0 {
			z.t.Fatalf("no ghost text but zgod highlights remain: %v", state)
		}

		return
	}

	start := utf8.RuneCountInString(state.buffer)
	end := start + utf8.RuneCountInString(state.postDisplay)

	if want := fmt.Sprintf(
		"%d %d fg=8 memo=zgod-suggest",
		start,
		end,
	); !slices.Equal(
		entries,
		[]string{want},
	) {
		z.t.Fatalf("zgod highlights = %q, want [%q]; state: %v", entries, want, state)
	}
}

func (z *zshPTY) assertNoJobNotices() {
	z.t.Helper()

	transcript := z.transcript()
	if notice := regexp.MustCompile(`\[\d+\]\s+[+-]?\s*\d+|terminated|done\s+\S`).
		FindString(transcript); notice != "" {
		z.t.Fatalf("terminal shows job-control output %q\ntranscript:\n%q", notice, transcript)
	}
}

// sendAndWaitForPrompt sends keys that end the line and waits for the next prompt, since zsh
// discards typeahead when a line is interrupted.
func (z *zshPTY) sendAndWaitForPrompt(keys string) {
	z.t.Helper()

	mark := len(z.transcript())
	z.send(keys)
	z.waitForOutput(mark, "\x1b[J> ")
}

var sgrSequence = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// waitForOutput waits for text to be drawn after offset since, ignoring color changes, and
// returns the transcript length to continue from.
func (z *zshPTY) waitForOutput(since int, text string) int {
	z.t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		transcript := z.transcript()
		if strings.Contains(sgrSequence.ReplaceAllString(transcript[since:], ""), text) {
			return len(transcript)
		}

		if time.Now().After(deadline) {
			z.t.Fatalf("terminal never showed %q\ntranscript:\n%q", text, transcript[since:])
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func (z *zshPTY) suggestPrefixes() []string {
	z.t.Helper()

	data, err := os.ReadFile(filepath.Join(z.dir, "suggest.log"))
	if err != nil && !os.IsNotExist(err) {
		z.t.Fatal(err)
	}

	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestZshAutosuggestShowsAsyncGhostTextWithoutBlocking(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history:    []string{"git status --short", "echo héllo wörld-foo bar"},
		slowPrefix: "git s",
	})

	z.send("gi")
	z.waitForGhost("gi", "t status --short")

	// The fetch for "git s" stalls, so the ghost text must come from narrowing the previous
	// suggestion, and the dump key must still be handled while it is in flight.
	z.send("t s")

	state := z.state()
	if state.buffer != "git s" || state.postDisplay != "tatus --short" {
		t.Fatalf("narrowed state = %v, want ghost %q", state, "tatus --short")
	}

	z.assertGhostHighlight(state)

	slowPID := z.waitForFetchPID("slow.pid")

	// The next fetch waits behind the stalled one and is answered once the server catches up.
	z.send(keyCtrlU + "echo h")

	if state = z.state(); state.buffer != "echo h" || state.postDisplay != "" {
		t.Fatalf("while a fetch stalls: state = %v, want no ghost text", state)
	}

	z.release()
	z.waitForGhost("echo h", "éllo wörld-foo bar")

	if pids := z.serverPIDs(); !slices.Equal(pids, []int{slowPID}) {
		t.Fatalf("suggest servers = %v, want only %d kept across canceled fetches", pids, slowPID)
	}

	z.assertNoJobNotices()

	z.assertStderrReachesTerminal()
}

func (z *zshPTY) assertStderrReachesTerminal() {
	z.t.Helper()

	// Closing server fds must never redirect the shell's own stderr to /dev/null. The printed
	// text differs from the typed line the terminal echoes.
	mark := len(z.transcript())
	z.sendAndWaitForPrompt(keyCtrlU + "print -u2 STDERR_$((40 + 2))" + keyEnter)
	z.waitForOutput(mark, "STDERR_42")
}

func (z *zshPTY) release() {
	z.t.Helper()

	if err := os.WriteFile(filepath.Join(z.dir, "release"), nil, 0o600); err != nil {
		z.t.Fatal(err)
	}
}

func (z *zshPTY) serverPIDs() []int {
	z.t.Helper()

	data, err := os.ReadFile(filepath.Join(z.dir, "serve.pids"))
	if err != nil && !os.IsNotExist(err) {
		z.t.Fatal(err)
	}

	var pids []int

	for field := range strings.FieldsSeq(string(data)) {
		pid, err := strconv.Atoi(field)
		if err != nil {
			z.t.Fatalf("malformed server pid %q", field)
		}

		pids = append(pids, pid)
	}

	return pids
}

func (z *zshPTY) waitForServers(count int) []int {
	z.t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		if pids := z.serverPIDs(); len(pids) >= count {
			return pids
		}

		if time.Now().After(deadline) {
			z.t.Fatalf("started %d suggest servers, want %d", len(z.serverPIDs()), count)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// A stale reply that would still fit the current line must not be shown, so the slow fetch
// answers with text that also extends the newer buffer. Keys typed while it stalls queue only
// the latest line.
func TestZshAutosuggestDiscardsStaleReplies(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history:    []string{"git status --short"},
		slowPrefix: "gi",
		slowReply:  "git stale",
	})

	z.send("gi")
	z.waitForFetchPID("slow.pid")

	for _, step := range []struct {
		key    string
		buffer string
	}{{"t", "git"}, {" ", "git "}, {"\x7f", "git"}} {
		z.send(step.key)

		if state := z.state(); state.buffer != step.buffer || state.postDisplay != "" {
			t.Fatalf(
				"while a fetch stalls: state = %v, want %q without ghost text",
				state,
				step.buffer,
			)
		}
	}

	z.release()
	z.waitForGhost("git", " status --short")

	if transcript := z.transcript(); strings.Contains(transcript, "stale") {
		t.Fatalf("stale reply was drawn\ntranscript:\n%q", transcript)
	}

	if prefixes := z.suggestPrefixes(); !slices.Equal(prefixes, []string{"gi", "git"}) {
		t.Fatalf("fetches = %q, want the stalled one and only the latest buffer after it", prefixes)
	}
}

func TestZshAutosuggestRestartsServerAfterItDies(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history:     []string{"git status --short", "ls -la"},
		crashPrefix: "gix",
	})

	z.send("gi")
	z.waitForGhost("gi", "t status --short")

	first := z.waitForServers(1)[0]

	z.send("x")
	z.assertFetchStopped(first)
	z.send(keyCtrlU + "l")
	z.waitForGhost("l", "s -la")

	second := z.waitForServers(2)[1]

	process, err := os.FindProcess(second)
	if err != nil {
		t.Fatal(err)
	}

	if err = process.Kill(); err != nil {
		t.Fatal(err)
	}

	z.assertFetchStopped(second)
	z.send("s")
	z.waitForGhost("ls", " -la")

	if pids := z.waitForServers(3); len(pids) != 3 {
		t.Fatalf("suggest servers = %v, want one restart per death", pids)
	}

	z.assertNoJobNotices()

	z.assertStderrReachesTerminal()
}

// A server that stops reading fails the next write before its exit is noticed, and that same
// keystroke must restart it and still get its suggestion.
func TestZshAutosuggestRestartsServerWhenRequestWriteFails(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history:    []string{"gi deaf", "git status --short"},
		deafPrefix: "gi",
	})

	z.send("gi")
	z.waitForGhost("gi", " deaf")

	deaf := z.waitForFetchPID("deaf.pid")

	t.Cleanup(func() {
		if process, err := os.FindProcess(deaf); err == nil {
			_ = process.Kill()
		}
	})

	z.send("t")
	z.waitForGhost("git", " status --short")

	if pids := z.serverPIDs(); len(pids) != 2 {
		t.Fatalf("suggest servers = %v, want a restart after the failed write", pids)
	}

	z.assertNoJobNotices()
	z.assertStderrReachesTerminal()
}

func TestZshAutosuggestServerExitsWithShell(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{history: []string{"git status --short"}})

	z.send("gi")
	z.waitForGhost("gi", "t status --short")

	server := z.waitForServers(1)[0]

	// A background job inherits the server's input pipe, so only the quit request ends it.
	z.sendAndWaitForPrompt(keyCtrlU + "sleep 30 &! print -r -- $! > sleep.pid" + keyEnter)

	sleeper := z.waitForFetchPID("sleep.pid")

	t.Cleanup(func() {
		if process, err := os.FindProcess(sleeper); err == nil {
			_ = process.Kill()
		}
	})

	z.send("exit" + keyEnter)

	select {
	case <-z.exited:
	case <-time.After(5 * time.Second):
		t.Fatalf("zsh did not exit\ntranscript:\n%q", z.transcript())
	}

	z.assertFetchStopped(server)

	if _, err := os.Stat(filepath.Join(z.dir, "quit")); err != nil {
		t.Fatalf("server never received a quit request: %v", err)
	}

	if strings.Contains(z.transcript(), "running jobs") {
		t.Fatalf("exit warned about jobs\ntranscript:\n%q", z.transcript())
	}
}

// Ctrl-C must end the line even when it lands while a suggestion reply is being handled.
func TestZshAutosuggestKeepsInterruptDuringReply(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git status --short"},
		rcAfter: `sysread() {
    builtin sysread "$@"
    local -i rc=$? i
    if (( rc == 0 )) && [[ ! -e "$ZDOTDIR/reading" ]]; then
        : > "$ZDOTDIR/reading"
        for (( i = 0; i < 1000000; i++ )); do
            [[ -e "$ZDOTDIR/interrupted" ]] && break
        done
    fi
    return $rc
}`,
	})

	z.send("gi")

	deadline := time.Now().Add(5 * time.Second)

	for {
		if _, err := os.Stat(filepath.Join(z.dir, "reading")); err == nil {
			break
		}

		if time.Now().After(deadline) {
			t.Fatalf("no reply was read\ntranscript:\n%q", z.transcript())
		}

		time.Sleep(10 * time.Millisecond)
	}

	mark := len(z.transcript())
	z.send(keyCtrlC)
	// Keep the handler running until the signal has reached the shell.
	time.Sleep(100 * time.Millisecond)

	if err := os.WriteFile(filepath.Join(z.dir, "interrupted"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	z.waitForOutput(mark, "\x1b[J> ")

	if state := z.state(); state.buffer != "" || state.postDisplay != "" {
		t.Fatalf("after ctrl+c: state = %v, want an empty line", state)
	}

	server := z.waitForServers(1)[0]

	z.send("gi")
	z.waitForGhost("gi", "t status --short")

	if pids := z.waitForServers(1); !slices.Equal(pids, []int{server}) {
		t.Fatalf("server pids = %v, want only %d", pids, server)
	}
}

// waitForFetchPID returns the pid a stalling fake fetch wrote to name once it has started.
func (z *zshPTY) waitForFetchPID(name string) int {
	z.t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		data, err := os.ReadFile(filepath.Join(z.dir, name))
		if err == nil && strings.HasSuffix(string(data), "\n") {
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				z.t.Fatalf("malformed fetch pid %q in %s", data, name)
			}

			return pid
		}

		if time.Now().After(deadline) {
			z.t.Fatalf("%s: fetch never started; prefixes: %q", name, z.suggestPrefixes())
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// assertFetchStopped checks a canceled fetch was killed and reaped rather than left
// running or as a zombie.
func (z *zshPTY) assertFetchStopped(pid int) {
	z.t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for {
		// Signal 0 still reaches a zombie, so only a reaped process reports done.
		if !processExists(z.t, pid) {
			return
		}

		if time.Now().After(deadline) {
			z.t.Fatalf("canceled fetch %d still exists", pid)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func processExists(t *testing.T, pid int) bool {
	t.Helper()

	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = process.Release() }()

	err = process.Signal(syscall.Signal(0))
	if errors.Is(err, os.ErrProcessDone) {
		return false
	}

	if err != nil {
		t.Fatalf("checking process %d: %v", pid, err)
	}

	return true
}

func TestZshAutosuggestAcceptKeysOnlyAcceptAtEndOfLine(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git status --short"},
		rcAfter: `bindkey '^[[F' end-of-line
bindkey '^[OF' end-of-line`,
	})

	for _, key := range []struct {
		name     string
		sequence string
	}{
		{"right arrow", keyRight},
		{"right arrow (application mode)", "\x1bOC"},
		{"ctrl+f", "\x06"},
		{"end", "\x1b[F"},
		{"end (application mode)", "\x1bOF"},
		{"ctrl+e", "\x05"},
	} {
		z.send(keyCtrlU + "gi")
		z.waitForGhost("gi", "t status --short")

		z.send(keyLeft + key.sequence)

		state := z.state()
		if state.buffer != "gi" || state.cursor != 2 || state.postDisplay != "t status --short" {
			t.Fatalf(
				"%s before the end of the line: state = %v, want cursor moved to 2 and ghost kept",
				key.name,
				state,
			)
		}

		z.send(key.sequence)

		state = z.state()
		if state.buffer != "git status --short" || state.cursor != len("git status --short") ||
			state.postDisplay != "" {
			t.Fatalf(
				"%s at the end of the line: state = %v, want the full suggestion accepted",
				key.name,
				state,
			)
		}

		z.assertGhostHighlight(state)
	}
}

func TestZshAutosuggestPartialAcceptFollowsWordchars(t *testing.T) {
	history := []string{"echo héllo wörld-foo bar"}

	t.Run("default WORDCHARS", func(t *testing.T) {
		z := startZshPTY(t, zshPTYOptions{
			history: history,
			rcAfter: `stty eof undef 2>/dev/null || true
bindkey '^D' forward-word
bindkey '^[[1;5C' forward-word
bindkey '^[[1;3C' forward-word`,
		})

		z.send("ec")
		z.waitForGhost("ec", "ho héllo wörld-foo bar")

		for _, step := range []struct {
			key    string
			buffer string
			ghost  string
		}{
			{"\x1bf", "echo ", "héllo wörld-foo bar"},
			{"\x1b[1;5C", "echo héllo ", "wörld-foo bar"},
			{"\x1b[1;3C", "echo héllo wörld-foo ", "bar"},
			{"\x04", "echo héllo wörld-foo bar", ""},
		} {
			z.send(step.key)

			state := z.state()
			if state.buffer != step.buffer || state.cursor != utf8.RuneCountInString(step.buffer) ||
				state.postDisplay != step.ghost {
				t.Fatalf(
					"after %q: state = %v, want buffer %q and ghost %q",
					step.key,
					state,
					step.buffer,
					step.ghost,
				)
			}

			z.assertGhostHighlight(state)
		}

		z.send(keyLeft + keyLeft + "\x1bf")

		if state := z.state(); state.cursor != utf8.RuneCountInString("echo héllo wörld-foo bar") {
			t.Fatalf("partial accept without ghost text should move forward a word: %v", state)
		}
	})

	t.Run("mid-line cursor crossing into ghost text", func(t *testing.T) {
		z := startZshPTY(t, zshPTYOptions{history: history})

		z.send("echo h")
		z.waitForGhost("echo h", "éllo wörld-foo bar")

		// Move back to the start of the line: first forward-word stays inside BUFFER.
		z.send("\x01\x1bf")

		state := z.state()
		if state.buffer != "echo h" || state.cursor != 5 ||
			state.postDisplay != "éllo wörld-foo bar" {
			t.Fatalf("mid-line word within buffer: state = %v, want cursor 5 and ghost kept", state)
		}

		// Second forward-word crosses from "h" into ghost text and accepts up to the word end.
		z.send("\x1bf")

		state = z.state()
		if state.buffer != "echo héllo " || state.cursor != utf8.RuneCountInString("echo héllo ") ||
			state.postDisplay != "wörld-foo bar" {
			t.Fatalf(
				"mid-line word crossing into ghost: state = %v, want %q + %q",
				state,
				"echo héllo ",
				"wörld-foo bar",
			)
		}

		z.assertGhostHighlight(state)
	})

	t.Run("empty WORDCHARS", func(t *testing.T) {
		z := startZshPTY(t, zshPTYOptions{history: history, rcAfter: "WORDCHARS=''"})

		z.send("echo héllo ")
		z.waitForGhost("echo héllo ", "wörld-foo bar")
		z.send("\x1bf")

		state := z.state()
		if state.buffer != "echo héllo wörld-" || state.postDisplay != "foo bar" {
			t.Fatalf("state = %v, want the word to stop at '-'", state)
		}

		z.assertGhostHighlight(state)
	})
}

func TestZshAutosuggestNeverRunsGhostText(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history: []string{"print -r -- one two"},
		rcAfter: `preexec_functions+=(__test_preexec)
__test_preexec() { print -r -- "$1" >> "$ZDOTDIR/executed" }`,
	})

	z.send("print -r -- one")
	z.waitForGhost("print -r -- one", " two")
	z.sendAndWaitForPrompt(keyEnter)

	state := z.state()
	if state.buffer != "" || state.postDisplay != "" {
		t.Fatalf("after enter: state = %v, want an empty line", state)
	}

	z.assertGhostHighlight(state)

	z.send("print -r -- on")
	z.waitForGhost("print -r -- on", "e two")
	z.sendAndWaitForPrompt(keyCtrlC)

	state = z.state()
	if state.buffer != "" || state.postDisplay != "" {
		t.Fatalf("after ctrl+c: state = %v, want an empty line", state)
	}

	z.assertGhostHighlight(state)

	executed, err := os.ReadFile(filepath.Join(z.dir, "executed"))
	if err != nil {
		t.Fatal(err)
	}

	if got := string(executed); got != "print -r -- one\n" {
		t.Fatalf("executed commands = %q, want only the typed command", got)
	}

	if strings.Contains(z.transcript(), "one two\r\n") {
		t.Fatalf("ghost text reached command output\ntranscript:\n%q", z.transcript())
	}
}

func TestZshAutosuggestUpArrowClearsGhostAndNavigates(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{history: []string{"ls -la", "ls -l"}})

	z.send("ls")
	z.waitForGhost("ls", " -la")
	z.send(keyUp)

	state := z.state()
	if state.buffer != "ls -la" || state.postDisplay != "" {
		t.Fatalf("after up: state = %v, want first match without ghost text", state)
	}

	z.assertGhostHighlight(state)

	z.send(keyCtrlU + "ls")
	z.waitForGhost("ls", " -la")
	z.send(keyUp + keyUp)

	state = z.state()
	if state.buffer != "ls -l" || state.postDisplay != "" ||
		state.lastWidget != "__zgod_up_widget" {
		t.Fatalf("after up twice: state = %v, want second match without ghost text", state)
	}

	z.assertGhostHighlight(state)
	z.assertNoJobNotices()
}

func TestZshAutosuggestUpDownFallsBackToNativeHistory(t *testing.T) {
	t.Run("missing binary falls back to native history", func(t *testing.T) {
		z := startZshPTY(t, zshPTYOptions{
			rcAfter: `print -s "native one"
print -s "native two"
__zgod_bin="$PWD/no-such-zgod"`,
		})

		z.send(keyUp)

		state := z.state()
		if state.buffer != "native two" || state.lastWidget != "__zgod_up_widget" {
			t.Fatalf("after first up: state = %v, want native two", state)
		}

		z.send(keyUp)

		state = z.state()
		if state.buffer != "native one" {
			t.Fatalf("after second up: state = %v, want native one", state)
		}

		z.send(keyDown)

		state = z.state()
		if state.buffer != "native two" || state.lastWidget != "__zgod_down_widget" {
			t.Fatalf("after down: state = %v, want native two", state)
		}

		z.assertNoJobNotices()
	})

	t.Run("empty zgod suggestions fall back to native history", func(t *testing.T) {
		z := startZshPTY(t, zshPTYOptions{
			history: []string{"ls -la"},
			rcAfter: `print -s "other first"
print -s "other second"`,
		})

		z.send("other")
		z.send(keyUp)

		state := z.state()
		if state.buffer != "other second" || state.lastWidget != "__zgod_up_widget" {
			t.Fatalf("after first up: state = %v, want other second", state)
		}

		z.send(keyUp)

		state = z.state()
		if state.buffer != "other first" {
			t.Fatalf("after second up: state = %v, want other first", state)
		}

		z.send(keyDown)

		state = z.state()
		if state.buffer != "other second" || state.lastWidget != "__zgod_down_widget" {
			t.Fatalf("after down: state = %v, want other second", state)
		}

		z.assertNoJobNotices()
	})
}

func TestZshAutosuggestPreservesOtherHighlighters(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git status --short"},
		rcBefore: `autoload -Uz add-zle-hook-widget
__test_hl() {
    region_highlight=(${region_highlight:#*memo=zsh-hl})
    [[ -n $BUFFER ]] && region_highlight+=("0 1 bold,memo=zsh-hl")
}
zle -N __test_hl
add-zle-hook-widget line-pre-redraw __test_hl`,
	})

	const otherHighlight = "0 1 bold memo=zsh-hl"

	z.send("gi")

	state := z.waitForGhost("gi", "t status --short")
	if got := state.highlightsWithMemo("zsh-hl"); !slices.Equal(got, []string{otherHighlight}) {
		t.Fatalf("zsh-hl highlights with ghost text = %q, want [%q]", got, otherHighlight)
	}

	z.send("x")

	state = z.waitFor("ghost text cleared", func(s zshLineState) bool {
		return s.buffer == "gix" && s.postDisplay == ""
	})
	z.assertGhostHighlight(state)

	if got := state.highlightsWithMemo("zsh-hl"); !slices.Equal(got, []string{otherHighlight}) {
		t.Fatalf("zsh-hl highlights after clearing = %q, want [%q]", got, otherHighlight)
	}
}

// The dump key is itself a widget and would reset the kill state, so this test watches the
// terminal for each fetch result instead.
func TestZshAutosuggestKeepsKillAndYankState(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{history: []string{"aaa xyz", "aaa bbb ccc"}})

	mark := len(z.transcript())

	z.send("zzz" + keyCtrlU + "aaa bbb")
	mark = z.waitForOutput(mark, " ccc")
	z.send(keyCtrlW)
	mark = z.waitForOutput(mark, "xyz")
	z.send(keyCtrlW + keyCtrlY)
	z.waitForOutput(mark, " ccc")
	z.send(keyAltY)

	if state := z.state(); state.buffer != "zzz" {
		t.Fatalf(
			"kills split or yank-pop refused after fetch results: state = %v, want the earlier kill",
			state,
		)
	}
}

// A miss with no ghost text on screen must not run a widget, which would reset the kill
// state of user widgets zgod cannot carry it over for.
func TestZshAutosuggestMissKeepsCustomKillState(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		rcAfter: `__test_kill() { zle backward-kill-word; zle -f kill }
zle -N __test_kill
bindkey '^Xk' __test_kill`,
	})

	z.send("aaa bbb ccc" + "\x18k")
	z.waitForFetchOf("aaa bbb ")
	z.send("\x18k" + keyCtrlY)

	if state := z.state(); state.buffer != "aaa bbb ccc" {
		t.Fatalf(
			"consecutive kills split by a fetch miss: state = %v, want %q",
			state,
			"aaa bbb ccc",
		)
	}
}

func TestZshAutosuggestWaitsForCompleteReplyWithoutBlocking(t *testing.T) {
	for _, test := range []struct {
		name    string
		tail    string
		ghost   string
		servers int
	}{
		{"line completed after a stall", "Z\n", "XYZ", 1},
		{"server exited without a newline", "Z", "", 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			z := startZshPTY(t, zshPTYOptions{
				history:       []string{"abc def"},
				partialPrefix: "ab",
				partialHead:   "abXY",
				partialTail:   test.tail,
			})

			z.send("ab")
			pid := z.waitForFetchPID("partial.pid")

			// The server has written half a line and stalls, so keys must still be handled
			// and the fragment must not be shown.
			if state := z.state(); state.buffer != "ab" || state.postDisplay != "" {
				t.Fatalf("while the reply is partial: state = %v, want no ghost text", state)
			}

			z.release()

			if test.ghost != "" {
				z.waitForGhost("ab", test.ghost)
			} else {
				z.assertFetchStopped(pid)

				state := z.state()
				if state.buffer != "ab" || state.postDisplay != "" {
					t.Fatalf("after an unterminated reply: state = %v, want no ghost text", state)
				}

				z.assertGhostHighlight(state)
			}

			z.send("c")
			z.waitForGhost("abc", " def")

			if pids := z.serverPIDs(); len(pids) != test.servers {
				t.Fatalf("suggest servers = %v, want %d", pids, test.servers)
			}
		})
	}
}

func TestZshAutosuggestLeavesForeignPostdisplayAlone(t *testing.T) {
	const foreign = " [foreign]"

	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git status --short"},
		rcAfter: `__test_foreign() { POSTDISPLAY=" [foreign]" }
zle -N __test_foreign
bindkey '^Xf' __test_foreign`,
	})

	assertForeign := func(step string, buffer string) {
		t.Helper()

		state := z.state()
		if state.buffer != buffer || state.postDisplay != foreign {
			t.Fatalf(
				"%s: state = %v, want buffer %q and the foreign POSTDISPLAY",
				step,
				state,
				buffer,
			)
		}

		if entries := state.highlightsWithMemo("zgod-suggest"); len(entries) != 0 {
			t.Fatalf("%s: foreign POSTDISPLAY styled as ghost text: %v", step, state)
		}
	}

	z.send("gi")
	z.waitForGhost("gi", "t status --short")
	z.send("\x18f")
	assertForeign("after another widget set it", "gi")

	for _, key := range []struct {
		name     string
		sequence string
	}{
		{"right arrow", keyRight},
		{"ctrl+e", "\x05"},
		{"alt+f", "\x1bf"},
	} {
		z.send(key.sequence)
		assertForeign(key.name+" at the end of the line", "gi")
	}

	// "git" has a matching suggestion and "gitx" does not.
	for _, buffer := range []string{"git", "gitx"} {
		z.send(buffer[len(buffer)-1:])
		z.waitForFetchOf(buffer)
		assertForeign("after the fetch for "+strconv.Quote(buffer), buffer)
	}

	z.send("\x12")
	assertForeign("after the search widget cleared suggestions", "gitx")
}

// waitForFetchOf waits until a fetch for prefix has run, then gives its reply time to land.
func (z *zshPTY) waitForFetchOf(prefix string) {
	z.t.Helper()

	deadline := time.Now().Add(5 * time.Second)

	for !slices.Contains(z.suggestPrefixes(), prefix) {
		if time.Now().After(deadline) {
			z.t.Fatalf("no fetch for %q; prefixes: %q", prefix, z.suggestPrefixes())
		}

		time.Sleep(10 * time.Millisecond)
	}

	time.Sleep(200 * time.Millisecond)
}

func TestZshAutosuggestWorksInViCommandMode(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history:  []string{"git status --short"},
		rcBefore: "bindkey -v",
	})

	z.send("gi")
	z.waitForGhost("gi", "t status --short")
	z.send("\x1b")

	state := z.waitFor("vi command mode", func(s zshLineState) bool {
		return s.keymap == "vicmd"
	})
	if state.buffer != "gi" || state.cursor != 1 || state.postDisplay != "t status --short" {
		t.Fatalf("in vi command mode: state = %v, want ghost kept", state)
	}

	z.assertGhostHighlight(state)

	// Moving left keeps ghost; '$' moves to end without accepting; second '$' accepts.
	z.send("h$")

	state = z.state()
	if state.buffer != "gi" || state.cursor != 1 || state.postDisplay != "t status --short" {
		t.Fatalf("vi '$' before end: state = %v, want cursor 1 and ghost kept", state)
	}

	z.send("w")

	state = z.state()
	if state.buffer != "git s" || state.postDisplay != "tatus --short" {
		t.Fatalf("vi 'w' partial accept: state = %v, want %q + %q", state, "git s", "tatus --short")
	}

	// 'A' accepts the rest and enters insert mode at EOL.
	z.send("A")

	state = z.state()
	if state.buffer != "git status --short" || state.postDisplay != "" || state.keymap != "main" {
		t.Fatalf("vi 'A' accept: state = %v, want full command in insert mode", state)
	}

	z.assertGhostHighlight(state)
}

func TestZshAutosuggestHistoryClearAndPostCompletion(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git checkout master"},
		rcBefore: `expand-or-complete() {
    LBUFFER="git check"
    CURSOR=${#LBUFFER}
}
zle -N expand-or-complete
fzf-tab-complete() {
    print -r -- "during:$POSTDISPLAY" > "$ZDOTDIR/during_complete"
    zle expand-or-complete
}
zle -N fzf-tab-complete`,
		rcAfter: `bindkey '^Xt' fzf-tab-complete`,
	})

	// Run a command so up-line-or-history (^P) has a history item to recall.
	z.sendAndWaitForPrompt("print -r -- prev" + keyEnter)
	z.send("git c")
	z.waitForGhost("git c", "heckout master")

	z.send("\x10")

	state := z.state()
	if state.buffer != "print -r -- prev" || state.postDisplay != "" {
		t.Fatalf("after ^P (up-line-or-history): state = %v, want ghost cleared", state)
	}

	// Completing via fzf-tab-complete clears ghost text before running, then resumes after.
	z.send(keyCtrlU + "git c")
	z.waitForGhost("git c", "heckout master")
	z.send("\x18t")
	z.waitForGhost("git check", "out master")

	during, err := os.ReadFile(filepath.Join(z.dir, "during_complete"))
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.TrimSpace(string(during)); got != "during:" {
		t.Fatalf("POSTDISPLAY during fzf-tab-complete = %q, want empty", got)
	}
}

func TestZshAutosuggestResumesAfterRegionDeactivates(t *testing.T) {
	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git status --short"},
		rcAfter: "bindkey '^Xr' deactivate-region",
	})

	z.send("gi")
	z.waitForGhost("gi", "t status --short")
	z.send("\x00")

	state := z.state()
	if state.buffer != "gi" || state.postDisplay != "" {
		t.Fatalf("with an active region: state = %v, want no ghost text", state)
	}

	z.assertGhostHighlight(state)
	z.send("\x18r")
	z.waitForGhost("gi", "t status --short")
}

// Keys typed during incremental search end the search, so a redraw hook records the line
// editor state instead of the dump key.
func TestZshAutosuggestStaysHiddenDuringIncrementalSearch(t *testing.T) {
	const searched = "print -r -- git stash"

	z := startZshPTY(t, zshPTYOptions{
		history: []string{"git status --short", searched + " list"},
		rcAfter: `__test_redraw() {
    # A state dump's redraw is written after the dump, racing the redraw count taken there.
    [[ $LASTWIDGET == __test_dump ]] && return
    print -rn -- "$BUFFER"$'\x1f'"$POSTDISPLAY"$'\x1e' >> "$ZDOTDIR/redraws"
}
zle -N __test_redraw
add-zle-hook-widget line-pre-redraw __test_redraw
bindkey '^Xs' history-incremental-search-backward`,
	})

	z.sendAndWaitForPrompt(searched + keyEnter)
	z.send("gi")
	z.waitForGhost("gi", "t status --short")

	fetches := len(z.suggestPrefixes())
	start := len(z.redraws())

	z.send("\x18s" + "stash")

	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(z.redraws()[start:], [2]string{searched, ""}) &&
		!slices.Contains(z.redraws()[start:], [2]string{searched, " list"}) {
		if time.Now().After(deadline) {
			t.Fatalf(
				"incremental search never matched %q; redraws: %q",
				searched,
				z.redraws()[start:],
			)
		}

		time.Sleep(10 * time.Millisecond)
	}

	// Leave time for a fetch of the matched line to answer before ending the search.
	time.Sleep(300 * time.Millisecond)

	during := z.redraws()[start:]

	z.send("\x07")
	z.waitForGhost("gi", "t status --short")

	for _, redraw := range during {
		if redraw[1] != "" {
			t.Fatalf("ghost text during incremental search: redraws %q", during)
		}
	}

	if prefixes := z.suggestPrefixes()[fetches:]; slices.Contains(prefixes, searched) {
		t.Fatalf("fetched suggestions during incremental search: %q", prefixes)
	}
}

func (z *zshPTY) redraws() [][2]string {
	z.t.Helper()

	data, err := os.ReadFile(filepath.Join(z.dir, "redraws"))
	if err != nil && !os.IsNotExist(err) {
		z.t.Fatal(err)
	}

	var redraws [][2]string

	for record := range strings.SplitSeq(string(data), "\x1e") {
		if buffer, postDisplay, ok := strings.Cut(record, "\x1f"); ok {
			redraws = append(redraws, [2]string{buffer, postDisplay})
		}
	}

	return redraws
}

var zshErrorText = regexp.MustCompile(
	`zsh:|zle:|not found|no such|add-zle-hook-widget|bad (option|pattern|math)`,
)

// The real server must see commands the shell records after it started, rank by a cwd with
// spaces and multibyte characters, and exit with the shell.
func TestZshAutosuggestWithRealZgodServer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pty tests need a Unix terminal")
	}

	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("zsh not available")
	}

	bin := filepath.Join(t.TempDir(), "zgod")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "github.com/zigai/zgod").
		CombinedOutput(); err != nil {
		t.Fatalf("building zgod: %v\n%s", err, out)
	}

	z := startZshPTY(t, zshPTYOptions{realZgod: bin})

	// The first eligible redraw starts the server, before any command is recorded.
	z.send("zz")
	z.state()
	z.sendAndWaitForPrompt(keyCtrlU + "print -r -- $__zgod_suggest_pid > server.pid" + keyEnter)

	server := z.waitForFetchPID("server.pid")

	cmdline, err := exec.CommandContext(t.Context(), "ps", "-o", "args=", "-p", strconv.Itoa(server)).
		Output()
	if err != nil || !strings.Contains(string(cmdline), " suggest --serve ") {
		t.Fatalf("server %d cmdline = %q (%v), want zgod suggest --serve", server, cmdline, err)
	}

	for _, line := range []string{
		"mkdir -p 'a dir/é ü' other && cd 'a dir/é ü'",
		"print -r -- héllo wörld",
		"cd ../../other",
		"print -r -- héllo zebra",
		"cd '../a dir/é ü'",
	} {
		z.sendAndWaitForPrompt(line + keyEnter)
	}

	z.send("print -r -- hé")
	z.waitForGhost("print -r -- hé", "llo wörld")
	z.send(keyCtrlU + "print -r -- héllo z")
	z.waitForGhost("print -r -- héllo z", "ebra")

	// Terminal signals meant for the line or a foreground shell loop must not reach the server.
	z.sendAndWaitForPrompt(keyCtrlC)

	mark := len(z.transcript())
	z.send(`while :; do print -r -- "$((40 + 2))" > "$ZDOTDIR/loop"; done` + keyEnter)
	z.waitForFetchPID("loop")
	z.send("\x1a\x1c" + keyCtrlC)
	z.waitForOutput(mark, "\x1b[J> ")
	z.send("print -r -- hé")
	z.waitForGhost("print -r -- hé", "llo wörld")
	z.send(keyCtrlU)

	z.assertNoJobNotices()
	z.assertStderrReachesTerminal()

	z.sendAndWaitForPrompt(
		`print -r -- $__zgod_suggest_pid > "$ZDOTDIR/server-after.pid"` + keyEnter,
	)

	if after := z.waitForFetchPID("server-after.pid"); after != server {
		t.Fatalf("server pid changed from %d to %d; want one server for the session", server, after)
	}

	z.send("exit" + keyEnter)

	select {
	case <-z.exited:
	case <-time.After(5 * time.Second):
		t.Fatalf("zsh did not exit\ntranscript:\n%q", z.transcript())
	}

	z.assertFetchStopped(server)
}

func TestZshAutosuggestStaysOffWhenDisabledOrUnsupported(t *testing.T) {
	for _, test := range []struct {
		name string
		opts zshPTYOptions
	}{
		{"disabled by config", zshPTYOptions{init: InitOptions{DisableAutosuggest: true}}},
		{"zsh older than 5.9", zshPTYOptions{rcBefore: "ZSH_VERSION=5.8"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.opts.history = []string{"git status --short"}
			z := startZshPTY(t, test.opts)

			z.sendAndWaitForPrompt(
				`print -r -- ${+widgets[__zgod_suggest_pre_redraw]} ${+functions[__zgod_suggest_fetch]} > hooks` +
					keyEnter,
			)

			hooks, err := os.ReadFile(filepath.Join(z.dir, "hooks"))
			if err != nil {
				t.Fatal(err)
			}

			if got := string(hooks); got != "0 0\n" {
				t.Fatalf("autosuggest widget and functions defined = %q, want %q", got, "0 0\n")
			}

			z.send("gi")

			if state := z.state(); state.buffer != "gi" || state.postDisplay != "" {
				t.Fatalf("after typing: state = %v, want no ghost text", state)
			}

			z.send(keyUp)

			if state := z.state(); state.buffer != "git status --short" {
				t.Fatalf("up arrow: state = %v, want the history match", state)
			}

			if prefixes := z.suggestPrefixes(); !slices.Equal(prefixes, []string{"gi"}) {
				t.Fatalf("suggest calls = %q, want only the up arrow lookup", prefixes)
			}

			if problem := zshErrorText.FindString(z.transcript()); problem != "" {
				t.Fatalf("terminal shows error %q\ntranscript:\n%q", problem, z.transcript())
			}
		})
	}
}

type fishRunOptions struct {
	args   []string
	script string
}

func runFishRecording(t *testing.T, opts fishRunOptions, records int) []capturedRecord {
	t.Helper()

	if _, err := exec.LookPath("fish"); err != nil {
		t.Skip("fish not available")
	}

	tempDir := t.TempDir()
	captureDir := filepath.Join(tempDir, "captures")
	installRecordCaptureScript(t, tempDir)

	if err := os.Mkdir(captureDir, 0o755); err != nil {
		t.Fatal(err)
	}

	initScript, err := InitScript(ShellFish, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(Fish) error: %v", err)
	}

	if err := os.WriteFile(
		filepath.Join(tempDir, "init.fish"),
		[]byte(initScript),
		0o644,
	); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// --no-config would imply private mode, so isolate configuration through the environment.
	cmd := exec.CommandContext(ctx, "fish", append(opts.args, "-c", opts.script)...)
	cmd.Dir = tempDir
	cmd.Env = append(
		os.Environ(),
		"HOME="+tempDir,
		"XDG_CONFIG_HOME="+tempDir,
		"PATH="+tempDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TERM=dumb",
		"ZGOD_CAPTURE_DIR="+captureDir,
	)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fish execution failed: %v\n%s", err, out)
	}

	if len(out) != 0 {
		t.Fatalf("fish printed unexpected output: %s", out)
	}

	return waitForCapturedRecords(t, captureDir, records)
}

func TestFishInitScriptRecordsCommands(t *testing.T) {
	large := strings.Repeat("y", 200_000)
	multiline := "-dash first\n  'quoted' \\ $HOME"

	records := runFishRecording(t, fishRunOptions{script: `
source init.fish
emit fish_preexec 'echo fish_test'
false
emit fish_postexec 'echo fish_test'
set -l large (string repeat -n 200000 y)
emit fish_preexec "$large"
emit fish_postexec "$large"
set -l multiline "-dash first
  'quoted' \\ \$HOME"
emit fish_preexec "$multiline"
emit fish_postexec "$multiline"
`}, 3)

	record := capturedRecordByCommand(t, records, "echo fish_test")
	if record.flags["--exit-code"] != "1" || record.flags["--command-stdin"] != "true" {
		t.Fatalf("record flags = %v, want exit code 1 and stdin command", record.flags)
	}

	capturedRecordByCommand(t, records, large)
	capturedRecordByCommand(t, records, multiline)
}

func TestFishInitScriptKeepsMillisecondStartOrder(t *testing.T) {
	before := time.Now().UnixMilli()
	records := runFishRecording(t, fishRunOptions{script: `
source init.fish
set -g CMD_DURATION 0
emit fish_preexec first
emit fish_postexec first
command sleep 0.05
set -g CMD_DURATION 40
emit fish_preexec second
emit fish_postexec second
`}, 2)
	after := time.Now().UnixMilli()

	first := capturedInt(t, capturedRecordByCommand(t, records, "first"), "--ts")
	second := capturedInt(t, capturedRecordByCommand(t, records, "second"), "--ts")

	if first < before-1000 || first > after {
		t.Fatalf("first start = %d, want near [%d, %d]", first, before, after)
	}

	if second < first {
		t.Fatalf("second start %d precedes first start %d", second, first)
	}
}

func TestFishInitScriptDefaultsMissingDuration(t *testing.T) {
	records := runFishRecording(t, fishRunOptions{script: `
source init.fish
set -e CMD_DURATION
emit fish_preexec 'echo no-duration'
emit fish_postexec 'echo no-duration'
`}, 1)

	if got := records[0].flags["--duration"]; got != "0" {
		t.Fatalf("duration = %q, want 0", got)
	}
}

func TestFishInitScriptSkipsPrivateMode(t *testing.T) {
	records := runFishRecording(t, fishRunOptions{args: []string{"--private"}, script: `
source init.fish
emit fish_preexec 'echo private'
emit fish_postexec 'echo private'
set -e fish_private_mode
emit fish_preexec 'echo public'
emit fish_postexec 'echo public'
`}, 1)

	if records[0].command != "echo public" {
		t.Fatalf("recorded %q, want only the public command", records[0].command)
	}
}

func TestFishInitScriptReSourcingKeepsSession(t *testing.T) {
	records := runFishRecording(t, fishRunOptions{script: `
source init.fish
emit fish_preexec one
emit fish_postexec one
source init.fish
emit fish_preexec two
emit fish_postexec two
`}, 2)

	one := capturedRecordByCommand(t, records, "one").flags["--session"]
	two := capturedRecordByCommand(t, records, "two").flags["--session"]

	if one == "" || one != two {
		t.Fatalf("sessions = %q and %q, want the same session", one, two)
	}
}

func TestInitScriptWithConfig(t *testing.T) {
	opts := InitOptions{ConfigPath: "/custom/config.toml"}
	for _, s := range []Shell{ShellZsh, ShellBash, ShellFish, ShellPowerShell, ShellPwsh} {
		script, err := InitScript(s, opts)
		if err != nil {
			t.Errorf("InitScript(%v) error: %v", s, err)
			continue
		}

		if !strings.Contains(script, "ZGOD_CONFIG") {
			t.Errorf("InitScript(%v) output doesn't contain 'ZGOD_CONFIG'", s)
		}

		if !strings.Contains(script, "/custom/config.toml") {
			t.Errorf("InitScript(%v) output doesn't contain config path", s)
		}
	}
}

func TestInitScriptEscapesConfigPath(t *testing.T) {
	tests := []struct {
		name       string
		shell      Shell
		configPath string
		want       string
	}{
		{
			name:       "bash",
			shell:      ShellBash,
			configPath: `/tmp/o'hare$cfg`,
			want:       `export ZGOD_CONFIG='/tmp/o'\''hare$cfg'`,
		},
		{
			name:       "zsh",
			shell:      ShellZsh,
			configPath: `/tmp/o'hare$cfg`,
			want:       `export ZGOD_CONFIG='/tmp/o'\''hare$cfg'`,
		},
		{
			name:       "fish",
			shell:      ShellFish,
			configPath: `/tmp/$HOME"cfg`,
			want:       `set -gx ZGOD_CONFIG "/tmp/\$HOME\"cfg"`,
		},
		{
			name:       shellNamePowerShell,
			shell:      ShellPowerShell,
			configPath: `C:\tmp\o'hare`,
			want:       `$env:ZGOD_CONFIG = 'C:\tmp\o''hare'`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			script, err := InitScript(tt.shell, InitOptions{ConfigPath: tt.configPath})
			if err != nil {
				t.Fatalf("InitScript(%v) error: %v", tt.shell, err)
			}

			if !strings.Contains(script, tt.want) {
				t.Fatalf("InitScript(%v) output doesn't contain %q", tt.shell, tt.want)
			}
		})
	}
}

func runPowerShellRecording(t *testing.T, body string, records int) ([]capturedRecord, string) {
	t.Helper()

	psBin, err := findPowerShell()
	if err != nil {
		t.Skip("powershell not available")
	}

	tempDir := t.TempDir()
	captureDir := filepath.Join(tempDir, "captures")
	installFakeZgod(t, tempDir)

	if err := os.Mkdir(captureDir, 0o755); err != nil {
		t.Fatal(err)
	}

	initScript, err := InitScript(ShellPowerShell, InitOptions{BinPath: "zgod"})
	if err != nil {
		t.Fatalf("InitScript(PowerShell) error: %v", err)
	}

	initPath := filepath.Join(tempDir, "zgod-init.ps1")
	if err := os.WriteFile(initPath, []byte(initScript), 0o644); err != nil {
		t.Fatal(err)
	}

	script := strings.NewReplacer("$ZGOD_INIT", powerShellQuote(initPath), "$PWSH", powerShellQuote(psBin)).
		Replace(body)
	scriptContent := fmt.Sprintf(`
$env:PATH = %s + [System.IO.Path]::PathSeparator + $env:PATH
$env:ZGOD_CAPTURE_DIR = %s
%s
`, powerShellQuote(tempDir), powerShellQuote(captureDir), script)

	output := runPowerShellScript(t, scriptContent)

	return waitForCapturedRecords(t, captureDir, records), output
}

func TestPowerShellInitScriptTracksPowerShellFailures(t *testing.T) {
	records, output := runPowerShellRecording(t, `
. $ZGOD_INIT
__zgod_preexec "native 42 first"
& $PWSH -NoProfile -NonInteractive -Command "exit 42"
__zgod_postexec
__zgod_preexec "native 42 second"
& $PWSH -NoProfile -NonInteractive -Command "exit 42"
__zgod_postexec
__zgod_preexec "native 130"
& $PWSH -NoProfile -NonInteractive -Command "exit 130"
__zgod_postexec
__zgod_preexec "Get-Item missing"
Get-Item -LiteralPath ([System.IO.Path]::Combine($PWD.Path, "missing")) -ErrorAction SilentlyContinue
__zgod_postexec
__zgod_preexec 'Write-Output "last=$LASTEXITCODE"'
Write-Output "last=$LASTEXITCODE"
__zgod_postexec
`, 5)

	for command, want := range map[string]string{
		"native 42 first":                   "42",
		"native 42 second":                  "42",
		"native 130":                        "130",
		"Get-Item missing":                  "1",
		`Write-Output "last=$LASTEXITCODE"`: "0",
	} {
		if got := capturedRecordByCommand(t, records, command).flags["--exit-code"]; got != want {
			t.Fatalf("%q exit code = %q, want %q", command, got, want)
		}
	}

	if !strings.Contains(output, "last=130") {
		t.Fatalf("output %q does not show the untouched $LASTEXITCODE", output)
	}
}

func TestPowerShellInitScriptRecordsExactCommandThroughStdin(t *testing.T) {
	large := strings.Repeat("z", 200_000)
	multiline := "Write-Output \"a b\" \\\\server\\share\\\n'ünï' -- zgod"

	records, _ := runPowerShellRecording(t, `
. $ZGOD_INIT
__zgod_preexec ('z' * 200000)
__zgod_postexec
__zgod_preexec @'
Write-Output "a b" \\server\share\
'ünï' -- zgod
'@
__zgod_postexec
__zgod_preexec "zgod stats"
__zgod_postexec
`, 3)

	for _, command := range []string{large, multiline, "zgod stats"} {
		record := capturedRecordByCommand(t, records, command)
		if record.flags["--command-stdin"] != "true" || record.flags["--command"] != "" {
			t.Fatalf("record flags = %v, want command passed through stdin", record.flags)
		}
	}
}

func TestPowerShellInitScriptRecordsMeasuredDuration(t *testing.T) {
	before := time.Now().UnixMilli()
	records, _ := runPowerShellRecording(t, `
. $ZGOD_INIT
__zgod_preexec "Start-Sleep"
Start-Sleep -Milliseconds 300
__zgod_postexec
`, 1)
	after := time.Now().UnixMilli()

	start := capturedInt(t, records[0], "--ts")
	if start < before || start > after {
		t.Fatalf("start = %d, want within [%d, %d]", start, before, after)
	}

	if durationMS := capturedInt(
		t,
		records[0],
		"--duration",
	); durationMS < 300 ||
		durationMS > after-start {
		t.Fatalf("duration = %d, want between 300 and %d", durationMS, after-start)
	}
}

const powerShellReadLineStubs = `
function Get-Module {
    param($Name)
    if ($Name -eq "PSReadLine") { return [PSCustomObject]@{ Name = "PSReadLine" } }
    return $null
}
function Set-PSReadLineKeyHandler { param($Chord, $ScriptBlock) }
function Set-PSReadLineOption { param($AddToHistoryHandler) }
`

func TestPowerShellInitScriptReSourcingKeepsSessionAndPrompt(t *testing.T) {
	records, output := runPowerShellRecording(t, powerShellReadLineStubs+`
function prompt { "user-prompt success=$?" }
. $ZGOD_INIT
__zgod_preexec "first"
__zgod_postexec
. $ZGOD_INIT
__zgod_preexec "Get-Item missing"
Get-Item -LiteralPath ([System.IO.Path]::Combine($PWD.Path, "missing")) -ErrorAction SilentlyContinue
prompt
`, 2)

	first := capturedRecordByCommand(t, records, "first").flags["--session"]
	if second := capturedRecordByCommand(t, records, "Get-Item missing").flags["--session"]; first == "" ||
		first != second {
		t.Fatalf("sessions = %q and %q, want the same session", first, second)
	}

	if strings.TrimSpace(output) != "user-prompt success=False" {
		t.Fatalf("prompt output = %q, want the original prompt once with the failed status", output)
	}
}

func TestInstantExecutePathsRecordSelectedCommand(t *testing.T) {
	t.Run("bash", testInstantExecutePathsBash)
	t.Run(shellNamePowerShell, testInstantExecutePathsPowerShell)
}

func testInstantExecutePathsBash(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		command:      "__zgod_search",
		searchResult: "execute\necho instant_ran",
	})

	if !strings.Contains(result.output, "instant_ran") {
		t.Fatalf("output %q does not contain instant_ran", result.output)
	}

	if !slices.Equal(result.recorded, []string{"echo instant_ran"}) {
		t.Fatalf("recorded = %q, want [\"echo instant_ran\"]", result.recorded)
	}
}

func powerShellReadLineAssembly(t *testing.T) string {
	t.Helper()

	psBin, err := findPowerShell()
	if err != nil {
		t.Skip("powershell not available")
	}

	assemblyPath := filepath.Join(t.TempDir(), "psreadline-test.dll")
	compileScript := fmt.Sprintf(`
$source = @'
namespace Microsoft.PowerShell {
    public class PSConsoleReadLine {
        public static void GetBufferState(out string input, out int cursor) {
            input = "";
            cursor = 0;
        }
        public static void RevertLine() {}
        public static void Insert(string s) {}
    }
}
'@
Add-Type -TypeDefinition $source -OutputAssembly %s -ErrorAction Stop
`, powerShellQuote(assemblyPath))

	compile := exec.CommandContext(
		t.Context(),
		psBin,
		"-NoProfile",
		"-NonInteractive",
		"-Command",
		compileScript,
	)
	if output, compileErr := compile.CombinedOutput(); compileErr != nil {
		t.Fatalf("compiling PowerShell test assembly: %v\n%s", compileErr, output)
	}

	return "Add-Type -Path " + powerShellQuote(assemblyPath) + "\n"
}

func testInstantExecutePathsPowerShell(t *testing.T) {
	stubs := powerShellReadLineAssembly(t) + powerShellReadLineStubs

	records, output := runPowerShellRecording(t, stubs+`
. $ZGOD_INIT
__zgod_search
`, 1)
	if !strings.Contains(output, "instant_ps_ran") {
		t.Fatalf("output %q does not contain instant_ps_ran", output)
	}

	if records[0].command != "Write-Output instant_ps_ran" ||
		records[0].flags["--exit-code"] != "0" {
		t.Fatalf("recorded = %+v, want successful Write-Output instant_ps_ran", records)
	}

	failing, failingOutput := runPowerShellRecording(t, stubs+`
$env:ZGOD_TEST_SELECTED = 'throw "instant failure"'
. $ZGOD_INIT
try { __zgod_search } catch { Write-Output "caught: $($_.Exception.Message)" }
`, 1)
	if !strings.Contains(failingOutput, "caught: instant failure") {
		t.Fatalf("output %q does not surface the terminating error", failingOutput)
	}

	if failing[0].command != `throw "instant failure"` || failing[0].flags["--exit-code"] != "1" {
		t.Fatalf("recorded = %+v, want the failed instant command with exit code 1", failing)
	}
}

func TestPowerShellInitScriptDoesNotCreateJobsPerCommand(t *testing.T) {
	script, err := InitScript(ShellPowerShell, InitOptions{})
	if err != nil {
		t.Fatalf("InitScript(PowerShell) error: %v", err)
	}

	if strings.Contains(script, "Start-Job") {
		t.Fatal("InitScript(PowerShell) should not use Start-Job")
	}

	mustContain := []string{
		"function __zgod_record_async",
		"[System.Diagnostics.ProcessStartInfo]::new()",
		"[System.Diagnostics.Process]::Start($psi)",
	}

	for _, needle := range mustContain {
		if !strings.Contains(script, needle) {
			t.Fatalf("InitScript(PowerShell) output doesn't contain %q", needle)
		}
	}
}

// Windows PowerShell 5.1 runs on .NET Framework, which lacks these .NET Core APIs; pwsh tests
// cannot catch them.
func TestPowerShellInitScriptAvoidsAPIsMissingFromWindowsPowerShell(t *testing.T) {
	script, err := InitScript(ShellPowerShell, InitOptions{})
	if err != nil {
		t.Fatalf("InitScript(PowerShell) error: %v", err)
	}

	for _, api := range []string{"UnixEpoch", ".ArgumentList"} {
		if strings.Contains(script, api) {
			t.Fatalf("InitScript(PowerShell) uses %s, which Windows PowerShell 5.1 lacks", api)
		}
	}
}

func TestPowerShellInitScriptChecksPSReadLineBeforeHandlers(t *testing.T) {
	if _, err := findPowerShell(); err != nil {
		t.Skip("powershell not available")
	}

	initScript, err := InitScript(ShellPowerShell, InitOptions{})
	if err != nil {
		t.Fatalf("InitScript(PowerShell) error: %v", err)
	}

	scriptContent := fmt.Sprintf(`
function Get-Module { param($Name) return $null }
function Set-PSReadLineKeyHandler { throw "Set-PSReadLineKeyHandler should not be called when PSReadLine is absent" }
function Set-PSReadLineOption { throw "Set-PSReadLineOption should not be called when PSReadLine is absent" }
%s
Write-Output "sourced successfully"
`, initScript)

	output := runPowerShellScript(t, scriptContent)
	if !strings.Contains(output, "sourced successfully") {
		t.Fatalf("output %q does not contain 'sourced successfully'", output)
	}
}

func TestPowerShellInitScriptPreservesPostCommandLookupAction(t *testing.T) {
	script, err := InitScript(ShellPowerShell, InitOptions{})
	if err != nil {
		t.Fatalf("InitScript(PowerShell) error: %v", err)
	}

	if strings.Contains(script, "PostCommandLookupAction") {
		t.Fatal("InitScript(PowerShell) should not overwrite PostCommandLookupAction")
	}

	if _, err := findPowerShell(); err != nil {
		t.Skip("powershell not available")
	}

	scriptContent := fmt.Sprintf(`
$called = $false
$ExecutionContext.InvokeCommand.PostCommandLookupAction = { param($cmd, $args) $global:called = $true }
%s
$null = Get-Command Get-Date -ErrorAction SilentlyContinue
if ($called) {
    Write-Output "preserved"
}
`, script)

	output := runPowerShellScript(t, scriptContent)
	if !strings.Contains(output, "preserved") {
		t.Fatalf("output %q does not contain 'preserved'", output)
	}
}

func TestProfilePathFishUsesConfD(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	got, err := ProfilePath(ShellFish)
	if err != nil {
		t.Fatalf("ProfilePath(ShellFish) error: %v", err)
	}

	want := filepath.Join(home, ".config", "fish", "conf.d", "zgod.fish")
	if got != want {
		t.Fatalf("ProfilePath(ShellFish) = %q, want %q", got, want)
	}
}

func TestPowerShellProfilePathDistinguishesWindowsShells(t *testing.T) {
	home := filepath.Join("C:", "Users", "me")

	classic := powerShellProfilePathForHome(home, ShellPowerShell, "windows")
	if !strings.Contains(
		classic,
		filepath.Join("Documents", "WindowsPowerShell", "Microsoft.PowerShell_profile.ps1"),
	) {
		t.Fatalf("classic PowerShell profile path = %q, want WindowsPowerShell profile", classic)
	}

	modern := powerShellProfilePathForHome(home, ShellPwsh, "windows")
	if !strings.Contains(
		modern,
		filepath.Join("Documents", "PowerShell", "Microsoft.PowerShell_profile.ps1"),
	) {
		t.Fatalf("pwsh profile path = %q, want PowerShell profile", modern)
	}
}

func TestInstallFishWritesToConfD(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	binPath := filepath.Join(home, "bin", "zgod")
	t.Setenv("ZGOD_BIN", binPath)

	if err := Install(io.Discard, ShellFish, ""); err != nil {
		t.Fatalf("Install(Fish) error: %v", err)
	}

	configPath := filepath.Join(home, ".config", "fish", "conf.d", "zgod.fish")

	content, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", configPath, err)
	}

	want := "# zgod shell integration\n" + setupLine(ShellFish, "", binPath) + "\n"
	if string(content) != want {
		t.Fatalf("installed config = %q, want %q", string(content), want)
	}

	legacyPath := filepath.Join(home, ".config", "fish", "config.fish")
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy fish config should not be created, stat err = %v", err)
	}
}

func TestInstallFishDetectsLegacyConfigFishInstall(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	legacyPath := filepath.Join(home, ".config", "fish", "config.fish")
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o750); err != nil {
		t.Fatalf("MkdirAll(%q) error: %v", filepath.Dir(legacyPath), err)
	}

	legacyContent := "# zgod shell integration\n" + legacySetupLine(ShellFish, "") + "\n"
	if err := os.WriteFile(legacyPath, []byte(legacyContent), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", legacyPath, err)
	}

	err := Install(io.Discard, ShellFish, "")
	if !errors.Is(err, errAlreadyInstalled) {
		t.Fatalf("Install(Fish) error = %v, want errAlreadyInstalled", err)
	}

	if !strings.Contains(err.Error(), legacyPath) {
		t.Fatalf("Install(Fish) error = %q, want path %q", err.Error(), legacyPath)
	}

	configPath := filepath.Join(home, ".config", "fish", "conf.d", "zgod.fish")
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("new fish config should not be created, stat err = %v", err)
	}
}

func TestInstallReplacesManagedSetupLineOnReinstall(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	work := t.TempDir()
	t.Chdir(work)

	rcPath := filepath.Join(home, ".bashrc")

	initialRC := "# user start\nexport FOO=bar\n"
	if err := os.WriteFile(rcPath, []byte(initialRC), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", rcPath, err)
	}

	oldBin := filepath.Join(t.TempDir(), "zgod")
	t.Setenv("ZGOD_BIN", oldBin)

	if err := Install(io.Discard, ShellBash, "rel/old.toml"); err != nil {
		t.Fatalf("first Install error: %v", err)
	}

	absOldCfg := filepath.Join(work, "rel", "old.toml")

	firstContent := mustReadFile(t, rcPath)
	if !strings.Contains(string(firstContent), setupLine(ShellBash, absOldCfg, oldBin)) {
		t.Fatalf(
			"first install did not resolve relative config path %q:\n%s",
			absOldCfg,
			firstContent,
		)
	}

	if err := os.WriteFile(
		rcPath,
		append(firstContent, []byte("# user end\n")...),
		0o644,
	); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", rcPath, err)
	}

	newBin := filepath.Join(t.TempDir(), "zgod")
	newCfg := filepath.Join(t.TempDir(), "new.toml")
	t.Setenv("ZGOD_BIN", newBin)

	if err := Install(io.Discard, ShellBash, newCfg); err != nil {
		t.Fatalf("second Install error: %v", err)
	}

	content := string(mustReadFile(t, rcPath))
	if count := strings.Count(content, "# zgod shell integration"); count != 1 {
		t.Fatalf("managed block count = %d, want 1\n%s", count, content)
	}

	if strings.Contains(content, oldBin) || strings.Contains(content, absOldCfg) {
		t.Fatalf("stale bin or config remained in rc:\n%s", content)
	}

	wantSetup := setupLine(ShellBash, newCfg, newBin)
	if !strings.Contains(content, wantSetup) {
		t.Fatalf("updated setup line %q missing from rc:\n%s", wantSetup, content)
	}

	if !strings.Contains(content, "# user start\nexport FOO=bar\n") ||
		!strings.Contains(content, "# user end\n") {
		t.Fatalf("surrounding rc content not preserved:\n%s", content)
	}
}

func TestInstallPreservesOtherToolInitLines(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	const otherTool = `eval "$(zoxide init bash)"` + "\n"

	rcPath := filepath.Join(home, ".bashrc")
	if err := os.WriteFile(rcPath, []byte(otherTool), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", rcPath, err)
	}

	for _, bin := range []string{
		filepath.Join(t.TempDir(), "zgod"),
		filepath.Join(t.TempDir(), "zgod"),
	} {
		t.Setenv("ZGOD_BIN", bin)

		if err := Install(io.Discard, ShellBash, ""); err != nil {
			t.Fatalf("Install(Bash) error: %v", err)
		}

		want := otherTool + installBlockHeader + "\n" + setupLine(ShellBash, "", bin) + "\n"
		if got := string(mustReadFile(t, rcPath)); got != want {
			t.Fatalf("rc = %q, want %q", got, want)
		}
	}
}

func TestReplaceManagedSetupLineKeepsOtherLines(t *testing.T) {
	posix := []string{
		`eval "$(%[1]s init %[2]s)"`,
		`if command -v %[1]s >/dev/null 2>&1; then eval "$(%[1]s init %[2]s)"; fi`,
	}
	powerShell := []string{
		`Invoke-Expression (& %[1]s init %[2]s)`,
		`%[1]s init %[2]s | Invoke-Expression`,
	}
	formats := map[Shell][]string{
		ShellBash: posix,
		ShellZsh:  posix,
		ShellFish: {
			`%[1]s init %[2]s | source`,
			`type -q %[1]s; and %[1]s init %[2]s | source`,
		},
		ShellPowerShell: powerShell,
		ShellPwsh:       powerShell,
	}
	tools := []string{
		"mytool", "zoxide", "starship", "oh-my-posh", "myzgod", "/bin/notzgod", "zgod-extra",
		"/opt/zgod/mytool",
	}

	for shell, shellFormats := range formats {
		lines := []string{
			"# " + setupLine(shell, "", "zgod"),
			fmt.Sprintf(`echo "zgod init %s" | source; eval "$x"; Invoke-Expression $x`, shell),
		}

		for _, format := range shellFormats {
			for _, tool := range tools {
				lines = append(lines, fmt.Sprintf(format, tool, shell))
			}
		}

		for _, line := range lines {
			content := installBlockHeader + "\n" + line + "\n"
			if got, replaced := replaceManagedSetupLine(shell, content, "new", "new"); replaced {
				t.Errorf("%s: replaced %q: %q", shell, line, got)
			}
		}
	}
}

func TestReplaceManagedSetupLineReplacesZgodLines(t *testing.T) {
	bins := []string{
		"zgod",
		"/usr/local/bin/zgod",
		"/tmp/my zgod/bin/zgod",
		"/tmp/a; b & c (d)/zgod",
		"/path/o'reilly/zgod",
		`/tmp/a"b/$dir/zgod`,
		`C:\Program Files\zgod\zgod.exe`,
		`C:\Users\o'reilly\ZGod.EXE`,
	}
	unquoted := map[Shell][]string{
		ShellBash:       {`eval "$(/usr/local/bin/zgod init bash)"`},
		ShellZsh:        {`eval "$(zgod init zsh)"`},
		ShellFish:       {`zgod init fish | source`, `type -q zgod && zgod init fish | source`},
		ShellPowerShell: {`Invoke-Expression (& zgod init powershell)`},
		ShellPwsh: {
			`zgod init pwsh | Invoke-Expression`,
			`Invoke-Expression (zgod init pwsh)`,
		},
	}

	for shell, lines := range unquoted {
		for _, config := range []string{"", "/custom/config.toml"} {
			lines = append(lines, legacySetupLine(shell, config))

			for _, bin := range bins {
				lines = append(lines, setupLine(shell, config, bin))
			}
		}

		for _, line := range lines {
			content := "before\r\n" + line + "\r\nafter\r\n"
			want := "before\r\nnew\r\nafter\r\n"

			got, replaced := replaceManagedSetupLine(shell, content, "new", "new")
			if !replaced || got != want {
				t.Errorf("%s: line %q: got %q, replaced %t", shell, line, got, replaced)
			}
		}
	}
}

func TestInstallZshUsesZDOTDIR(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	zdotdir := filepath.Join(t.TempDir(), "zsh")
	t.Setenv("ZDOTDIR", zdotdir)

	bin := filepath.Join(t.TempDir(), "zgod")
	t.Setenv("ZGOD_BIN", bin)

	if err := Install(io.Discard, ShellZsh, ""); err != nil {
		t.Fatalf("Install(Zsh) error: %v", err)
	}

	zshrc := filepath.Join(zdotdir, ".zshrc")
	if !strings.Contains(string(mustReadFile(t, zshrc)), setupLine(ShellZsh, "", bin)) {
		t.Fatalf("%q missing zsh setup line", zshrc)
	}

	if _, err := os.Stat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatalf("home .zshrc should not be created when ZDOTDIR is set, err = %v", err)
	}
}

func TestInstallFishUsesXDGConfigHomeAndIgnoresRelative(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)

	xdgDir := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdgDir)

	bin := filepath.Join(t.TempDir(), "zgod")
	t.Setenv("ZGOD_BIN", bin)

	if err := Install(io.Discard, ShellFish, ""); err != nil {
		t.Fatalf("Install(Fish) error: %v", err)
	}

	xdgFish := filepath.Join(xdgDir, "fish", "conf.d", "zgod.fish")
	if !strings.Contains(string(mustReadFile(t, xdgFish)), setupLine(ShellFish, "", bin)) {
		t.Fatalf("%q missing fish setup line", xdgFish)
	}

	t.Setenv("XDG_CONFIG_HOME", "relative/xdg")

	if err := Install(io.Discard, ShellFish, ""); err != nil {
		t.Fatalf("Install(Fish) with relative XDG error: %v", err)
	}

	homeFish := filepath.Join(home, ".config", "fish", "conf.d", "zgod.fish")
	if !strings.Contains(string(mustReadFile(t, homeFish)), setupLine(ShellFish, "", bin)) {
		t.Fatalf("%q missing fish setup line", homeFish)
	}
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v", path, err)
	}

	return data
}

func TestBashInitScriptRecordsFullCommandLine(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	tests := []struct {
		name    string
		command string
		want    string
	}{
		{
			name:    "pipeline",
			command: "echo one | cat",
			want:    "echo one | cat",
		},
		{
			name:    "compound if",
			command: "if true; then echo ok; fi",
			want:    "if true; then echo ok; fi",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runBashInitScriptCommandCapture(t, bashCaptureOptions{
				command: tt.command,
			})
			if got != tt.want {
				t.Fatalf("recorded command = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBashInitScriptIgnoresExistingPromptCommand(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
		prelude:       "set +o history",
		promptCommand: "echo oldpc >/dev/null",
		command:       "echo one\necho two",
	})

	want := []string{"echo one", "echo two"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("recorded commands = %q, want %q", got, want)
	}
}

func TestBashInitScriptPreservesLeadingSpaceCommand(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	got := runBashInitScriptCommandCapture(t, bashCaptureOptions{
		command: " echo private",
	})
	if got != " echo private" {
		t.Fatalf("recorded command = %q, want %q", got, " echo private")
	}
}

func TestBashInitScriptDoesNotRecordStaleHistoryLine(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
		prelude: "HISTCONTROL=ignorespace",
		command: "echo before\n echo skipped\necho after",
	})

	want := []string{"echo before", "echo after"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("recorded commands = %q, want %q", got, want)
	}
}

func TestBashInitScriptRecordsStartingDirectory(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		prelude: "mkdir subdir",
		command: "cd subdir",
	})

	if len(result.recordedDirs) == 0 {
		t.Fatal("no directories were recorded")
	}

	want := canonicalTestPath(bashWorkingDir(t, result.tempDir))
	if got := canonicalTestPath(result.recordedDirs[len(result.recordedDirs)-1]); got != want {
		t.Fatalf("recorded directory = %q, want %q", got, want)
	}
}

func TestBashInitScriptPreservesOriginalPromptCommand(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		promptCommand: `printf 'seen\n' >> prompt-seen.log`,
		command:       "echo hi",
	})

	logPath := filepath.Join(result.tempDir, "prompt-seen.log")

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v\n%s", logPath, err, result.output)
	}

	if !strings.Contains(string(data), "seen\n") {
		t.Fatalf("prompt log = %q, want to contain %q", string(data), "seen\n")
	}
}

func TestBashInitScriptPreservesArrayPromptCommand(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		prelude: `PROMPT_COMMAND=(
  'printf "array-a\n" >> prompt-array.log'
  'printf "%s\n" "$?" >> prompt-array-exit.log'
)`,
		command: "false",
	})

	for _, tc := range []struct {
		name string
		want string
	}{
		{name: "prompt-array.log", want: "array-a\n"},
		{name: "prompt-array-exit.log", want: "1\n"},
	} {
		path := filepath.Join(result.tempDir, tc.name)

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile(%q) error: %v\n%s", path, err, result.output)
		}

		if !strings.Contains(string(data), tc.want) {
			t.Fatalf("%s = %q, want to contain %q", tc.name, string(data), tc.want)
		}
	}
}

func TestBashInitScriptPreservesOriginalDebugTrap(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		prelude: `trap 'if [[ "$BASH_COMMAND" == *"echo keep-me"* ]]; then printf "seen\n" >> debug.log; fi' DEBUG`,
		command: "echo keep-me",
	})

	logPath := filepath.Join(result.tempDir, "debug.log")

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) error: %v\n%s", logPath, err, result.output)
	}

	if !strings.Contains(string(data), "seen\n") {
		t.Fatalf("debug log = %q, want to contain %q", string(data), "seen\n")
	}
}

func TestBashInitScriptDoesNotSkipUnderscoreCommands(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	got := runBashInitScriptCommandCapture(t, bashCaptureOptions{
		command: "_tool arg",
		executables: map[string]string{
			"_tool": "#!/usr/bin/env bash\nexit 0\n",
		},
	})
	if got != "_tool arg" {
		t.Fatalf("recorded command = %q, want %q", got, "_tool arg")
	}
}

func TestBashInitScriptRecordsMillisecondTimestamps(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	tests := []struct {
		name          string
		epochRealtime string
		wantTS        string
	}{
		{name: "comma separator", epochRealtime: "1700000000,123456", wantTS: "1700000000123"},
		{name: "dot separator", epochRealtime: "1700000000.123456", wantTS: "1700000000123"},
		{name: "short fraction", epochRealtime: "1700000000,5", wantTS: "1700000000500"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Unsetting EPOCHREALTIME removes its special behavior so it can hold a fixed value.
			result := runBashInitScript(t, bashCaptureOptions{
				prelude: "unset EPOCHREALTIME; EPOCHREALTIME=" + tt.epochRealtime,
				command: "true",
			})

			if len(result.records) != 1 {
				t.Fatalf("records = %+v, want one", result.records)
			}

			if got := result.records[0]; got.ts != tt.wantTS || got.duration != "0" {
				t.Fatalf("ts, duration = %q, %q, want %q, %q", got.ts, got.duration, tt.wantTS, "0")
			}
		})
	}

	t.Run("without EPOCHREALTIME", func(t *testing.T) {
		result := runBashInitScript(t, bashCaptureOptions{
			prelude: "unset EPOCHREALTIME",
			command: "sleep 0.3",
		})

		if len(result.records) != 1 {
			t.Fatalf("records = %+v, want one", result.records)
		}

		assertBashRecordNearNow(t, result.records[0])

		if _, err := exec.LookPath("perl"); err != nil {
			return
		}

		if durationMS, _ := strconv.Atoi(result.records[0].duration); durationMS < 300 ||
			durationMS >= 1000 {
			t.Fatalf("duration = %sms, want the 300ms the command ran", result.records[0].duration)
		}
	})

	t.Run("without EPOCHREALTIME or a working perl", func(t *testing.T) {
		// A function shadows perl on every platform, whatever PATH lookup the shell uses.
		result := runBashInitScript(t, bashCaptureOptions{
			prelude: "unset EPOCHREALTIME; perl() { return 1; }",
			command: "true",
		})

		if len(result.records) != 1 {
			t.Fatalf("records = %+v, want one", result.records)
		}

		assertBashRecordNearNow(t, result.records[0])

		if !strings.HasSuffix(result.records[0].ts, "000") {
			t.Fatalf("ts = %q, want whole seconds in milliseconds", result.records[0].ts)
		}
	})

	t.Run("comma decimal locale", func(t *testing.T) {
		const locale = "sl_SI.UTF-8"

		bashBin, err := findBash()
		if err != nil {
			t.Skip("bash not available")
		}

		probe := exec.CommandContext(
			t.Context(),
			bashBin,
			"--noprofile",
			"--norc",
			"-c",
			`printf '%s' "$EPOCHREALTIME"`,
		)

		probe.Env = append(os.Environ(), "LC_ALL="+locale)

		output, err := probe.Output()
		if err != nil || !strings.Contains(string(output), ",") {
			t.Skipf("%s locale does not give a comma EPOCHREALTIME: %q", locale, output)
		}

		result := runBashInitScript(t, bashCaptureOptions{
			env:     []string{"LC_ALL=" + locale},
			command: "true",
		})

		if len(result.records) != 1 {
			t.Fatalf("records = %+v, want one\n%s", result.records, result.output)
		}

		assertBashRecordNearNow(t, result.records[0])
	})
}

func assertBashRecordNearNow(t *testing.T, record bashRecord) {
	t.Helper()

	ts, err := strconv.ParseInt(record.ts, 10, 64)
	if err != nil {
		t.Fatalf("ts = %q, want milliseconds: %v", record.ts, err)
	}

	if age := time.Since(time.UnixMilli(ts)); age < -time.Second || age > time.Minute {
		t.Fatalf("ts = %q is %v away from now", record.ts, age)
	}

	if _, err := strconv.ParseUint(record.duration, 10, 64); err != nil {
		t.Fatalf("duration = %q, want nonnegative milliseconds: %v", record.duration, err)
	}
}

func TestBashInitScriptRecordsDurationAndExitCode(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{command: "sleep 0.3; false"})
	if len(result.records) != 1 {
		t.Fatalf("records = %+v, want one", result.records)
	}

	record := result.records[0]

	durationMS, err := strconv.ParseInt(record.duration, 10, 64)
	if err != nil {
		t.Fatalf("duration = %q, want milliseconds: %v", record.duration, err)
	}

	if durationMS < 300 || durationMS > 3000 {
		t.Fatalf("duration = %dms, want the 300ms the command ran", durationMS)
	}

	if record.exitCode != "1" {
		t.Fatalf("exit code = %q, want %q", record.exitCode, "1")
	}
}

func TestBashInitScriptPassesCommandsThroughStdin(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	tests := []struct {
		name    string
		command string
	}{
		{name: "multiline", command: "echo 'first\nsecond' >/dev/null"},
		{name: "special characters", command: `printf '%s %%s \\ "$HOME" * ;' >/dev/null`},
		{name: "larger than one argument", command: ": " + strings.Repeat("x", 200*1024)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Readline in some bash builds, such as 3.2, takes minutes to echo a 200 KiB line
			// on a dumb terminal, and this check of how commands reach zgod does not need it.
			got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
				command:   tt.command,
				noEditing: true,
			})
			if !slices.Equal(got, []string{tt.command}) {
				t.Fatalf("recorded commands = %.200q, want %.200q", got, tt.command)
			}
		})
	}
}

func TestBashInitScriptRecordsZgodCommands(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
		command: "zgod --version && echo ok\nzgod config show",
	})

	want := []string{"zgod --version && echo ok", "zgod config show"}
	if !slices.Equal(got, want) {
		t.Fatalf("recorded commands = %q, want %q", got, want)
	}
}

func TestBashInitScriptWithNounset(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		prelude: "set -u",
		command: "echo nounset-ok\n__zgod_search\necho after-search",
	})
	if strings.Contains(result.output, "unbound variable") {
		t.Fatalf("unexpected unbound variable with set -u:\n%s", result.output)
	}

	want := []string{"echo nounset-ok", "echo after-search"}
	if !slices.Equal(result.recorded, want) {
		t.Fatalf("recorded commands = %q, want %q\n%s", result.recorded, want, result.output)
	}
}

func TestBashInitScriptHistoryControl(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	tests := []struct {
		name    string
		prelude string
		command string
		want    []string
	}{
		{
			name:    "ignoredups repeated command",
			prelude: "HISTCONTROL=ignoredups",
			command: "echo dup\necho dup",
			want:    []string{"echo dup", "echo dup"},
		},
		{
			name:    "erasedups repeated command",
			prelude: "HISTCONTROL=erasedups",
			command: "echo dup\necho dup",
			want:    []string{"echo dup", "echo dup"},
		},
		{
			name:    "ignoreboth repeated pipeline",
			prelude: "HISTCONTROL=ignoreboth",
			command: "echo one | cat\necho one | cat",
			want:    []string{"echo one | cat"},
		},
		{
			name:    "ignoreboth leading space between duplicates",
			prelude: "HISTCONTROL=ignoreboth",
			command: "echo dup\n echo secret\necho dup",
			want:    []string{"echo dup"},
		},
		{
			name:    "ignorespace leading space with empty history",
			prelude: "HISTCONTROL=ignorespace",
			command: " echo secret\necho after",
			want:    []string{"echo after"},
		},
		{
			name:    "ignoreboth repeated leading space",
			prelude: "HISTCONTROL=ignoreboth",
			command: "echo secret\n echo secret\necho visible",
			want:    []string{"echo secret", "echo visible"},
		},
		{
			name:    "histignore",
			prelude: "HISTIGNORE='echo ignored'",
			command: "echo ignored\necho ignored",
			want:    []string{"echo ignored", "echo ignored"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
				prelude: tt.prelude,
				command: tt.command,
			})
			if !slices.Equal(got, tt.want) {
				t.Fatalf("recorded commands = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBashInitScriptRecordsExecutedCommandWhenHistoryChanges(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	tests := []struct {
		name          string
		prelude       string
		promptCommand string
		command       string
		want          []string
	}{
		{
			name:    "history disabled mid-session",
			command: "echo one\nset +o history\necho two",
			want:    []string{"echo one", "set +o history", "echo two"},
		},
		{
			name:    "history -s",
			command: "echo one\nhistory -s fake-entry\necho two",
			want:    []string{"echo one", "history -s fake-entry", "echo two"},
		},
		{
			name:    "history -d",
			command: "echo one\nhistory -d -1\necho two",
			want:    []string{"echo one", "history -d -1", "echo two"},
		},
		{
			name:          "prompt command rereads history file",
			prelude:       "HISTCONTROL=ignorespace",
			promptCommand: "history -a; history -c; history -r",
			command:       "printf 'other-terminal\\n' >> \"$HISTFILE\"\n echo secret\necho two",
			want:          []string{`printf 'other-terminal\n' >> "$HISTFILE"`, "echo two"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
				prelude:       tt.prelude,
				promptCommand: tt.promptCommand,
				command:       tt.command,
			})
			if !slices.Equal(got, tt.want) {
				t.Fatalf("recorded commands = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBashInitScriptExtractsModifiedHistoryLine(t *testing.T) {
	bashBin, err := findBash()
	if err != nil {
		t.Skip("bash not available")
	}

	initScript, err := InitScript(ShellBash, InitOptions{})
	if err != nil {
		t.Fatalf("InitScript(Bash) error: %v", err)
	}

	tests := []struct {
		line string
		want string
	}{
		{line: "   12  echo plain", want: "echo plain"},
		{line: "   12* echo modified", want: "echo modified"},
		{line: "   12   echo private", want: " echo private"},
		{line: "   12* echo 'multi\nline'", want: "echo 'multi\nline'"},
	}

	for _, tt := range tests {
		cmd := exec.CommandContext(
			t.Context(),
			bashBin, "--noprofile", "--norc", "-c",
			`eval "$1" 2>/dev/null; __zgod_extract_history_command "$2"`,
			"bash", initScript, tt.line,
		)

		output, err := cmd.Output()
		if err != nil {
			t.Fatalf("extracting %q failed: %v", tt.line, err)
		}

		if string(output) != tt.want {
			t.Fatalf("extracted %q from %q, want %q", output, tt.line, tt.want)
		}
	}
}

func TestBashInitScriptIgnoresStartupCommandsAfterInit(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	got := runBashInitScriptCommandCaptures(t, bashCaptureOptions{
		files:    map[string]string{".bash_history": "echo from-old-session\n"},
		postlude: "alias ll='ls -l'\necho rc-line >/dev/null",
		command:  "echo real",
	})

	if !slices.Equal(got, []string{"echo real"}) {
		t.Fatalf("recorded commands = %q, want [\"echo real\"]", got)
	}
}

func TestBashInitScriptSurvivesResourcing(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	t.Run("keeps hooks and session", func(t *testing.T) {
		result := runBashInitScript(t, bashCaptureOptions{
			command: "echo one\nsource \"$HOME/bashrc\"\necho two",
		})

		want := []string{"echo one", `source "$HOME/bashrc"`, "echo two"}
		if !slices.Equal(result.recorded, want) {
			t.Fatalf("recorded commands = %q, want %q\n%s", result.recorded, want, result.output)
		}

		session := result.records[0].session
		for _, record := range result.records {
			if session == "" || record.session != session {
				t.Fatalf("sessions differ across re-sourcing: %+v", result.records)
			}
		}
	})

	t.Run("runs original prompt command once per prompt", func(t *testing.T) {
		result := runBashInitScript(t, bashCaptureOptions{
			promptCommand: `printf 'seen\n' >> prompt-seen.log`,
			command:       "echo one\nsource \"$HOME/bashrc\"\necho two",
		})

		data, err := os.ReadFile(filepath.Join(result.tempDir, "prompt-seen.log"))
		if err != nil {
			t.Fatalf("ReadFile error: %v\n%s", err, result.output)
		}

		if got := strings.Count(string(data), "seen\n"); got != 4 {
			t.Fatalf("original prompt command ran %d times, want 4", got)
		}
	})
}

func TestBashInitScriptPreservesDebugTrapWithSingleQuotes(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		prelude: `trap 'printf "%s\n" "it'\''s" >> debug-quote.log' DEBUG`,
		command: "echo hi",
	})

	data, err := os.ReadFile(filepath.Join(result.tempDir, "debug-quote.log"))
	if err != nil {
		t.Fatalf("ReadFile error: %v\n%s", err, result.output)
	}

	if !strings.Contains(string(data), "it's\n") || strings.Contains(string(data), `\'`) {
		t.Fatalf("debug log = %q, want lines of %q", data, "it's")
	}
}

func TestBashInitScriptReplacesArrayPromptCommand(t *testing.T) {
	if _, err := findBash(); err != nil {
		t.Skip("bash not available")
	}

	result := runBashInitScript(t, bashCaptureOptions{
		prelude: `PROMPT_COMMAND=(':' 'printf "b\n" >> prompt-array.log')`,
		command: "true",
	})

	data, err := os.ReadFile(filepath.Join(result.tempDir, "prompt-array.log"))
	if err != nil {
		t.Fatalf("ReadFile error: %v\n%s", err, result.output)
	}

	if got := strings.Count(string(data), "b\n"); got != 2 {
		t.Fatalf("second PROMPT_COMMAND element ran %d times, want once per prompt (2)", got)
	}
}

const bashFakeZgod = `#!/usr/bin/env bash
set -eu

case "${1:-}" in
search)
	printf '%s' "$ZGOD_SEARCH_RESULT"
	;;
record)
	shift
	ts="" duration="" exit_code="" directory="" session="" command_stdin=""
	while [ "$#" -gt 0 ]; do
		case "$1" in
		--ts) ts=$2 ;;
		--duration) duration=$2 ;;
		--exit-code) exit_code=$2 ;;
		--directory) directory=$2 ;;
		--session) session=$2 ;;
		--command-stdin)
			command_stdin=1
			shift
			continue
			;;
		*) exit 2 ;;
		esac
		shift 2
	done
	[ -n "$command_stdin" ] || exit 2
	command=$(cat; printf .)
	record=$(mktemp "$ZGOD_CAPTURE_DIR/record.XXXXXX")
	printf '%s\037%s\037%s\037%s\037%s\037%s' \
		"$ts" "$duration" "$exit_code" "$session" "$directory" "${command%.}" >"$record"
	;;
esac
`

type bashCaptureOptions struct {
	command       string
	prelude       string
	postlude      string
	promptCommand string
	searchResult  string
	env           []string
	files         map[string]string
	executables   map[string]string
	noEditing     bool
}

type bashRecord struct {
	ts        string
	duration  string
	exitCode  string
	session   string
	directory string
	command   string
}

type bashRunResult struct {
	records      []bashRecord
	recorded     []string
	recordedDirs []string
	tempDir      string
	output       string
}

func runBashInitScriptCommandCapture(t *testing.T, opts bashCaptureOptions) string {
	t.Helper()

	result := runBashInitScript(t, opts)
	if len(result.recorded) == 0 {
		t.Fatalf("no command was recorded")
	}

	return result.recorded[len(result.recorded)-1]
}

func runBashInitScriptCommandCaptures(t *testing.T, opts bashCaptureOptions) []string {
	t.Helper()

	return runBashInitScript(t, opts).recorded
}

func runBashInitScript(t *testing.T, opts bashCaptureOptions) bashRunResult {
	t.Helper()

	initScript, err := InitScript(ShellBash, InitOptions{})
	if err != nil {
		t.Fatalf("InitScript(Bash) error: %v", err)
	}

	tempDir := t.TempDir()
	captureDir := filepath.Join(tempDir, "records")
	rcPath := filepath.Join(tempDir, "bashrc")

	if err := os.Mkdir(captureDir, 0o755); err != nil {
		t.Fatalf("Mkdir(%q) error: %v", captureDir, err)
	}

	executables := map[string]string{"zgod": bashFakeZgod}
	maps.Copy(executables, opts.executables)

	for name, content := range executables {
		path := filepath.Join(tempDir, name)
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatalf("WriteFile(%q) error: %v", path, err)
		}
	}

	for name, content := range opts.files {
		path := filepath.Join(tempDir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) error: %v", path, err)
		}
	}

	rcContent := "PS1=''\n"
	if opts.prelude != "" {
		rcContent += opts.prelude + "\n"
	}

	if opts.promptCommand != "" {
		rcContent += fmt.Sprintf("PROMPT_COMMAND=%q\n", opts.promptCommand)
	}

	rcContent += strings.ReplaceAll(initScript, "</dev/tty", "</dev/null")
	if opts.postlude != "" {
		rcContent += "\n" + opts.postlude + "\n"
	}

	if err := os.WriteFile(rcPath, []byte(rcContent), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error: %v", rcPath, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Bash accepts long options only before single-character ones.
	args := []string{"--noprofile"}
	if opts.noEditing {
		args = append(args, "--noediting")
	}

	bashBin, err := findBash()
	if err != nil {
		t.Fatalf("findBash() error: %v", err)
	}

	cmd := exec.CommandContext(ctx, bashBin, append(args, "--rcfile", rcPath, "-i")...)
	cmd.Dir = tempDir
	cmd.Env = append(
		os.Environ(),
		"HOME="+tempDir,
		"PATH="+tempDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"TERM=dumb",
		"ZGOD_CAPTURE_DIR="+captureDir,
		"ZGOD_SEARCH_RESULT="+opts.searchResult,
	)
	cmd.Env = append(cmd.Env, opts.env...)
	cmd.Stdin = strings.NewReader(opts.command + "\nexit 0\n")

	recordersDone := startBashRecorderTracking(t, cmd, captureDir)

	output, runErr := cmd.CombinedOutput()
	if runErr != nil {
		t.Fatalf("running bash failed: %v\n%s", runErr, output)
	}

	recordersDone()

	records := readBashRecords(t, captureDir)
	result := bashRunResult{records: records, tempDir: tempDir, output: string(output)}

	for _, record := range records {
		result.recorded = append(result.recorded, record.command)
		result.recordedDirs = append(result.recordedDirs, record.directory)
	}

	return result
}

// startBashRecorderTracking returns a function that waits until the background
// record processes spawned by the shell have exited.
func startBashRecorderTracking(t *testing.T, cmd *exec.Cmd, captureDir string) func() {
	t.Helper()

	if runtime.GOOS == "windows" {
		return func() { waitForStableBashRecords(t, captureDir) }
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe error: %v", err)
	}

	cmd.ExtraFiles = []*os.File{writer}

	return func() {
		_ = writer.Close()

		defer func() { _ = reader.Close() }()

		if err := reader.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline error: %v", err)
		}

		// Every recorder inherits the pipe, so EOF means all of them have exited.
		if _, err := io.Copy(io.Discard, reader); err != nil {
			t.Fatalf("waiting for background recorders: %v", err)
		}
	}
}

func waitForStableBashRecords(t *testing.T, captureDir string) {
	t.Helper()

	previous := -1

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		entries, err := os.ReadDir(captureDir)
		if err != nil {
			t.Fatalf("ReadDir(%q) error: %v", captureDir, err)
		}

		if len(entries) == previous {
			return
		}

		previous = len(entries)

		time.Sleep(250 * time.Millisecond)
	}
}

func readBashRecords(t *testing.T, dir string) []bashRecord {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q) error: %v", dir, err)
	}

	records := make([]bashRecord, 0, len(entries))

	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("ReadFile(%q) error: %v", entry.Name(), err)
		}

		fields := strings.SplitN(string(data), "\x1f", 6)
		if len(fields) != 6 {
			t.Fatalf("malformed record %q", data)
		}

		records = append(records, bashRecord{
			ts:        fields[0],
			duration:  fields[1],
			exitCode:  fields[2],
			session:   fields[3],
			directory: fields[4],
			command:   fields[5],
		})
	}

	slices.SortStableFunc(records, func(a, b bashRecord) int {
		return cmp.Or(cmp.Compare(len(a.ts), len(b.ts)), strings.Compare(a.ts, b.ts))
	})

	return records
}

func bashWorkingDir(t *testing.T, dir string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	bashBin, err := findBash()
	if err != nil {
		t.Fatalf("findBash() error: %v", err)
	}

	cmd := exec.CommandContext(ctx, bashBin, "--noprofile", "--norc", "-c", "pwd")
	cmd.Dir = dir

	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("running bash pwd failed: %v", err)
	}

	return strings.TrimSpace(string(output))
}

func canonicalTestPath(path string) string {
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}

	return canonical
}

func setTestHome(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOMEDRIVE", "")
	t.Setenv("HOMEPATH", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("ZDOTDIR", "")
}
