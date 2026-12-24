package keymap

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

type MatchStatus uint8

const (
	MatchNone MatchStatus = iota
	MatchExact
	MatchPending
)

type ResolveResult struct {
	Status  MatchStatus
	Action  Action
	Flushed []tea.KeyPressMsg
}

type Resolver struct {
	km          *Keymap
	scopes      []Scope
	pending     Sequence
	pendingMsgs []tea.KeyPressMsg
}

func NewResolver(km *Keymap) *Resolver {
	return &Resolver{
		km:          km,
		scopes:      nil,
		pending:     nil,
		pendingMsgs: nil,
	}
}

// Step feeds one key message into the resolver for the given scope stack. If a
// pending sequence fails to match, its buffered messages are returned in
// Flushed while the new message is resolved from a clean state in the same
// call.
func (r *Resolver) Step(scopes []Scope, msg tea.KeyPressMsg) ResolveResult {
	r.syncScopes(scopes)

	stroke, ok := FromBubbleTeaKey(msg)
	if !ok {
		flushed := slices.Clone(r.pendingMsgs)
		r.clearPending()

		return ResolveResult{Status: MatchNone, Action: ActionNone, Flushed: flushed}
	}

	if len(r.pending) == 0 {
		return r.stepFresh(scopes, stroke, msg, nil)
	}

	candidate := make(Sequence, len(r.pending)+1)
	copy(candidate, r.pending)
	candidate[len(r.pending)] = stroke

	status, action := r.match(scopes, candidate)
	if status == MatchExact {
		r.clearPending()

		return ResolveResult{Status: MatchExact, Action: action, Flushed: nil}
	}

	if status == MatchPending {
		r.pending = candidate
		r.pendingMsgs = append(r.pendingMsgs, msg)

		return ResolveResult{Status: MatchPending, Action: ActionNone, Flushed: nil}
	}

	flushed := slices.Clone(r.pendingMsgs)
	r.clearPending()

	return r.stepFresh(scopes, stroke, msg, flushed)
}

func (r *Resolver) Pending() string {
	return r.pending.String()
}

func (r *Resolver) Reset() {
	r.scopes = nil
	r.clearPending()
}

func (r *Resolver) stepFresh(
	scopes []Scope,
	stroke KeyStroke,
	msg tea.KeyPressMsg,
	flushed []tea.KeyPressMsg,
) ResolveResult {
	status, action := r.match(scopes, Sequence{stroke})
	if status == MatchExact {
		return ResolveResult{Status: MatchExact, Action: action, Flushed: flushed}
	}

	if status == MatchPending {
		r.pending = Sequence{stroke}
		r.pendingMsgs = []tea.KeyPressMsg{msg}

		return ResolveResult{Status: MatchPending, Action: ActionNone, Flushed: flushed}
	}

	return ResolveResult{Status: MatchNone, Action: ActionNone, Flushed: flushed}
}

func (r *Resolver) syncScopes(scopes []Scope) {
	if slices.Equal(scopes, r.scopes) {
		return
	}

	r.pending = nil
	r.pendingMsgs = nil
	r.scopes = slices.Clone(scopes)
}

func (r *Resolver) clearPending() {
	r.pending = nil
	r.pendingMsgs = nil
}

func (r *Resolver) match(scopes []Scope, seq Sequence) (MatchStatus, Action) {
	for _, scope := range scopes {
		root, ok := r.km.tries[scope]
		if !ok || root == nil {
			continue
		}

		node, matched := matchTrie(root, seq)
		if !matched {
			continue
		}

		if node.action != ActionNone {
			return MatchExact, node.action
		}

		if len(node.children) > 0 {
			return MatchPending, ActionNone
		}
	}

	return MatchNone, ActionNone
}

func matchTrie(root *trieNode, seq Sequence) (*trieNode, bool) {
	node := root

	for _, stroke := range seq {
		child, ok := node.children[stroke]
		if !ok {
			return nil, false
		}

		node = child
	}

	return node, true
}
