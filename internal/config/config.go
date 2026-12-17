package config

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/zigai/strata"

	"github.com/zigai/zgod/internal/db"
	"github.com/zigai/zgod/internal/paths"
)

const (
	AppName   = "zgod"
	EnvPrefix = "ZGOD_"
)

var (
	errInvalidSetting           = errors.New("invalid configuration setting")
	errNoMatchModeEnabled       = errors.New("at least one match mode must be enabled")
	errInvalidDBPath            = errors.New("invalid db.path")
	errInvalidDefaultScope      = errors.New("invalid default_scope")
	errDefaultModeNotEnabled    = errors.New("default_mode is not enabled")
	errInvalidDefaultMode       = errors.New("invalid default_mode")
	errInvalidDefaultFailFilter = errors.New("invalid default_fail_filter")
	errInvalidMultilinePreview  = errors.New("invalid multiline_preview")
)

//nolint:recvcheck // SetDefaults and ValidateWith mutate or carry metadata; read-only methods keep value receivers
type Config struct {
	DB      DBConfig      `json:"db"      toml:"db"`
	Filters FilterConfig  `json:"filters" toml:"filters"`
	Theme   ThemeConfig   `json:"theme"   toml:"theme"`
	Display DisplayConfig `json:"display" toml:"display"`
	Keys    KeysConfig    `json:"keys"    toml:"keys"`
	Suggest SuggestConfig `json:"suggest" toml:"suggest"`
}

type DBConfig struct {
	Path string `json:"path" toml:"path"`
}

type FilterConfig struct {
	IgnoreSpace      bool     `json:"ignoreSpace"      toml:"ignore_space"`
	ExitCode         []int    `json:"exitCode"         toml:"exit_code"`
	CommandGlob      []string `json:"commandGlob"      toml:"command_glob"`
	CommandRegex     []string `json:"commandRegex"     toml:"command_regex"`
	DirectoryGlob    []string `json:"directoryGlob"    toml:"directory_glob"`
	DirectoryRegex   []string `json:"directoryRegex"   toml:"directory_regex"`
	MaxCommandLength int      `json:"maxCommandLength" toml:"max_command_length"`
}

func Default() Config {
	var cfg Config
	cfg.SetDefaults()

	return cfg
}

func (c *Config) SetDefaults() {
	c.DB = DBConfig{
		Path: "",
	}
	c.Filters = FilterConfig{
		IgnoreSpace:      true,
		ExitCode:         []int{130},
		CommandGlob:      []string{},
		CommandRegex:     []string{},
		DirectoryGlob:    []string{},
		DirectoryRegex:   []string{},
		MaxCommandLength: 0,
	}
	c.Theme = DefaultTheme()
	c.Display = DefaultDisplay()
	c.Keys = DefaultKeys()
	c.Suggest = DefaultSuggest()
}

func Load() (Config, error) {
	return LoadWithOptions(LoadOptions{Path: "", NoConfig: false, Overrides: nil})
}

func (c Config) Validate() error {
	return c.ValidateWith(nil)
}

func (c *Config) ValidateWith(meta *strata.Metadata) error {
	if err := wrapConfigError(meta, "db.path", c.validateDBPath()); err != nil {
		return err
	}

	if err := wrapConfigError(meta, "display", c.validateEnabledModes()); err != nil {
		return err
	}

	if err := wrapConfigError(meta, "display.default_scope", c.validateDefaultScope()); err != nil {
		return err
	}

	if err := wrapConfigError(meta, "display.default_mode", c.validateDefaultMode()); err != nil {
		return err
	}

	if err := wrapConfigError(
		meta,
		"display.default_fail_filter",
		c.validateDefaultFailFilter(),
	); err != nil {
		return err
	}

	if err := wrapConfigError(
		meta,
		"display.multiline_preview",
		c.validateMultilinePreview(),
	); err != nil {
		return err
	}

	return c.validateValues(meta)
}

func (c Config) Save() error {
	configPath, err := EditPath(LoadOptions{Path: "", NoConfig: false, Overrides: nil})
	if err != nil {
		return fmt.Errorf("resolving config file path: %w", err)
	}

	if err = paths.EnsureParentDir(configPath, 0o700); err != nil {
		return fmt.Errorf("creating config directory: %w", err)
	}

	if err = strata.Save[Config](configPath, c, strata.WithFileMode(0o600)); err != nil {
		return fmt.Errorf("saving configuration: %w", err)
	}

	return nil
}

func (c Config) DatabasePath() (string, error) {
	if c.DB.Path != "" {
		path, err := paths.ExpandTilde(c.DB.Path)
		if err != nil {
			return "", fmt.Errorf("expanding database path %q: %w", c.DB.Path, err)
		}

		if !filepath.IsAbs(path) {
			return "", fmt.Errorf(
				"%w %q: must be absolute or start with ~/",
				errInvalidDBPath,
				c.DB.Path,
			)
		}

		return path, nil
	}

	path, err := paths.DatabaseFile()
	if err != nil {
		return "", fmt.Errorf("resolving default database path: %w", err)
	}

	return path, nil
}

func (c Config) validateDBPath() error {
	if c.DB.Path == "" {
		return nil
	}

	path, err := paths.ExpandTilde(c.DB.Path)
	if err != nil {
		return fmt.Errorf("expanding database path %q: %w", c.DB.Path, err)
	}

	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w %q: must be absolute or start with ~/", errInvalidDBPath, c.DB.Path)
	}

	return nil
}

func (c Config) validateEnabledModes() error {
	if !c.Display.EnableFuzzy && !c.Display.EnableRegex && !c.Display.EnableGlob {
		return errNoMatchModeEnabled
	}

	return nil
}

func (c Config) validateDefaultScope() error {
	switch c.Display.DefaultScope {
	case "", "normal", "cwd":
		return nil
	default:
		return fmt.Errorf(
			"%w %q: must be \"normal\" or \"cwd\"",
			errInvalidDefaultScope,
			c.Display.DefaultScope,
		)
	}
}

func (c Config) validateDefaultMode() error {
	switch c.Display.DefaultMode {
	case "", "fuzzy":
		if c.Display.DefaultMode == "fuzzy" && !c.Display.EnableFuzzy {
			return fmt.Errorf("%w: %q", errDefaultModeNotEnabled, c.Display.DefaultMode)
		}

		return nil
	case "regex":
		if !c.Display.EnableRegex {
			return fmt.Errorf("%w: %q", errDefaultModeNotEnabled, c.Display.DefaultMode)
		}

		return nil
	case "glob":
		if !c.Display.EnableGlob {
			return fmt.Errorf("%w: %q", errDefaultModeNotEnabled, c.Display.DefaultMode)
		}

		return nil
	default:
		return fmt.Errorf(
			"%w %q: must be \"fuzzy\", \"regex\", or \"glob\"",
			errInvalidDefaultMode,
			c.Display.DefaultMode,
		)
	}
}

func (c Config) validateDefaultFailFilter() error {
	if _, ok := db.ParseFailFilterMode(c.Display.DefaultFailFilter); ok {
		return nil
	}

	return fmt.Errorf(
		"%w %q: must be \"include\", \"exclude\", or \"only\"",
		errInvalidDefaultFailFilter,
		c.Display.DefaultFailFilter,
	)
}

func (c Config) validateMultilinePreview() error {
	switch c.Display.MultilinePreview {
	case "", "popup", "preview_pane", "expand", "collapsed":
		return nil
	default:
		return fmt.Errorf(
			"%w %q: must be \"popup\", \"preview_pane\", \"expand\", or \"collapsed\"",
			errInvalidMultilinePreview,
			c.Display.MultilinePreview,
		)
	}
}

func wrapConfigError(meta *strata.Metadata, key string, err error) error {
	if err == nil {
		return nil
	}

	if meta == nil {
		return err
	}

	//nolint:wrapcheck // ConfigError already carries the key and responsible origin
	return meta.NewConfigError(key, err)
}
