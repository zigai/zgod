package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/zigai/strata"

	"github.com/zigai/zgod/internal/keymap"
)

//nolint:recvcheck // SetDefaults mutates; Bindings and Compile are read-only value methods
type KeysConfig struct {
	Global  map[string][]string `json:"global"  toml:"global"`
	Search  map[string][]string `json:"search"  toml:"search"`
	Help    map[string][]string `json:"help"    toml:"help"`
	Preview map[string][]string `json:"preview" toml:"preview"`
}

func DefaultKeys() KeysConfig {
	var keys KeysConfig
	keys.SetDefaults()

	return keys
}

func (k *KeysConfig) SetDefaults() {
	defaults := keymap.DefaultBindings()
	k.Global = defaults[keymap.ScopeGlobal]
	k.Search = defaults[keymap.ScopeSearch]
	k.Help = defaults[keymap.ScopeHelp]
	k.Preview = defaults[keymap.ScopePreview]
}

func (k KeysConfig) Bindings() map[keymap.Scope]map[string][]string {
	return map[keymap.Scope]map[string][]string{
		keymap.ScopeGlobal:  k.Global,
		keymap.ScopeSearch:  k.Search,
		keymap.ScopeHelp:    k.Help,
		keymap.ScopePreview: k.Preview,
	}
}

func (k KeysConfig) Compile() (*keymap.Keymap, error) {
	km, validationErrs := keymap.Compile(k.Bindings())
	if len(validationErrs) > 0 {
		errs := make([]error, len(validationErrs))
		for i, e := range validationErrs {
			errs[i] = e
		}

		return nil, fmt.Errorf("compile keymap: %w", errors.Join(errs...))
	}

	return km, nil
}

func validateKeysWith(keys KeysConfig, meta *strata.Metadata) error {
	_, validationErrs := keymap.Compile(keys.Bindings())
	if len(validationErrs) == 0 {
		return nil
	}

	errs := make([]error, 0, len(validationErrs))
	for _, e := range validationErrs {
		e = attributeConflict(e, meta)

		configKey := strataKey("keys", string(e.Scope))
		if e.Action != "" {
			configKey = strataKey("keys", string(e.Scope), e.Action)
		}

		errs = append(
			errs,
			wrapConfigError(meta, configKey, fmt.Errorf("%w: %w", errInvalidSetting, e.Err)),
		)
	}

	return errors.Join(errs...)
}

func attributeConflict(e keymap.ValidationError, meta *strata.Metadata) keymap.ValidationError {
	if meta == nil || e.ConflictWith == "" || e.ConflictWith == e.Action {
		return e
	}

	actionOrigin, actionOK := meta.Where(strataKey("keys", string(e.Scope), e.Action))
	otherOrigin, otherOK := meta.Where(strataKey("keys", string(e.Scope), e.ConflictWith))

	actionIsDefault := !actionOK || actionOrigin.Source == strata.SourceDefault
	otherFromLayer := otherOK && otherOrigin.Source != strata.SourceDefault

	if actionIsDefault && otherFromLayer {
		return e.FlippedConflict()
	}

	return e
}

func strataKey(tokens ...string) string {
	escaped := make([]string, len(tokens))
	for i, token := range tokens {
		token = strings.ReplaceAll(token, `\`, `\\`)
		escaped[i] = strings.ReplaceAll(token, `.`, `\.`)
	}

	return strings.Join(escaped, ".")
}
