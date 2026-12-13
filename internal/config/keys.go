package config

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	bubbleteaNamedKeys = map[string]bool{
		"ctrl+@":           true,
		"ctrl+a":           true,
		"ctrl+b":           true,
		"ctrl+c":           true,
		"ctrl+d":           true,
		"ctrl+e":           true,
		"ctrl+f":           true,
		"ctrl+g":           true,
		"ctrl+h":           true,
		"ctrl+j":           true,
		"ctrl+k":           true,
		"ctrl+l":           true,
		"ctrl+n":           true,
		"ctrl+o":           true,
		"ctrl+p":           true,
		"ctrl+q":           true,
		"ctrl+r":           true,
		"ctrl+s":           true,
		"ctrl+t":           true,
		"ctrl+u":           true,
		"ctrl+v":           true,
		"ctrl+w":           true,
		"ctrl+x":           true,
		"ctrl+y":           true,
		"ctrl+z":           true,
		"ctrl+\\":          true,
		"ctrl+]":           true,
		"ctrl+^":           true,
		"ctrl+_":           true,
		"tab":              true,
		"enter":            true,
		"esc":              true,
		"backspace":        true,
		"up":               true,
		"down":             true,
		"right":            true,
		"left":             true,
		"shift+tab":        true,
		"home":             true,
		"end":              true,
		"ctrl+home":        true,
		"ctrl+end":         true,
		"shift+home":       true,
		"shift+end":        true,
		"ctrl+shift+home":  true,
		"ctrl+shift+end":   true,
		"pgup":             true,
		"pgdown":           true,
		"ctrl+pgup":        true,
		"ctrl+pgdown":      true,
		"delete":           true,
		"insert":           true,
		"ctrl+up":          true,
		"ctrl+down":        true,
		"ctrl+right":       true,
		"ctrl+left":        true,
		"shift+up":         true,
		"shift+down":       true,
		"shift+right":      true,
		"shift+left":       true,
		"ctrl+shift+up":    true,
		"ctrl+shift+down":  true,
		"ctrl+shift+left":  true,
		"ctrl+shift+right": true,
		"f1":               true,
		"f2":               true,
		"f3":               true,
		"f4":               true,
		"f5":               true,
		"f6":               true,
		"f7":               true,
		"f8":               true,
		"f9":               true,
		"f10":              true,
		"f11":              true,
		"f12":              true,
		"f13":              true,
		"f14":              true,
		"f15":              true,
		"f16":              true,
		"f17":              true,
		"f18":              true,
		"f19":              true,
		"f20":              true,
	}

	hardcodedControlKeys = map[string]bool{
		"ctrl+c": true,
		"ctrl+d": true,
		"ctrl+n": true,
		"ctrl+p": true,
		"ctrl+r": true,
	}
)

type KeyConfig struct {
	ModeNext       string `json:"modeNext"       toml:"mode_next"`
	ModeFuzzy      string `json:"modeFuzzy"      toml:"mode_fuzzy"`
	ModeRegex      string `json:"modeRegex"      toml:"mode_regex"`
	ModeGlob       string `json:"modeGlob"       toml:"mode_glob"`
	ToggleCWD      string `json:"toggleCwd"      toml:"toggle_cwd"`
	ToggleDedupe   string `json:"toggleDedupe"   toml:"toggle_dedupe"`
	ToggleFails    string `json:"toggleFails"    toml:"toggle_fails"`
	SortHistory    string `json:"sortHistory"    toml:"sort_history"`
	Accept         string `json:"accept"         toml:"accept"`
	Cancel         string `json:"cancel"         toml:"cancel"`
	Up             string `json:"up"             toml:"up"`
	Down           string `json:"down"           toml:"down"`
	PageUp         string `json:"pageUp"         toml:"page_up"`
	PageDown       string `json:"pageDown"       toml:"page_down"`
	Top            string `json:"top"            toml:"top"`
	Bottom         string `json:"bottom"         toml:"bottom"`
	Select1        string `json:"select1"        toml:"select_1"`
	Select2        string `json:"select2"        toml:"select_2"`
	Select3        string `json:"select3"        toml:"select_3"`
	Select4        string `json:"select4"        toml:"select_4"`
	Select5        string `json:"select5"        toml:"select_5"`
	Select6        string `json:"select6"        toml:"select_6"`
	Select7        string `json:"select7"        toml:"select_7"`
	Select8        string `json:"select8"        toml:"select_8"`
	Select9        string `json:"select9"        toml:"select_9"`
	Select0        string `json:"select0"        toml:"select_0"`
	Help           string `json:"help"           toml:"help"`
	PreviewCommand string `json:"previewCommand" toml:"preview_command"`
}

func DefaultKeys() KeyConfig {
	return KeyConfig{
		ModeNext:       "ctrl+s",
		ModeFuzzy:      "alt+f",
		ModeRegex:      "alt+r",
		ModeGlob:       "alt+g",
		ToggleCWD:      "alt+d",
		ToggleDedupe:   "ctrl+g",
		ToggleFails:    "ctrl+f",
		SortHistory:    "alt+t",
		Accept:         "enter",
		Cancel:         "esc",
		Up:             "up",
		Down:           "down",
		PageUp:         "pgup",
		PageDown:       "pgdown",
		Top:            "home",
		Bottom:         "end",
		Select1:        "alt+1",
		Select2:        "alt+2",
		Select3:        "alt+3",
		Select4:        "alt+4",
		Select5:        "alt+5",
		Select6:        "alt+6",
		Select7:        "alt+7",
		Select8:        "alt+8",
		Select9:        "alt+9",
		Select0:        "alt+0",
		Help:           "f1",
		PreviewCommand: "alt+p",
	}
}

func validateKeys(keys KeyConfig) error {
	bindings := []struct {
		name string
		spec string
	}{
		{"mode_next", keys.ModeNext},
		{"mode_fuzzy", keys.ModeFuzzy},
		{"mode_regex", keys.ModeRegex},
		{"mode_glob", keys.ModeGlob},
		{"toggle_cwd", keys.ToggleCWD},
		{"toggle_dedupe", keys.ToggleDedupe},
		{"toggle_fails", keys.ToggleFails},
		{"sort_history", keys.SortHistory},
		{"accept", keys.Accept},
		{"cancel", keys.Cancel},
		{"up", keys.Up},
		{"down", keys.Down},
		{"page_up", keys.PageUp},
		{"page_down", keys.PageDown},
		{"top", keys.Top},
		{"bottom", keys.Bottom},
		{"select_1", keys.Select1},
		{"select_2", keys.Select2},
		{"select_3", keys.Select3},
		{"select_4", keys.Select4},
		{"select_5", keys.Select5},
		{"select_6", keys.Select6},
		{"select_7", keys.Select7},
		{"select_8", keys.Select8},
		{"select_9", keys.Select9},
		{"select_0", keys.Select0},
		{"help", keys.Help},
		{"preview_command", keys.PreviewCommand},
	}

	claimed := make(map[string]string, len(bindings))
	for _, binding := range bindings {
		if err := validateKeySpec(binding.name, binding.spec); err != nil {
			return err
		}

		if owner, exists := claimed[binding.spec]; exists {
			return fmt.Errorf(
				"%w: keys.%s = %q duplicates keys.%s",
				errInvalidSetting,
				binding.name,
				binding.spec,
				owner,
			)
		}

		claimed[binding.spec] = binding.name
	}

	return nil
}

func validateKeySpec(name string, spec string) error {
	if spec == "" {
		return fmt.Errorf("%w: keys.%s cannot be empty", errInvalidSetting, name)
	}

	if hardcodedControlKeys[spec] {
		return fmt.Errorf(
			"%w: keys.%s = %q conflicts with a built-in control key",
			errInvalidSetting,
			name,
			spec,
		)
	}

	base, hasAlt := strings.CutPrefix(spec, "alt+")
	if bubbleteaNamedKeys[base] {
		return nil
	}

	if base == " " {
		if hasAlt {
			return nil
		}

		return fmt.Errorf(
			"%w: keys.%s = %q requires a modifier",
			errInvalidSetting,
			name,
			spec,
		)
	}

	if r, size := utf8.DecodeRuneInString(base); size == len(base) &&
		r != utf8.RuneError &&
		!unicode.IsControl(r) {
		if hasAlt {
			return nil
		}

		return fmt.Errorf(
			"%w: keys.%s = %q requires a modifier",
			errInvalidSetting,
			name,
			spec,
		)
	}

	return fmt.Errorf(
		"%w: keys.%s = %q is not a supported key name",
		errInvalidSetting,
		name,
		spec,
	)
}
