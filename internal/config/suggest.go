package config

const defaultSuggestMaxLength = 200

type SuggestConfig struct {
	EnableUpArrow     bool     `json:"enable_up_arrow"    toml:"enable_up_arrow"`
	EnableAutosuggest bool     `json:"enable_autosuggest" toml:"enable_autosuggest"`
	UseRepoRoot       bool     `json:"use_repo_root"      toml:"use_repo_root"`
	MaxLength         int      `json:"max_length"         toml:"max_length"`
	ExcludeGlobal     []string `json:"exclude_global"     toml:"exclude_global"`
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
