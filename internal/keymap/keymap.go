package keymap

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

var (
	ErrUnknownScope     = errors.New("unknown scope")
	ErrUnknownAction    = errors.New("unknown action")
	ErrDuplicateBinding = errors.New("duplicate binding")
	ErrPrefixConflict   = errors.New("prefix conflict")
)

type ValidationError struct {
	Scope        Scope
	Action       string
	Key          string
	ConflictWith string
	Err          error

	conflictKey  string
	conflictBase error
}

func (e ValidationError) Error() string {
	path := "keymap." + string(e.Scope)
	if e.Action != "" {
		path += "." + e.Action
	}

	return path + ": " + e.Err.Error()
}

func (e ValidationError) Unwrap() error {
	return e.Err
}

func (e ValidationError) FlippedConflict() ValidationError {
	if e.ConflictWith == "" || e.ConflictWith == e.Action || e.conflictBase == nil {
		return e
	}

	return ValidationError{
		Scope:        e.Scope,
		Action:       e.ConflictWith,
		Key:          e.conflictKey,
		ConflictWith: e.Action,
		Err: conflictError(
			e.conflictBase,
			e.conflictKey,
			e.Key,
			e.ConflictWith,
			e.Action,
		),
		conflictKey:  e.Key,
		conflictBase: e.conflictBase,
	}
}

type trieNode struct {
	children map[KeyStroke]*trieNode
	action   Action
}

func newTrieNode() *trieNode {
	return &trieNode{children: map[KeyStroke]*trieNode{}, action: ActionNone}
}

type Keymap struct {
	bindings map[Action][]Sequence
	tries    map[Scope]*trieNode
}

func Compile(bindings map[Scope]map[string][]string) (*Keymap, []ValidationError) {
	errs := unknownScopeErrors(bindings)

	compiled := make(map[Scope]map[Action][]Sequence, len(Scopes()))
	for _, scope := range Scopes() {
		scopeBindings, scopeErrs := compileScope(scope, bindings[scope])
		compiled[scope] = scopeBindings

		errs = append(errs, scopeErrs...)
	}

	if len(errs) > 0 {
		return nil, errs
	}

	actionBindings := make(map[Action][]Sequence)
	tries := make(map[Scope]*trieNode, len(Scopes()))

	for _, scope := range Scopes() {
		maps.Copy(actionBindings, compiled[scope])

		tries[scope] = buildTrie(compiled[scope])
	}

	return &Keymap{bindings: actionBindings, tries: tries}, nil
}

func MustCompileDefault() *Keymap {
	km, errs := Compile(DefaultBindings())
	if len(errs) > 0 {
		panic(fmt.Sprintf("keymap: invalid default bindings: %v", errs))
	}

	return km
}

func (k *Keymap) Keys(action Action) []string {
	seqs := k.bindings[action]
	if len(seqs) == 0 {
		return nil
	}

	out := make([]string, len(seqs))
	for i, seq := range seqs {
		out[i] = seq.String()
	}

	return out
}

func (k *Keymap) PrimaryKey(action Action) string {
	seqs := k.bindings[action]
	if len(seqs) == 0 {
		return ""
	}

	return seqs[0].String()
}

func (k *Keymap) HasKey(action Action, seq string) bool {
	parsed, err := ParseSequence(seq)
	if err != nil {
		return false
	}

	target := parsed.String()

	for _, bound := range k.bindings[action] {
		if bound.String() == target {
			return true
		}
	}

	return false
}

func (k *Keymap) HasBindings(action Action) bool {
	return len(k.bindings[action]) > 0
}

type claim struct {
	key    string
	action string
}

func unknownScopeErrors(raw map[Scope]map[string][]string) []ValidationError {
	var errs []ValidationError

	for scope := range raw {
		if _, ok := ParseScope(string(scope)); ok {
			continue
		}

		errs = append(errs, ValidationError{
			Scope:        scope,
			Action:       "",
			Key:          "",
			ConflictWith: "",
			Err:          fmt.Errorf("%w %q", ErrUnknownScope, string(scope)),
			conflictKey:  "",
			conflictBase: nil,
		})
	}

	slices.SortFunc(errs, func(a ValidationError, b ValidationError) int {
		return strings.Compare(string(a.Scope), string(b.Scope))
	})

	return errs
}

func compileScope(
	scope Scope,
	raw map[string][]string,
) (map[Action][]Sequence, []ValidationError) {
	errs := unknownActionErrors(scope, raw)
	bindings := map[Action][]Sequence{}

	var claims []claim

	for _, spec := range SpecsForScope(scope) {
		for _, rawKey := range raw[spec.Name] {
			seq, err := ParseSequence(rawKey)
			if err != nil {
				errs = append(errs, ValidationError{
					Scope:        scope,
					Action:       spec.Name,
					Key:          rawKey,
					ConflictWith: "",
					Err:          fmt.Errorf("binding %q: %w", rawKey, err),
					conflictKey:  "",
					conflictBase: nil,
				})

				continue
			}

			key := seq.String()

			if conflict, ok := findConflict(claims, scope, key, spec.Name); ok {
				errs = append(errs, conflict)

				continue
			}

			claims = append(claims, claim{key: key, action: spec.Name})
			bindings[spec.ID] = append(bindings[spec.ID], seq)
		}
	}

	return bindings, errs
}

func scopeError(scope Scope, action string, err error) ValidationError {
	return ValidationError{
		Scope:        scope,
		Action:       action,
		Key:          "",
		ConflictWith: "",
		Err:          err,
		conflictKey:  "",
		conflictBase: nil,
	}
}

func unknownActionErrors(scope Scope, raw map[string][]string) []ValidationError {
	names := make([]string, 0, len(raw))
	for name := range raw {
		names = append(names, name)
	}

	slices.Sort(names)

	var errs []ValidationError

	for _, name := range names {
		if _, ok := LookupAction(scope, name); ok {
			continue
		}

		err := fmt.Errorf("%w %q", ErrUnknownAction, name)
		if suggestion := suggestAction(scope, name); suggestion != "" {
			err = fmt.Errorf("%w (did you mean %q?)", err, suggestion)
		}

		errs = append(errs, scopeError(scope, name, err))
	}

	return errs
}

func suggestAction(scope Scope, name string) string {
	best := ""
	bestDistance := max(2, len(name)/3) + 1

	for _, spec := range registry {
		if spec.Scope != scope {
			continue
		}

		if d := editDistance(name, spec.Name); d < bestDistance {
			best = spec.Name
			bestDistance = d
		}
	}

	return best
}

func findConflict(
	claims []claim,
	scope Scope,
	key string,
	action string,
) (ValidationError, bool) {
	for _, existing := range claims {
		var sentinel error

		switch {
		case existing.key == key:
			sentinel = ErrDuplicateBinding
		case strings.HasPrefix(existing.key, key+" ") ||
			strings.HasPrefix(key, existing.key+" "):
			sentinel = ErrPrefixConflict
		default:
			continue
		}

		return ValidationError{
			Scope:        scope,
			Action:       action,
			Key:          key,
			ConflictWith: existing.action,
			Err:          conflictError(sentinel, key, existing.key, action, existing.action),
			conflictKey:  existing.key,
			conflictBase: sentinel,
		}, true
	}

	return ValidationError{
		Scope:        "",
		Action:       "",
		Key:          "",
		ConflictWith: "",
		Err:          nil,
		conflictKey:  "",
		conflictBase: nil,
	}, false
}

func conflictError(
	sentinel error,
	key string,
	otherKey string,
	action string,
	otherAction string,
) error {
	if action == otherAction {
		if errors.Is(sentinel, ErrDuplicateBinding) {
			return fmt.Errorf("%w: %q is duplicated on %q", sentinel, key, action)
		}

		return fmt.Errorf("%w: %q overlaps %q", sentinel, key, otherKey)
	}

	if errors.Is(sentinel, ErrDuplicateBinding) {
		return fmt.Errorf(
			"%w: %q is already bound to %q (set %s = [] to unbind)",
			sentinel,
			key,
			otherAction,
			otherAction,
		)
	}

	return fmt.Errorf(
		"%w: %q overlaps %q bound to %q (set %s = [] to unbind)",
		sentinel,
		key,
		otherKey,
		otherAction,
		otherAction,
	)
}

func editDistance(a string, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)

	for j := range prev {
		prev[j] = j
	}

	for i := 1; i <= len(ra); i++ {
		curr[0] = i

		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}

			curr[j] = min(prev[j]+1, curr[j-1]+1, prev[j-1]+cost)
		}

		prev, curr = curr, prev
	}

	return prev[len(rb)]
}

func buildTrie(bindings map[Action][]Sequence) *trieNode {
	root := newTrieNode()

	for action, seqs := range bindings {
		for _, seq := range seqs {
			root.insert(seq, action)
		}
	}

	return root
}

func (n *trieNode) insert(seq Sequence, action Action) {
	node := n

	for _, stroke := range seq {
		child, ok := node.children[stroke]
		if !ok {
			child = newTrieNode()
			node.children[stroke] = child
		}

		node = child
	}

	node.action = action
}
