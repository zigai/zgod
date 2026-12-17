package config

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/zigai/strata"

	"github.com/zigai/zgod/internal/keymap"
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
		`keys.search.move_up=["notakey"]`,
		`keys.search.accept=["  "]`,
		`keys.search.select_1=["ctrl+1"]`,
		`keys.search.half_page_down=["ctrl+p"]`,
		`keys.search.move_up=["enter"]`,
		`keys.help.toggle_unbound=["g"]`,
		`keys.bogus.redraw=["f2"]`,
		`keys.search.bogus=["f2"]`,
	} {
		t.Run(assignment, func(t *testing.T) {
			path := setTestHomes(t, t.TempDir())

			opts := LoadOptions{
				Path:      "",
				NoConfig:  false,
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

func TestValidateKeysRejectsConflictsAndUnknownActions(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(*Config)
		wantErr     error
		wantContain string
	}{
		{
			name: "duplicate binding across actions",
			mutate: func(c *Config) {
				c.Keys.Search["select_1"] = []string{"enter"}
			},
			wantErr:     keymap.ErrDuplicateBinding,
			wantContain: "keys.search.select_1",
		},
		{
			name: "duplicate binding within action",
			mutate: func(c *Config) {
				c.Keys.Search["move_up"] = []string{"up", "up"}
			},
			wantErr:     keymap.ErrDuplicateBinding,
			wantContain: "keys.search.move_up",
		},
		{
			name: "prefix conflict",
			mutate: func(c *Config) {
				c.Keys.Help["toggle_unbound"] = []string{"g"}
			},
			wantErr:     keymap.ErrPrefixConflict,
			wantContain: "keys.help.toggle_unbound",
		},
		{
			name: "unknown action",
			mutate: func(c *Config) {
				c.Keys.Search["bogus"] = []string{"f2"}
			},
			wantErr:     keymap.ErrUnknownAction,
			wantContain: "keys.search.bogus",
		},
		{
			name: "invalid key name",
			mutate: func(c *Config) {
				c.Keys.Search["move_up"] = []string{"notakey"}
			},
			wantErr:     keymap.ErrInvalidKey,
			wantContain: "keys.search.move_up",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(&cfg)

			err := cfg.ValidateWith(strata.NewRecorder().Metadata())
			if !errors.Is(err, errInvalidSetting) {
				t.Fatalf("Validate() error = %v, want errInvalidSetting", err)
			}

			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Validate() error = %v, want %v", err, tt.wantErr)
			}

			if !strings.Contains(err.Error(), tt.wantContain) {
				t.Fatalf("Validate() error = %q, want substring %q", err.Error(), tt.wantContain)
			}
		})
	}
}

func TestValidateKeysAllowsUnbindingAndForbiddenKeys(t *testing.T) {
	cfg := Default()
	cfg.Keys.Global["interrupt"] = []string{}
	cfg.Keys.Search["delete_char_or_cancel"] = []string{}
	cfg.Keys.Search["move_down"] = []string{"down"}
	cfg.Keys.Search["half_page_down"] = []string{"ctrl+d"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected valid keybindings: %v", err)
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		t.Fatalf("Keys.Compile() error: %v", err)
	}

	if km.HasBindings(keymap.ActionGlobalInterrupt) {
		t.Error("global.interrupt should be unbound")
	}

	if km.HasBindings(keymap.ActionSearchDeleteCharOrCancel) {
		t.Error("search.delete_char_or_cancel should be unbound")
	}

	if !km.HasKey(keymap.ActionSearchMoveDown, "down") {
		t.Error("search.move_down should remain bound to down")
	}

	for _, key := range []string{"ctrl+n", "ctrl+r"} {
		if km.HasKey(keymap.ActionSearchMoveDown, key) {
			t.Errorf("search.move_down should no longer be bound to %q", key)
		}
	}

	if !km.HasKey(keymap.ActionSearchHalfPageDown, "ctrl+d") {
		t.Error("search.half_page_down should be bound to ctrl+d")
	}
}

func TestValidateKeysAcceptsPrintableKeys(t *testing.T) {
	cfg := Default()
	cfg.Keys.Help["close"] = []string{"q", "esc"}
	cfg.Keys.Search["help_open"] = []string{"?"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected printable keybindings: %v", err)
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		t.Fatalf("Keys.Compile() error: %v", err)
	}

	for _, key := range []string{"q", "esc"} {
		if !km.HasKey(keymap.ActionHelpClose, key) {
			t.Errorf("help.close should be bound to %q", key)
		}
	}

	if !km.HasKey(keymap.ActionSearchHelpOpen, "?") {
		t.Error("search.help_open should be bound to ?")
	}
}

func TestValidateKeysAllowsSameKeyAcrossScopes(t *testing.T) {
	cfg := Default()
	cfg.Keys.Search["cancel"] = []string{"esc"}
	cfg.Keys.Help["close"] = []string{"esc"}
	cfg.Keys.Preview["close"] = []string{"esc"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected cross-scope keybinding: %v", err)
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		t.Fatalf("Keys.Compile() error: %v", err)
	}

	for _, action := range []keymap.Action{
		keymap.ActionSearchCancel,
		keymap.ActionHelpClose,
		keymap.ActionPreviewClose,
	} {
		if !km.HasKey(action, "esc") {
			t.Errorf("action %v should be bound to esc", action)
		}
	}
}

func TestValidateKeysAcceptsScopedRemappings(t *testing.T) {
	cfg := Default()
	cfg.Keys.Search["mode_next"] = []string{"f12"}
	cfg.Keys.Help["page_up"] = []string{"shift+tab"}
	cfg.Keys.Preview["help_open"] = []string{"f12"}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() rejected valid keybindings: %v", err)
	}

	km, err := cfg.Keys.Compile()
	if err != nil {
		t.Fatalf("Keys.Compile() error: %v", err)
	}

	if !km.HasKey(keymap.ActionSearchModeNext, "f12") {
		t.Error("search.mode_next should be bound to f12")
	}

	if !km.HasKey(keymap.ActionHelpPageUp, "shift+tab") {
		t.Error("help.page_up should be bound to shift+tab")
	}

	if !km.HasKey(keymap.ActionPreviewHelpOpen, "f12") {
		t.Error("preview.help_open should be bound to f12")
	}
}
