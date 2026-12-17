package keymap

type Scope string

const (
	ScopeGlobal  Scope = "global"
	ScopeSearch  Scope = "search"
	ScopeHelp    Scope = "help"
	ScopePreview Scope = "preview"
)

func Scopes() []Scope {
	return []Scope{ScopeGlobal, ScopeSearch, ScopeHelp, ScopePreview}
}

func ParseScope(s string) (Scope, bool) {
	for _, scope := range Scopes() {
		if string(scope) == s {
			return scope, true
		}
	}

	return "", false
}
