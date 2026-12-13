package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestInvalidValuesDoNotCreateDefaults(t *testing.T) {
	for _, assignment := range []string{
		"display.startup_limit=-1",
		"display.time_format=\"invalid\"",
		"display.duration_format=\"invalid\"",
		"filters.max_command_length=-1",
		"filters.command_regex=[\"[\"]",
		"filters.directory_regex=[\"[\"]",
		"filters.directory_glob=[\"[\"]",
		"keys.accept=\"notakey\"",
		"keys.help=\"?\"",
		"keys.select_1=\"ctrl+1\"",
		"keys.mode_next=\"ctrl+p\"",
		"keys.mode_next=\"alt+f\"",
	} {
		t.Run(assignment, func(t *testing.T) {
			path := setTestHomes(t, t.TempDir())

			opts := LoadOptions{
				Path:      "",
				NoConfig:  false,
				NoCreate:  false,
				Overrides: []string{assignment},
			}
			if _, err := LoadWithOptions(opts); err == nil {
				t.Fatal("invalid value accepted")
			}

			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("invalid value created config: %v", err)
			}
		})
	}
}

func TestValidateKeysRejectsInvalidPrintableDuplicateAndHardcoded(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*Config)
		wantContain string
	}{
		{
			name:        "unrecognized key name",
			mutate:      func(c *Config) { c.Keys.Accept = "notakey" },
			wantContain: "keys.accept",
		},
		{
			name:        "unproducible ctrl+digit",
			mutate:      func(c *Config) { c.Keys.Select1 = "ctrl+1" },
			wantContain: "keys.select_1",
		},
		{
			name:        "uppercase modifier",
			mutate:      func(c *Config) { c.Keys.ModeNext = "Ctrl+S" },
			wantContain: "keys.mode_next",
		},
		{
			name:        "empty key",
			mutate:      func(c *Config) { c.Keys.Help = "" },
			wantContain: "keys.help",
		},
		{
			name:        "unmodified printable question mark",
			mutate:      func(c *Config) { c.Keys.Help = "?" },
			wantContain: "keys.help",
		},
		{
			name:        "unmodified printable space",
			mutate:      func(c *Config) { c.Keys.Accept = " " },
			wantContain: "keys.accept",
		},
		{
			name:        "hardcoded ctrl+p",
			mutate:      func(c *Config) { c.Keys.ModeNext = "ctrl+p" },
			wantContain: "keys.mode_next",
		},
		{
			name:        "hardcoded ctrl+d",
			mutate:      func(c *Config) { c.Keys.ToggleCWD = "ctrl+d" },
			wantContain: "keys.toggle_cwd",
		},
		{
			name:        "duplicate binding",
			mutate:      func(c *Config) { c.Keys.SortHistory = c.Keys.ModeFuzzy },
			wantContain: "keys.sort_history",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)

			err := cfg.Validate()
			if !errors.Is(err, errInvalidSetting) {
				t.Fatalf("Validate() error = %v, want errInvalidSetting", err)
			}

			if !strings.Contains(err.Error(), tc.wantContain) {
				t.Fatalf("Validate() error = %q, want substring %q", err.Error(), tc.wantContain)
			}
		})
	}
}

func TestValidateKeysAcceptsValidRemappings(t *testing.T) {
	cfg := Default()
	cfg.Keys.Help = "alt+?"
	cfg.Keys.ModeNext = "ctrl+k"
	cfg.Keys.PageUp = "shift+tab"
	cfg.Keys.PreviewCommand = "f12"

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected valid keybindings: %v", err)
	}
}
