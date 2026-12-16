package match

import (
	"strings"
	"unicode/utf8"

	"github.com/bmatcuk/doublestar/v4"
)

const (
	// globDoublestar is the default fallback glob kind.
	globDoublestar globKind = iota
	globLiteral
	globStarSegments
)

type GlobMatcher struct{}

type globKind int

type compiledGlob struct {
	kind     globKind
	pattern  string
	segments []starSegment
}

type starSegment struct {
	prefix  string
	middle  []string
	suffix  string
	hasStar bool
}

func (m *GlobMatcher) Match(pattern string, candidates []string) []Match {
	return m.MatchInto(pattern, candidates, nil)
}

func (m *GlobMatcher) MatchInto(pattern string, candidates []string, dst []Match) []Match {
	if pattern == "" {
		return nil
	}

	if !doublestar.ValidatePattern(pattern) {
		return nil
	}

	glob := compileGlob(pattern)

	matches := dst[:0]
	if cap(matches) < len(candidates) {
		matches = make([]Match, 0, len(candidates))
	}

	for i, c := range candidates {
		if !glob.match(c) {
			continue
		}

		matches = append(matches, Match{
			Index:         i,
			Score:         1,
			MatchedRanges: nil,
		})
	}

	return matches
}

func compileGlob(pattern string) compiledGlob {
	glob := compiledGlob{kind: globDoublestar, pattern: pattern, segments: nil}

	// doublestar compares runes, so an invalid byte in a name decodes to
	// utf8.RuneError and would equal a literal U+FFFD or another invalid byte
	// in the pattern. Byte-wise comparison is only equivalent without those.
	if !utf8.ValidString(pattern) || strings.ContainsRune(pattern, utf8.RuneError) {
		return glob
	}

	if strings.ContainsAny(pattern, `?[{\`) || strings.Contains(pattern, "**") {
		return glob
	}

	if !strings.Contains(pattern, "*") {
		glob.kind = globLiteral
		return glob
	}

	parts := strings.Split(pattern, "/")

	glob.kind = globStarSegments
	glob.segments = make([]starSegment, len(parts))

	for i, part := range parts {
		glob.segments[i] = compileStarSegment(part)
	}

	return glob
}

func compileStarSegment(pattern string) starSegment {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return starSegment{prefix: pattern, middle: nil, suffix: "", hasStar: false}
	}

	return starSegment{
		prefix:  parts[0],
		middle:  parts[1 : len(parts)-1],
		suffix:  parts[len(parts)-1],
		hasStar: true,
	}
}

func (g *compiledGlob) match(name string) bool {
	switch g.kind {
	case globLiteral:
		return name == g.pattern
	case globStarSegments:
		return g.matchSegments(name)
	case globDoublestar:
		return doublestar.MatchUnvalidated(g.pattern, name)
	default:
		return doublestar.MatchUnvalidated(g.pattern, name)
	}
}

func (g *compiledGlob) matchSegments(name string) bool {
	// '*' never matches '/', so the name needs exactly the pattern's
	// separators and each segment pair matches independently.
	last := len(g.segments) - 1

	for i := range last {
		sep := strings.IndexByte(name, '/')
		if sep < 0 || !g.segments[i].match(name[:sep]) {
			return false
		}

		name = name[sep+1:]
	}

	if strings.IndexByte(name, '/') >= 0 {
		return false
	}

	return g.segments[last].match(name)
}

func (s *starSegment) match(name string) bool {
	if !s.hasStar {
		return name == s.prefix
	}

	if len(name) < len(s.prefix)+len(s.suffix) ||
		!strings.HasPrefix(name, s.prefix) ||
		!strings.HasSuffix(name, s.suffix) {
		return false
	}

	rest := name[len(s.prefix) : len(name)-len(s.suffix)]
	for _, part := range s.middle {
		idx := strings.Index(rest, part)
		if idx < 0 {
			return false
		}

		rest = rest[idx+len(part):]
	}

	return true
}
