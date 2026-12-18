package cli

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/charmbracelet/x/term"
	"github.com/spf13/cobra"

	"github.com/zigai/zgod/internal/db"
)

const (
	suggestRequestHeaderFields = 7
	maxServeSuggestionIndex    = 50
)

var (
	errMalformedSuggestRequest = errors.New("malformed suggest request")
	errSuggestDatabaseMissing  = errors.New("suggest database does not exist")
)

type suggestServer struct {
	dbPath      string
	opts        db.SuggestOptions
	useRepoRoot bool

	//exhaustruct:optional
	database *sql.DB
	//exhaustruct:optional
	dbFile os.FileInfo

	//exhaustruct:optional
	cachedRepoCWD string
	//exhaustruct:optional
	cachedRepoCWDInfo os.FileInfo
	//exhaustruct:optional
	cachedRepoRoot string
}

type suggestRequest struct {
	seq         string
	cwd         string
	prefix      string
	sessionID   string
	prevCommand string
	index       int
}

type suggestReadResult struct {
	request    suggestRequest
	hasRequest bool
	err        error
}

func runSuggestServer(cmd *cobra.Command) error {
	cfg, dbPath, err := loadSuggestConfig(cmd)
	if err != nil {
		return err
	}

	// A server run by hand stays in the foreground so it can read the terminal.
	if file, ok := cmd.InOrStdin().(*os.File); ok && !term.IsTerminal(file.Fd()) {
		leaveTerminalProcessGroup()
	}

	server := &suggestServer{
		dbPath:      dbPath,
		opts:        suggestFilterOptions(cmd, cfg, 1, true),
		useRepoRoot: cfg.Suggest.UseRepoRoot,
	}
	defer server.closeDatabase()

	return server.serve(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
}

func (s *suggestServer) serve(
	ctx context.Context,
	input io.Reader,
	output io.Writer,
	diagnostics io.Writer,
) error {
	reader := bufio.NewReader(input)
	writer := bufio.NewWriter(output)

	sigIntCh := make(chan os.Signal, 1)
	sigTermCh := make(chan os.Signal, 1)

	signal.Notify(sigIntCh, syscall.SIGINT)
	signal.Notify(sigTermCh, syscall.SIGTERM)

	defer signal.Stop(sigIntCh)
	defer signal.Stop(sigTermCh)

	requests := make(chan suggestReadResult)
	done := make(chan struct{})

	defer func() {
		close(done)

		if closer, ok := input.(io.Closer); ok {
			_ = closer.Close()
		}
	}()

	go readSuggestRequests(reader, requests, done)

	var reply []byte

	for {
		if stopped, err := s.signalStop(sigIntCh, sigTermCh); stopped {
			return err
		}

		select {
		case <-sigIntCh:
			s.closeDatabase()
			return exitError{code: exitInterrupted}
		case <-sigTermCh:
			s.closeDatabase()
			return nil
		case read := <-requests:
			if read.err != nil || !read.hasRequest {
				return read.err
			}

			if err := s.answerSuggestRequest(
				ctx,
				read.request,
				writer,
				diagnostics,
				&reply,
			); err != nil {
				return err
			}
		}
	}
}

func readSuggestRequests(
	reader *bufio.Reader,
	requests chan<- suggestReadResult,
	done <-chan struct{},
) {
	var payload []byte

	for {
		request, ok, err := readSuggestRequest(reader, &payload)
		select {
		case requests <- suggestReadResult{request: request, hasRequest: ok, err: err}:
		case <-done:
			return
		}

		if err != nil || !ok {
			return
		}
	}
}

func (s *suggestServer) signalStop(
	sigIntCh <-chan os.Signal,
	sigTermCh <-chan os.Signal,
) (bool, error) {
	select {
	case <-sigIntCh:
		s.closeDatabase()
		return true, exitError{code: exitInterrupted}
	case <-sigTermCh:
		s.closeDatabase()
		return true, nil
	default:
		return false, nil
	}
}

func (s *suggestServer) answerSuggestRequest(
	ctx context.Context,
	request suggestRequest,
	writer *bufio.Writer,
	diagnostics io.Writer,
	reply *[]byte,
) error {
	suggestion, err := s.suggest(ctx, request)
	if !keepDatabaseOpenBetweenRequests {
		s.closeDatabase()
	}

	if err != nil {
		// A failed lookup answers with no suggestion so the shell keeps its server.
		if _, writeErr := fmt.Fprintf(
			diagnostics,
			"zgod suggest --serve: %v\n",
			err,
		); writeErr != nil {
			return fmt.Errorf("writing diagnostics: %w", writeErr)
		}
	}

	*reply = append((*reply)[:0], "R "...)
	*reply = append(*reply, request.seq...)

	if suggestion != "" {
		*reply = append(*reply, ' ')
		*reply = append(*reply, suggestion...)
	}

	*reply = append(*reply, '\n')

	if _, err = writer.Write(*reply); err != nil {
		return fmt.Errorf("writing suggestion: %w", err)
	}

	if err = writer.Flush(); err != nil {
		return fmt.Errorf("writing suggestion: %w", err)
	}

	return nil
}

func readSuggestRequest(reader *bufio.Reader, payload *[]byte) (suggestRequest, bool, error) {
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) {
			return suggestRequest{}, false, nil
		}

		if errors.Is(err, bufio.ErrBufferFull) {
			return suggestRequest{}, false, fmt.Errorf(
				"%w: header longer than %d bytes",
				errMalformedSuggestRequest,
				reader.Size(),
			)
		}

		if err != nil {
			return suggestRequest{}, false, fmt.Errorf("reading suggest request: %w", err)
		}

		headerLine := string(line[:len(line)-1])
		switch headerLine {
		case "":
			continue
		case "Q":
			return suggestRequest{}, false, nil
		}

		// Without a valid header the payload length is unknown, so the stream cannot resync.
		header, err := parseSuggestRequestHeader(headerLine)
		if err != nil {
			return suggestRequest{}, false, err
		}

		totalBytes := header.cwdBytes + header.prefixBytes + header.sessionBytes + header.prevBytes

		*payload = slices.Grow((*payload)[:0], totalBytes)[:totalBytes]
		if _, err = io.ReadFull(reader, *payload); err != nil {
			// A client that disconnects partway through a request ends the session cleanly.
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return suggestRequest{}, false, nil
			}

			return suggestRequest{}, false, fmt.Errorf("reading suggest request: %w", err)
		}

		pos := 0
		cwd := string((*payload)[pos : pos+header.cwdBytes])
		pos += header.cwdBytes
		prefix := string((*payload)[pos : pos+header.prefixBytes])
		pos += header.prefixBytes
		sessionID := string((*payload)[pos : pos+header.sessionBytes])
		pos += header.sessionBytes
		prevCommand := string((*payload)[pos : pos+header.prevBytes])

		return suggestRequest{
			seq:         header.seq,
			cwd:         cwd,
			prefix:      prefix,
			sessionID:   sessionID,
			prevCommand: prevCommand,
			index:       header.index,
		}, true, nil
	}
}

type suggestRequestHeader struct {
	seq          string
	cwdBytes     int
	prefixBytes  int
	sessionBytes int
	prevBytes    int
	index        int
}

func parseSuggestRequestHeader(header string) (suggestRequestHeader, error) {
	fields := strings.Split(header, " ")
	if len(fields) != suggestRequestHeaderFields || fields[0] != "S" {
		return suggestRequestHeader{}, fmt.Errorf("%w: %q", errMalformedSuggestRequest, header)
	}

	if _, err := strconv.ParseUint(fields[1], 10, 64); err != nil {
		return suggestRequestHeader{}, fmt.Errorf(
			"%w: sequence %q",
			errMalformedSuggestRequest,
			fields[1],
		)
	}

	cwdBytes, cwdErr := parseBoundedInt(fields[2], maxCommandBytes)
	prefixBytes, prefixErr := parseBoundedInt(fields[3], maxCommandBytes)
	sessionBytes, sessionErr := parseBoundedInt(fields[4], maxCommandBytes)
	prevBytes, prevErr := parseBoundedInt(fields[5], maxCommandBytes)
	index, indexErr := parseBoundedInt(fields[6], maxServeSuggestionIndex)

	if cwdErr != nil || prefixErr != nil || sessionErr != nil || prevErr != nil || indexErr != nil {
		return suggestRequestHeader{}, fmt.Errorf(
			"%w: invalid lengths or index in %q",
			errMalformedSuggestRequest,
			header,
		)
	}

	return suggestRequestHeader{
		seq:          fields[1],
		cwdBytes:     cwdBytes,
		prefixBytes:  prefixBytes,
		sessionBytes: sessionBytes,
		prevBytes:    prevBytes,
		index:        index,
	}, nil
}

func parseBoundedInt(raw string, maxValue int) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 || value > maxValue {
		return 0, errMalformedSuggestRequest
	}

	return value, nil
}

func (s *suggestServer) suggest(ctx context.Context, req suggestRequest) (string, error) {
	opts := s.opts
	opts.CWD = req.cwd
	opts.Prefix = req.prefix
	opts.SessionID = req.sessionID
	opts.PrevCommand = req.prevCommand
	opts.RepoRoot = s.repoRoot(req.cwd)
	opts.Limit = req.index + 1

	results, err := s.query(ctx, opts)
	if err != nil && !errors.Is(err, errSuggestDatabaseMissing) {
		// The handle may outlive its file, so a failed lookup retries once on a fresh one.
		s.closeDatabase()
		results, err = s.query(ctx, opts)
	}

	if errors.Is(err, errSuggestDatabaseMissing) {
		return "", nil
	}

	if err != nil {
		s.closeDatabase()
		return "", err
	}

	if req.index >= len(results) {
		return "", nil
	}

	return results[req.index], nil
}

func (s *suggestServer) query(ctx context.Context, opts db.SuggestOptions) ([]string, error) {
	database, err := s.currentDatabase(ctx)
	if err != nil {
		return nil, err
	}

	results, err := db.NewHistoryStore(database).Suggest(ctx, opts)
	if err != nil {
		return nil, fmt.Errorf("suggesting history: %w", err)
	}

	return results, nil
}

func (s *suggestServer) currentDatabase(ctx context.Context) (*sql.DB, error) {
	info, err := os.Stat(s.dbPath)
	if errors.Is(err, os.ErrNotExist) {
		s.closeDatabase()
		return nil, fmt.Errorf("%w: %q", errSuggestDatabaseMissing, s.dbPath)
	}

	if err != nil {
		return nil, fmt.Errorf("stating database %q: %w", s.dbPath, err)
	}

	// A restore or atomic rename puts a different file at the path the open handle came from.
	if s.database != nil && os.SameFile(s.dbFile, info) {
		return s.database, nil
	}

	s.closeDatabase()

	database, err := openSuggestDatabase(ctx, s.dbPath)
	if err != nil {
		return nil, err
	}

	s.database = database
	s.dbFile = info

	return database, nil
}

func (s *suggestServer) closeDatabase() {
	if s.database != nil {
		_ = s.database.Close()
	}

	s.database = nil
	s.dbFile = nil
}

func (s *suggestServer) repoRoot(cwd string) string {
	if !s.useRepoRoot || cwd == "" {
		return ""
	}

	info, err := os.Stat(cwd)
	if err != nil {
		s.cachedRepoCWDInfo = nil
		return gitRoot(cwd)
	}

	// Creating .git in cwd changes its modification time, and removing the found root's .git
	// is checked directly, so typing in one directory repeats neither lookup walk.
	if s.cachedRepoCWDInfo != nil && cwd == s.cachedRepoCWD &&
		os.SameFile(info, s.cachedRepoCWDInfo) &&
		info.ModTime().Equal(s.cachedRepoCWDInfo.ModTime()) && s.cachedRepoRootExists() {
		return s.cachedRepoRoot
	}

	s.cachedRepoCWD = cwd
	s.cachedRepoCWDInfo = info
	s.cachedRepoRoot = gitRoot(cwd)

	return s.cachedRepoRoot
}

func (s *suggestServer) cachedRepoRootExists() bool {
	if s.cachedRepoRoot == "" {
		return false
	}

	_, err := os.Stat(filepath.Join(s.cachedRepoRoot, ".git"))

	return err == nil
}
