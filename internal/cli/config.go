package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/zigai/strata"
	"github.com/zigai/strata/codec"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/paths"
)

var (
	errInvalidEditorCommand = errors.New("invalid editor command")
	errMissingKeyValue      = errors.New("missing required argument <key=value>")
	errMissingKey           = errors.New("missing required argument <key>")
	errUnexpectedArgument   = errors.New("unexpected argument")
)

var runEditorProcess = func(name string, args []string) error {
	// #nosec G204 -- $EDITOR/$VISUAL is user-controlled by design for a local CLI
	c := exec.Command(name, args...)
	c.Stdin = os.Stdin
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr

	return c.Run()
}

func runConfigShow(cmd *cobra.Command, _ []string) error {
	if flagBool(cmd, "raw") {
		path, err := config.EditPath(configOptions(cmd))
		if err != nil {
			return fmt.Errorf("resolving config path: %w", err)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("reading config: %w", err)
		}

		if _, err = cmd.OutOrStdout().Write(data); err != nil {
			return fmt.Errorf("writing raw config: %w", err)
		}

		return nil
	}

	if flagBool(cmd, "history") {
		_, meta, err := config.LoadWithMetadata(configOptions(cmd))
		if err != nil {
			return fmt.Errorf("loading configuration: %w", err)
		}

		maxWidth := 0
		if !flagBool(cmd, "no-truncate") {
			maxWidth = terminalWidth(cmd.OutOrStdout())
		}

		return writeConfigHistory(cmd.OutOrStdout(), meta, maxWidth)
	}

	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}

	if flagBool(cmd, "json") {
		return writeJSON(cmd.OutOrStdout(), cfg)
	}

	data, err := config.EncodeTOML(cfg)
	if err != nil {
		return fmt.Errorf("encoding configuration: %w", err)
	}

	if _, err = cmd.OutOrStdout().Write(data); err != nil {
		return fmt.Errorf("writing effective config: %w", err)
	}

	return nil
}

func writeConfigHistory(output io.Writer, meta *strata.Metadata, maxWidth int) error {
	columns := []tableColumn{
		{Header: "KEY", Alignment: tableAlignmentLeft, Truncatable: false},
		{Header: "VALUE", Alignment: tableAlignmentLeft, Truncatable: true},
		{Header: "SOURCE", Alignment: tableAlignmentLeft, Truncatable: false},
	}

	rows := make([][]string, 0)

	for _, origin := range meta.Origins() {
		rows = append(rows, []string{origin.Key, origin.RawValue, origin.Location()})

		history := meta.History(origin.Key)
		if len(history) <= 1 {
			continue
		}

		for _, prior := range slices.Backward(history[:len(history)-1]) {
			rows = append(rows, []string{"  (overrode)", prior.RawValue, prior.Location()})
		}
	}

	return writeTable(output, columns, rows, tableOptions{
		MaxWidth:     maxWidth,
		EmptyMessage: "No configuration values found.",
	})
}

func runConfigEdit(cmd *cobra.Command, _ []string) error {
	editor := configEditor()

	path, err := config.EditPath(configOptions(cmd))
	if err != nil {
		return fmt.Errorf("resolving config path: %w", err)
	}

	original, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading config file: %w", err)
	}

	if errors.Is(err, os.ErrNotExist) {
		original = []byte(config.DefaultTemplate())
	}

	tempPath, cleanup, err := createEditTempFile(path, original)
	if err != nil {
		return err
	}

	defer cleanup()

	if err = runEditor(editor, tempPath); err != nil {
		return fmt.Errorf("running editor: %w", err)
	}

	// #nosec G703 -- tempPath was created by this process
	edited, err := os.ReadFile(tempPath)
	if err != nil {
		return fmt.Errorf("reading edited config: %w", err)
	}

	if len(bytes.TrimSpace(edited)) == 0 || bytes.Equal(edited, original) {
		if _, err = fmt.Fprintln(cmd.ErrOrStderr(), "No changes saved."); err != nil {
			return fmt.Errorf("writing edit notice: %w", err)
		}

		return nil
	}

	if err = paths.EnsureParentDir(path, 0o700); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}

	if err = writeEditedConfig(path, edited); err != nil {
		return fmt.Errorf("writing edited config: %w", err)
	}

	return nil
}

func configEditor() string {
	if editor := os.Getenv("VISUAL"); editor != "" {
		return editor
	}

	if editor := os.Getenv("EDITOR"); editor != "" {
		return editor
	}

	if runtime.GOOS == "windows" {
		return "notepad"
	}

	return "vi"
}

func createEditTempFile(targetPath string, content []byte) (string, func(), error) {
	dir := filepath.Dir(targetPath)

	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		file, err := os.CreateTemp(dir, ".zgod-edit-*.toml")
		if err != nil {
			return "", nil, fmt.Errorf("creating edit temp file: %w", err)
		}

		path := file.Name()
		cleanup := func() { _ = os.Remove(path) }

		if err = writeTempContent(file, content); err != nil {
			cleanup()

			return "", nil, err
		}

		return path, cleanup, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, fmt.Errorf("stating config directory: %w", err)
	}

	tempDir, err := os.MkdirTemp("", "zgod-edit-*")
	if err != nil {
		return "", nil, fmt.Errorf("creating edit temp dir: %w", err)
	}

	file, err := os.CreateTemp(tempDir, "config-*.toml")
	if err != nil {
		_ = os.RemoveAll(tempDir)

		return "", nil, fmt.Errorf("creating edit temp file: %w", err)
	}

	path := file.Name()
	cleanup := func() { _ = os.RemoveAll(tempDir) }

	if err = writeTempContent(file, content); err != nil {
		cleanup()

		return "", nil, err
	}

	return path, cleanup, nil
}

func writeEditedConfig(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".zgod-config-*.tmp")
	if err != nil {
		return fmt.Errorf("creating temporary config file: %w", err)
	}

	tempPath := file.Name()
	defer func() { _ = os.Remove(tempPath) }()

	if err := writeTempContent(file, data); err != nil {
		return err
	}

	if err = os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replacing config file: %w", err)
	}

	return nil
}

func writeTempContent(file *os.File, content []byte) error {
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()

		return fmt.Errorf("setting temporary file permissions: %w", err)
	}

	if _, err := file.Write(content); err != nil {
		_ = file.Close()

		return fmt.Errorf("writing temporary file: %w", err)
	}

	if err := file.Sync(); err != nil {
		_ = file.Close()

		return fmt.Errorf("syncing temporary file: %w", err)
	}

	if err := file.Close(); err != nil {
		return fmt.Errorf("closing temporary file: %w", err)
	}

	return nil
}

func runConfigInit(cmd *cobra.Command, _ []string) error {
	path, err := config.Init(config.InitOptions{
		Load:      configOptions(cmd),
		Overwrite: flagBool(cmd, "force"),
	})
	if err != nil {
		return fmt.Errorf("initializing config: %w", err)
	}

	if _, err = fmt.Fprintf(
		cmd.ErrOrStderr(),
		"Created configuration file at %s\n",
		path,
	); err != nil {
		return fmt.Errorf("writing init result: %w", err)
	}

	return nil
}

func runConfigPath(cmd *cobra.Command, _ []string) error {
	path, err := config.EditPath(configOptions(cmd))
	if err != nil {
		return fmt.Errorf("resolving config path: %w", err)
	}

	if _, err = fmt.Fprintln(cmd.OutOrStdout(), path); err != nil {
		return fmt.Errorf("writing config path: %w", err)
	}

	return nil
}

func runConfigSet(cmd *cobra.Command, args []string) error {
	key, raw, _ := strings.Cut(args[0], "=")
	key = strings.TrimSpace(key)
	raw = strings.TrimSpace(raw)

	path, err := config.Set(configOptions(cmd), key, parseConfigValue(key, raw))
	if err != nil {
		return fmt.Errorf("setting configuration: %w", err)
	}

	if _, err = fmt.Fprintf(cmd.ErrOrStderr(), "%s: set %s\n", path, key); err != nil {
		return fmt.Errorf("writing set result: %w", err)
	}

	return nil
}

func runConfigUnset(cmd *cobra.Command, args []string) error {
	path, err := config.Unset(configOptions(cmd), args[0])
	if err != nil {
		return fmt.Errorf("unsetting configuration: %w", err)
	}

	if _, err = fmt.Fprintf(cmd.ErrOrStderr(), "%s: unset %s\n", path, args[0]); err != nil {
		return fmt.Errorf("writing unset result: %w", err)
	}

	return nil
}

type configKeyEntry struct {
	Scope       string   `json:"scope"`
	Action      string   `json:"action"`
	FullName    string   `json:"fullName"`
	Category    string   `json:"category"`
	Keys        []string `json:"keys"`
	DefaultKeys []string `json:"defaultKeys"`
	Bound       bool     `json:"bound"`
	Description string   `json:"description"`
}

func runConfigKeys(cmd *cobra.Command, _ []string) error {
	cfg, err := loadConfig(cmd)
	if err != nil {
		return err
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		return fmt.Errorf("compiling keymap: %w", err)
	}

	entries := collectConfigKeyEntries(
		km,
		flagString(cmd, "scope"),
		flagBool(cmd, "bound"),
		flagBool(cmd, "unbound"),
	)

	switch flagString(cmd, "format") {
	case "json":
		return writeJSON(cmd.OutOrStdout(), entries)
	case "toml":
		return writeConfigKeysTOML(cmd.OutOrStdout(), entries)
	case "table":
		maxWidth := 0
		if !flagBool(cmd, "no-truncate") {
			maxWidth = terminalWidth(cmd.OutOrStdout())
		}

		return writeConfigKeysTable(cmd.OutOrStdout(), entries, maxWidth)
	default:
		return fmt.Errorf("%w: --format must be one of table, json, toml", errUsage)
	}
}

func collectConfigKeyEntries(
	km *keymap.Keymap,
	scope string,
	boundOnly bool,
	unboundOnly bool,
) []configKeyEntry {
	specs := keymap.AllSpecs()
	entries := make([]configKeyEntry, 0, len(specs))

	for _, spec := range specs {
		if scope != "" && string(spec.Scope) != scope {
			continue
		}

		keys := nonNilStrings(km.Keys(spec.ID))

		bound := len(keys) > 0
		if boundOnly && !bound {
			continue
		}

		if unboundOnly && bound {
			continue
		}

		entries = append(entries, configKeyEntry{
			Scope:       string(spec.Scope),
			Action:      spec.Name,
			FullName:    spec.FullName(),
			Category:    spec.Category,
			Keys:        keys,
			DefaultKeys: nonNilStrings(spec.DefaultKeys),
			Bound:       bound,
			Description: spec.Summary,
		})
	}

	return entries
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

func writeConfigKeysTable(output io.Writer, entries []configKeyEntry, maxWidth int) error {
	columns := []tableColumn{
		{Header: "SCOPE", Alignment: tableAlignmentLeft, Truncatable: false},
		{Header: "ACTION", Alignment: tableAlignmentLeft, Truncatable: false},
		{Header: "KEYS", Alignment: tableAlignmentLeft, Truncatable: false},
		{Header: "DEFAULT", Alignment: tableAlignmentLeft, Truncatable: false},
		{Header: "DESCRIPTION", Alignment: tableAlignmentLeft, Truncatable: true},
	}

	rows := make([][]string, 0, len(entries))

	for _, entry := range entries {
		keys := strings.Join(entry.Keys, ", ")
		if keys == "" {
			keys = "(unbound)"
		}

		defaults := strings.Join(entry.DefaultKeys, ", ")
		if defaults == "" {
			defaults = "(unbound)"
		}

		rows = append(rows, []string{
			entry.Scope,
			entry.Action,
			keys,
			defaults,
			entry.Description,
		})
	}

	return writeTable(output, columns, rows, tableOptions{
		MaxWidth:     maxWidth,
		EmptyMessage: "No keybindings found.",
	})
}

func writeConfigKeysTOML(output io.Writer, entries []configKeyEntry) error {
	for _, scope := range keymap.Scopes() {
		scopeEntries := make([]configKeyEntry, 0)

		for _, entry := range entries {
			if entry.Scope == string(scope) {
				scopeEntries = append(scopeEntries, entry)
			}
		}

		if len(scopeEntries) == 0 {
			continue
		}

		if _, err := fmt.Fprintf(output, "[keys.%s]\n", scope); err != nil {
			return fmt.Errorf("writing keybinding scope: %w", err)
		}

		for _, entry := range scopeEntries {
			if err := writeConfigKeyTOMLEntry(output, entry); err != nil {
				return err
			}
		}

		if _, err := fmt.Fprintln(output); err != nil {
			return fmt.Errorf("writing keybinding separator: %w", err)
		}
	}

	return nil
}

func writeConfigKeyTOMLEntry(output io.Writer, entry configKeyEntry) error {
	if !entry.Bound {
		if _, err := fmt.Fprintf(
			output,
			"# %s = []  # %s\n",
			entry.Action,
			entry.Description,
		); err != nil {
			return fmt.Errorf("writing unbound keybinding: %w", err)
		}

		return nil
	}

	quoted := make([]string, len(entry.Keys))
	for index, key := range entry.Keys {
		quoted[index] = strconv.Quote(key)
	}

	if _, err := fmt.Fprintf(
		output,
		"%s = [%s] # %s\n",
		entry.Action,
		strings.Join(quoted, ", "),
		entry.Description,
	); err != nil {
		return fmt.Errorf("writing bound keybinding: %w", err)
	}

	return nil
}

func parseConfigValue(key string, raw string) any {
	var parsed config.Config
	if err := codec.NewTOML().Decode([]byte(key+" = "+raw), &parsed); err != nil {
		return raw
	}

	value, ok := configValueAt(&parsed, strings.Split(key, "."))
	if !ok {
		return raw
	}

	return value
}

func configValueAt(root *config.Config, tokens []string) (any, bool) {
	value := reflect.ValueOf(root).Elem()

	for _, token := range tokens {
		for value.Kind() == reflect.Pointer {
			if value.IsNil() {
				return nil, false
			}

			value = value.Elem()
		}

		if value.Kind() == reflect.Struct {
			field, ok := configFieldByTOMLName(value.Type(), token)
			if !ok {
				return nil, false
			}

			value = value.FieldByIndex(field.Index)

			continue
		}

		if value.Kind() != reflect.Map || value.Type().Key().Kind() != reflect.String {
			return nil, false
		}

		entry := value.MapIndex(reflect.ValueOf(token).Convert(value.Type().Key()))
		if !entry.IsValid() {
			return nil, false
		}

		value = entry
	}

	return value.Interface(), true
}

func configFieldByTOMLName(typ reflect.Type, name string) (reflect.StructField, bool) {
	for field := range typ.Fields() {
		if !field.IsExported() {
			continue
		}

		tag, _, _ := strings.Cut(field.Tag.Get("toml"), ",")
		if tag == "-" {
			continue
		}

		if tag == "" {
			tag = field.Name
		}

		if tag == name {
			return field, true
		}
	}

	return reflect.StructField{}, false
}

func runEditor(editor string, path string) error {
	args, err := splitCommandLine(editor)
	if err != nil {
		return err
	}

	return runEditorProcess(args[0], append(args[1:], path))
}

func splitCommandLine(command string) ([]string, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, fmt.Errorf("%w: empty command", errInvalidEditorCommand)
	}

	args, err := splitCommandTokens(command)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidEditorCommand, err)
	}

	if len(args) == 0 {
		return nil, fmt.Errorf("%w: empty command", errInvalidEditorCommand)
	}

	if args[0] == "" {
		return nil, fmt.Errorf("%w: empty executable", errInvalidEditorCommand)
	}

	return args, nil
}

func registerConfigCommand(root *cobra.Command) {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Manage configuration",
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	show := &cobra.Command{Use: "show", Short: "Print effective configuration", RunE: runConfigShow}
	show.Flags().Bool("raw", false, "Print the chosen config file without validation")
	show.Flags().Bool("json", false, "Print effective configuration as JSON")
	show.Flags().Bool("history", false, "Show overridden values from lower layers")
	show.Flags().Bool(
		"no-truncate",
		false,
		"Do not truncate long values in --history output (requires --history)",
	)

	edit := &cobra.Command{
		Use:   "edit",
		Short: "Open the user configuration in an editor",
		RunE:  runConfigEdit,
	}

	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Write a config file with every default filled in",
		Args:  cobra.NoArgs,
		RunE:  runConfigInit,
	}
	initCmd.Flags().BoolP("force", "f", false, "Overwrite an existing config file")

	path := &cobra.Command{
		Use:   "path",
		Short: "Show the config file path",
		Args:  cobra.NoArgs,
		RunE:  runConfigPath,
	}

	set := &cobra.Command{
		Use:   "set <key=value>",
		Short: "Change one setting in the config file",
		Args: func(_ *cobra.Command, args []string) error {
			switch len(args) {
			case 0:
				return errMissingKeyValue
			case 1:
				return config.ValidateOverrides([]string{args[0]})
			default:
				return fmt.Errorf("%w %q", errUnexpectedArgument, args[1])
			}
		},
		RunE: runConfigSet,
	}

	unset := &cobra.Command{
		Use:   "unset <key>",
		Short: "Remove one setting from the config file",
		Args: func(_ *cobra.Command, args []string) error {
			switch len(args) {
			case 0:
				return errMissingKey
			case 1:
				return nil
			default:
				return fmt.Errorf("%w %q", errUnexpectedArgument, args[1])
			}
		},
		RunE: runConfigUnset,
	}

	keys := &cobra.Command{
		Use:   "keys",
		Short: "List all keybinding actions and their bindings",
		Args:  cobra.NoArgs,
		RunE:  runConfigKeys,
	}
	keys.Flags().
		StringP("scope", "s", "", "Filter to a single `global|search|help|preview` scope")
	keys.Flags().String("format", "table", "Output `table|json|toml` format (table, json, or toml)")
	keys.Flags().Bool("bound", false, "Show only currently bound actions")
	keys.Flags().Bool("unbound", false, "Show only currently unbound actions")
	keys.Flags().Bool(
		"no-truncate",
		false,
		"Do not truncate long descriptions in table output",
	)
	registerFlagCompletions(keys, "format", []string{"table", "json", "toml"})
	registerFlagCompletions(keys, "scope", []string{"global", "search", "help", "preview"})

	cmd.AddCommand(show, edit, initCmd, path, set, unset, keys)
	root.AddCommand(cmd)
}

func registerFlagCompletions(cmd *cobra.Command, name string, values []string) {
	err := cmd.RegisterFlagCompletionFunc(
		name,
		func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return values, cobra.ShellCompDirectiveNoFileComp
		},
	)
	if err != nil {
		panic(fmt.Sprintf("registering %s completion: %v", name, err))
	}
}
