package config

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/zigai/strata"
	"github.com/zigai/strata/codec"

	"github.com/zigai/zgod/internal/keymap"
	"github.com/zigai/zgod/internal/paths"
)

type LoadOptions struct {
	Path     string
	NoConfig bool
	//exhaustruct:optional
	NoLocalConfig bool
	Overrides     []string
}

func LoadWithMetadata(opts LoadOptions) (Config, *strata.Metadata, error) {
	cfg := Default()
	if err := ValidateOverrides(opts.Overrides); err != nil {
		return cfg, nil, err
	}

	options, err := strataOptions(opts)
	if err != nil {
		return cfg, nil, err
	}

	loaded, meta, err := strata.LoadWithMetadata[Config](options...)
	if err != nil {
		return cfg, nil, err
	}

	return loaded, meta, nil
}

func LoadWithOptions(opts LoadOptions) (Config, error) {
	cfg, _, err := LoadWithMetadata(opts)

	return cfg, err
}

func ValidateOverrides(assignments []string) error {
	for _, assignment := range assignments {
		key, _, err := splitAssignment(assignment)
		if err != nil {
			return err
		}

		tokens := strings.Split(key, ".")
		if !configKeyDeclared(reflect.TypeFor[Config](), tokens) {
			return fmt.Errorf("%w: unknown key %q", errInvalidSetting, key)
		}

		if err := validateOverrideKeyAction(tokens); err != nil {
			return err
		}

		var cfg Config
		if err = codec.NewTOML().Decode([]byte(assignment), &cfg); err != nil {
			return fmt.Errorf("%w: --set %s: %w", errInvalidSetting, key, err)
		}
	}

	return nil
}

func EditPath(opts LoadOptions) (string, error) {
	explicit := opts.Path
	if explicit == "" {
		explicit = os.Getenv("ZGOD_CONFIG")
	}

	if explicit != "" {
		expanded, err := paths.ExpandTilde(explicit)
		if err != nil {
			return "", fmt.Errorf("expanding config path: %w", err)
		}

		return expanded, nil
	}

	path, err := strata.EditPath(
		strata.WithAppName(AppName),
		strata.WithFormats("toml"),
	)
	if err != nil {
		return "", fmt.Errorf("resolving config path: %w", err)
	}

	return path, nil
}

func Init(opts LoadOptions, overwrite bool) (string, error) {
	path, err := EditPath(opts)
	if err != nil {
		return "", err
	}

	if err = paths.EnsureParentDir(path, 0o700); err != nil {
		return "", fmt.Errorf("creating config directory: %w", err)
	}

	initOptions := []strata.Option{strata.WithFileMode(0o600)}
	if overwrite {
		initOptions = append(initOptions, strata.WithOverwrite())
	}

	if err = strata.Init[Config](path, initOptions...); err != nil {
		return "", fmt.Errorf("initializing configuration %q: %w", path, err)
	}

	return path, nil
}

func Set(opts LoadOptions, key string, value any) (string, error) {
	path, err := EditPath(opts)
	if err != nil {
		return "", err
	}

	if err = strata.Set[Config](path, key, value); err != nil {
		return "", fmt.Errorf("setting configuration %s in %q: %w", key, path, err)
	}

	return path, nil
}

func Unset(opts LoadOptions, key string) (string, error) {
	path, err := EditPath(opts)
	if err != nil {
		return "", err
	}

	if err = strata.Unset[Config](path, key); err != nil {
		return "", fmt.Errorf("unsetting configuration %s in %q: %w", key, path, err)
	}

	return path, nil
}

func EncodeTOML(cfg Config) ([]byte, error) {
	data, err := codec.NewTOML().Encode(cfg)
	if err != nil {
		return nil, fmt.Errorf("encoding config TOML: %w", err)
	}

	return data, nil
}

func strataOptions(opts LoadOptions) ([]strata.Option, error) {
	if opts.NoConfig {
		options := []strata.Option{
			strata.WithoutFileDiscovery(),
			strata.WithEnvPrefix(EnvPrefix),
			strata.WithStrict(),
		}

		return appendOverridesContribution(options, opts.Overrides), nil
	}

	options := []strata.Option{
		strata.WithFormats("toml"),
		strata.WithEnvPrefix(EnvPrefix),
		strata.WithStrict(),
	}

	explicit := opts.Path
	if explicit == "" {
		explicit = os.Getenv("ZGOD_CONFIG")
	}

	if explicit != "" {
		expanded, err := paths.ExpandTilde(explicit)
		if err != nil {
			return nil, fmt.Errorf("expanding config path: %w", err)
		}

		options = append(options, strata.WithoutFileDiscovery(), strata.WithPath(expanded))

		return appendOverridesContribution(options, opts.Overrides), nil
	}

	options = append(options, strata.WithAppName(AppName))
	if !opts.NoLocalConfig {
		options = append(options, strata.WithOptionalPath(".zgod.toml"))
	}

	return appendOverridesContribution(options, opts.Overrides), nil
}

func appendOverridesContribution(
	options []strata.Option,
	overrides []string,
) []strata.Option {
	if len(overrides) == 0 {
		return options
	}

	return append(options, strata.WithContribution(func(cfg *Config, rec *strata.Recorder) error {
		for _, assignment := range overrides {
			key, rawValue, err := splitAssignment(assignment)
			if err != nil {
				return err
			}

			if err = codec.NewTOML().Decode([]byte(assignment), cfg); err != nil {
				return fmt.Errorf("%w: --set %s: %w", errInvalidSetting, key, err)
			}

			rec.Record(strata.Origin{
				Key:      key,
				Source:   strata.SourceFlag,
				Path:     "--set",
				Line:     0,
				RawValue: rawValue,
				IsSecret: false,
			})
		}

		return nil
	}))
}

func splitAssignment(assignment string) (string, string, error) {
	key, value, found := strings.Cut(assignment, "=")
	key = strings.TrimSpace(key)

	if !found || key == "" || !strings.Contains(key, ".") {
		return "", "", fmt.Errorf("%w: --set requires key=TOML-value", errInvalidSetting)
	}

	if slices.Contains(strings.Split(key, "."), "") {
		return "", "", fmt.Errorf(
			"%w: --set key %q has an empty segment",
			errInvalidSetting,
			key,
		)
	}

	return key, strings.TrimSpace(value), nil
}

func validateOverrideKeyAction(tokens []string) error {
	if len(tokens) == 0 || tokens[0] != "keys" {
		return nil
	}

	if len(tokens) != 3 {
		return fmt.Errorf(
			"%w: keybinding override must be keys.<scope>.<action>",
			errInvalidSetting,
		)
	}

	scope, ok := keymap.ParseScope(tokens[1])
	if !ok {
		return fmt.Errorf("%w: unknown keybinding scope %q", errInvalidSetting, tokens[1])
	}

	if _, ok = keymap.LookupAction(scope, tokens[2]); !ok {
		return fmt.Errorf(
			"%w: unknown keybinding action %q in scope %q",
			errInvalidSetting,
			tokens[2],
			scope,
		)
	}

	return nil
}

func configKeyDeclared(typ reflect.Type, tokens []string) bool {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	if len(tokens) == 0 {
		return true
	}

	if typ.Kind() == reflect.Struct {
		field, ok := findConfigField(typ, tokens[0])
		if !ok {
			return false
		}

		return configKeyDeclared(field.Type, tokens[1:])
	}

	if typ.Kind() == reflect.Map {
		return configKeyDeclared(typ.Elem(), tokens[1:])
	}

	return false
}

func findConfigField(typ reflect.Type, name string) (reflect.StructField, bool) {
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
