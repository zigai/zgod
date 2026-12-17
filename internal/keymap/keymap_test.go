package keymap

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func overridden(overrides map[Scope]map[string][]string) map[Scope]map[string][]string {
	raw := DefaultBindings()

	for scope, actions := range overrides {
		if _, ok := raw[scope]; !ok {
			raw[scope] = map[string][]string{}
		}

		for name, keys := range actions {
			raw[scope][name] = slices.Clone(keys)
		}
	}

	return raw
}

func compileOverrides(t *testing.T, overrides map[Scope]map[string][]string) *Keymap {
	t.Helper()

	km, errs := Compile(overridden(overrides))
	if len(errs) > 0 {
		t.Fatalf("Compile returned errors: %v", errs)
	}

	return km
}

func compileErrors(t *testing.T, raw map[Scope]map[string][]string) []ValidationError {
	t.Helper()

	km, errs := Compile(raw)
	if len(errs) == 0 {
		t.Fatalf("Compile succeeded, want errors")
	}

	if km != nil {
		t.Fatalf("Compile returned a keymap alongside errors")
	}

	return errs
}

func TestDefaultBindingsCompileAndRegistryIsComplete(t *testing.T) {
	t.Parallel()

	_, errs := Compile(DefaultBindings())
	if len(errs) > 0 {
		t.Fatalf("default bindings invalid: %v", errs)
	}

	if MustCompileDefault() == nil {
		t.Fatal("MustCompileDefault returned nil")
	}

	for action := ActionNone + 1; action <= ActionPreviewHelpOpen; action++ {
		spec, ok := Spec(action)
		if !ok {
			t.Errorf("action %d missing from registry", action)
			continue
		}

		if spec.ID != action {
			t.Errorf("Spec(%d).ID = %d", action, spec.ID)
		}
	}

	if got, want := len(AllSpecs()), int(ActionPreviewHelpOpen); got != want {
		t.Errorf("registry has %d specs, want %d", got, want)
	}

	if _, ok := Spec(ActionNone); ok {
		t.Error("ActionNone should not be registered")
	}

	if _, ok := Spec(Action(9999)); ok {
		t.Error("out-of-range action should not be registered")
	}
}

func TestRegistryIsConsistent(t *testing.T) {
	t.Parallel()

	seen := map[scopedName]bool{}
	counts := map[Scope]int{}

	for _, spec := range AllSpecs() {
		if spec.ID == ActionNone || spec.Name == "" || spec.Category == "" || spec.Summary == "" {
			t.Errorf("incomplete spec %+v", spec)
		}

		if _, ok := ParseScope(string(spec.Scope)); !ok {
			t.Errorf("spec %s has invalid scope %q", spec.Name, spec.Scope)
		}

		if spec.Name != strings.ToLower(spec.Name) || strings.ContainsAny(spec.Name, " \t\n") {
			t.Errorf("action name %q is not snake_case", spec.Name)
		}

		if spec.FullName() != string(spec.Scope)+"."+spec.Name {
			t.Errorf("%s FullName() = %q", spec.Name, spec.FullName())
		}

		key := scopedName{scope: spec.Scope, name: spec.Name}
		if seen[key] {
			t.Errorf("duplicate action name %q in scope %q", spec.Name, spec.Scope)
		}

		seen[key] = true
		counts[spec.Scope]++

		for _, rawKey := range spec.DefaultKeys {
			seq, err := ParseSequence(rawKey)
			if err != nil {
				t.Errorf("%s default %q failed to parse: %v", spec.FullName(), rawKey, err)
				continue
			}

			if seq.String() != rawKey {
				t.Errorf("%s default %q is not canonical (got %q)",
					spec.FullName(), rawKey, seq.String())
			}
		}
	}

	wantCounts := map[Scope]int{
		ScopeGlobal:  3,
		ScopeSearch:  91,
		ScopeHelp:    15,
		ScopePreview: 19,
	}

	for _, scope := range Scopes() {
		if counts[scope] != wantCounts[scope] {
			t.Errorf("%s has %d actions, want %d", scope, counts[scope], wantCounts[scope])
		}
	}
}

func TestSpecsCopyIsolation(t *testing.T) {
	t.Parallel()

	specs := AllSpecs()
	if len(specs) == 0 {
		t.Fatal("AllSpecs returned no specs")
	}

	specs[0].DefaultKeys[0] = "mutated"
	specs[0].Summary = "mutated"

	first, ok := Spec(ActionGlobalInterrupt)
	if !ok || first.DefaultKeys[0] != "ctrl+c" || first.Summary == "mutated" {
		t.Errorf("AllSpecs leaks registry state: %+v", first)
	}

	searchSpecs := SpecsForScope(ScopeSearch)
	for i := range searchSpecs {
		if searchSpecs[i].Name == "move_up" {
			searchSpecs[i].DefaultKeys[0] = "changed"
		}
	}

	spec, ok := Spec(ActionSearchMoveUp)
	if !ok || spec.DefaultKeys[0] != "up" {
		t.Errorf("SpecsForScope leaks registry state: %+v", spec)
	}
}

func TestSpecsForScopeFiltersAndPreservesOrder(t *testing.T) {
	t.Parallel()

	for _, scope := range Scopes() {
		specs := SpecsForScope(scope)
		if len(specs) == 0 {
			t.Errorf("SpecsForScope(%s) returned no specs", scope)
		}

		for _, spec := range specs {
			if spec.Scope != scope {
				t.Errorf("SpecsForScope(%s) included %s spec", scope, spec.Scope)
			}
		}
	}

	if got := SpecsForScope(Scope("unknown")); len(got) != 0 {
		t.Errorf("unknown scope specs = %v, want empty", got)
	}
}

func TestLookupAction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scope  Scope
		action string
		want   Action
		found  bool
	}{
		{
			name:   "search move up",
			scope:  ScopeSearch,
			action: "move_up",
			want:   ActionSearchMoveUp,
			found:  true,
		},
		{
			name:   "global interrupt",
			scope:  ScopeGlobal,
			action: "interrupt",
			want:   ActionGlobalInterrupt,
			found:  true,
		},
		{name: "help close", scope: ScopeHelp, action: "close", want: ActionHelpClose, found: true},
		{
			name:   "preview close",
			scope:  ScopePreview,
			action: "close",
			want:   ActionPreviewClose,
			found:  true,
		},
		{
			name:   "wrong scope",
			scope:  ScopeGlobal,
			action: "move_up",
			want:   ActionNone,
			found:  false,
		},
		{
			name:   "help name in search",
			scope:  ScopeSearch,
			action: "close",
			want:   ActionNone,
			found:  false,
		},
		{name: "unknown name", scope: ScopeSearch, action: "nope", want: ActionNone, found: false},
	}

	for _, tt := range tests {
		spec, ok := LookupAction(tt.scope, tt.action)
		if ok != tt.found || spec.ID != tt.want {
			t.Errorf("%s: LookupAction(%s, %q) = %d, %v; want %d, %v",
				tt.name, tt.scope, tt.action, spec.ID, ok, tt.want, tt.found)
		}
	}

	spec, _ := LookupAction(ScopeSearch, "move_up")
	spec.DefaultKeys[0] = "changed"

	again, _ := LookupAction(ScopeSearch, "move_up")
	if again.DefaultKeys[0] != "up" {
		t.Errorf("LookupAction leaks registry state: %+v", again)
	}
}

func TestDefaultBindingsContents(t *testing.T) {
	t.Parallel()

	defaults := DefaultBindings()

	for _, scope := range Scopes() {
		if _, ok := defaults[scope]; !ok {
			t.Errorf("DefaultBindings missing scope %s", scope)
		}
	}

	boundCounts := map[Scope]int{}

	for _, spec := range AllSpecs() {
		keys, ok := defaults[spec.Scope][spec.Name]
		if len(spec.DefaultKeys) == 0 {
			if ok {
				t.Errorf("%s is unbound by default but present in DefaultBindings", spec.FullName())
			}

			continue
		}

		if !ok || !slices.Equal(keys, spec.DefaultKeys) {
			t.Errorf("%s defaults = %v (present %v), want %v",
				spec.FullName(), keys, ok, spec.DefaultKeys)
		}

		boundCounts[spec.Scope]++
	}

	wantBound := map[Scope]int{
		ScopeGlobal:  1,
		ScopeSearch:  42,
		ScopeHelp:    11,
		ScopePreview: 11,
	}

	for _, scope := range Scopes() {
		if boundCounts[scope] != wantBound[scope] {
			t.Errorf("%s has %d bound defaults, want %d",
				scope, boundCounts[scope], wantBound[scope])
		}
	}

	if got := defaults[ScopeSearch]["move_down"]; !slices.Equal(
		got,
		[]string{"down", "ctrl+n", "ctrl+r"},
	) {
		t.Errorf("move_down defaults = %v", got)
	}

	if got := defaults[ScopeHelp]["scroll_top"]; !slices.Equal(got, []string{"home", "g g"}) {
		t.Errorf("help scroll_top defaults = %v", got)
	}

	if got := defaults[ScopeGlobal]["interrupt"]; !slices.Equal(got, []string{"ctrl+c"}) {
		t.Errorf("global interrupt defaults = %v", got)
	}

	defaults[ScopeSearch]["move_up"][0] = "changed"

	if got := DefaultBindings()[ScopeSearch]["move_up"][0]; got != "up" {
		t.Errorf("DefaultBindings shares state across calls, got %q", got)
	}
}

func TestKeymapQueries(t *testing.T) {
	t.Parallel()

	km := MustCompileDefault()

	if got := km.Keys(
		ActionSearchMoveDown,
	); !slices.Equal(
		got,
		[]string{"down", "ctrl+n", "ctrl+r"},
	) {
		t.Errorf("Keys(move_down) = %v", got)
	}

	if got := km.Keys(ActionHelpScrollTop); !slices.Equal(got, []string{"home", "g g"}) {
		t.Errorf("Keys(help scroll_top) = %v", got)
	}

	if got := km.PrimaryKey(ActionSearchMoveUp); got != "up" {
		t.Errorf("PrimaryKey(move_up) = %q, want up", got)
	}

	if got := km.PrimaryKey(ActionSearchHalfPageDown); got != "" {
		t.Errorf("PrimaryKey(unbound) = %q, want empty", got)
	}

	if got := km.Keys(ActionSearchHalfPageDown); len(got) != 0 {
		t.Errorf("Keys(unbound) = %v, want empty", got)
	}

	if !km.HasBindings(ActionSearchMoveUp) {
		t.Error("HasBindings(move_up) = false, want true")
	}

	if km.HasBindings(ActionSearchHalfPageDown) {
		t.Error("HasBindings(half_page_down) = true, want false")
	}

	hasKeyTests := []struct {
		name   string
		action Action
		seq    string
		want   bool
	}{
		{name: "primary", action: ActionSearchMoveUp, seq: "up", want: true},
		{name: "secondary", action: ActionSearchMoveUp, seq: "ctrl+p", want: true},
		{name: "case insensitive parse", action: ActionSearchMoveUp, seq: "CTRL+P", want: true},
		{name: "other action key", action: ActionSearchMoveUp, seq: "down", want: false},
		{name: "chord", action: ActionHelpScrollTop, seq: "g g", want: true},
		{name: "chord first key only", action: ActionHelpScrollTop, seq: "g", want: false},
		{name: "unbound action", action: ActionSearchHalfPageDown, seq: "ctrl+d", want: false},
		{name: "invalid sequence", action: ActionSearchMoveUp, seq: "foobar", want: false},
		{name: "blank sequence", action: ActionSearchMoveUp, seq: "   ", want: false},
	}

	for _, tt := range hasKeyTests {
		if got := km.HasKey(tt.action, tt.seq); got != tt.want {
			t.Errorf("%s: HasKey(%v, %q) = %v, want %v",
				tt.name, tt.action, tt.seq, got, tt.want)
		}
	}

	keys := km.Keys(ActionSearchMoveUp)
	keys[0] = "changed"

	if got := km.Keys(ActionSearchMoveUp)[0]; got != "up" {
		t.Errorf("Keys leaks internal state, got %q", got)
	}

	if got := km.Keys(Action(9999)); len(got) != 0 {
		t.Errorf("Keys(unknown action) = %v, want empty", got)
	}
}

func TestCompileTreatsMissingActionsAsUnboundAndAllowsUnbinding(t *testing.T) {
	t.Parallel()

	km, errs := Compile(map[Scope]map[string][]string{
		ScopeSearch: {"move_up": {"up"}},
	})
	if len(errs) > 0 {
		t.Fatalf("Compile returned errors: %v", errs)
	}

	if !km.HasKey(ActionSearchMoveUp, "up") {
		t.Error("move_up should be bound")
	}

	if km.HasBindings(ActionSearchMoveDown) {
		t.Error("missing move_down should be unbound")
	}

	km = compileOverrides(t, map[Scope]map[string][]string{
		ScopeSearch: {"move_up": {}},
	})

	if km.HasBindings(ActionSearchMoveUp) {
		t.Error("explicit empty slice should unbind move_up")
	}

	if km.PrimaryKey(ActionSearchMoveUp) != "" {
		t.Errorf("PrimaryKey(unbound override) = %q", km.PrimaryKey(ActionSearchMoveUp))
	}

	km = compileOverrides(t, map[Scope]map[string][]string{
		ScopeSearch: {"half_page_down": {"ctrl+x"}},
	})

	if !km.HasKey(ActionSearchHalfPageDown, "ctrl+x") {
		t.Error("explicit binding should bind half_page_down")
	}

	if !km.HasKey(ActionSearchMoveUp, "up") {
		t.Error("untouched default should remain bound")
	}
}

func TestCompileRejectsUnknownScope(t *testing.T) {
	t.Parallel()

	raw := DefaultBindings()
	raw["sidebar"] = map[string][]string{"quit": {"q"}}

	errs := compileErrors(t, raw)
	if len(errs) != 1 || !errors.Is(errs[0], ErrUnknownScope) || errs[0].Scope != "sidebar" {
		t.Errorf("errors = %v, want one ErrUnknownScope for sidebar", errs)
	}

	if !strings.Contains(errs[0].Error(), "keymap.sidebar") {
		t.Errorf("error %q missing scope path", errs[0].Error())
	}

	raw = DefaultBindings()
	raw["zeta"] = nil
	raw["alpha"] = nil

	errs = compileErrors(t, raw)
	if len(errs) != 2 || errs[0].Scope != "alpha" || errs[1].Scope != "zeta" {
		t.Errorf("errors = %v, want sorted alpha then zeta", errs)
	}
}

func TestCompileRejectsUnknownActionAndSuggestsCloseMatch(t *testing.T) {
	t.Parallel()

	raw := overridden(map[Scope]map[string][]string{
		ScopeSearch: {
			"move_upp":     {"q"},
			"banana_split": {"x"},
		},
	})

	errs := compileErrors(t, raw)
	if len(errs) != 2 {
		t.Fatalf("errors = %v, want 2", errs)
	}

	for _, err := range errs {
		if !errors.Is(err, ErrUnknownAction) || err.Scope != ScopeSearch || err.Key != "" {
			t.Errorf("unexpected error %+v", err)
		}
	}

	if errs[0].Action != "banana_split" || strings.Contains(errs[0].Error(), "did you mean") {
		t.Errorf("dissimilar name should not get a suggestion: %+v", errs[0])
	}

	if errs[1].Action != "move_upp" ||
		!strings.Contains(errs[1].Error(), `did you mean "move_up"?`) {
		t.Errorf("missing suggestion in %+v", errs[1])
	}
}

func TestCompileReportsKeySyntaxErrors(t *testing.T) {
	t.Parallel()

	raw := overridden(map[Scope]map[string][]string{
		ScopeSearch: {
			"move_up": {"foobar"},
			"page_up": {"  "},
		},
	})

	errs := compileErrors(t, raw)
	if len(errs) != 2 {
		t.Fatalf("errors = %v, want 2", errs)
	}

	var invalid, blank bool

	for _, err := range errs {
		invalid = invalid || errors.Is(err, ErrInvalidKey)
		blank = blank || errors.Is(err, ErrBlankBinding)
	}

	if !invalid || !blank {
		t.Errorf("errors = %v, want ErrInvalidKey and ErrBlankBinding", errs)
	}

	if !errors.Is(errs[0], ErrInvalidKey) || errs[0].Action != "move_up" ||
		errs[0].Key != "foobar" {
		t.Errorf("first error = %+v, want invalid move_up key", errs[0])
	}

	if !errors.Is(errs[1], ErrBlankBinding) || errs[1].Action != "page_up" || errs[1].Key != "  " {
		t.Errorf("second error = %+v, want blank page_up key", errs[1])
	}

	var verr ValidationError
	if !errors.As(errs[0], &verr) || verr.Scope != ScopeSearch {
		t.Errorf("errors.As failed on %v", errs[0])
	}

	if !strings.Contains(errs[0].Error(), "keymap.search.move_up") {
		t.Errorf("error %q missing action path", errs[0].Error())
	}

	flipped := verr.FlippedConflict()
	if flipped.Action != verr.Action || flipped.ConflictWith != "" || flipped.Key != verr.Key {
		t.Errorf("syntax error flip changed fields: %+v", flipped)
	}
}

func TestCompileRejectsDuplicateBindingAndFlippedAttribution(t *testing.T) {
	t.Parallel()

	errs := compileErrors(t, overridden(map[Scope]map[string][]string{
		ScopeSearch: {"move_up": {"down"}},
	}))

	if len(errs) != 1 || !errors.Is(errs[0], ErrDuplicateBinding) {
		t.Fatalf("errors = %v, want one ErrDuplicateBinding", errs)
	}

	err := errs[0]
	if err.Scope != ScopeSearch || err.Action != "move_down" ||
		err.ConflictWith != "move_up" || err.Key != "down" {
		t.Errorf("unexpected duplicate error fields: %+v", err)
	}

	msg := err.Error()
	for _, want := range []string{"move_down", "move_up", `"down"`, "set move_up = [] to unbind"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing %q", msg, want)
		}
	}

	flipped := err.FlippedConflict()
	if flipped.Action != "move_up" || flipped.ConflictWith != "move_down" ||
		flipped.Scope != ScopeSearch || flipped.Key != "down" {
		t.Errorf("flipped fields = %+v", flipped)
	}

	if !errors.Is(flipped, ErrDuplicateBinding) {
		t.Errorf("flipped error lost ErrDuplicateBinding: %v", flipped)
	}

	for _, want := range []string{"move_up", "move_down", "set move_down = [] to unbind"} {
		if !strings.Contains(flipped.Error(), want) {
			t.Errorf("flipped error %q missing %q", flipped.Error(), want)
		}
	}

	same := compileErrors(t, overridden(map[Scope]map[string][]string{
		ScopeSearch: {"move_up": {"up", "up"}},
	}))

	if len(same) != 1 || !errors.Is(same[0], ErrDuplicateBinding) ||
		same[0].Action != "move_up" || same[0].ConflictWith != "move_up" {
		t.Fatalf("same-action duplicate = %+v, want duplicate on move_up", same)
	}

	sameMsg := same[0].Error()
	if strings.Contains(sameMsg, "to unbind") {
		t.Errorf("same-action duplicate should not suggest unbinding: %q", sameMsg)
	}

	if !strings.Contains(sameMsg, `"up" is duplicated on "move_up"`) {
		t.Errorf("same-action duplicate %q missing duplicate message", sameMsg)
	}

	flippedSame := same[0].FlippedConflict()
	if flippedSame.Action != "move_up" || flippedSame.ConflictWith != "move_up" {
		t.Errorf("same-action flip changed fields: %+v", flippedSame)
	}
}

func TestCompileRejectsPrefixConflicts(t *testing.T) {
	t.Parallel()

	t.Run("longer after shorter", func(t *testing.T) {
		t.Parallel()

		errs := compileErrors(t, overridden(map[Scope]map[string][]string{
			ScopeHelp: {"toggle_unbound": {"g"}},
		}))

		if len(errs) != 1 || !errors.Is(errs[0], ErrPrefixConflict) {
			t.Fatalf("errors = %v, want one ErrPrefixConflict", errs)
		}

		err := errs[0]
		if err.Action != "toggle_unbound" || err.ConflictWith != "scroll_top" || err.Key != "g" {
			t.Errorf("unexpected prefix error fields: %+v", err)
		}

		msg := err.Error()
		for _, want := range []string{
			`"g" overlaps "g g"`,
			`"scroll_top"`,
			"set scroll_top = [] to unbind",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("error %q missing %q", msg, want)
			}
		}

		flipped := err.FlippedConflict()
		if flipped.Action != "scroll_top" || flipped.ConflictWith != "toggle_unbound" ||
			flipped.Key != "g g" {
			t.Errorf("flipped prefix error = %+v", flipped)
		}

		if !errors.Is(flipped, ErrPrefixConflict) {
			t.Errorf("flipped error lost ErrPrefixConflict: %v", flipped)
		}

		for _, want := range []string{
			`"g g" overlaps "g"`,
			`"toggle_unbound"`,
			"set toggle_unbound = [] to unbind",
		} {
			if !strings.Contains(flipped.Error(), want) {
				t.Errorf("flipped error %q missing %q", flipped.Error(), want)
			}
		}
	})

	t.Run("shorter after longer", func(t *testing.T) {
		t.Parallel()

		raw := overridden(map[Scope]map[string][]string{
			ScopePreview: {
				"scroll_top": {"x x"},
				"copy":       {"x"},
			},
		})

		errs := compileErrors(t, raw)
		if len(errs) != 1 || !errors.Is(errs[0], ErrPrefixConflict) {
			t.Fatalf("errors = %v, want one ErrPrefixConflict", errs)
		}

		if errs[0].Action != "copy" || errs[0].ConflictWith != "scroll_top" ||
			errs[0].Key != "x" {
			t.Errorf("unexpected prefix error fields: %+v", errs[0])
		}
	})

	t.Run("same action", func(t *testing.T) {
		t.Parallel()

		errs := compileErrors(t, overridden(map[Scope]map[string][]string{
			ScopeHelp: {"scroll_top": {"home", "g", "g g"}},
		}))

		if len(errs) != 1 || !errors.Is(errs[0], ErrPrefixConflict) {
			t.Fatalf("errors = %v, want one ErrPrefixConflict", errs)
		}

		if errs[0].Action != "scroll_top" || errs[0].ConflictWith != "scroll_top" {
			t.Errorf("unexpected same-action prefix error: %+v", errs[0])
		}

		msg := errs[0].Error()
		if strings.Contains(msg, "to unbind") {
			t.Errorf("same-action prefix conflict should not suggest unbinding: %q", msg)
		}

		if !strings.Contains(msg, `"g g" overlaps "g"`) {
			t.Errorf("same-action prefix conflict %q missing overlap message", msg)
		}
	})
}

func TestCompileAllowsSameKeyInDifferentScopes(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"redraw": {"ctrl+p"}},
	})

	if !km.HasKey(ActionGlobalRedraw, "ctrl+p") {
		t.Error("global redraw should be bound to ctrl+p")
	}

	if !km.HasKey(ActionSearchMoveUp, "ctrl+p") {
		t.Error("search move_up should remain bound to ctrl+p")
	}

	if !km.HasKey(ActionHelpScrollUp, "ctrl+p") {
		t.Error("help scroll_up should remain bound to ctrl+p")
	}
}

func TestScopesAndParseScope(t *testing.T) {
	t.Parallel()

	want := []Scope{ScopeGlobal, ScopeSearch, ScopeHelp, ScopePreview}
	if got := Scopes(); !slices.Equal(got, want) {
		t.Errorf("Scopes() = %v, want %v", got, want)
	}

	for _, scope := range want {
		got, ok := ParseScope(string(scope))
		if !ok || got != scope {
			t.Errorf("ParseScope(%q) = %q, %v; want %q, true", scope, got, ok, scope)
		}
	}

	for _, invalid := range []string{"", "GLOBAL", "sidebar", "unknown"} {
		if _, ok := ParseScope(invalid); ok {
			t.Errorf("ParseScope(%q) should fail", invalid)
		}
	}
}
