package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	prefixCWDScanLimit     = 2000
	prefixRepoScanLimit    = 1000
	prefixSessionScanLimit = 200
)

// SuggestOptions selects history suggestions. Zero fields turn their filter or ranking off.
//
//exhaustruct:optional
type SuggestOptions struct {
	CWD             string
	RepoRoot        string
	Prefix          string
	SessionID       string
	PrevCommand     string
	NowMS           int64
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
	cwdExists     bool
	homeDir       string
	seen          map[string]struct{}
	results       []string
}

func ExceedsCommandLength(command string, maxChars int) bool {
	return maxChars > 0 && utf8.RuneCountInString(command) > maxChars
}

func (c *suggestCollector) full() bool {
	return len(c.results) >= c.opts.Limit
}

func (c *suggestCollector) add(command string, nonCWD bool) {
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

	if nonCWD && matchesAnyCommandGlob(command, c.excludeGlobal) {
		return
	}

	if c.cwdExists && isMissingCDTarget(command, c.opts.CWD, c.homeDir) {
		return
	}

	c.seen[command] = struct{}{}
	c.results = append(c.results, command)
}

func (s *HistoryStore) Suggest(ctx context.Context, opts SuggestOptions) ([]string, error) {
	if opts.Limit <= 0 {
		return nil, nil
	}

	excludeGlobal, err := compileCommandGlobs(opts.ExcludeGlobal)
	if err != nil {
		return nil, err
	}

	if opts.Prefix != "" {
		return s.suggestByPrefix(ctx, opts, excludeGlobal)
	}

	return s.suggestChronological(ctx, opts, excludeGlobal)
}

func (s *HistoryStore) suggestChronological(
	ctx context.Context,
	opts SuggestOptions,
	excludeGlobal []*regexp.Regexp,
) ([]string, error) {
	homeDir, _ := os.UserHomeDir()
	collector := &suggestCollector{
		opts:          opts,
		excludeGlobal: excludeGlobal,
		cwdExists:     directoryExistsOnDisk(opts.CWD),
		homeDir:       homeDir,
		seen:          make(map[string]struct{}, opts.Limit),
		results:       make([]string, 0, opts.Limit),
	}

	steps := []func() error{
		func() error { return s.maybeCollectSessionLastFailure(ctx, opts, collector) },
		func() error { return s.maybeCollectSessionDirSuggestions(ctx, opts, collector) },
		func() error { return s.maybeCollectDirSuggestions(ctx, opts, collector) },
		func() error { return s.maybeCollectRepoSuggestions(ctx, opts, collector) },
		func() error { return s.collectGlobalSuggestions(ctx, collector) },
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

func (s *HistoryStore) suggestByPrefix(
	ctx context.Context,
	opts SuggestOptions,
	excludeGlobal []*regexp.Regexp,
) ([]string, error) {
	candidates, err := s.collectGlobalPrefixCandidates(ctx, opts.Prefix)
	if err != nil {
		return nil, err
	}

	if len(candidates) == 0 {
		return nil, nil
	}

	if opts.CWD != "" {
		if err := s.enrichCWDPrefixCandidates(ctx, opts.CWD, opts.Prefix, candidates); err != nil {
			return nil, err
		}
	}

	if opts.RepoRoot != "" {
		if err := s.enrichRepoPrefixCandidates(
			ctx,
			opts.RepoRoot,
			opts.CWD,
			opts.Prefix,
			candidates,
		); err != nil {
			return nil, err
		}
	}

	if opts.SessionID != "" {
		if err := s.enrichSessionPrefixCandidates(
			ctx,
			opts.SessionID,
			opts.Prefix,
			candidates,
		); err != nil {
			return nil, err
		}
	}

	if opts.PrevCommand != "" {
		if err := s.enrichTransitionPrefixCandidates(
			ctx,
			opts.PrevCommand,
			opts.CWD,
			opts.Prefix,
			candidates,
		); err != nil {
			return nil, err
		}
	}

	return rankSuggestCandidates(candidates, opts, excludeGlobal), nil
}

func (s *HistoryStore) collectGlobalPrefixCandidates(
	ctx context.Context,
	prefix string,
) (map[string]*suggestCandidate, error) {
	var (
		query string
		args  []any
	)

	if upper, ok := utf8PrefixUpperBound(prefix); ok {
		query = `SELECT command, run_count, success_count, last_ts_ms, last_exit_code, last_success_ts_ms
			 FROM command_stats
			 WHERE command >= ? AND command < ?`
		args = []any{prefix, upper}
	} else {
		query = `SELECT command, run_count, success_count, last_ts_ms, last_exit_code, last_success_ts_ms
			 FROM command_stats
			 WHERE substr(command, 1, ?) = ?`
		args = []any{utf8.RuneCountInString(prefix), prefix}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if isMissingTableError(err, "command_stats") {
		return s.collectGlobalPrefixCandidatesFromHistory(ctx, prefix)
	}

	if err != nil {
		return nil, fmt.Errorf("querying command stats for suggestions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	candidates := make(map[string]*suggestCandidate)

	for rows.Next() {
		c := &suggestCandidate{}
		if err = rows.Scan(
			&c.command,
			&c.globalRuns,
			&c.globalSuccesses,
			&c.globalLastTSMS,
			&c.globalLastExit,
			&c.globalLastOKTSMS,
		); err != nil {
			return nil, fmt.Errorf("scanning command stats candidate: %w", err)
		}

		candidates[c.command] = c
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating command stats candidates: %w", err)
	}

	return candidates, nil
}

func (s *HistoryStore) collectGlobalPrefixCandidatesFromHistory(
	ctx context.Context,
	prefix string,
) (map[string]*suggestCandidate, error) {
	var (
		query string
		args  []any
	)

	if upper, ok := utf8PrefixUpperBound(prefix); ok {
		query = `SELECT command, exit_code, ts_ms
			 FROM history
			 WHERE command >= ? AND command < ?
			 ORDER BY ts_ms DESC, id DESC`
		args = []any{prefix, upper}
	} else {
		query = `SELECT command, exit_code, ts_ms
			 FROM history
			 WHERE substr(command, 1, ?) = ?
			 ORDER BY ts_ms DESC, id DESC`
		args = []any{utf8.RuneCountInString(prefix), prefix}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("querying history prefix candidates: %w", err)
	}

	defer func() { _ = rows.Close() }()

	candidates := make(map[string]*suggestCandidate)

	for rows.Next() {
		var (
			command  string
			exitCode int
			tsMS     int64
		)

		if err = rows.Scan(&command, &exitCode, &tsMS); err != nil {
			return nil, fmt.Errorf("scanning history prefix candidate: %w", err)
		}

		c, exists := candidates[command]
		if !exists {
			c = &suggestCandidate{
				command:        command,
				globalLastTSMS: tsMS,
				globalLastExit: exitCode,
			}
			candidates[command] = c
		}

		c.globalRuns++
		if exitCode == 0 {
			c.globalSuccesses++
			if tsMS > c.globalLastOKTSMS {
				c.globalLastOKTSMS = tsMS
			}
		}
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating history prefix candidates: %w", err)
	}

	return candidates, nil
}

func (s *HistoryStore) enrichCWDPrefixCandidates(
	ctx context.Context,
	dir string,
	prefix string,
	candidates map[string]*suggestCandidate,
) error {
	var (
		query string
		args  []any
	)

	if upper, ok := utf8PrefixUpperBound(prefix); ok {
		query = `SELECT command, exit_code, ts_ms
			 FROM history
			 WHERE directory = ? AND command >= ? AND command < ?
			 ORDER BY ts_ms DESC, id DESC
			 LIMIT ?`
		args = []any{dir, prefix, upper, prefixCWDScanLimit}
	} else {
		query = `SELECT command, exit_code, ts_ms
			 FROM history
			 WHERE directory = ? AND substr(command, 1, ?) = ?
			 ORDER BY ts_ms DESC, id DESC
			 LIMIT ?`
		args = []any{dir, utf8.RuneCountInString(prefix), prefix, prefixCWDScanLimit}
	}

	return s.scanScopePrefixRows(ctx, query, args, func(command string, exitCode int, tsMS int64) {
		c, ok := candidates[command]
		if !ok {
			return
		}

		c.cwdRuns++
		if tsMS > c.cwdLastTSMS {
			c.cwdLastTSMS = tsMS
		}

		if exitCode == 0 {
			c.cwdSuccesses++
			if tsMS > c.cwdLastOKTSMS {
				c.cwdLastOKTSMS = tsMS
			}
		}
	})
}

func (s *HistoryStore) enrichRepoPrefixCandidates(
	ctx context.Context,
	repoRoot string,
	excludeDir string,
	prefix string,
	candidates map[string]*suggestCandidate,
) error {
	subtreeClause, subtreeArgs := directorySubtreeClause(repoRoot)
	pClause, prefixArgs := prefixClause("command", prefix)

	clauses := []string{subtreeClause, pClause}
	args := make([]any, 0, len(subtreeArgs)+len(prefixArgs)+2)
	args = append(args, subtreeArgs...)
	args = append(args, prefixArgs...)

	if excludeDir != "" {
		clauses = append(clauses, "directory != ?")
		args = append(args, excludeDir)
	}

	args = append(args, prefixRepoScanLimit)
	query := "SELECT command, exit_code, ts_ms FROM history WHERE " +
		strings.Join(clauses, " AND ") + " ORDER BY ts_ms DESC, id DESC LIMIT ?"

	return s.scanScopePrefixRows(ctx, query, args, func(command string, exitCode int, tsMS int64) {
		c, ok := candidates[command]
		if !ok {
			return
		}

		c.repoRuns++
		if tsMS > c.repoLastTSMS {
			c.repoLastTSMS = tsMS
		}

		if exitCode == 0 {
			c.repoSuccesses++
			if tsMS > c.repoLastOKTSMS {
				c.repoLastOKTSMS = tsMS
			}
		}
	})
}

func (s *HistoryStore) enrichSessionPrefixCandidates(
	ctx context.Context,
	sessionID string,
	prefix string,
	candidates map[string]*suggestCandidate,
) error {
	var (
		query string
		args  []any
	)

	if upper, ok := utf8PrefixUpperBound(prefix); ok {
		query = `SELECT command, exit_code, ts_ms
			 FROM history
			 WHERE session_id = ? AND command >= ? AND command < ?
			 ORDER BY ts_ms DESC, id DESC
			 LIMIT ?`
		args = []any{sessionID, prefix, upper, prefixSessionScanLimit}
	} else {
		query = `SELECT command, exit_code, ts_ms
			 FROM history
			 WHERE session_id = ? AND substr(command, 1, ?) = ?
			 ORDER BY ts_ms DESC, id DESC
			 LIMIT ?`
		args = []any{sessionID, utf8.RuneCountInString(prefix), prefix, prefixSessionScanLimit}
	}

	return s.scanScopePrefixRows(ctx, query, args, func(command string, _ int, tsMS int64) {
		c, ok := candidates[command]
		if !ok {
			return
		}

		c.sessionRuns++
		if tsMS > c.sessionLastTSMS {
			c.sessionLastTSMS = tsMS
		}
	})
}

func (s *HistoryStore) enrichTransitionPrefixCandidates(
	ctx context.Context,
	prevCommand string,
	cwd string,
	prefix string,
	candidates map[string]*suggestCandidate,
) error {
	var (
		query string
		args  []any
	)

	if upper, ok := utf8PrefixUpperBound(prefix); ok {
		query = `SELECT next_command, directory, count, last_ts_ms
			 FROM command_transition
			 WHERE prev_command = ? AND next_command >= ? AND next_command < ?`
		args = []any{prevCommand, prefix, upper}
	} else {
		query = `SELECT next_command, directory, count, last_ts_ms
			 FROM command_transition
			 WHERE prev_command = ? AND substr(next_command, 1, ?) = ?`
		args = []any{prevCommand, utf8.RuneCountInString(prefix), prefix}
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if isMissingTableError(err, "command_transition") {
		return nil
	}

	if err != nil {
		return fmt.Errorf("querying command transitions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			nextCommand string
			directory   string
			count       int
			lastTSMS    int64
		)

		if err = rows.Scan(&nextCommand, &directory, &count, &lastTSMS); err != nil {
			return fmt.Errorf("scanning command transition: %w", err)
		}

		c, ok := candidates[nextCommand]
		if !ok {
			continue
		}

		c.transitionGlobalCount += count
		if lastTSMS > c.transitionGlobalLastTSMS {
			c.transitionGlobalLastTSMS = lastTSMS
		}

		if cwd != "" && directory == cwd {
			c.transitionDirCount += count
			if lastTSMS > c.transitionDirLastTSMS {
				c.transitionDirLastTSMS = lastTSMS
			}
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterating command transitions: %w", err)
	}

	return nil
}

func (s *HistoryStore) scanScopePrefixRows(
	ctx context.Context,
	query string,
	args []any,
	visit func(command string, exitCode int, tsMS int64),
) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("querying scoped suggestions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			command  string
			exitCode int
			tsMS     int64
		)

		if err = rows.Scan(&command, &exitCode, &tsMS); err != nil {
			return fmt.Errorf("scanning scoped suggestion: %w", err)
		}

		visit(command, exitCode, tsMS)
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterating scoped suggestions: %w", err)
	}

	return nil
}

func (s *HistoryStore) maybeCollectSessionLastFailure(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if !opts.IncludeLastFail || opts.SessionID == "" {
		return nil
	}

	return s.collectSessionLastFailure(ctx, opts.SessionID, collector)
}

func (s *HistoryStore) maybeCollectSessionDirSuggestions(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if opts.SessionID == "" || opts.CWD == "" {
		return nil
	}

	query := `SELECT h.command
		 FROM history h
		 LEFT JOIN command_stats cs ON cs.command = h.command
		 WHERE h.session_id = ? AND h.directory = ?
		   AND (h.exit_code = 0 OR h.exit_code IN (130, 143) OR COALESCE(cs.success_count, 0) > 0)
		 ORDER BY h.ts_ms DESC, h.id DESC`

	err := s.scanSuggestions(ctx, query, []any{opts.SessionID, opts.CWD}, false, collector)
	if isMissingTableError(err, "command_stats") {
		fallback := `SELECT command
			 FROM history
			 WHERE session_id = ? AND directory = ? AND exit_code = 0
			 ORDER BY ts_ms DESC, id DESC`

		return s.scanSuggestions(ctx, fallback, []any{opts.SessionID, opts.CWD}, false, collector)
	}

	return err
}

func (s *HistoryStore) maybeCollectDirSuggestions(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if opts.CWD == "" {
		return nil
	}

	query := `SELECT h.command
		 FROM history h
		 LEFT JOIN command_stats cs ON cs.command = h.command
		 WHERE h.directory = ?
		   AND (h.exit_code = 0 OR h.exit_code IN (130, 143) OR COALESCE(cs.success_count, 0) > 0)
		 ORDER BY h.ts_ms DESC, h.id DESC`

	err := s.scanSuggestions(ctx, query, []any{opts.CWD}, false, collector)
	if isMissingTableError(err, "command_stats") {
		fallback := `SELECT command
			 FROM history
			 WHERE directory = ? AND exit_code = 0
			 ORDER BY ts_ms DESC, id DESC`

		return s.scanSuggestions(ctx, fallback, []any{opts.CWD}, false, collector)
	}

	return err
}

func (s *HistoryStore) maybeCollectRepoSuggestions(
	ctx context.Context,
	opts SuggestOptions,
	collector *suggestCollector,
) error {
	if opts.RepoRoot == "" {
		return nil
	}

	subtreeClause, subtreeArgs := directorySubtreeClauseColumn("h.directory", opts.RepoRoot)
	clauses := []string{
		"(h.exit_code = 0 OR h.exit_code IN (130, 143) OR COALESCE(cs.success_count, 0) > 0)",
		subtreeClause,
	}
	args := subtreeArgs

	if opts.CWD != "" {
		clauses = append(clauses, "h.directory != ?")
		args = append(args, opts.CWD)
	}

	query := `SELECT h.command
		 FROM history h
		 LEFT JOIN command_stats cs ON cs.command = h.command
		 WHERE ` + strings.Join(clauses, " AND ") + `
		 ORDER BY h.ts_ms DESC, h.id DESC`

	err := s.scanSuggestions(ctx, query, args, true, collector)
	if isMissingTableError(err, "command_stats") {
		return s.collectRepoSuggestionsLegacy(ctx, opts.RepoRoot, opts.CWD, collector)
	}

	return err
}

func (s *HistoryStore) collectRepoSuggestionsLegacy(
	ctx context.Context,
	repoRoot string,
	excludeDir string,
	collector *suggestCollector,
) error {
	subtreeClause, subtreeArgs := directorySubtreeClause(repoRoot)
	clauses := []string{"exit_code = 0", subtreeClause}
	args := subtreeArgs

	if excludeDir != "" {
		clauses = append(clauses, "directory != ?")
		args = append(args, excludeDir)
	}

	query := "SELECT command FROM history WHERE " + strings.Join(clauses, " AND ") +
		" ORDER BY ts_ms DESC, id DESC"

	return s.scanSuggestions(ctx, query, args, true, collector)
}

func (s *HistoryStore) collectSessionLastFailure(
	ctx context.Context,
	sessionID string,
	collector *suggestCollector,
) error {
	var (
		command  string
		exitCode int
	)

	err := s.db.QueryRowContext(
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

func (s *HistoryStore) collectGlobalSuggestions(
	ctx context.Context,
	collector *suggestCollector,
) error {
	query := `SELECT command
		 FROM command_stats
		 WHERE success_count > 0 OR last_exit_code IN (130, 143)
		 ORDER BY
		   CASE
		     WHEN last_exit_code IN (130, 143) AND last_ts_ms > last_success_ts_ms
		     THEN last_ts_ms
		     ELSE last_success_ts_ms
		   END DESC,
		   CASE
		     WHEN last_exit_code IN (130, 143) AND (
		       last_ts_ms > last_success_ts_ms
		       OR (last_ts_ms = last_success_ts_ms AND last_id > last_success_id)
		     )
		     THEN last_id
		     ELSE last_success_id
		   END DESC`

	err := s.scanSuggestions(ctx, query, nil, true, collector)
	if !isMissingTableError(err, "command_stats") {
		return err
	}

	legacy := `SELECT command
		 FROM latest_command
		 WHERE exit_code = 0
		 ORDER BY ts_ms DESC, history_id DESC`

	err = s.scanSuggestions(ctx, legacy, nil, true, collector)
	if isMissingTableError(err, "latest_command") {
		fallback := `SELECT command
			 FROM history
			 WHERE exit_code = 0
			 ORDER BY ts_ms DESC, id DESC`

		return s.scanSuggestions(ctx, fallback, nil, true, collector)
	}

	return err
}

func (s *HistoryStore) scanSuggestions(
	ctx context.Context,
	query string,
	args []any,
	nonCWD bool,
	collector *suggestCollector,
) error {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("querying suggestions: %w", err)
	}

	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var command string
		if err = rows.Scan(&command); err != nil {
			return fmt.Errorf("scanning suggestion: %w", err)
		}

		collector.add(command, nonCWD)

		if collector.full() {
			break
		}
	}

	if err = rows.Err(); err != nil {
		return fmt.Errorf("iterating suggestions: %w", err)
	}

	return nil
}

func prefixClause(column string, prefix string) (string, []any) {
	if upper, ok := utf8PrefixUpperBound(prefix); ok {
		return "(" + column + " >= ? AND " + column + " < ?)", []any{prefix, upper}
	}

	return "substr(" + column + ", 1, ?) = ?", []any{utf8.RuneCountInString(prefix), prefix}
}

// Directories are stored as the shell reported them, so on Windows either separator
// can follow the root and the root is matched without rewriting its separators.
func directorySubtreeClause(root string) (string, []any) {
	return directorySubtreeClauseColumn("directory", root)
}

func directorySubtreeClauseColumn(column string, root string) (string, []any) {
	if root == "" {
		return "0 = 1", nil
	}

	base := strings.TrimRight(root, pathSeparators)
	clauses := make([]string, 0, 1+len(pathSeparators))
	args := make([]any, 0, 1+2*len(pathSeparators))

	// The filesystem root trims to "", which as an equality would match unknown directories.
	if base != "" {
		clauses = append(clauses, column+" = ?")
		args = append(args, base)
	}

	for _, sep := range pathSeparators {
		clauses = append(clauses, "("+column+" >= ? AND "+column+" < ?)")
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
