package keymap

import (
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func flushedStrings(msgs []tea.KeyPressMsg) []string {
	out := make([]string, len(msgs))
	for i, msg := range msgs {
		out[i] = msg.String()
	}

	return out
}

func TestResolverSingleKeysAndScopeFallback(t *testing.T) {
	t.Parallel()

	r := NewResolver(MustCompileDefault())
	scopes := []Scope{ScopeSearch, ScopeGlobal}

	tests := []struct {
		name string
		msg  tea.KeyPressMsg
		want Action
	}{
		{
			name: "global interrupt",
			msg:  modSpecialKey('c', tea.ModCtrl),
			want: ActionGlobalInterrupt,
		},
		{name: "move up", msg: specialKey(tea.KeyUp), want: ActionSearchMoveUp},
		{name: "move up ctrl p", msg: modSpecialKey('p', tea.ModCtrl), want: ActionSearchMoveUp},
		{name: "move down", msg: specialKey(tea.KeyDown), want: ActionSearchMoveDown},
		{
			name: "move down ctrl n",
			msg:  modSpecialKey('n', tea.ModCtrl),
			want: ActionSearchMoveDown,
		},
		{
			name: "move down ctrl r",
			msg:  modSpecialKey('r', tea.ModCtrl),
			want: ActionSearchMoveDown,
		},
		{name: "accept", msg: specialKey(tea.KeyEnter), want: ActionSearchAccept},
		{name: "cancel", msg: specialKey(tea.KeyEsc), want: ActionSearchCancel},
		{
			name: "delete char or cancel",
			msg:  modSpecialKey('d', tea.ModCtrl),
			want: ActionSearchDeleteCharOrCancel,
		},
		{name: "select 1", msg: altRuneKey('1'), want: ActionSearchSelect1},
		{name: "select 0", msg: altRuneKey('0'), want: ActionSearchSelect0},
		{name: "help open", msg: specialKey(tea.KeyF1), want: ActionSearchHelpOpen},
		{name: "preview open", msg: altRuneKey('p'), want: ActionSearchPreviewOpen},
		{name: "input left", msg: specialKey(tea.KeyLeft), want: ActionSearchInputCursorLeft},
		{name: "input word left", msg: altSpecialKey(tea.KeyLeft), want: ActionSearchInputWordLeft},
		{
			name: "input ctrl left",
			msg:  modSpecialKey(tea.KeyLeft, tea.ModCtrl),
			want: ActionSearchInputWordLeft,
		},
		{
			name: "input backspace",
			msg:  specialKey(tea.KeyBackspace),
			want: ActionSearchInputDeleteCharBackward,
		},
	}

	for _, tt := range tests {
		got := r.Step(scopes, tt.msg)
		if got.Status != MatchExact || got.Action != tt.want || len(got.Flushed) != 0 {
			t.Errorf("%s: Step = %+v, want exact %v", tt.name, got, tt.want)
		}

		if r.Pending() != "" {
			t.Errorf("%s: pending = %q, want empty", tt.name, r.Pending())
		}
	}

	if got := r.Step(scopes, runeKey('z')); got.Status != MatchNone ||
		got.Action != ActionNone || len(got.Flushed) != 0 {
		t.Errorf("unhandled z = %+v, want none", got)
	}

	if got := r.Step(scopes, tea.KeyPressMsg{Code: 'a', Text: "ab"}); got.Status != MatchNone ||
		len(got.Flushed) != 0 {
		t.Errorf("multi-rune ime = %+v, want none", got)
	}

	if got := r.Step(
		[]Scope{ScopeSearch},
		modSpecialKey('c', tea.ModCtrl),
	); got.Status != MatchNone {
		t.Errorf("ctrl+c without global scope = %+v, want none", got)
	}
}

func TestResolverChordsAndPendingDisplay(t *testing.T) {
	t.Parallel()

	r := NewResolver(MustCompileDefault())
	helpScopes := []Scope{ScopeHelp, ScopeGlobal}

	got := r.Step(helpScopes, runeKey('g'))
	if got.Status != MatchPending || got.Action != ActionNone || len(got.Flushed) != 0 {
		t.Fatalf("first g = %+v, want pending", got)
	}

	if r.Pending() != "g" {
		t.Errorf("Pending() = %q, want g", r.Pending())
	}

	got = r.Step(helpScopes, runeKey('g'))
	if got.Status != MatchExact || got.Action != ActionHelpScrollTop {
		t.Errorf("g = %+v, want help scroll_top", got)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after chord = %q, want empty", r.Pending())
	}

	if got = r.Step(helpScopes, runeKey('G')); got.Status != MatchExact ||
		got.Action != ActionHelpScrollBottom {
		t.Errorf("G = %+v, want help scroll_bottom", got)
	}

	previewScopes := []Scope{ScopePreview, ScopeGlobal}
	if got = r.Step(previewScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("preview first g = %+v, want pending", got)
	}

	if got = r.Step(previewScopes, runeKey('g')); got.Status != MatchExact ||
		got.Action != ActionPreviewScrollTop {
		t.Errorf("preview g = %+v, want preview scroll_top", got)
	}
}

func TestResolverMismatchFlushesAndReSteps(t *testing.T) {
	t.Parallel()

	r := NewResolver(MustCompileDefault())
	helpScopes := []Scope{ScopeHelp, ScopeGlobal}

	if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("g = %+v, want pending", got)
	}

	got := r.Step(helpScopes, specialKey(tea.KeyEsc))
	if got.Status != MatchExact || got.Action != ActionHelpClose {
		t.Errorf("esc after g = %+v, want help close", got)
	}

	if want := []string{"g"}; !slices.Equal(flushedStrings(got.Flushed), want) {
		t.Errorf("Flushed = %q, want %q", flushedStrings(got.Flushed), want)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after mismatch = %q, want empty", r.Pending())
	}

	if got = r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("second chord g = %+v, want pending", got)
	}

	got = r.Step(helpScopes, runeKey('x'))
	if got.Status != MatchNone || got.Action != ActionNone {
		t.Errorf("x after g = %+v, want none", got)
	}

	if want := []string{"g"}; !slices.Equal(flushedStrings(got.Flushed), want) {
		t.Errorf("Flushed = %q, want %q", flushedStrings(got.Flushed), want)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after unhandled mismatch = %q, want empty", r.Pending())
	}

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"redraw": {"x x"}},
	})
	r = NewResolver(km)

	if got = r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("configured g = %+v, want pending", got)
	}

	got = r.Step(helpScopes, runeKey('x'))
	if got.Status != MatchPending || got.Action != ActionNone {
		t.Errorf("x after g = %+v, want new pending chord", got)
	}

	if want := []string{"g"}; !slices.Equal(flushedStrings(got.Flushed), want) {
		t.Errorf("Flushed = %q, want %q", flushedStrings(got.Flushed), want)
	}

	if r.Pending() != "x" {
		t.Errorf("Pending() = %q, want x", r.Pending())
	}

	got = r.Step(helpScopes, runeKey('x'))
	if got.Status != MatchExact || got.Action != ActionGlobalRedraw {
		t.Errorf("x = %+v, want global redraw", got)
	}

	if len(got.Flushed) != 0 {
		t.Errorf("completed chord flushed %q, want none", flushedStrings(got.Flushed))
	}
}

func TestResolverMultiStepChord(t *testing.T) {
	t.Parallel()

	km := compileOverrides(t, map[Scope]map[string][]string{
		ScopeGlobal: {"quit": {"ctrl+x ctrl+y ctrl+z"}},
	})
	r := NewResolver(km)
	helpScopes := []Scope{ScopeHelp, ScopeGlobal}

	if got := r.Step(helpScopes, modSpecialKey('x', tea.ModCtrl)); got.Status != MatchPending {
		t.Fatalf("ctrl+x = %+v, want pending", got)
	}

	if r.Pending() != "ctrl+x" {
		t.Errorf("Pending() = %q, want ctrl+x", r.Pending())
	}

	if got := r.Step(helpScopes, modSpecialKey('y', tea.ModCtrl)); got.Status != MatchPending {
		t.Fatalf("ctrl+y = %+v, want pending", got)
	}

	if r.Pending() != "ctrl+x ctrl+y" {
		t.Errorf("Pending() = %q, want ctrl+x ctrl+y", r.Pending())
	}

	got := r.Step(helpScopes, modSpecialKey('z', tea.ModCtrl))
	if got.Status != MatchExact || got.Action != ActionGlobalQuit || len(got.Flushed) != 0 {
		t.Errorf("ctrl+z = %+v, want global quit", got)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after chord = %q, want empty", r.Pending())
	}

	r.Step(helpScopes, modSpecialKey('x', tea.ModCtrl))
	r.Step(helpScopes, modSpecialKey('y', tea.ModCtrl))

	got = r.Step(helpScopes, specialKey(tea.KeyEsc))
	if got.Status != MatchExact || got.Action != ActionHelpClose {
		t.Errorf("esc after two pending keys = %+v, want help close", got)
	}

	if want := []string{"ctrl+x", "ctrl+y"}; !slices.Equal(flushedStrings(got.Flushed), want) {
		t.Errorf("Flushed = %q, want %q", flushedStrings(got.Flushed), want)
	}
}

func TestResolverShadowingPriority(t *testing.T) {
	t.Parallel()

	t.Run("higher scope exact wins over lower prefix", func(t *testing.T) {
		t.Parallel()

		km := compileOverrides(t, map[Scope]map[string][]string{
			ScopeSearch: {"accept": {"g"}},
			ScopeGlobal: {"redraw": {"g g"}},
		})
		r := NewResolver(km)

		got := r.Step([]Scope{ScopeSearch, ScopeGlobal}, runeKey('g'))
		if got.Status != MatchExact || got.Action != ActionSearchAccept {
			t.Errorf("g = %+v, want search accept", got)
		}
	})

	t.Run("higher scope prefix shadows lower exact", func(t *testing.T) {
		t.Parallel()

		km := compileOverrides(t, map[Scope]map[string][]string{
			ScopeGlobal: {"quit": {"g"}},
		})
		r := NewResolver(km)
		helpScopes := []Scope{ScopeHelp, ScopeGlobal}

		if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
			t.Fatalf("help g = %+v, want pending prefix", got)
		}

		if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchExact ||
			got.Action != ActionHelpScrollTop {
			t.Errorf("help g = %+v, want help scroll_top", got)
		}

		if got := r.Step([]Scope{ScopeGlobal}, runeKey('g')); got.Status != MatchExact ||
			got.Action != ActionGlobalQuit {
			t.Errorf("global g = %+v, want global quit", got)
		}
	})

	t.Run("scope order picks highest binding", func(t *testing.T) {
		t.Parallel()

		km := compileOverrides(t, map[Scope]map[string][]string{
			ScopeGlobal: {"redraw": {"ctrl+p"}},
		})

		tests := []struct {
			name   string
			scopes []Scope
			want   Action
		}{
			{
				name:   "search over global",
				scopes: []Scope{ScopeSearch, ScopeGlobal},
				want:   ActionSearchMoveUp,
			},
			{
				name:   "help over search and global",
				scopes: []Scope{ScopeHelp, ScopeSearch, ScopeGlobal},
				want:   ActionHelpScrollUp,
			},
			{
				name:   "global alone",
				scopes: []Scope{ScopeGlobal},
				want:   ActionGlobalRedraw,
			},
		}

		for _, tt := range tests {
			r := NewResolver(km)

			got := r.Step(tt.scopes, modSpecialKey('p', tea.ModCtrl))
			if got.Status != MatchExact || got.Action != tt.want {
				t.Errorf("%s: ctrl+p = %+v, want %v", tt.name, got, tt.want)
			}
		}
	})
}

func TestResolverScopeChangeAndReset(t *testing.T) {
	t.Parallel()

	r := NewResolver(MustCompileDefault())
	helpScopes := []Scope{ScopeHelp, ScopeGlobal}

	if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("g = %+v, want pending", got)
	}

	if got := r.Step([]Scope{ScopeSearch, ScopeGlobal}, runeKey('g')); got.Status != MatchNone ||
		len(got.Flushed) != 0 {
		t.Errorf("g after scope change = %+v, want none without flush", got)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after scope change = %q, want empty", r.Pending())
	}

	if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("fresh g = %+v, want pending", got)
	}

	equalScopes := []Scope{ScopeHelp, ScopeGlobal}
	if got := r.Step(equalScopes, runeKey('g')); got.Status != MatchExact ||
		got.Action != ActionHelpScrollTop {
		t.Errorf("equivalent scope slice should continue chord: %+v", got)
	}

	if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("g before reset = %+v, want pending", got)
	}

	r.Reset()

	if r.Pending() != "" {
		t.Errorf("Pending() after Reset = %q, want empty", r.Pending())
	}

	if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Errorf("g after Reset = %+v, want fresh pending", got)
	}
}

func TestResolverUnrepresentableInputFlushesPending(t *testing.T) {
	t.Parallel()

	r := NewResolver(MustCompileDefault())
	helpScopes := []Scope{ScopeHelp, ScopeGlobal}

	unsupported := modSpecialKey('a', tea.ModMeta)
	if got := r.Step(
		helpScopes,
		unsupported,
	); got.Status != MatchNone ||
		got.Action != ActionNone ||
		len(got.Flushed) != 0 {
		t.Errorf("unsupported key alone = %+v, want none", got)
	}

	if got := r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("g = %+v, want pending", got)
	}

	got := r.Step(helpScopes, unsupported)
	if got.Status != MatchNone || got.Action != ActionNone {
		t.Errorf("unsupported key after g = %+v, want none", got)
	}

	if want := []string{"g"}; !slices.Equal(flushedStrings(got.Flushed), want) {
		t.Errorf("Flushed = %q, want %q", flushedStrings(got.Flushed), want)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after unsupported key = %q, want empty", r.Pending())
	}

	if got = r.Step(helpScopes, runeKey('g')); got.Status != MatchPending {
		t.Fatalf("g before ime = %+v, want pending", got)
	}

	got = r.Step(helpScopes, tea.KeyPressMsg{Code: 'a', Text: "ab"})
	if got.Status != MatchNone || len(got.Flushed) != 1 {
		t.Errorf("ime after g = %+v, want none with one flushed", got)
	}

	if r.Pending() != "" {
		t.Errorf("Pending() after ime = %q, want empty", r.Pending())
	}
}
