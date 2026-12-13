package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

// SuggestOptions selects history suggestions. Zero fields turn their filter or ranking off.
//
//exhaustruct:optional
type SuggestOptions struct {
	CWD             string
	RepoRoot        string
	Prefix          string
	SessionID       string
	Limit           int
	IncludeLastFail bool
	SkipExact       bool
	SingleLine      bool
	MaxLength       int
	ExcludeGlobal   []string
}

type suggestCollector struct {
	opts          SuggestOptions
	excludeGlobal []*regexp.Regexp
	seen          map[string]struct{}
	results       []string
}

func ExceedsCommandLength(command string, maxChars int) bool {
	return maxChars > 0 && utf8.RuneCountInString(command) > maxChars
}

func (c *suggestCollector) full() bool {
	return len(c.results) >= c.opts.Limit
}

func (c *suggestCollector) add(command string, global bool) {
	if c.full() || command == "" {
		return
	}

	if c.opts.SkipExact && command == c.opts.Prefix {
		return
	}

	if c.opts.SingleLine && strings.ContainsAny(command, "\r\n") {
		return
	}

	if ExceedsCommandLength(command, c.opts.MaxLength) {
		return
	}

	if _, exists := c.seen[command]; exists {
		return
	}

	if global && matchesAnyCommandGlob(command, c.excludeGlobal) {
		return
	}

	c.seen[command] = struct{}{}
	c.results = append(c.results, command)
}

func (r *HistoryRepo) Suggest(ctx context.Context, opts SuggestOptions) ([]string, error) {
	if opts.Limit <= 0 {
		return nil, nil
	}

	excludeGlobal, err := compileCommandGlobs(opts.ExcludeGlobal)
	if err != nil {
		return nil, err
	}

	matched, err := r.anyCommandMayMatchPrefix(ctx, opts.Prefix)
	if err != nil {
		return nil, err
	}

	if !matched {
		return nil, nil
	}

	collector := &suggestCollector{
		opts:          opts,
		excludeGlobal: excludeGlobal,
		seen:          make(map[string]struct{}, opts.Limit),
		results:       make([]string, 0, opts.Limit),
	}

	steps := []func() error{
		func() error { return r.maybeCollectSessionLastFailure(ctx, opts, collector) },
		func() error { return r.maybeCollectDirSuggestions(ctx, opts, collector) },
		func() error { return r.maybeCollectRepoSuggestions(ctx, opts, collector) },
		func() error { return r.collectGlobalSuggestions(ctx, opts.Prefix, collector) },
	}
	for _, step := range steps {
		if collector.full() {
			break
		}

		if err := step(); err != nil {
			return nil, err
		}
	}

	return collector.results, nil
}

func (r *HistoryRepo) anyCommandMayMatchPrefix(ctx context.Context, prefix string) (bool, error) {
	if prefix == "" {
		return true, nil
	}

	upper, ok := utf8PrefixUpperBound(prefix)
	if !ok {
		return true, nil
	}

	var found int

	err := r.db.QueryRowContext(
		ctx,
		`SELECT 1 FROM latest_command WHERE command >= ? AND command < ? LIMIT 1`,
		prefix,
		upper,
	).Scan(&found)

	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case isMissingTableError(err, "latest_command"):
		return true, nil
	default:
		return false, fmt.Errorf("checking suggestion prefix: %w", err)
	}
}

func (r *HistoryRepo) maybeCollectSessionLastFailure(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if !opts.IncludeLastFail || opts.SessionID == "" || opts.Prefix != "" {
		return nil
	}

	return r.collectSessionLastFailure(ctx, opts.SessionID, collector)
}

func (r *HistoryRepo) maybeCollectDirSuggestions(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if opts.CWD == "" {
		return nil
	}

	return r.collectDirSuggestions(ctx, opts.CWD, opts.Prefix, collector)
}

func (r *HistoryRepo) maybeCollectRepoSuggestions(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if opts.RepoRoot == "" {
		return nil
	}

	return r.collectRepoSuggestions(ctx, opts.RepoRoot, opts.CWD, opts.Prefix, collector)
}

func (r *HistoryRepo) collectSessionLastFailure(
	ctx context.Context,
	sessionID string,
	collector *suggestCollector,
) error {
	var (
		command  string
		exitCode int
	)

	err := r.db.QueryRowContext(
		ctx,
		`SELECT command, exit_code
		 FROM history
		 WHERE session_id = ?
		 ORDER BY ts_ms DESC, id DESC
		 LIMIT 1`,
		sessionID,
	).Scan(&command, &exitCode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("querying latest session command: %w", err)
	}

	if exitCode != 0 {
		collector.add(command, false)
	}

	return nil
}

func (r *HistoryRepo) collectDirSuggestions(
	ctx context.Context,
	dir string,
	prefix string,
	collector *suggestCollector,
) error {
	var (
		query string
		args  []any
	)

	if prefix == "" {
		query = `SELECT command
		         FROM history
		         WHERE directory = ? AND exit_code = 0
		         ORDER BY ts_ms DESC, id DESC`
		args = []any{dir}
	} else {
		query = `SELECT command
		         FROM history
		         WHERE directory = ? AND exit_code = 0 AND substr(command, 1, ?) = ?
		         ORDER BY ts_ms DESC, id DESC`
		args = []any{dir, utf8.RuneCountInString(prefix), prefix}
	}

	return r.scanSuggestions(ctx, query, args, false, collector)
}

func (r *HistoryRepo) collectRepoSuggestions(
	ctx context.Context,
	repoRoot string,
	excludeDir string,
	prefix string,
	collector *suggestCollector,
) error {
	subtreeClause, subtreeArgs := directorySubtreeClause(repoRoot)

	clauses := []string{"exit_code = 0", subtreeClause}
	args := subtreeArgs

	if excludeDir != "" {
		clauses = append(clauses, "directory != ?")
		args = append(args, excludeDir)
	}

	if prefix != "" {
		clauses = append(clauses, "substr(command, 1, ?) = ?")
		args = append(args, utf8.RuneCountInString(prefix), prefix)
	}

	query := "SELECT command FROM history WHERE " + strings.Join(clauses, " AND ") +
		" ORDER BY ts_ms DESC, id DESC"

	return r.scanSuggestions(ctx, query, args, false, collector)
}

func (r *HistoryRepo) collectGlobalSuggestions(
	ctx context.Context,
	prefix string,
	collector *suggestCollector,
) error {
	var (
		query string
		args  []any
	)

	if prefix == "" {
		query = `SELECT command
		         FROM latest_command
		         WHERE exit_code = 0
		         ORDER BY ts_ms DESC, history_id DESC`
	} else if upper, ok := utf8PrefixUpperBound(prefix); ok {
		query = `SELECT command
		         FROM latest_command
		         WHERE command >= ? AND command < ? AND exit_code = 0
		         ORDER BY ts_ms DESC, history_id DESC`
		args = []any{prefix, upper}
	} else {
		query = `SELECT command
		         FROM latest_command
		         WHERE exit_code = 0 AND substr(command, 1, ?) = ?
		         ORDER BY ts_ms DESC, history_id DESC`
		args = []any{utf8.RuneCountInString(prefix), prefix}
	}

	err := r.scanSuggestions(ctx, query, args, true, collector)
	if isMissingTableError(err, "latest_command") {
		return r.collectGlobalSuggestionsFromHistory(ctx, prefix, collector)
	}

	return err
}

func (r *HistoryRepo) collectGlobalSuggestionsFromHistory(
	ctx context.Context,
	prefix string,
	collector *suggestCollector,
) error {
	var (
		query string
		args  []any
	)

	if prefix == "" {
		query = `SELECT command
		         FROM history
		         WHERE exit_code = 0
		         ORDER BY ts_ms DESC, id DESC`
	} else {
		query = `SELECT command
		         FROM history
		         WHERE exit_code = 0 AND substr(command, 1, ?) = ?
		         ORDER BY ts_ms DESC, id DESC`
		args = []any{utf8.RuneCountInString(prefix), prefix}
	}

	return r.scanSuggestions(ctx, query, args, true, collector)
}

func (r *HistoryRepo) scanSuggestions(
	ctx context.Context,
	query string,
	args []any,
	global bool,
	collector *suggestCollector,
) error {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("querying suggestions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var command string
		if err = rows.Scan(&command); err != nil {
			return fmt.Errorf("scanning suggestion: %w", err)
		}

		collector.add(command, global)

		if collector.full() {
			break
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterating suggestions: %w", err)
	}

	return nil
}

// Directories are stored as the shell reported them, so on Windows either separator
// can follow the root and the root is matched without rewriting its separators.
func directorySubtreeClause(root string) (string, []any) {
	base := strings.TrimRight(root, pathSeparators)
	clauses := make([]string, 0, 1+len(pathSeparators))
	clauses = append(clauses, "directory = ?")
	args := make([]any, 0, 1+2*len(pathSeparators))
	args = append(args, base)

	for _, sep := range pathSeparators {
		clauses = append(clauses, "(directory >= ? AND directory < ?)")
		args = append(args, base+string(sep), base+string(sep+1))
	}

	return "(" + strings.Join(clauses, " OR ") + ")", args
}

func utf8PrefixUpperBound(prefix string) (string, bool) {
	raw := []byte(prefix)
	for i := len(raw) - 1; i >= 0; i-- {
		if raw[i] < math.MaxUint8 {
			raw[i]++
			return string(raw[:i+1]), true
		}
	}

	return "", false
}

func compileCommandGlobs(patterns []string) ([]*regexp.Regexp, error) {
	compiled := make([]*regexp.Regexp, 0, len(patterns))
	for _, pattern := range patterns {
		var b strings.Builder
		b.WriteString("(?s)^")

		for _, r := range pattern {
			switch r {
			case '*':
				b.WriteString(".*")
			case '?':
				b.WriteString(".")
			case '.', '+', '(', ')', '{', '}', '[', ']', '^', '$', '|', '\\':
				b.WriteRune('\\')
				b.WriteRune(r)
			default:
				b.WriteRune(r)
			}
		}

		b.WriteString("$")

		re, err := regexp.Compile(b.String())
		if err != nil {
			return nil, fmt.Errorf("compiling command glob %q: %w", pattern, err)
		}

		compiled = append(compiled, re)
	}

	return compiled, nil
}

func matchesAnyCommandGlob(command string, patterns []*regexp.Regexp) bool {
	for _, pattern := range patterns {
		if pattern.MatchString(command) {
			return true
		}
	}

	return false
}
