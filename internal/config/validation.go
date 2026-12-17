package config

import (
	"fmt"
	"regexp"
	"slices"

	"github.com/bmatcuk/doublestar/v4"
	"github.com/zigai/strata"
)

func (c Config) validateValues(meta *strata.Metadata) error {
	for _, setting := range []struct {
		key     string
		value   string
		choices []string
	}{
		{"display.time_format", c.Display.TimeFormat, []string{"", "relative", "absolute"}},
		{"display.duration_format", c.Display.DurationFormat, []string{"", "auto", "ms", "s"}},
	} {
		if !slices.Contains(setting.choices, setting.value) {
			return wrapConfigError(meta, setting.key, fmt.Errorf(
				"%w: %s must be one of %q",
				errInvalidSetting,
				setting.key,
				setting.choices,
			))
		}
	}

	if c.Display.StartupLimit < 0 {
		return wrapConfigError(meta, "display.startup_limit", fmt.Errorf(
			"%w: display.startup_limit must be nonnegative (0 loads all history)",
			errInvalidSetting,
		))
	}

	if c.Filters.MaxCommandLength < 0 {
		return wrapConfigError(meta, "filters.max_command_length", fmt.Errorf(
			"%w: filters.max_command_length must be nonnegative (0 disables the limit)",
			errInvalidSetting,
		))
	}

	if c.Suggest.MaxLength < 0 {
		return wrapConfigError(meta, "suggest.max_length", fmt.Errorf(
			"%w: suggest.max_length must be nonnegative (0 disables the limit)",
			errInvalidSetting,
		))
	}

	if err := validateKeysWith(c.Keys, meta); err != nil {
		return err
	}

	return c.validateFilterPatterns(meta)
}

func (c Config) validateFilterPatterns(meta *strata.Metadata) error {
	for _, setting := range []struct {
		key      string
		patterns []string
	}{
		{"filters.command_regex", c.Filters.CommandRegex},
		{"filters.directory_regex", c.Filters.DirectoryRegex},
	} {
		for _, pattern := range setting.patterns {
			if _, err := regexp.Compile(pattern); err != nil {
				return wrapConfigError(meta, setting.key, fmt.Errorf(
					"%w: %s: %w",
					errInvalidSetting,
					setting.key,
					err,
				))
			}
		}
	}

	for _, pattern := range c.Filters.DirectoryGlob {
		if !doublestar.ValidatePattern(pattern) {
			return wrapConfigError(meta, "filters.directory_glob", fmt.Errorf(
				"%w: filters.directory_glob contains an invalid glob",
				errInvalidSetting,
			))
		}
	}

	return nil
}
