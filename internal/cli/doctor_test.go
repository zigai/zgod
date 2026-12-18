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
)

func doctorTestBinaryName() string {
	if runtime.GOOS == "windows" {
		return "zgod.exe"
	}

	return "zgod"
}

func setupDoctorTest(t *testing.T) (string, string) {
	t.Helper()

	base := setCLITestHomes(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("SHELL", "")

	binDir := filepath.Join(base, "bin")
	writeDoctorFixture(
		t,
		filepath.Join(binDir, doctorTestBinaryName()),
		"#!/bin/sh\nexit 0\n",
		0o755,
	)
	t.Setenv("PATH", binDir)

	return base, cwd
}

func writeDoctorFixture(t *testing.T, path string, data string, mode os.FileMode) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}

	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}

	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("Chmod(%q): %v", path, err)
	}
}

func runDoctorCommand(t *testing.T, args []string, input string) (int, string, string) {
	t.Helper()

	var out, diagnostics bytes.Buffer

	code := execute(
		append([]string{"doctor"}, args...),
		strings.NewReader(input),
		&out,
		&diagnostics,
	)

	return code, out.String(), diagnostics.String()
}

func parseDoctorReport(t *testing.T, output string) doctorReport {
	t.Helper()

	var report doctorReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("unmarshaling doctor report: %v\n%s", err, output)
	}

	return report
}

func requireDoctorCheck(t *testing.T, report doctorReport, id string) doctorCheck {
	t.Helper()

	for _, check := range report.Checks {
		if check.ID == id {
			return check
		}
	}

	t.Fatalf("missing doctor check %q in %+v", id, report.Checks)

	return doctorCheck{}
}

func hasDoctorCheck(report doctorReport, id string) bool {
	for _, check := range report.Checks {
		if check.ID == id {
			return true
		}
	}

	return false
}

func TestDoctorReadOnlyInvariant(t *testing.T) {
	base, cwd := setupDoctorTest(t)

	beforeBase, err := snapshotFileTree(base)
	if err != nil {
		t.Fatalf("snapshotting base: %v", err)
	}

	beforeCWD, err := snapshotFileTree(cwd)
	if err != nil {
		t.Fatalf("snapshotting cwd: %v", err)
	}

	code, output, diagnostics := runDoctorCommand(t, nil, "")
	if code != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if !strings.Contains(output, "No problems found.") {
		t.Fatalf("stdout=%q, want clean report", output)
	}

	if strings.Contains(diagnostics, "Run 'zgod doctor --fix'") {
		t.Fatalf("unexpected fix hint: %q", diagnostics)
	}

	afterBase, err := snapshotFileTree(base)
	if err != nil {
		t.Fatalf("snapshotting base after run: %v", err)
	}

	afterCWD, err := snapshotFileTree(cwd)
	if err != nil {
		t.Fatalf("snapshotting cwd after run: %v", err)
	}

	if !reflect.DeepEqual(beforeBase, afterBase) {
		t.Fatalf("doctor changed HOME state:\nbefore=%v\nafter=%v", beforeBase, afterBase)
	}

	if !reflect.DeepEqual(beforeCWD, afterCWD) {
		t.Fatalf("doctor changed working directory:\nbefore=%v\nafter=%v", beforeCWD, afterCWD)
	}
}

func TestDoctorBrokenConfigSyntax(t *testing.T) {
	base, _ := setupDoctorTest(t)
	configPath := filepath.Join(base, "config", "zgod", "config.toml")
	writeDoctorFixture(t, configPath, "not = [valid\n", 0o600)

	code, output, diagnostics := runDoctorCommand(t, []string{"--json"}, "")
	if code != 1 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if strings.Contains(diagnostics, "Error:") {
		t.Fatalf("failure banner duplicated in stderr: %q", diagnostics)
	}

	report := parseDoctorReport(t, output)

	load := requireDoctorCheck(t, report, "config.load")
	if load.Status != doctorStatusFail || load.Fix == nil {
		t.Fatalf("config.load=%+v", load)
	}

	keys := requireDoctorCheck(t, report, "config.keys")
	if keys.Status != doctorStatusSkip || keys.Needs != "config.load" ||
		keys.Message != "needs config.load" {
		t.Fatalf("config.keys=%+v", keys)
	}

	validate := requireDoctorCheck(t, report, "config.validate")
	if validate.Status != doctorStatusSkip || validate.Needs != "config.load" {
		t.Fatalf("config.validate=%+v", validate)
	}

	if report.Summary.Fail == 0 {
		t.Fatalf("summary=%+v, want failure", report.Summary)
	}

	textCode, textOut, _ := runDoctorCommand(t, nil, "")
	if textCode != 1 {
		t.Fatalf("text exit=%d", textCode)
	}

	if !strings.Contains(textOut, "Config") || !strings.Contains(textOut, "needs config.load") {
		t.Fatalf("text report missing config checks: %q", textOut)
	}
}

func TestDoctorUnknownConfigKey(t *testing.T) {
	base, _ := setupDoctorTest(t)
	configPath := filepath.Join(base, "config", "zgod", "config.toml")
	writeDoctorFixture(t, configPath, "unknown_key = true\n", 0o600)

	code, output, diagnostics := runDoctorCommand(t, []string{"--json"}, "")
	if code != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report := parseDoctorReport(t, output)

	keys := requireDoctorCheck(t, report, "config.keys")
	if keys.Status != doctorStatusWarn || keys.Fix == nil || keys.Fix.Automatic {
		t.Fatalf("config.keys=%+v", keys)
	}

	if len(keys.Details) != 1 ||
		!strings.Contains(keys.Details[0], `"unknown_key" at `) ||
		!strings.Contains(keys.Details[0], ":1") {
		t.Fatalf("config.keys details=%q", keys.Details)
	}

	load := requireDoctorCheck(t, report, "config.load")
	if load.Status != doctorStatusOK {
		t.Fatalf("config.load=%+v", load)
	}

	_, textOut, _ := runDoctorCommand(t, nil, "")

	wantDetail := `"unknown_key" at ` + filepath.FromSlash("~/config/zgod/config.toml") + ":1"
	if !strings.Contains(textOut, wantDetail) {
		t.Fatalf("text detail not abbreviated/present: %q", textOut)
	}
}

func TestDoctorNoConfig(t *testing.T) {
	base, _ := setupDoctorTest(t)
	configPath := filepath.Join(base, "config", "zgod", "config.toml")
	writeDoctorFixture(t, configPath, "unknown_key = true\n", 0o600)

	code, output, diagnostics := runDoctorCommand(t, []string{"--no-config", "--json"}, "")
	if code != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report := parseDoctorReport(t, output)
	if len(report.Paths.Config) != 1 || report.Paths.Config[0].Status != "skipped" {
		t.Fatalf("paths.config=%+v", report.Paths.Config)
	}

	load := requireDoctorCheck(t, report, "config.load")
	if load.Status != doctorStatusSkip || load.Message != "--no-config" {
		t.Fatalf("config.load=%+v", load)
	}

	keys := requireDoctorCheck(t, report, "config.keys")
	if keys.Status != doctorStatusSkip || keys.Message != "--no-config" {
		t.Fatalf("config.keys=%+v", keys)
	}

	if hasDoctorCheck(report, "config.permissions") {
		t.Fatal("config.permissions should be omitted with --no-config")
	}
}

func TestDoctorDuplicateInstallPaths(t *testing.T) {
	setupDoctorTest(t)

	dirOne := t.TempDir()
	dirTwo := t.TempDir()
	pathOne := filepath.Join(dirOne, doctorTestBinaryName())
	pathTwo := filepath.Join(dirTwo, doctorTestBinaryName())

	writeDoctorFixture(t, pathOne, "#!/bin/sh\nexit 0\n", 0o755)
	writeDoctorFixture(t, pathTwo, "#!/bin/sh\nexit 0\n", 0o755)
	t.Setenv("PATH", dirOne+string(os.PathListSeparator)+dirTwo)

	code, output, diagnostics := runDoctorCommand(t, []string{"--json"}, "")
	if code != 0 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report := parseDoctorReport(t, output)

	install := requireDoctorCheck(t, report, "install.path")
	if install.Status != doctorStatusWarn || install.Message != "2 copies found on PATH" {
		t.Fatalf("install.path=%+v", install)
	}

	if !reflect.DeepEqual(install.Details, []string{pathOne, pathTwo}) {
		t.Fatalf("install.path details=%q, want %q", install.Details, []string{pathOne, pathTwo})
	}

	if install.Fix == nil || install.Fix.Automatic {
		t.Fatalf("install.path fix=%+v", install.Fix)
	}

	linkDir := t.TempDir()
	if err := os.Symlink(pathOne, filepath.Join(linkDir, doctorTestBinaryName())); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	t.Setenv("PATH", dirOne+string(os.PathListSeparator)+linkDir)

	code, output, diagnostics = runDoctorCommand(t, []string{"--json"}, "")
	if code != 0 {
		t.Fatalf("symlink exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report = parseDoctorReport(t, output)

	install = requireDoctorCheck(t, report, "install.path")
	if install.Status != doctorStatusOK ||
		!strings.Contains(install.Message, "no other copies on PATH") {
		t.Fatalf("symlink install.path=%+v", install)
	}
}

func TestDoctorCorruptDatabase(t *testing.T) {
	base, _ := setupDoctorTest(t)
	dbPath := filepath.Join(base, "data", "zgod", "history.db")
	writeDoctorFixture(t, dbPath, "not a sqlite database", 0o600)

	code, output, diagnostics := runDoctorCommand(t, []string{"--json"}, "")
	if code != 1 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if strings.Contains(diagnostics, "Error:") {
		t.Fatalf("failure banner duplicated in stderr: %q", diagnostics)
	}

	report := parseDoctorReport(t, output)

	schema := requireDoctorCheck(t, report, "database.schema")
	if schema.Status != doctorStatusFail || schema.Fix == nil {
		t.Fatalf("database.schema=%+v", schema)
	}

	integrity := requireDoctorCheck(t, report, "database.integrity")
	if integrity.Status != doctorStatusSkip || integrity.Needs != "database.schema" {
		t.Fatalf("database.integrity=%+v", integrity)
	}

	smoke := requireDoctorCheck(t, report, "smoke.suggest")
	if smoke.Status != doctorStatusSkip || smoke.Needs != "database.schema" {
		t.Fatalf("smoke.suggest=%+v", smoke)
	}

	if report.Summary.Fail == 0 {
		t.Fatalf("summary=%+v, want failure", report.Summary)
	}
}

func TestDoctorJSONMatchesTextAndOmitsUnused(t *testing.T) {
	base, _ := setupDoctorTest(t)
	configPath := filepath.Join(base, "config", "zgod", "config.toml")
	writeDoctorFixture(t, configPath, "unknown_key = true\n", 0o600)

	code, jsonOut, diagnostics := runDoctorCommand(t, []string{"--json"}, "")
	if code != 0 {
		t.Fatalf("json exit=%d stdout=%q stderr=%q", code, jsonOut, diagnostics)
	}

	report := parseDoctorReport(t, jsonOut)

	if !strings.Contains(jsonOut, "\n  \"version\":") ||
		!strings.Contains(jsonOut, "\n  \"checks\": [") {
		t.Fatalf("JSON is not 2-space indented:\n%s", jsonOut)
	}

	for _, forbidden := range []string{
		`"cache"`,
		`"state"`,
		`"logs"`,
		`"env_secrets"`,
		`"env"`,
		"Not used",
	} {
		if strings.Contains(jsonOut, forbidden) {
			t.Fatalf("JSON contains unused field %q:\n%s", forbidden, jsonOut)
		}
	}

	counts := map[string]int{}
	for _, check := range report.Checks {
		counts[check.Status]++
	}

	if counts[doctorStatusOK] != report.Summary.OK ||
		counts[doctorStatusInfo] != report.Summary.Info ||
		counts[doctorStatusWarn] != report.Summary.Warn ||
		counts[doctorStatusFail] != report.Summary.Fail ||
		counts[doctorStatusSkip] != report.Summary.Skip {
		t.Fatalf("summary=%+v does not match checks=%v", report.Summary, counts)
	}

	_, textOut, textDiagnostics := runDoctorCommand(t, nil, "")
	if textDiagnostics != "" {
		t.Fatalf("text stderr=%q", textDiagnostics)
	}

	if !strings.Contains(textOut, report.Verdict) {
		t.Fatalf("text missing verdict %q:\n%s", report.Verdict, textOut)
	}

	if !strings.Contains(textOut, doctorSummaryLine(report.Summary)) {
		t.Fatalf("text missing summary line:\n%s", textOut)
	}

	for _, check := range report.Checks {
		if !strings.Contains(textOut, doctorCheckName(check)) {
			t.Fatalf("text missing check name %q:\n%s", doctorCheckName(check), textOut)
		}

		if !strings.Contains(textOut, check.Message) {
			t.Fatalf("text missing check message %q:\n%s", check.Message, textOut)
		}
	}

	if strings.Contains(textOut, "cache") ||
		strings.Contains(textOut, "state") ||
		strings.Contains(textOut, "logs") ||
		strings.Contains(textOut, "Not used") {
		t.Fatalf("text contains unused locations:\n%s", textOut)
	}
}

func TestDoctorNoColorAndPipedOutputNoANSI(t *testing.T) {
	base, _ := setupDoctorTest(t)
	configPath := filepath.Join(base, "config", "zgod", "config.toml")
	writeDoctorFixture(t, configPath, "unknown_key = true\n", 0o644)
	t.Setenv("TERM", "xterm-256color")

	code, output, diagnostics := runDoctorCommand(t, nil, "")
	if code != 0 {
		t.Fatalf("piped exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if strings.Contains(output, "\x1b[") {
		t.Fatalf("piped output contains ANSI escapes: %q", output)
	}

	t.Setenv("NO_COLOR", "1")

	code, output, diagnostics = runDoctorCommand(t, nil, "")
	if code != 0 {
		t.Fatalf("NO_COLOR exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if strings.Contains(output, "\x1b[") {
		t.Fatalf("NO_COLOR output contains ANSI escapes: %q", output)
	}
}

func TestDoctorFixPermissionsAndQuarantine(t *testing.T) {
	base, _ := setupDoctorTest(t)
	configPath := filepath.Join(base, "config", "zgod", "config.toml")
	writeDoctorFixture(t, configPath, "# valid\n", 0o644)

	before, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat config before fix: %v", err)
	}

	// Windows has no group or other permission bits to loosen or repair.
	checksPermissions := runtime.GOOS != "windows"

	quarantinePath := filepath.Join(base, "data", "zgod", "history.db.corrupt-123")
	writeDoctorFixture(t, quarantinePath, "corrupt", 0o600)

	code, output, diagnostics := runDoctorCommand(t, []string{"--fix"}, "n\n")
	if code != 2 {
		t.Fatalf("non-TTY destructive exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if !strings.Contains(diagnostics, "--yes") {
		t.Fatalf("stderr=%q, want --yes guidance", diagnostics)
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}

	if info.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("config permissions changed before confirmation: %04o", info.Mode().Perm())
	}

	if _, err = os.Stat(quarantinePath); err != nil {
		t.Fatalf("quarantine file removed before confirmation: %v", err)
	}

	code, output, diagnostics = runDoctorCommand(t, []string{"--fix", "--yes", "--json"}, "")
	if code != 0 {
		t.Fatalf("fix exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report := parseDoctorReport(t, output)
	if report.Fixes == nil {
		t.Fatal("JSON fixes array missing")
	}

	actionIDs := map[string]bool{}
	for _, action := range *report.Fixes {
		actionIDs[action.ID] = true
	}

	if !actionIDs["database.quarantine"] || actionIDs["config.permissions"] != checksPermissions {
		t.Fatalf(
			"fixes=%+v, want database.quarantine and config.permissions=%t",
			*report.Fixes,
			checksPermissions,
		)
	}

	if _, err = os.Stat(quarantinePath); !os.IsNotExist(err) {
		t.Fatalf("quarantine file still exists: %v", err)
	}

	if checksPermissions {
		info, err = os.Stat(configPath)
		if err != nil {
			t.Fatalf("stat config after fix: %v", err)
		}

		if info.Mode().Perm() != 0o600 {
			t.Fatalf("config permissions=%04o, want 0600", info.Mode().Perm())
		}

		permissions := requireDoctorCheck(t, report, "config.permissions")
		if permissions.Status != doctorStatusOK || !strings.Contains(permissions.Message, "0600") {
			t.Fatalf("final config.permissions=%+v", permissions)
		}
	}

	if hasDoctorCheck(report, "database.quarantine") {
		t.Fatalf("database.quarantine still present after cleanup: %+v", report.Checks)
	}

	if report.Summary.Fail != 0 || report.Summary.Warn != 0 {
		t.Fatalf("summary=%+v, want no failures or warnings", report.Summary)
	}
}

func TestDoctorPendingRecordsFix(t *testing.T) {
	base, _ := setupDoctorTest(t)
	dbPath := filepath.Join(base, "data", "zgod", "history.db")
	pendingPath := filepath.Join(dbPath+".pending", "00000000000000000001-1-1-00.json")
	record := `{"tsMs":1700000000000,"duration":0,"exitCode":0,` +
		`"command":"echo pending","directory":"/tmp","sessionId":"s1","hostname":"host"}` + "\n"
	writeDoctorFixture(t, pendingPath, record, 0o600)

	code, output, diagnostics := runDoctorCommand(t, []string{"--json"}, "")
	if code != 0 {
		t.Fatalf("report exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report := parseDoctorReport(t, output)

	pending := requireDoctorCheck(t, report, "database.pending")
	if pending.Status != doctorStatusWarn || pending.Fix == nil || !pending.Fix.Automatic {
		t.Fatalf("database.pending=%+v", pending)
	}

	code, output, diagnostics = runDoctorCommand(t, []string{"--fix", "--json"}, "")
	if code != 0 {
		t.Fatalf("fix exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	report = parseDoctorReport(t, output)
	if report.Fixes == nil || len(*report.Fixes) == 0 {
		t.Fatalf("fixes=%+v, want database.pending action", report.Fixes)
	}

	if _, err := os.Stat(pendingPath); !os.IsNotExist(err) {
		t.Fatalf("pending record still exists: %v", err)
	}

	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("database was not created by drain: %v", err)
	}

	if hasDoctorCheck(report, "database.pending") {
		t.Fatalf("database.pending still present after drain: %+v", report.Checks)
	}

	schema := requireDoctorCheck(t, report, "database.schema")
	if schema.Status != doctorStatusOK {
		t.Fatalf("database.schema=%+v", schema)
	}
}

func TestDoctorYesRequiresFix(t *testing.T) {
	setupDoctorTest(t)

	code, output, diagnostics := runDoctorCommand(t, []string{"--yes"}, "")
	if code != 2 {
		t.Fatalf("exit=%d stdout=%q stderr=%q", code, output, diagnostics)
	}

	if output != "" {
		t.Fatalf("stdout=%q, want empty", output)
	}

	if !strings.Contains(diagnostics, "--yes requires --fix") {
		t.Fatalf("stderr=%q, want --yes requires --fix", diagnostics)
	}
}
