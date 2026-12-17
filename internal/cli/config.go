package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/zigai/strata"
	"github.com/zigai/strata/codec"

	"github.com/zigai/zgod/internal/config"
	"github.com/zigai/zgod/internal/keymap"
)

var (
	errNoEditorConfigured   = errors.New("no editor found: set $EDITOR or $VISUAL")
	errInvalidEditorCommand = errors.New("invalid editor command")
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

		return writeConfigHistory(cmd.OutOrStdout(), meta)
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

func writeConfigHistory(output io.Writer, meta *strata.Metadata) error {
	w := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "KEY\tVALUE\tSOURCE"); err != nil {
		return fmt.Errorf("writing history heading: %w", err)
	}

	for _, origin := range meta.Origins() {
		if _, err := fmt.Fprintf(
			w,
			"%s\t%s\t%s\n",
			origin.Key,
			origin.RawValue,
			origin.Location(),
		); err != nil {
			return fmt.Errorf("writing setting: %w", err)
		}

		history := meta.History(origin.Key)
		if len(history) <= 1 {
			continue
		}

		for _, prior := range slices.Backward(history[:len(history)-1]) {
			if _, err := fmt.Fprintf(
				w,
				"  (overrode)\t%s\t%s\n",
				prior.RawValue,
				prior.Location(),
			); err != nil {
				return fmt.Errorf("writing setting history: %w", err)
			}
		}
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("flushing settings: %w", err)
	}

	return nil
}

func runConfigEdit(cmd *cobra.Command, _ []string) error {
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = os.Getenv("VISUAL")
	}

	if editor == "" {
		return errNoEditorConfigured
	}

	opts := configOptions(cmd)

	path, err := config.EditPath(opts)
	if err != nil {
		return fmt.Errorf("resolving config path: %w", err)
	}

	if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if _, err = config.Init(opts, false); err != nil {
			return fmt.Errorf("creating config file: %w", err)
		}
	} else if err != nil {
		return fmt.Errorf("stating config file: %w", err)
	}

	return runEditor(editor, path)
}

func runConfigInit(cmd *cobra.Command, _ []string) error {
	path, err := config.Init(configOptions(cmd), flagBool(cmd, "force"))
	if err != nil {
		return fmt.Errorf("initializing config: %w", err)
	}

	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", path); err != nil {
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
	path, err := config.Set(
		configOptions(cmd),
		args[0],
		parseConfigValue(args[0], args[1]),
	)
	if err != nil {
		return fmt.Errorf("setting configuration: %w", err)
	}

	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: set %s\n", path, args[0]); err != nil {
		return fmt.Errorf("writing set result: %w", err)
	}

	return nil
}

func runConfigUnset(cmd *cobra.Command, args []string) error {
	path, err := config.Unset(configOptions(cmd), args[0])
	if err != nil {
		return fmt.Errorf("unsetting configuration: %w", err)
	}

	if _, err = fmt.Fprintf(cmd.OutOrStdout(), "%s: unset %s\n", path, args[0]); err != nil {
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

	switch {
	case flagBool(cmd, "json"):
		return writeJSON(cmd.OutOrStdout(), entries)
	case flagBool(cmd, "toml"):
		return writeConfigKeysTOML(cmd.OutOrStdout(), entries)
	default:
		return writeConfigKeysTable(cmd.OutOrStdout(), entries)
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

func writeConfigKeysTable(output io.Writer, entries []configKeyEntry) error {
	w := tabwriter.NewWriter(output, 0, 0, 2, ' ', 0)
	if _, err := fmt.Fprintln(w, "SCOPE\tACTION\tKEYS\tDEFAULT\tDESCRIPTION"); err != nil {
		return fmt.Errorf("writing keybinding heading: %w", err)
	}

	for _, entry := range entries {
		keys := strings.Join(entry.Keys, ", ")
		if keys == "" {
			keys = "(unbound)"
		}

		defaults := strings.Join(entry.DefaultKeys, ", ")
		if defaults == "" {
			defaults = "(unbound)"
		}

		if _, err := fmt.Fprintf(
			w,
			"%s\t%s\t%s\t%s\t%s\n",
			entry.Scope,
			entry.Action,
			keys,
			defaults,
			entry.Description,
		); err != nil {
			return fmt.Errorf("writing keybinding: %w", err)
		}
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("flushing keybindings: %w", err)
	}

	return nil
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
		Use:     "config",
		Short:   "Manage configuration",
		GroupID: "management",
		RunE:    func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	show := &cobra.Command{Use: "show", Short: "Print effective configuration", RunE: runConfigShow}
	show.Flags().Bool("raw", false, "Print the chosen config file without validation")
	show.Flags().Bool("json", false, "Print effective configuration as JSON")
	show.Flags().Bool("history", false, "Show overridden values from lower layers")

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
	initCmd.Flags().Bool("force", false, "Overwrite an existing config file")

	path := &cobra.Command{
		Use:   "path",
		Short: "Show the config file path",
		Args:  cobra.NoArgs,
		RunE:  runConfigPath,
	}

	set := &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Change one setting in the config file",
		Args:  cobra.ExactArgs(2),
		RunE:  runConfigSet,
	}

	unset := &cobra.Command{
		Use:   "unset <key>",
		Short: "Remove one setting from the config file",
		Args:  cobra.ExactArgs(1),
		RunE:  runConfigUnset,
	}

	keys := &cobra.Command{
		Use:   "keys",
		Short: "List all keybinding actions and their bindings",
		Args:  cobra.NoArgs,
		RunE:  runConfigKeys,
	}
	keys.Flags().String("scope", "", "Filter to a single scope (global, search, help, preview)")
	keys.Flags().Bool("bound", false, "Show only currently bound actions")
	keys.Flags().Bool("unbound", false, "Show only currently unbound actions")
	keys.Flags().Bool("json", false, "Print actions as JSON")
	keys.Flags().Bool("toml", false, "Print a copy-pasteable TOML template")

	cmd.AddCommand(show, edit, initCmd, path, set, unset, keys)
	root.AddCommand(cmd)
}
