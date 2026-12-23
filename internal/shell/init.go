package shell

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"

	"github.com/zigai/zgod/internal/paths"
)

const installBlockHeader = "# zgod shell integration"

//go:embed templates/*.tmpl
var templateFS embed.FS

var errAlreadyInstalled = errors.New("zgod is already installed")

type InitOptions struct {
	ConfigPath string
	BinPath    string
	//exhaustruct:optional
	DisableUpArrow bool
	//exhaustruct:optional
	DisableAutosuggest bool
	// SuggestMaxLength is the longest line that gets ghost text; 0 disables the limit.
	SuggestMaxLength int
}

func InitScript(s Shell, opts InitOptions) (string, error) {
	name := fmt.Sprintf("templates/%s.tmpl", templateName(s))

	data, err := templateFS.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("reading template for %s: %w", s, err)
	}

	tmpl, err := template.New(s.String()).Funcs(template.FuncMap{
		"bashQuote":       bashQuote,
		"zshQuote":        bashQuote,
		"fishQuote":       fishQuote,
		"powerShellQuote": powerShellQuote,
	}).Parse(string(data))
	if err != nil {
		return "", fmt.Errorf("parsing template for %s: %w", s, err)
	}

	if opts.BinPath == "" {
		opts.BinPath = "zgod"
	}

	var buf bytes.Buffer
	if err = tmpl.Execute(&buf, opts); err != nil {
		return "", fmt.Errorf("executing template for %s: %w", s, err)
	}

	return buf.String(), nil
}

func Install(w io.Writer, s Shell, zgodConfigPath string) error {
	if w == nil {
		w = os.Stderr
	}

	resolvedZgodConfigPath, err := resolveInstallConfigPath(zgodConfigPath)
	if err != nil {
		return err
	}

	profilePath, err := ProfilePath(s)
	if err != nil {
		return err
	}

	if err = os.MkdirAll(filepath.Dir(profilePath), 0o750); err != nil {
		return fmt.Errorf("creating shell profile directory: %w", err)
	}

	line := setupLine(s, resolvedZgodConfigPath, CurrentExecutablePath())
	legacyLine := legacySetupLine(s, resolvedZgodConfigPath)

	if err := ensureNoLegacyFishInstall(s, profilePath, line, legacyLine); err != nil {
		return err
	}

	// #nosec G304 -- profilePath is derived from known shell config locations
	content, err := os.ReadFile(profilePath)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("reading shell profile: %w", err)
	}

	contentText := string(content)
	if strings.Contains(contentText, line) {
		return fmt.Errorf("%w in %s", errAlreadyInstalled, profilePath)
	}

	updated, err := updateSetupLine(s, profilePath, contentText, legacyLine, line)
	if err != nil {
		return err
	}

	if updated {
		_, _ = fmt.Fprintf(w, "Updated zgod in %s\n", profilePath)
		printRestartHint(w, s, profilePath)

		return nil
	}

	if err := writeSetupLine(profilePath, content, line); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(w, "Added zgod to %s\n", profilePath)
	printRestartHint(w, s, profilePath)

	return nil
}

func ProfilePath(s Shell) (string, error) {
	switch s {
	case ShellBash:
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("getting home directory: %w", err)
		}

		return filepath.Join(home, ".bashrc"), nil
	case ShellZsh:
		if zdotdir := os.Getenv("ZDOTDIR"); zdotdir != "" {
			return filepath.Join(zdotdir, ".zshrc"), nil
		}

		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("getting home directory: %w", err)
		}

		return filepath.Join(home, ".zshrc"), nil
	case ShellFish:
		configRoot, err := paths.XDGConfigHome()
		if err != nil {
			return "", fmt.Errorf("getting config directory: %w", err)
		}

		return filepath.Join(configRoot, "fish", "conf.d", "zgod.fish"), nil
	case ShellPowerShell, ShellPwsh:
		return powerShellProfilePath(s)
	case ShellUnspecified:
	}

	return "", fmt.Errorf("%w: %s", errUnsupportedShell, s)
}

// CurrentExecutablePath returns the executable path shell integrations should run.
func CurrentExecutablePath() string {
	const fallback = "zgod"

	if override := os.Getenv("ZGOD_BIN"); override != "" {
		return absolutePathOrOriginal(override)
	}

	arg0 := os.Args[0]
	if arg0 == "" {
		return fallback
	}

	if !strings.ContainsRune(arg0, os.PathSeparator) {
		path, err := exec.LookPath(arg0)
		if err != nil {
			return arg0
		}

		return absolutePathOrOriginal(path)
	}

	path := absolutePathOrOriginal(arg0)
	if isGoRunExecutable(path) {
		return fallback
	}

	return path
}

func templateName(s Shell) string {
	if s == ShellPwsh {
		return shellNamePowerShell
	}

	return s.String()
}

func resolveInstallConfigPath(customConfigPath string) (string, error) {
	if customConfigPath == "" {
		return "", nil
	}

	expanded, err := paths.ExpandTilde(customConfigPath)
	if err != nil {
		return "", fmt.Errorf("expanding config path %q: %w", customConfigPath, err)
	}

	abs, err := filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolving config path %q: %w", customConfigPath, err)
	}

	return abs, nil
}

func powerShellProfilePath(s Shell) (string, error) {
	if runtime.GOOS == "windows" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("getting home directory: %w", err)
		}

		return powerShellProfilePathForHome(home, s, runtime.GOOS), nil
	}

	configRoot, err := paths.UserConfigRoot()
	if err != nil {
		return "", fmt.Errorf("getting config directory: %w", err)
	}

	return filepath.Join(configRoot, shellNamePowerShell, "Microsoft.PowerShell_profile.ps1"), nil
}

func powerShellProfilePathForHome(home string, s Shell, goos string) string {
	if goos == "windows" {
		if s == ShellPowerShell {
			return filepath.Join(
				home,
				"Documents",
				"WindowsPowerShell",
				"Microsoft.PowerShell_profile.ps1",
			)
		}

		return filepath.Join(home, "Documents", "PowerShell", "Microsoft.PowerShell_profile.ps1")
	}

	return filepath.Join(home, ".config", shellNamePowerShell, "Microsoft.PowerShell_profile.ps1")
}

func absolutePathOrOriginal(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}

	return abs
}

func isGoRunExecutable(path string) bool {
	goBuildDir := string(os.PathSeparator) + "go-build"
	exeDir := string(os.PathSeparator) + "exe" + string(os.PathSeparator)

	return strings.Contains(path, goBuildDir) && strings.Contains(path, exeDir)
}

func legacySetupLine(s Shell, customConfigPath string) string {
	shellName := s.String()
	switch s {
	case ShellBash, ShellZsh:
		if customConfigPath != "" {
			return fmt.Sprintf(
				`if command -v zgod >/dev/null 2>&1; then eval "$(zgod init %s --config %s)"; fi`,
				shellName,
				bashQuote(customConfigPath),
			)
		}

		return fmt.Sprintf(
			`if command -v zgod >/dev/null 2>&1; then eval "$(zgod init %s)"; fi`,
			shellName,
		)
	case ShellFish:
		if customConfigPath != "" {
			return fmt.Sprintf(
				`type -q zgod; and zgod init %s --config %s | source`,
				shellName,
				fishQuote(customConfigPath),
			)
		}

		return fmt.Sprintf(`type -q zgod; and zgod init %s | source`, shellName)
	case ShellPowerShell, ShellPwsh:
		if customConfigPath != "" {
			return fmt.Sprintf(
				`if (Get-Command zgod -ErrorAction SilentlyContinue) `+
					`{ Invoke-Expression (& zgod init %s --config %s) }`,
				shellName,
				powerShellQuote(customConfigPath),
			)
		}

		return fmt.Sprintf(
			`if (Get-Command zgod -ErrorAction SilentlyContinue) { Invoke-Expression (& zgod init %s) }`,
			shellName,
		)
	case ShellUnspecified:
	}

	return ""
}

func setupLine(s Shell, customConfigPath string, binPath string) string {
	shellName := s.String()
	switch s {
	case ShellBash, ShellZsh:
		bin := binPath

		if binPath != "zgod" {
			bin = bashQuote(binPath)
		}

		if customConfigPath != "" {
			return fmt.Sprintf(
				`if command -v %s >/dev/null 2>&1; then eval "$(%s init %s --config %s)"; fi`,
				bin,
				bin,
				shellName,
				bashQuote(customConfigPath),
			)
		}

		return fmt.Sprintf(
			`if command -v %s >/dev/null 2>&1; then eval "$(%s init %s)"; fi`,
			bin,
			bin,
			shellName,
		)
	case ShellFish:
		bin := binPath

		if binPath != "zgod" {
			bin = fishQuote(binPath)
		}

		if customConfigPath != "" {
			return fmt.Sprintf(
				`if test -x %s; or type -q %s; %s init %s --config %s | source; end`,
				bin,
				bin,
				bin,
				shellName,
				fishQuote(customConfigPath),
			)
		}

		return fmt.Sprintf(
			`if test -x %s; or type -q %s; %s init %s | source; end`,
			bin,
			bin,
			bin,
			shellName,
		)
	case ShellPowerShell, ShellPwsh:
		bin := binPath

		if binPath != "zgod" {
			bin = powerShellQuote(binPath)
		}

		if customConfigPath != "" {
			return fmt.Sprintf(
				`if ((Test-Path -LiteralPath %s -PathType Leaf) -or (Get-Command %s -ErrorAction SilentlyContinue)) `+
					`{ Invoke-Expression (& %s init %s --config %s) }`,
				bin,
				bin,
				bin,
				shellName,
				powerShellQuote(customConfigPath),
			)
		}

		return fmt.Sprintf(
			`if ((Test-Path -LiteralPath %s -PathType Leaf) -or (Get-Command %s -ErrorAction SilentlyContinue)) `+
				`{ Invoke-Expression (& %s init %s) }`,
			bin,
			bin,
			bin,
			shellName,
		)
	case ShellUnspecified:
	}

	return ""
}

func bashQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func fishQuote(s string) string {
	escaped := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		`$`, `\$`,
	).Replace(s)

	return `"` + escaped + `"`
}

func powerShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func writeSetupLine(configPath string, content []byte, line string) error {
	// #nosec G304,G302 -- configPath is derived from known shell config locations, 0644 needed for shell configs
	f, err := os.OpenFile(configPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening config file: %w", err)
	}

	defer func() { _ = f.Close() }()

	if len(content) > 0 && !strings.HasSuffix(string(content), "\n") {
		if _, err = f.WriteString("\n"); err != nil {
			return fmt.Errorf("writing to config file: %w", err)
		}
	}

	if _, err = f.WriteString(installBlockHeader + "\n" + line + "\n"); err != nil {
		return fmt.Errorf("writing to config file: %w", err)
	}

	return nil
}

func ensureNoLegacyFishInstall(
	s Shell,
	configPath string,
	line string,
	legacyLine string,
) error {
	if s != ShellFish {
		return nil
	}

	configRoot, err := paths.XDGConfigHome()
	if err != nil {
		return fmt.Errorf("getting config directory: %w", err)
	}

	legacyPath := filepath.Join(configRoot, "fish", "config.fish")
	if legacyPath == configPath {
		return nil
	}

	legacyContent, err := os.ReadFile(legacyPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}

		return fmt.Errorf("reading config file: %w", err)
	}

	text := string(legacyContent)
	if strings.Contains(text, line) ||
		(legacyLine != line && strings.Contains(text, legacyLine)) ||
		strings.Contains(text, installBlockHeader) {
		return fmt.Errorf("%w in %s", errAlreadyInstalled, legacyPath)
	}

	return nil
}

func updateSetupLine(
	s Shell,
	configPath string,
	contentText string,
	oldLine string,
	newLine string,
) (bool, error) {
	updated, replaced := replaceManagedSetupLine(s, contentText, oldLine, newLine)
	if !replaced {
		return false, nil
	}

	// #nosec G306,G703 -- configPath is derived from known shell config locations
	if err := os.WriteFile(configPath, []byte(updated), 0o644); err != nil {
		return false, fmt.Errorf("updating config file: %w", err)
	}

	return true, nil
}

func replaceManagedSetupLine(
	s Shell,
	contentText string,
	oldLine string,
	newLine string,
) (string, bool) {
	if oldLine != newLine && strings.Contains(contentText, oldLine) {
		return strings.Replace(contentText, oldLine, newLine, 1), true
	}

	lines := strings.Split(contentText, "\n")
	for i := range lines {
		trimmed := strings.TrimSuffix(lines[i], "\r")
		if trimmed == installBlockHeader && i+1 < len(lines) &&
			isShellSetupLine(strings.TrimSuffix(lines[i+1], "\r"), s) {
			suffix := ""
			if strings.HasSuffix(lines[i+1], "\r") {
				suffix = "\r"
			}

			lines[i+1] = newLine + suffix

			return strings.Join(lines, "\n"), true
		}

		if isShellSetupLine(trimmed, s) {
			suffix := ""
			if strings.HasSuffix(lines[i], "\r") {
				suffix = "\r"
			}

			lines[i] = newLine + suffix

			return strings.Join(lines, "\n"), true
		}
	}

	return "", false
}

func isShellSetupLine(line string, s Shell) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}

	if !invokesZgodInit(trimmed, s) {
		return false
	}

	switch s {
	case ShellBash, ShellZsh:
		return strings.Contains(trimmed, `eval "$`)
	case ShellFish:
		return strings.Contains(trimmed, "| source")
	case ShellPowerShell, ShellPwsh:
		return strings.Contains(trimmed, "Invoke-Expression")
	case ShellUnspecified:
	}

	return false
}

// Other tools share the `init <shell>` syntax, so the command itself must be zgod.
func invokesZgodInit(line string, s Shell) bool {
	initArgs := " init " + s.String()

	for start := range line {
		if !startsCommand(line[:start]) {
			continue
		}

		command, rest := cutShellWord(line[start:], s)
		if strings.HasPrefix(rest, initArgs) && isZgodCommand(command) {
			return true
		}
	}

	return false
}

func startsCommand(before string) bool {
	return before == "" ||
		strings.HasSuffix(before, "(") ||
		strings.HasSuffix(before, "; ") ||
		strings.HasSuffix(before, "; and ") ||
		strings.HasSuffix(before, "& ")
}

func cutShellWord(text string, s Shell) (string, string) {
	var (
		word  strings.Builder
		quote byte
	)

	for i := 0; i < len(text); i++ {
		char := text[i]

		var next byte
		if i+1 < len(text) {
			next = text[i+1]
		}

		switch {
		case escapesNext(s, quote, char, next):
			word.WriteByte(next)

			i++
		case quote != 0 && char == quote:
			quote = 0
		case quote == 0 && (char == '\'' || char == '"'):
			quote = char
		case quote == 0 && strings.IndexByte(" \t;|&()", char) >= 0:
			return word.String(), text[i:]
		default:
			word.WriteByte(char)
		}
	}

	return word.String(), ""
}

func escapesNext(s Shell, quote byte, char byte, next byte) bool {
	if s == ShellPowerShell || s == ShellPwsh {
		return quote == '\'' && char == '\'' && next == '\''
	}

	if char != '\\' || next == 0 {
		return false
	}

	switch quote {
	case '\'':
		return s == ShellFish && (next == '\'' || next == '\\')
	case '"':
		return next == '"' || next == '\\' || next == '$'
	}

	return true
}

func isZgodCommand(command string) bool {
	name := command[strings.LastIndexAny(command, `/\`)+1:]
	if strings.Contains(command, `\`) || strings.EqualFold(filepath.Ext(name), ".exe") {
		return strings.EqualFold(name, "zgod") || strings.EqualFold(name, "zgod.exe")
	}

	return name == "zgod"
}

func printRestartHint(w io.Writer, s Shell, configPath string) {
	if s == ShellPowerShell || s == ShellPwsh {
		_, _ = fmt.Fprintln(w, "Restart PowerShell or run: . $PROFILE")
	} else {
		_, _ = fmt.Fprintln(w, "Restart your shell or run: source "+configPath)
	}
}
