package cli

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"go/build"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/zigai/strata"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/paths"
	"github.com/zigai/zgod/internal/shell"
)

const (
	doctorStatusOK   = "ok"
	doctorStatusInfo = "info"
	doctorStatusWarn = "warn"
	doctorStatusFail = "fail"
	doctorStatusSkip = "skip"

	doctorGroupInstall  = "Install"
	doctorGroupConfig   = "Config"
	doctorGroupDatabase = "Database"
	doctorGroupShell    = "Shell"
	doctorGroupSmoke    = "Smoke"

	doctorStatusWidth = 4
	doctorSizeUnit    = 1 << 10
	doctorLooseMask   = 0o077
)

type doctorBuild struct {
	Commit string `json:"commit"`
	Date   string `json:"date,omitempty"`
	Target string `json:"target"`
}

type doctorInstall struct {
	Executable string `json:"executable"`
	Method     string `json:"method,omitempty"`
}

type doctorPathEntry struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Source string `json:"source,omitempty"`
}

type doctorPaths struct {
	Config   []doctorPathEntry `json:"config"`
	Data     string            `json:"data"`
	Database string            `json:"database"`
}

type doctorFix struct {
	Manual    string `json:"manual"`
	Automatic bool   `json:"automatic"`
}

type doctorCheck struct {
	ID      string     `json:"id"`
	Group   string     `json:"group"`
	Status  string     `json:"status"`
	Message string     `json:"message"`
	Details []string   `json:"details,omitempty"`
	Needs   string     `json:"needs,omitempty"`
	Fix     *doctorFix `json:"fix,omitempty"`
}

type doctorSummary struct {
	OK   int `json:"ok"`
	Info int `json:"info"`
	Warn int `json:"warn"`
	Fail int `json:"fail"`
	Skip int `json:"skip"`
}

type doctorFixAction struct {
	ID     string `json:"id"`
	Action string `json:"action"`
	Result string `json:"result"`
}

type doctorReport struct {
	Version string             `json:"version"`
	Build   doctorBuild        `json:"build"`
	Install doctorInstall      `json:"install"`
	Paths   doctorPaths        `json:"paths"`
	Env     map[string]string  `json:"env,omitempty"`
	Checks  []doctorCheck      `json:"checks"`
	Verdict string             `json:"verdict"`
	Summary doctorSummary      `json:"summary"`
	Fixes   *[]doctorFixAction `json:"fixes,omitempty"`
}

type doctorState struct {
	inspection             config.Inspection
	noConfig               bool
	dataDir                string
	dbPath                 string
	dbPathValidationFailed bool
}

type doctorDatabaseObservation struct {
	exists   bool
	schemaOK bool
}

func registerDoctorCommand(root *cobra.Command) {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Diagnose local environment and installation",
		Args: func(cmd *cobra.Command, args []string) error {
			if flagBool(cmd, "yes") && !flagBool(cmd, "fix") {
				return fmt.Errorf("%w: --yes requires --fix", errUsage)
			}

			return noArgs()(cmd, args)
		},
		RunE: runDoctor,
	}

	cmd.Flags().SortFlags = false
	cmd.Flags().Bool("fix", false, "Apply automatic repairs for detected problems")
	cmd.Flags().BoolP("yes", "y", false, "Confirm destructive repairs without prompting")
	cmd.Flags().Bool("json", false, "Emit the diagnostic report as JSON")

	root.AddCommand(cmd)
}

func runDoctor(cmd *cobra.Command, _ []string) error {
	state := collectDoctorState(cmd)
	report := collectDoctorReport(state)
	ranFix := flagBool(cmd, "fix")

	if ranFix {
		fixes, err := applyDoctorFixes(cmd, state, report, flagBool(cmd, "yes"))
		if err != nil {
			return err
		}

		state = collectDoctorState(cmd)
		report = collectDoctorReport(state)

		fixCopy := fixes
		if fixCopy == nil {
			fixCopy = []doctorFixAction{}
		}

		report.Fixes = &fixCopy
		if home, homeErr := os.UserHomeDir(); homeErr == nil {
			abbreviateDoctorReport(&report, home)
		}
	}

	if flagBool(cmd, "json") {
		if err := writeJSON(cmd.OutOrStdout(), report); err != nil {
			return fmt.Errorf("writing doctor report: %w", err)
		}
	} else if err := renderDoctorText(cmd, report); err != nil {
		return err
	}

	if !ranFix {
		if err := writeDoctorFixHint(cmd, report.Checks); err != nil {
			return err
		}
	}

	if report.Summary.Fail > 0 {
		return exitError{code: 1}
	}

	return nil
}

func collectDoctorState(cmd *cobra.Command) doctorState {
	opts := configOptions(cmd)
	inspection := config.Inspect(opts)
	dataDir, _ := paths.DataDir()
	dbPathValidationFailed := isDBPathValidationError(inspection.ValidateErr)
	dbPath := ""

	if !dbPathValidationFailed {
		if resolved, err := inspection.Config.DatabasePath(); err == nil {
			dbPath = resolved
		}
	}

	if dbPath == "" {
		dbPath, _ = paths.DatabaseFile()
	}

	return doctorState{
		inspection:             inspection,
		noConfig:               opts.NoConfig,
		dataDir:                dataDir,
		dbPath:                 dbPath,
		dbPathValidationFailed: dbPathValidationFailed,
	}
}

func isDBPathValidationError(err error) bool {
	if err == nil {
		return false
	}

	configErr, ok := errors.AsType[*strata.ConfigError](err)

	return ok && configErr.Key == "db.path"
}

func collectDoctorReport(state doctorState) doctorReport {
	version, buildData := doctorBuildInfo()
	executable := doctorExecutable()

	configEntries := make([]doctorPathEntry, 0, len(state.inspection.Files))
	for _, file := range state.inspection.Files {
		configEntries = append(configEntries, doctorPathEntry{
			Path:   file.Path,
			Status: file.Status,
			Source: file.Source,
		})
	}

	checks := make([]doctorCheck, 0, 16)
	checks = append(checks, installChecks()...)
	checks = append(checks, configChecks(state)...)

	databaseResult, observation := databaseChecks(state)
	checks = append(checks, databaseResult...)
	checks = append(checks, shellChecks()...)
	checks = append(checks, smokeChecks(state, observation)...)

	summary := summarizeDoctorChecks(checks)
	report := doctorReport{
		Version: version,
		Build:   buildData,
		Install: doctorInstall{Executable: executable, Method: detectInstallMethod(executable)},
		Paths: doctorPaths{
			Config:   configEntries,
			Data:     state.dataDir,
			Database: state.dbPath,
		},
		Env:     doctorEnvironment(),
		Checks:  checks,
		Verdict: doctorVerdict(summary),
		Summary: summary,
		Fixes:   nil,
	}

	if home, err := os.UserHomeDir(); err == nil {
		abbreviateDoctorReport(&report, home)
	}

	return report
}

func doctorBuildInfo() (string, doctorBuild) {
	info, _ := debug.ReadBuildInfo()
	versionValue := version

	if info != nil {
		versionValue = doctorBuildVersion(info)
	}

	commitValue, modified, date := doctorBuildSettings(info)
	if modified == "true" {
		commitValue += ", dirty"
	}

	return versionValue, doctorBuild{
		Commit: commitValue,
		Date:   date,
		Target: runtime.GOOS + "/" + runtime.GOARCH,
	}
}

func doctorBuildVersion(info *debug.BuildInfo) string {
	if version == "dev" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}

	return version
}

func doctorBuildSettings(info *debug.BuildInfo) (string, string, string) {
	commitValue := commit
	modified := dirty
	date := ""

	if info == nil {
		return commitValue, modified, date
	}

	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			if commitValue == "none" {
				commitValue = setting.Value[:min(shortCommitLen, len(setting.Value))]
			}
		case "vcs.modified":
			if modified == "" {
				modified = setting.Value
			}
		case "vcs.time":
			if parsed, err := time.Parse(time.RFC3339, setting.Value); err == nil {
				date = parsed.Format("2006-01-02")
			}
		}
	}

	return commitValue, modified, date
}

func doctorExecutable() string {
	executable, err := os.Executable()
	if err != nil || executable == "" {
		executable = os.Args[0]
	}

	if executable == "" {
		return "zgod"
	}

	if absolute, err := filepath.Abs(executable); err == nil {
		return absolute
	}

	return executable
}

func detectInstallMethod(executable string) string {
	clean := filepath.Clean(executable)
	gobin := os.Getenv("GOBIN")
	gopath := os.Getenv("GOPATH")

	if gopath == "" {
		gopath = build.Default.GOPATH
	}

	if gopath == "" {
		if home, err := os.UserHomeDir(); err == nil {
			gopath = filepath.Join(home, "go")
		}
	}

	switch {
	case doctorPathUnder(clean, gobin):
		return "go"
	case doctorPathUnder(clean, filepath.Join(gopath, "bin")):
		return "go"
	case strings.Contains(filepath.ToSlash(clean), "/opt/homebrew/"),
		strings.Contains(filepath.ToSlash(clean), "/Cellar/"):
		return "homebrew"
	case doctorPathUnder(clean, filepath.Join(homeDirOrEmpty(), ".local", "bin")):
		return "local"
	case doctorPathUnder(clean, "/usr/bin"):
		return "system"
	case doctorPathUnder(clean, "/usr/local/bin"):
		return "system"
	default:
		return ""
	}
}

func homeDirOrEmpty() string {
	home, _ := os.UserHomeDir()
	return home
}

func doctorPathUnder(path string, dir string) bool {
	if dir == "" {
		return false
	}

	relative, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil {
		return false
	}

	return relative != "." &&
		relative != ".." &&
		!strings.HasPrefix(relative, ".."+string(os.PathSeparator))
}

func doctorEnvironment() map[string]string {
	nameSet := map[string]struct{}{"ZGOD_CONFIG": {}, "ZGOD_BIN": {}}

	for _, envVar := range strata.EnvVars[config.Config](config.EnvPrefix) {
		if envVar.Name != "" {
			nameSet[envVar.Name] = struct{}{}
		}

		for _, name := range envVar.Names {
			nameSet[name] = struct{}{}
		}
	}

	names := make([]string, 0, len(nameSet))
	for name := range nameSet {
		names = append(names, name)
	}

	sort.Strings(names)

	env := make(map[string]string)

	for _, name := range names {
		if value, ok := os.LookupEnv(name); ok && value != "" {
			env[name] = value
		}
	}

	if len(env) == 0 {
		return nil
	}

	return env
}

func newDoctorCheck(id string, group string, status string, message string) doctorCheck {
	return doctorCheck{
		ID:      id,
		Group:   group,
		Status:  status,
		Message: message,
		Details: nil,
		Needs:   "",
		Fix:     nil,
	}
}

func (c doctorCheck) withDetails(details ...string) doctorCheck {
	c.Details = details
	return c
}

func (c doctorCheck) withNeeds(checkID string) doctorCheck {
	c.Needs = checkID
	return c
}

func (c doctorCheck) withFix(manual string, automatic bool) doctorCheck {
	c.Fix = &doctorFix{Manual: manual, Automatic: automatic}
	return c
}

func installChecks() []doctorCheck {
	type executableCopy struct {
		path string
		info os.FileInfo
	}

	name := "zgod"
	if runtime.GOOS == "windows" {
		name = "zgod.exe"
	}

	copies := make([]executableCopy, 0, 2)

	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}

		candidate := filepath.Join(dir, name)

		//nolint:gosec // PATH entries are exactly the paths doctor must inspect
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}

		if runtime.GOOS != "windows" && info.Mode().Perm()&0o111 == 0 {
			continue
		}

		duplicate := false

		for _, existing := range copies {
			if os.SameFile(existing.info, info) {
				duplicate = true
				break
			}
		}

		if duplicate {
			continue
		}

		copies = append(copies, executableCopy{path: candidate, info: info})
	}

	switch len(copies) {
	case 1:
		return []doctorCheck{
			newDoctorCheck(
				"install.path",
				doctorGroupInstall,
				doctorStatusOK,
				copies[0].path+", no other copies on PATH",
			),
		}
	case 0:
		return []doctorCheck{
			newDoctorCheck(
				"install.path",
				doctorGroupInstall,
				doctorStatusInfo,
				"zgod not found on PATH",
			),
		}
	default:
		details := make([]string, len(copies))
		for i, copyPath := range copies {
			details[i] = copyPath.path
		}

		return []doctorCheck{
			newDoctorCheck(
				"install.path",
				doctorGroupInstall,
				doctorStatusWarn,
				fmt.Sprintf("%d copies found on PATH", len(copies)),
			).withDetails(details...).withFix(
				"Remove unused copies so PATH resolves to one binary",
				false,
			),
		}
	}
}

func configChecks(state doctorState) []doctorCheck {
	inspection := state.inspection
	checks := make([]doctorCheck, 0, 4)

	switch {
	case state.noConfig:
		checks = append(
			checks,
			newDoctorCheck("config.load", doctorGroupConfig, doctorStatusSkip, "--no-config"),
		)
	case inspection.LoadErr != nil:
		fix := "Fix the configuration file"
		if inspection.ProblemPath != "" {
			fix = "Fix or remove " + inspection.ProblemPath
		}

		checks = append(
			checks,
			newDoctorCheck(
				"config.load",
				doctorGroupConfig,
				doctorStatusFail,
				inspection.LoadErr.Error(),
			).withFix(fix, false),
		)
	case inspection.HasConfigFile:
		checks = append(
			checks,
			newDoctorCheck(
				"config.load",
				doctorGroupConfig,
				doctorStatusOK,
				"Configuration loaded",
			),
		)
	default:
		checks = append(checks, newDoctorCheck(
			"config.load",
			doctorGroupConfig,
			doctorStatusInfo,
			"Using built-in defaults (no config file on disk)",
		))
	}

	checks = append(checks, configKeysCheck(inspection, state.noConfig)...)
	checks = append(checks, configValidateCheck(inspection))

	if runtime.GOOS != "windows" {
		if permissions := configPermissionsCheck(inspection); permissions != nil {
			checks = append(checks, *permissions)
		}
	}

	return checks
}

func configKeysCheck(inspection config.Inspection, noConfig bool) []doctorCheck {
	if noConfig {
		return []doctorCheck{
			newDoctorCheck("config.keys", doctorGroupConfig, doctorStatusSkip, "--no-config"),
		}
	}

	if inspection.LoadErr != nil {
		return []doctorCheck{
			newDoctorCheck("config.keys", doctorGroupConfig, doctorStatusSkip, "needs config.load").
				withNeeds("config.load"),
		}
	}

	if !inspection.HasConfigFile {
		return nil
	}

	if len(inspection.UnknownKeys) > 0 {
		details := make([]string, len(inspection.UnknownKeys))
		for i, unknown := range inspection.UnknownKeys {
			details[i] = formatDoctorUnknownKey(unknown)
		}

		word := "keys"
		if len(inspection.UnknownKeys) == 1 {
			word = "key"
		}

		return []doctorCheck{
			newDoctorCheck(
				"config.keys",
				doctorGroupConfig,
				doctorStatusWarn,
				fmt.Sprintf("%d unknown %s", len(inspection.UnknownKeys), word),
			).withDetails(details...).withFix(
				"Rename or remove the unknown configuration keys",
				false,
			),
		}
	}

	return []doctorCheck{
		newDoctorCheck("config.keys", doctorGroupConfig, doctorStatusOK, "All keys recognized"),
	}
}

func formatDoctorUnknownKey(unknown config.UnknownKey) string {
	location := unknown.Path
	if unknown.Line > 0 {
		location = fmt.Sprintf("%s:%d", unknown.Path, unknown.Line)
	}

	detail := fmt.Sprintf("%q at %s", unknown.Key, location)
	if unknown.Suggestion != "" {
		detail += fmt.Sprintf(" (did you mean %q?)", unknown.Suggestion)
	}

	return detail
}

func configValidateCheck(inspection config.Inspection) doctorCheck {
	if inspection.LoadErr != nil {
		return newDoctorCheck(
			"config.validate",
			doctorGroupConfig,
			doctorStatusSkip,
			"needs config.load",
		).withNeeds("config.load")
	}

	if inspection.ValidateErr != nil {
		return newDoctorCheck(
			"config.validate",
			doctorGroupConfig,
			doctorStatusFail,
			inspection.ValidateErr.Error(),
		).withFix("Fix invalid configuration values", false)
	}

	return newDoctorCheck(
		"config.validate",
		doctorGroupConfig,
		doctorStatusOK,
		"Configuration is valid",
	)
}

func configPermissionsCheck(inspection config.Inspection) *doctorCheck {
	if len(inspection.PermissionPaths) == 0 {
		return nil
	}

	var (
		firstPath string
		firstMode os.FileMode
		loosePath string
		looseMode os.FileMode
	)

	for _, path := range inspection.PermissionPaths {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}

		mode := info.Mode().Perm()

		if firstPath == "" {
			firstPath = path
			firstMode = mode
		}

		if mode&doctorLooseMask != 0 && loosePath == "" {
			loosePath = path
			looseMode = mode
		}
	}

	if loosePath != "" {
		check := newDoctorCheck(
			"config.permissions",
			doctorGroupConfig,
			doctorStatusWarn,
			fmt.Sprintf("%s is accessible to group/others (mode %04o)", loosePath, looseMode),
		).withFix("chmod 600 "+loosePath, true)

		return &check
	}

	if firstPath == "" {
		return nil
	}

	check := newDoctorCheck(
		"config.permissions",
		doctorGroupConfig,
		doctorStatusOK,
		fmt.Sprintf("%s permissions %04o", firstPath, firstMode),
	)

	return &check
}

func databaseChecks(state doctorState) ([]doctorCheck, doctorDatabaseObservation) {
	checks := make([]doctorCheck, 0, 5)
	observation := doctorDatabaseObservation{exists: false, schemaOK: false}

	if state.dbPathValidationFailed {
		checks = append(checks, newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusSkip,
			"needs config.validate",
		).withNeeds("config.validate"))

		return checks, observation
	}

	dbPath := state.dbPath
	if dbPath == "" {
		checks = append(checks, newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusFail,
			"Database path could not be resolved",
		).withFix("Set db.path or ZGOD_CONFIG", false))

		return checks, observation
	}

	info, statErr := os.Stat(dbPath)
	switch {
	case errors.Is(statErr, os.ErrNotExist):
		checks = append(checks, newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusInfo,
			fmt.Sprintf("No history database yet at %s; created on first recorded command", dbPath),
		))
	case statErr != nil:
		checks = append(checks, newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusFail,
			fmt.Sprintf("Cannot access database at %s: %v", dbPath, statErr),
		).withFix("Check permissions on "+dbPath, false))
	case info.IsDir():
		checks = append(checks, newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusFail,
			fmt.Sprintf("Database path %s is a directory", dbPath),
		).withFix("Move or remove "+dbPath, false))
	default:
		observation.exists = true

		checks = append(checks, databaseFileCheck(dbPath, info))
	}

	if observation.exists {
		schemaCheck, schemaOK := databaseSchemaCheck(dbPath)
		observation.schemaOK = schemaOK

		checks = append(checks, schemaCheck)

		if schemaOK {
			checks = append(checks, databaseIntegrityCheck(dbPath))
		} else {
			checks = append(checks, newDoctorCheck(
				"database.integrity",
				doctorGroupDatabase,
				doctorStatusSkip,
				"needs database.schema",
			).withNeeds("database.schema"))
		}
	}

	checks = append(checks, databasePendingChecks(dbPath)...)
	checks = append(checks, databaseQuarantineChecks(dbPath)...)

	return checks, observation
}

func databaseFileCheck(dbPath string, info os.FileInfo) doctorCheck {
	if runtime.GOOS != "windows" && info.Mode().Perm()&doctorLooseMask != 0 {
		return newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusWarn,
			fmt.Sprintf("%s is accessible to group/others (mode %04o)", dbPath, info.Mode().Perm()),
		).withFix("chmod 600 "+dbPath, true)
	}

	file, err := os.Open(dbPath)
	if err != nil {
		return newDoctorCheck(
			"database.file",
			doctorGroupDatabase,
			doctorStatusFail,
			fmt.Sprintf("%s is not readable: %v", dbPath, err),
		).withFix("chmod 600 "+dbPath, true)
	}

	_ = file.Close()

	return newDoctorCheck(
		"database.file",
		doctorGroupDatabase,
		doctorStatusOK,
		fmt.Sprintf("%s (%s)", dbPath, formatDoctorByteSize(info.Size())),
	)
}

func databaseSchemaCheck(dbPath string) (doctorCheck, bool) {
	database, err := db.OpenReadOnly(context.Background(), dbPath)
	if err != nil {
		return newDoctorCheck(
			"database.schema",
			doctorGroupDatabase,
			doctorStatusFail,
			fmt.Sprintf("Opening database read-only: %v", err),
		).withFix("Inspect or replace "+dbPath, false), false
	}

	versionErr := db.ValidateSupportedSchemaVersion(context.Background(), database)
	schemaErr := db.ValidateHistorySchema(database)
	closeErr := database.Close()

	if versionErr != nil || schemaErr != nil {
		combined := errors.Join(versionErr, schemaErr)

		return newDoctorCheck(
			"database.schema",
			doctorGroupDatabase,
			doctorStatusFail,
			combined.Error(),
		).withFix("Inspect or replace "+dbPath, false), false
	}

	if closeErr != nil {
		return newDoctorCheck(
			"database.schema",
			doctorGroupDatabase,
			doctorStatusFail,
			fmt.Sprintf("Closing database: %v", closeErr),
		).withFix("Inspect or replace "+dbPath, false), false
	}

	return newDoctorCheck(
		"database.schema",
		doctorGroupDatabase,
		doctorStatusOK,
		"History schema is valid",
	), true
}

func databaseIntegrityCheck(dbPath string) doctorCheck {
	database, err := db.OpenReadOnly(context.Background(), dbPath)
	if err != nil {
		return newDoctorCheck(
			"database.integrity",
			doctorGroupDatabase,
			doctorStatusFail,
			fmt.Sprintf("Opening database read-only: %v", err),
		).withFix("Inspect or replace "+dbPath, false)
	}

	findings, checkErr := runDoctorQuickCheck(database)
	closeErr := database.Close()

	if checkErr != nil {
		return newDoctorCheck(
			"database.integrity",
			doctorGroupDatabase,
			doctorStatusFail,
			checkErr.Error(),
		).withFix("Inspect or replace "+dbPath, false)
	}

	if len(findings) == 1 && strings.EqualFold(strings.TrimSpace(findings[0]), "ok") {
		if closeErr != nil {
			return newDoctorCheck(
				"database.integrity",
				doctorGroupDatabase,
				doctorStatusFail,
				fmt.Sprintf("Closing database: %v", closeErr),
			).withFix("Inspect or replace "+dbPath, false)
		}

		return newDoctorCheck(
			"database.integrity",
			doctorGroupDatabase,
			doctorStatusOK,
			"SQLite quick_check passed",
		)
	}

	message := "SQLite quick_check returned no rows"
	if len(findings) > 0 {
		message = "SQLite quick_check failed: " + strings.Join(findings, "; ")
	}

	return newDoctorCheck(
		"database.integrity",
		doctorGroupDatabase,
		doctorStatusFail,
		message,
	).withFix("Inspect or replace "+dbPath, false)
}

func runDoctorQuickCheck(database *sql.DB) ([]string, error) {
	rows, err := database.QueryContext(context.Background(), "PRAGMA quick_check")
	if err != nil {
		return nil, fmt.Errorf("running SQLite quick_check: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var findings []string

	for rows.Next() {
		var finding string
		if err = rows.Scan(&finding); err != nil {
			return nil, fmt.Errorf("scanning SQLite quick_check result: %w", err)
		}

		findings = append(findings, finding)
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating SQLite quick_check results: %w", err)
	}

	return findings, nil
}

func databasePendingChecks(dbPath string) []doctorCheck {
	if dbPath == "" {
		return nil
	}

	pendingPaths, err := pendingRecordPaths(dbPath)
	if err != nil || len(pendingPaths) == 0 {
		return nil
	}

	word := "records"
	if len(pendingPaths) == 1 {
		word = "record"
	}

	return []doctorCheck{
		newDoctorCheck(
			"database.pending",
			doctorGroupDatabase,
			doctorStatusWarn,
			fmt.Sprintf("%d pending history %s queued", len(pendingPaths), word),
		).withFix("Drain queued records into database", true),
	}
}

func databaseQuarantineChecks(dbPath string) []doctorCheck {
	if dbPath == "" {
		return nil
	}

	files := doctorQuarantineFiles(dbPath)
	if len(files) == 0 {
		return nil
	}

	details := make([]string, len(files))
	for i, path := range files {
		details[i] = filepath.Base(path)
	}

	word := "files"
	if len(files) == 1 {
		word = "file"
	}

	return []doctorCheck{
		newDoctorCheck(
			"database.quarantine",
			doctorGroupDatabase,
			doctorStatusWarn,
			fmt.Sprintf("%d quarantined corrupt database %s", len(files), word),
		).withDetails(details...).withFix("Inspect or remove quarantined files", true),
	}
}

func doctorQuarantineFiles(dbPath string) []string {
	dir := filepath.Dir(dbPath)
	base := filepath.Base(dbPath)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	prefixes := []string{
		base + ".corrupt-",
		base + "-wal.corrupt-",
		base + "-shm.corrupt-",
	}

	var files []string

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		name := entry.Name()
		matched := false

		for _, prefix := range prefixes {
			if strings.HasPrefix(name, prefix) {
				matched = true
				break
			}
		}

		if matched {
			files = append(files, filepath.Join(dir, name))
		}
	}

	sort.Strings(files)

	return files
}

func shellChecks() []doctorCheck {
	shellName := filepath.Base(os.Getenv("SHELL"))

	var parsed shell.Shell

	switch shellName {
	case "bash":
		parsed = shell.ShellBash
	case "zsh":
		parsed = shell.ShellZsh
	case "fish":
		parsed = shell.ShellFish
	default:
		return []doctorCheck{
			newDoctorCheck(
				"shell.integration",
				doctorGroupShell,
				doctorStatusInfo,
				"Could not detect supported shell from $SHELL",
			),
		}
	}

	profilePath, err := shell.ProfilePath(parsed)
	if err != nil {
		return []doctorCheck{
			newDoctorCheck(
				"shell.integration",
				doctorGroupShell,
				doctorStatusInfo,
				fmt.Sprintf("Could not resolve %s profile path", shellName),
			),
		}
	}

	content, readErr := os.ReadFile(profilePath)
	if readErr == nil && strings.Contains(string(content), "zgod init") {
		return []doctorCheck{
			newDoctorCheck(
				"shell.integration",
				doctorGroupShell,
				doctorStatusOK,
				fmt.Sprintf("%s integration found in %s", shellName, profilePath),
			),
		}
	}

	return []doctorCheck{
		newDoctorCheck(
			"shell.integration",
			doctorGroupShell,
			doctorStatusWarn,
			fmt.Sprintf("%s integration not found in %s", shellName, profilePath),
		).withFix("zgod install "+shellName, false),
	}
}

func smokeChecks(state doctorState, observation doctorDatabaseObservation) []doctorCheck {
	if !observation.exists {
		return nil
	}

	if !observation.schemaOK {
		return []doctorCheck{
			newDoctorCheck(
				"smoke.suggest",
				doctorGroupSmoke,
				doctorStatusSkip,
				"needs database.schema",
			).withNeeds("database.schema"),
		}
	}

	database, err := db.OpenReadOnly(context.Background(), state.dbPath)
	if err != nil {
		return []doctorCheck{
			newDoctorCheck(
				"smoke.suggest",
				doctorGroupSmoke,
				doctorStatusFail,
				fmt.Sprintf("Opening database read-only: %v", err),
			).withFix("Inspect or replace "+state.dbPath, false),
		}
	}

	_, suggestErr := db.NewHistoryStore(database).Suggest(
		context.Background(),
		db.SuggestOptions{Limit: 1},
	)
	closeErr := database.Close()

	if suggestErr != nil {
		return []doctorCheck{
			newDoctorCheck(
				"smoke.suggest",
				doctorGroupSmoke,
				doctorStatusFail,
				fmt.Sprintf("Read-only suggestion query failed: %v", suggestErr),
			).withFix("Inspect or replace "+state.dbPath, false),
		}
	}

	if closeErr != nil {
		return []doctorCheck{
			newDoctorCheck(
				"smoke.suggest",
				doctorGroupSmoke,
				doctorStatusFail,
				fmt.Sprintf("Closing database: %v", closeErr),
			).withFix("Inspect or replace "+state.dbPath, false),
		}
	}

	return []doctorCheck{
		newDoctorCheck(
			"smoke.suggest",
			doctorGroupSmoke,
			doctorStatusOK,
			"Read-only suggestion query succeeded",
		),
	}
}

func summarizeDoctorChecks(checks []doctorCheck) doctorSummary {
	var summary doctorSummary

	for _, check := range checks {
		switch check.Status {
		case doctorStatusOK:
			summary.OK++
		case doctorStatusInfo:
			summary.Info++
		case doctorStatusWarn:
			summary.Warn++
		case doctorStatusFail:
			summary.Fail++
		case doctorStatusSkip:
			summary.Skip++
		}
	}

	return summary
}

func doctorVerdict(summary doctorSummary) string {
	switch {
	case summary.Fail == 0 && summary.Warn == 0:
		return "No problems found."
	case summary.Fail == 0:
		return fmt.Sprintf(
			"No failures; %d %s.",
			summary.Warn,
			pluralizeDoctor(summary.Warn, "warning", "warnings"),
		)
	case summary.Warn == 0:
		return fmt.Sprintf(
			"%d %s %s attention.",
			summary.Fail,
			pluralizeDoctor(summary.Fail, "failure", "failures"),
			pluralizeDoctor(summary.Fail, "needs", "need"),
		)
	default:
		return fmt.Sprintf(
			"%d %s and %d %s need attention.",
			summary.Fail,
			pluralizeDoctor(summary.Fail, "failure", "failures"),
			summary.Warn,
			pluralizeDoctor(summary.Warn, "warning", "warnings"),
		)
	}
}

func pluralizeDoctor(count int, singular string, plural string) string {
	if count == 1 {
		return singular
	}

	return plural
}

func applyDoctorFixes(
	cmd *cobra.Command,
	state doctorState,
	report doctorReport,
	yes bool,
) ([]doctorFixAction, error) {
	automatic := doctorAutomaticFixes(report)
	quarantine := doctorQuarantineFiles(state.dbPath)
	destructive := automatic["database.quarantine"] && len(quarantine) > 0
	confirmDestructive := false

	if destructive {
		confirmed, err := confirmDoctorQuarantine(cmd, quarantine, yes)
		if err != nil {
			return nil, err
		}

		confirmDestructive = confirmed
	}

	fixes := make([]doctorFixAction, 0, 4)
	applyDoctorSafeFixes(cmd, state, automatic, &fixes)

	if destructive {
		if confirmDestructive {
			applyDoctorQuarantineFix(cmd, quarantine, &fixes)
		} else {
			appendDoctorDeclinedQuarantine(cmd, &fixes)
		}
	}

	return fixes, nil
}

func doctorAutomaticFixes(report doctorReport) map[string]bool {
	automatic := make(map[string]bool)

	for _, check := range report.Checks {
		if (check.Status == doctorStatusWarn || check.Status == doctorStatusFail) &&
			check.Fix != nil &&
			check.Fix.Automatic {
			automatic[check.ID] = true
		}
	}

	return automatic
}

func confirmDoctorQuarantine(
	cmd *cobra.Command,
	quarantine []string,
	yes bool,
) (bool, error) {
	if yes {
		return true, nil
	}

	if flagBool(cmd, "json") || !inputIsTerminal(cmd) {
		return false, fmt.Errorf(
			"%w: removing quarantined database files requires --yes",
			errUsage,
		)
	}

	return promptDoctorConfirm(
		cmd,
		fmt.Sprintf("Remove %d quarantined database file(s)?", len(quarantine)),
	)
}

func appendDoctorDeclinedQuarantine(cmd *cobra.Command, fixes *[]doctorFixAction) {
	action := "remove quarantined database files"
	result := "declined"
	*fixes = append(*fixes, doctorFixAction{
		ID:     "database.quarantine",
		Action: action,
		Result: result,
	})

	_, _ = fmt.Fprintf(
		cmd.ErrOrStderr(),
		"database.quarantine: %s (%s)\n",
		action,
		result,
	)
}

func applyDoctorSafeFixes(
	cmd *cobra.Command,
	state doctorState,
	automatic map[string]bool,
	fixes *[]doctorFixAction,
) {
	if automatic["config.permissions"] {
		loose := doctorLooseConfigPaths(state.inspection.PermissionPaths)
		if len(loose) > 0 {
			runDoctorFix(
				cmd,
				fixes,
				"config.permissions",
				"chmod 600 "+strings.Join(loose, ", "),
				func() error {
					var errs []error

					for _, path := range loose {
						if err := os.Chmod(path, 0o600); err != nil {
							errs = append(errs, fmt.Errorf("chmod %s: %w", path, err))
						}
					}

					return errors.Join(errs...)
				},
			)
		}
	}

	if automatic["database.file"] && state.dbPath != "" {
		runDoctorFix(cmd, fixes, "database.file", "chmod 600 "+state.dbPath, func() error {
			if err := os.Chmod(state.dbPath, 0o600); err != nil {
				return fmt.Errorf("chmod %s: %w", state.dbPath, err)
			}

			return nil
		})
	}

	if automatic["database.pending"] && state.dbPath != "" {
		runDoctorFix(cmd, fixes, "database.pending", "drain pending history records", func() error {
			return drainPendingRecordsForSearch(state.dbPath)
		})
	}
}

func applyDoctorQuarantineFix(
	cmd *cobra.Command,
	quarantine []string,
	fixes *[]doctorFixAction,
) {
	action := fmt.Sprintf("remove %d quarantined database file(s)", len(quarantine))
	runDoctorFix(cmd, fixes, "database.quarantine", action, func() error {
		var errs []error

		for _, path := range quarantine {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, fmt.Errorf("remove %s: %w", path, err))
			}
		}

		return errors.Join(errs...)
	})
}

func runDoctorFix(
	cmd *cobra.Command,
	fixes *[]doctorFixAction,
	id string,
	action string,
	run func() error,
) {
	result := "fixed"
	if err := run(); err != nil {
		result = fmt.Sprintf("failed: %v", err)
	}

	*fixes = append(*fixes, doctorFixAction{
		ID:     id,
		Action: action,
		Result: result,
	})

	_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "%s: %s (%s)\n", id, action, result)
}

func doctorLooseConfigPaths(candidates []string) []string {
	var loose []string

	for _, path := range candidates {
		info, err := os.Stat(path)
		if err != nil || info.IsDir() {
			continue
		}

		if info.Mode().Perm()&doctorLooseMask != 0 {
			loose = append(loose, path)
		}
	}

	return loose
}

func promptDoctorConfirm(cmd *cobra.Command, question string) (bool, error) {
	if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s [y/N] ", question); err != nil {
		return false, fmt.Errorf("writing confirmation prompt: %w", err)
	}

	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("reading confirmation: %w", err)
	}

	answer := strings.ToLower(strings.TrimSpace(line))

	return answer == "y" || answer == "yes", nil
}

func writeDoctorFixHint(cmd *cobra.Command, checks []doctorCheck) error {
	count := 0

	for _, check := range checks {
		if (check.Status == doctorStatusWarn || check.Status == doctorStatusFail) &&
			check.Fix != nil &&
			check.Fix.Automatic {
			count++
		}
	}

	if count == 0 {
		return nil
	}

	if _, err := fmt.Fprintf(
		cmd.ErrOrStderr(),
		"Run 'zgod doctor --fix' to apply %d %s.\n",
		count,
		pluralizeDoctor(count, "fix", "fixes"),
	); err != nil {
		return fmt.Errorf("writing fix hint: %w", err)
	}

	return nil
}

func abbreviateDoctorReport(report *doctorReport, home string) {
	report.Install.Executable = abbreviatedHomePath(report.Install.Executable, home)

	for i := range report.Paths.Config {
		report.Paths.Config[i].Path = abbreviatedHomePath(report.Paths.Config[i].Path, home)
	}

	report.Paths.Data = abbreviatedHomePath(report.Paths.Data, home)
	report.Paths.Database = abbreviatedHomePath(report.Paths.Database, home)

	for key, value := range report.Env {
		report.Env[key] = abbreviatedHomePath(value, home)
	}

	for i := range report.Checks {
		check := &report.Checks[i]
		check.Message = abbreviatedHomePath(check.Message, home)

		for j := range check.Details {
			check.Details[j] = abbreviatedHomePath(check.Details[j], home)
		}

		if check.Fix != nil {
			check.Fix.Manual = abbreviatedHomePath(check.Fix.Manual, home)
		}
	}

	if report.Fixes != nil {
		for i := range *report.Fixes {
			action := &(*report.Fixes)[i]
			action.Action = abbreviatedHomePath(action.Action, home)
			action.Result = abbreviatedHomePath(action.Result, home)
		}
	}
}

func abbreviatedHomePath(value string, home string) string {
	if home == "" {
		return value
	}

	if value == home {
		return "~"
	}

	separator := string(os.PathSeparator)

	return strings.ReplaceAll(value, home+separator, "~"+separator)
}

func renderDoctorText(cmd *cobra.Command, report doctorReport) error {
	styled := doctorStyledOutput(cmd)

	width := 0
	if styled {
		width, _ = ttyWidth(cmd.OutOrStdout())
	}

	lines := doctorHeaderLines(report)
	lines = append(lines, renderDoctorCheckLines(report.Checks, styled, width)...)
	lines = append(lines, "", report.Verdict, doctorSummaryLine(report.Summary))

	if _, err := fmt.Fprint(cmd.OutOrStdout(), strings.Join(lines, "\n")+"\n"); err != nil {
		return fmt.Errorf("writing doctor report: %w", err)
	}

	return nil
}

func doctorHeaderLines(report doctorReport) []string {
	lines := []string{
		fmt.Sprintf(
			"zgod %s (%s) %s",
			report.Version,
			report.Build.Commit,
			report.Build.Target,
		),
	}
	appendDoctorFieldLines(&lines, "executable", []string{doctorExecutableDisplay(report.Install)})

	configValues := make([]string, len(report.Paths.Config))
	for i, entry := range report.Paths.Config {
		configValues[i] = formatDoctorConfigEntry(entry)
	}

	appendDoctorFieldLines(&lines, "config", configValues)
	appendDoctorFieldLines(&lines, "data", []string{report.Paths.Data})
	appendDoctorFieldLines(&lines, "database", []string{report.Paths.Database})

	if len(report.Env) > 0 {
		lines = append(lines, doctorEnvLines(report.Env)...)
	}

	lines = append(lines, "")

	return lines
}

func doctorEnvLines(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}

	sort.Strings(keys)

	values := make([]string, 0, len(keys))
	for _, key := range keys {
		values = append(values, key+"="+env[key])
	}

	var lines []string
	appendDoctorFieldLines(&lines, "env", values)

	return lines
}

func renderDoctorCheckLines(checks []doctorCheck, styled bool, width int) []string {
	lines := make([]string, 0, len(checks)*2)
	maxName := maxDoctorCheckName(checks)
	nameColumn := 2 + doctorStatusWidth + 2
	messageColumn := nameColumn + maxName + 2
	currentGroup := ""

	for _, check := range checks {
		if check.Group != currentGroup {
			if currentGroup != "" {
				lines = append(lines, "")
			}

			lines = append(lines, check.Group)
			currentGroup = check.Group
		}

		lines = append(lines, formatDoctorCheckLines(
			check,
			styled,
			width,
			maxName,
			nameColumn,
			messageColumn,
		)...)
	}

	return lines
}

func maxDoctorCheckName(checks []doctorCheck) int {
	maxName := 0
	for _, check := range checks {
		if length := len(doctorCheckName(check)); length > maxName {
			maxName = length
		}
	}

	return maxName
}

func formatDoctorCheckLines(
	check doctorCheck,
	styled bool,
	width int,
	maxName int,
	nameColumn int,
	messageColumn int,
) []string {
	name := doctorCheckName(check)
	padding := strings.Repeat(" ", max(doctorStatusWidth-len(check.Status), 0))
	styledPrefix := fmt.Sprintf(
		"  %s%s  %s  ",
		doctorColorStatus(check.Status, styled),
		padding,
		fmt.Sprintf("%-*s", maxName, name),
	)
	plainPrefix := fmt.Sprintf(
		"  %-*s  %-*s  ",
		doctorStatusWidth,
		check.Status,
		maxName,
		name,
	)
	lines := doctorWrapPrefix(plainPrefix, styledPrefix, check.Message, width, messageColumn)

	for _, detail := range check.Details {
		prefix := strings.Repeat(" ", messageColumn)
		lines = append(lines, doctorWrapPrefix(prefix, prefix, detail, width, messageColumn)...)
	}

	if check.Fix != nil {
		prefix := strings.Repeat(" ", nameColumn) + "fix: "

		fixText := check.Fix.Manual
		if check.Fix.Automatic {
			fixText += " (or: zgod doctor --fix)"
		}

		lines = append(lines, doctorWrapPrefix(prefix, prefix, fixText, width, len(prefix))...)
	}

	return lines
}

func doctorExecutableDisplay(install doctorInstall) string {
	if install.Method == "" {
		return install.Executable
	}

	return fmt.Sprintf("%s (%s)", install.Executable, install.Method)
}

func appendDoctorFieldLines(lines *[]string, label string, values []string) {
	if len(values) == 0 {
		return
	}

	for i, value := range values {
		if i == 0 {
			*lines = append(*lines, fmt.Sprintf("  %-10s  %s", label, value))
		} else {
			*lines = append(*lines, fmt.Sprintf("  %-10s  %s", "", value))
		}
	}
}

func formatDoctorConfigEntry(entry doctorPathEntry) string {
	switch entry.Status {
	case "loaded":
		if entry.Source != "" {
			return fmt.Sprintf("%s (loaded, via %s)", entry.Path, entry.Source)
		}

		return entry.Path + " (loaded)"
	case "not_found":
		return entry.Path + " (not found)"
	case "invalid":
		return entry.Path + " (invalid)"
	case "unreadable":
		return entry.Path + " (unreadable)"
	case "skipped":
		if entry.Source != "" {
			return fmt.Sprintf("%s (skipped, via %s)", entry.Path, entry.Source)
		}

		return entry.Path + " (skipped: --no-config)"
	default:
		return fmt.Sprintf("%s (%s)", entry.Path, entry.Status)
	}
}

func doctorCheckName(check doctorCheck) string {
	_, name, ok := strings.Cut(check.ID, ".")
	if !ok {
		return check.ID
	}

	return name
}

func doctorColorStatus(status string, styled bool) string {
	if !styled {
		return status
	}

	var code string

	switch status {
	case doctorStatusOK:
		code = "\x1b[32m"
	case doctorStatusInfo:
		code = "\x1b[94m"
	case doctorStatusWarn:
		code = "\x1b[33m"
	case doctorStatusFail:
		code = "\x1b[31m"
	case doctorStatusSkip:
		code = "\x1b[90m"
	default:
		return status
	}

	return code + status + "\x1b[0m"
}

func doctorStyledOutput(cmd *cobra.Command) bool {
	if !outputIsTerminal(cmd) {
		return false
	}

	if os.Getenv("NO_COLOR") != "" {
		return false
	}

	if os.Getenv("TERM") == "dumb" {
		return false
	}

	if flagBool(cmd, "no-color") {
		return false
	}

	return true
}

func doctorWrapPrefix(
	plainPrefix string,
	styledPrefix string,
	text string,
	width int,
	hanging int,
) []string {
	plainLength := len(plainPrefix)
	if width <= 0 || plainLength+len(text) <= width {
		return []string{styledPrefix + text}
	}

	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{styledPrefix}
	}

	lines := make([]string, 0, 2)
	current := styledPrefix
	currentLength := plainLength

	for i, word := range words {
		if i == 0 {
			current += word
			currentLength += len(word)

			continue
		}

		if currentLength+1+len(word) > width {
			lines = append(lines, current)
			current = strings.Repeat(" ", hanging) + word
			currentLength = hanging + len(word)

			continue
		}

		current += " " + word
		currentLength += 1 + len(word)
	}

	lines = append(lines, current)

	return lines
}

func doctorSummaryLine(summary doctorSummary) string {
	return fmt.Sprintf(
		"%d ok, %d info, %d warn, %d fail, %d skip",
		summary.OK,
		summary.Info,
		summary.Warn,
		summary.Fail,
		summary.Skip,
	)
}

func formatDoctorByteSize(size int64) string {
	if size < doctorSizeUnit {
		return fmt.Sprintf("%d B", size)
	}

	divisor := int64(doctorSizeUnit)
	exponent := 0

	for remaining := size / doctorSizeUnit; remaining >= doctorSizeUnit; remaining /= doctorSizeUnit {
		divisor *= doctorSizeUnit
		exponent++
	}

	return fmt.Sprintf("%.1f %ciB", float64(size)/float64(divisor), "KMGTPE"[exponent])
}
