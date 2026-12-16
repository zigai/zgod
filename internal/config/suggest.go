package config

const defaultSuggestMaxLength = 200

type SuggestConfig struct {
	EnableUpArrow     bool     `json:"enableUpArrow"     toml:"enable_up_arrow"`
	EnableAutosuggest bool     `json:"enableAutosuggest" toml:"enable_autosuggest"`
	UseRepoRoot       bool     `json:"useRepoRoot"       toml:"use_repo_root"`
	MaxLength         int      `json:"maxLength"         toml:"max_length"`
	ExcludeGlobal     []string `json:"excludeGlobal"     toml:"exclude_global"`
}

func DefaultSuggest() SuggestConfig {
	return SuggestConfig{
		EnableUpArrow:     true,
		EnableAutosuggest: true,
		UseRepoRoot:       true,
		MaxLength:         defaultSuggestMaxLength,
		ExcludeGlobal:     []string{"cd *"},
	}
}
