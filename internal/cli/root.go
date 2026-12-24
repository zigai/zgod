package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"
	"github.com/zigai/naja"
	"github.com/zigai/strata"
)

const (
	exitInterrupted  = 130
	pflagHelpRequest = "pflag: help requested"
)

var (
	version               = "dev"
	commit                = "none"
	dirty                 = ""
	errUsage              = errors.New("invalid usage")
	errSubcommandRequired = errors.New("subcommand required")
)

type exitError struct {
	code int
}

func (e exitError) Error() string {
	return fmt.Sprintf("exit status %d", e.code)
}

type jsonErrorEnvelope struct {
	Error jsonError `json:"error"`
}

type jsonError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

func Execute() {
	os.Exit(execute(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func execute(args []string, input io.Reader, output io.Writer, diagnostics io.Writer) int {
	root := newRootCommand()
	root.SetArgs(args)
	root.SetIn(input)
	root.SetOut(output)
	root.SetErr(diagnostics)
	routeFlagDiagnostics(root, diagnostics)

	// Check unknown subcommands before ExecuteC because Cobra skips Args
	// validation when --help is present and Find ignores unknown args when
	// root defines RunE.
	if err := validateSubcommandArgs(root, args); err != nil {
		return reportError(root, args, err)
	}

	if _, _, err := root.Find(args); err != nil {
		return reportError(root, args, wrapUsage(err))
	}

	cmd, err := root.ExecuteC()
	if err == nil {
		return 0
	}

	if cmd == nil {
		cmd = root
	}

	if errors.Is(err, errSubcommandRequired) {
		if isJSONMode(cmd, args) {
			return reportError(cmd, args, err)
		}

		_ = cmd.Help()

		return 2
	}

	return reportError(cmd, args, err)
}

func routeFlagDiagnostics(cmd *cobra.Command, output io.Writer) {
	cmd.Flags().SetOutput(output)
	cmd.PersistentFlags().SetOutput(output)

	for _, child := range cmd.Commands() {
		routeFlagDiagnostics(child, output)
	}
}

func reportError(cmd *cobra.Command, args []string, err error) int {
	if result, ok := errors.AsType[exitError](err); ok {
		return result.code
	}

	code := 1
	if errors.Is(err, errUsage) || errors.Is(err, errSubcommandRequired) {
		code = 2
	}

	message := errorMessage(err)
	if isJSONMode(cmd, args) {
		return writeJSONError(cmd, err, message, code)
	}

	prefix := "zgod:"
	if isStderrColorTTY(cmd) {
		prefix = "\x1b[1;31mzgod:\x1b[0m"
	}

	if errors.Is(err, errUsage) {
		hint := fmt.Sprintf("Run '%s --help' for details.", cmd.CommandPath())
		if isStderrColorTTY(cmd) {
			hint = "\x1b[2m" + hint + "\x1b[0m"
		}

		if _, writeErr := fmt.Fprintf(
			cmd.ErrOrStderr(),
			"%s %s\n\nUsage: %s\n\n%s\n",
			prefix,
			message,
			cmd.UseLine(),
			hint,
		); writeErr != nil {
			return 1
		}

		return code
	}

	if _, writeErr := fmt.Fprintf(cmd.ErrOrStderr(), "%s %s\n", prefix, message); writeErr != nil {
		return 1
	}

	return code
}

func writeJSONError(cmd *cobra.Command, err error, message string, code int) int {
	envelope := jsonErrorEnvelope{
		Error: jsonError{
			Code:    jsonErrorCode(err),
			Message: message,
			Hint:    "",
		},
	}
	if writeErr := writeJSON(cmd.ErrOrStderr(), envelope); writeErr != nil {
		return 1
	}

	return code
}

func errorMessage(err error) string {
	if errors.Is(err, errSubcommandRequired) {
		return "a subcommand is required"
	}

	message := err.Error()
	prefix := errUsage.Error() + ": "

	for strings.HasPrefix(message, prefix) {
		message = strings.TrimPrefix(message, prefix)
	}

	return message
}

func jsonErrorCode(err error) string {
	switch {
	case errors.Is(err, errSubcommandRequired):
		return "missing_subcommand"
	case errors.Is(err, errUsage):
		return "invalid_argument"
	case errors.Is(err, errImportSourceNotFound) || errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrPermission) || isPermissionDeniedError(err):
		return "permission_denied"
	case isConfigError(err):
		return "invalid_config"
	default:
		return "internal_error"
	}
}

func isConfigError(err error) bool {
	if _, ok := errors.AsType[*strata.ConfigError](err); ok {
		return true
	}

	if errors.Is(err, strata.ErrMalformed) || errors.Is(err, strata.ErrUnknownKey) ||
		errors.Is(err, strata.ErrInvalidEnvValue) {
		return true
	}

	message := err.Error()

	return strings.Contains(message, "loading configuration:") ||
		strings.Contains(message, "loading config:") ||
		strings.Contains(message, "invalid configuration setting") ||
		strings.Contains(message, "config error:")
}

func isJSONMode(cmd *cobra.Command, args []string) bool {
	if flagBool(cmd, "json") || flagString(cmd, "format") == "json" {
		return true
	}

	for index, arg := range args {
		if arg == "--" {
			break
		}

		switch {
		case arg == "--json" || arg == "--format=json":
			return true
		case arg == "--format" && index+1 < len(args) && args[index+1] == "json":
			return true
		}
	}

	return false
}

func isStderrColorTTY(cmd *cobra.Command) bool {
	file, ok := cmd.ErrOrStderr().(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}

	return term.IsTerminal(file.Fd())
}

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "zgod",
		Short: "Local shell history search tool",
		Long: "Search and record local shell history.\n\n" +
			"Configuration order: flags > environment > ./.zgod.toml > user config > system config > defaults.\n" +
			"Use --no-config to skip configuration files, or --set section.key=value to override a TOML setting.",
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if flagBool(cmd, "version") {
				if _, err := fmt.Fprintf(
					cmd.OutOrStdout(),
					"%s\n",
					versionText(),
				); err != nil {
					return fmt.Errorf("writing version: %w", err)
				}

				return nil
			}

			return errSubcommandRequired
		},
	}
	root.Flags().BoolP("version", "V", false, "Print version and build metadata")
	root.PersistentFlags().
		String("config", "", "Read this TOML `path` instead of discovered files (env: ZGOD_CONFIG)")
	root.PersistentFlags().
		Bool("no-config", false, "Skip all disk configuration and default-file creation")
	root.PersistentFlags().
		StringArray("set", nil, "Override section.key with a TOML `key=value`; repeatable; arrays replace lists")
	_ = root.MarkPersistentFlagFilename("config", "toml")
	registerSearchCommand(root)
	registerSuggestCommand(root)
	registerConfigCommand(root)
	registerInitCommand(root)
	registerInstallCommand(root)
	registerImportCommand(root)
	registerRecordCommand(root)
	root.InitDefaultCompletionCmd()
	registerDoctorCommand(root)

	var doctorCmd *cobra.Command

	for _, sub := range root.Commands() {
		if sub.Name() == "doctor" {
			doctorCmd = sub
			break
		}
	}

	naja.OrderBuiltins(root, doctorCmd)
	prepareCommand(root)
	naja.Apply(root)
	reapplyFlagErrorFunc(root)

	return root
}

func reapplyFlagErrorFunc(cmd *cobra.Command) {
	cmd.SetFlagErrorFunc(handleFlagError)

	for _, child := range cmd.Commands() {
		reapplyFlagErrorFunc(child)
	}
}

func prepareCommand(cmd *cobra.Command) {
	cmd.GroupID = ""
	cmd.Flags().SortFlags = false
	cmd.PersistentFlags().SortFlags = false
	cmd.Flags().Usage = func() {}
	cmd.PersistentFlags().Usage = func() {}
	cmd.Flags().AddFlagSet(cmd.PersistentFlags())

	if cmd.Flags().Lookup("help") == nil {
		cmd.Flags().Bool("help", false, "Show help")
	}

	cmd.SetFlagErrorFunc(handleFlagError)

	if cmd.Parent() != nil && len(cmd.Commands()) > 0 && cmd.Name() != "help" {
		cmd.RunE = func(*cobra.Command, []string) error {
			return errSubcommandRequired
		}
	}

	validate := cmd.Args
	if validate == nil {
		validate = noArgs()
		if cmd.Name() == "help" {
			validate = cobra.ArbitraryArgs
		}
	}

	cmd.Args = func(command *cobra.Command, args []string) error {
		if err := validate(command, args); err != nil {
			return wrapUsage(err)
		}

		return validateCommand(command)
	}
	for _, child := range cmd.Commands() {
		prepareCommand(child)
	}
}

func handleFlagError(_ *cobra.Command, err error) error {
	if err != nil && err.Error() == pflagHelpRequest {
		return fmt.Errorf("%w: unknown shorthand flag: 'h' in -h", errUsage)
	}

	return wrapUsage(err)
}

func wrapUsage(err error) error {
	if errors.Is(err, errUsage) {
		return err
	}

	return fmt.Errorf("%w: %w", errUsage, err)
}

func flagBool(cmd *cobra.Command, name string) bool {
	value, _ := cmd.Flags().GetBool(name)
	return value
}

func flagString(cmd *cobra.Command, name string) string {
	value, _ := cmd.Flags().GetString(name)
	return value
}

func validateSubcommandArgs(root *cobra.Command, args []string) error {
	cur := root
	skipNext := false

	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}

		if arg == "--" {
			break
		}

		if strings.HasPrefix(arg, "-") && arg != "-" {
			skipNext = flagConsumesNextArg(cur, arg)
			continue
		}

		if cur.Name() == "help" || len(cur.Commands()) == 0 {
			break
		}

		if cur == root &&
			(arg == cobra.ShellCompRequestCmd || arg == cobra.ShellCompNoDescRequestCmd) {
			return nil
		}

		next, ok := lookupSubcommand(cur, arg)
		if !ok {
			return fmt.Errorf("%w: unknown command %q for %q", errUsage, arg, cur.CommandPath())
		}

		cur = next
	}

	return nil
}

func lookupSubcommand(cmd *cobra.Command, name string) (*cobra.Command, bool) {
	for _, child := range cmd.Commands() {
		if child.Name() == name || slices.Contains(child.Aliases, name) {
			return child, true
		}
	}

	return nil, false
}

func flagConsumesNextArg(cmd *cobra.Command, arg string) bool {
	const shortFlagArgLength = 2

	if strings.Contains(arg, "=") {
		return false
	}

	if strings.HasPrefix(arg, "--") {
		return flagTakesValue(cmd, arg[2:], false)
	}

	if len(arg) == shortFlagArgLength {
		return flagTakesValue(cmd, arg[1:], true)
	}

	return false
}

func flagTakesValue(cmd *cobra.Command, name string, shorthand bool) bool {
	for cur := cmd; cur != nil; cur = cur.Parent() {
		if shorthand {
			if f := cur.LocalFlags().ShorthandLookup(name); f != nil {
				return f.Value.Type() != "bool"
			}

			if f := cur.PersistentFlags().ShorthandLookup(name); f != nil {
				return f.Value.Type() != "bool"
			}

			continue
		}

		if f := cur.LocalFlags().Lookup(name); f != nil {
			return f.Value.Type() != "bool"
		}

		if f := cur.PersistentFlags().Lookup(name); f != nil {
			return f.Value.Type() != "bool"
		}
	}

	return false
}
