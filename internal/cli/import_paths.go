package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/zigai/zgod/internal/paths"
)

const (
	windowsDrivePrefixLength = 3
	minSedScriptLength       = 4
	shortOptionLength        = 2
	twoRuneOperatorLength    = 2
	optionValuePairLength    = 2
	sedScriptDelimiters      = "/|#:,@!%+~"
	backslashEscapeRunes     = `ntrsSdDwWbB0"'.()[]{}+*?|^$\;`
	decimalDigits            = "0123456789"
	redirectionRunes         = "<>&|"
)

const (
	pathRequirementUnspecified pathRequirement = iota
	pathRequirementParentMustExist
	pathRequirementMustExist
)

const (
	optionUnspecified optionKind = iota
	optionValue
	optionValuePair
	optionCode
	optionProgramFile
)

const (
	pendingNone pendingKind = iota
	pendingSkip
	pendingPath
	pendingOutput
	pendingDescriptorOutput
	pendingCode
)

var (
	errUnterminatedSingleQuote = errors.New("unterminated single quote")
	errUnterminatedDoubleQuote = errors.New("unterminated double quote")

	mediaTypePattern = regexp.MustCompile(
		`^(application|audio|font|image|message|model|multipart|text|video|\*)/[\w*][\w!#$&^.+*-]*$`,
	)
	portProtocolPattern  = regexp.MustCompile(`(?i)^\d+([:-]\d+)?/(tcp|udp|sctp)$`)
	domainSegmentPattern = regexp.MustCompile(
		`^[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}/`,
	)
	versionSuffixPattern = regexp.MustCompile(
		`[^@]@(latest|upgrade|patch|none|v\d[\w.+-]*|\d+(\.\d+)+[\w.+-]*)$`,
	)
	imageTagPattern     = regexp.MustCompile(`/\w[\w.@-]*:\w[\w.-]*$`)
	numericSlashPattern = regexp.MustCompile(`^\d[\d./:-]*$`)

	redirectionOperators = []string{"<<<", "<<-", "<<", "<>", "<&", "<", ">>", ">|", ">&", ">"}

	shellDevicePaths = []string{
		"/dev/null",
		"/dev/tty",
		"/dev/stdin",
		"/dev/stdout",
		"/dev/stderr",
	}
	shellDevicePathPrefixes = []string{"/dev/fd/", "/dev/tcp/", "/dev/udp/"}

	argumentSpecs = newArgumentSpecs()
)

type pathRequirement int

type optionKind int

type pendingKind int

type pathCandidate struct {
	value       string
	requirement pathRequirement
	expandEnv   bool
}

type pathCandidateKey struct {
	value     string
	expandEnv bool
}

type createdPath struct {
	candidate   pathCandidate
	withParents bool
}

type directoryChange struct {
	target     pathCandidate
	resolvable bool
}

type segmentPaths struct {
	candidates      []pathCandidate
	created         []createdPath
	directoryChange *directoryChange
}

type shellLocation struct {
	directory string
	known     bool
}

type commandPathChecker struct {
	matchesRequirement func(string, pathRequirement) (bool, error)
	created            map[string]bool
	locations          []shellLocation
}

type argumentSpec struct {
	options                   map[string]optionKind
	hasPositionalProgram      bool
	codeEndsArguments         bool
	usesSingleDashLongOptions bool
	hasInputOperands          bool
}

type pendingArgument struct {
	kind        pendingKind
	requirement pathRequirement
	remaining   int
}

type pathExtractor struct {
	tokens               []commandToken
	location             shellLocation
	commandName          string
	commandIndex         int
	spec                 *argumentSpec
	gitSubcommand        string
	gitOperands          []pathCandidate
	afterDoubleDash      bool
	programConsumed      bool
	argumentsEnded       bool
	createsParents       bool
	lastOperandIndex     int
	directoryTargetIndex int
	token                commandToken
	pending              pendingArgument
	seen                 map[pathCandidateKey]pathRequirement
	created              []createdPath
}

type redirection struct {
	operator string
	target   string
}

type commandToken struct {
	text                string
	isOperator          bool
	quoted              bool
	leadingQuoted       bool
	hasLiteralDollar    bool
	hasExpandableDollar bool
	dynamic             bool
}

type heredoc struct {
	delimiter string
	stripTabs bool
}

type commandTokenizer struct {
	runes                  []rune
	tokens                 []commandToken
	current                strings.Builder
	token                  commandToken
	shellSyntax            bool
	inSingleQuote          bool
	inDoubleQuote          bool
	inBacktick             bool
	inComment              bool
	escaped                bool
	hasToken               bool
	parenDepth             int
	heredocs               []heredoc
	expectHeredocDelimiter bool
	heredocStripTabs       bool
}

func commandReferencesExistingPaths(command string, workingDirectory string) (bool, error) {
	return commandReferencesExistingPathsWithMatcher(
		command,
		workingDirectory,
		commandPathMatchesRequirement,
	)
}

func commandReferencesExistingPathsWithMatcher(
	command string,
	workingDirectory string,
	matchesRequirement func(string, pathRequirement) (bool, error),
) (bool, error) {
	// Historical commands can be incomplete; retain the tokens parsed before a quoting error.
	tokens, _ := tokenizeShellCommand(command)
	checker := newCommandPathChecker(workingDirectory, matchesRequirement)
	segment := make([]commandToken, 0, len(tokens))

	for _, token := range tokens {
		if !token.isOperator {
			if token.text != "" {
				segment = append(segment, token)
			}

			continue
		}

		ok, err := checker.checkSegment(segment, token.text)
		if err != nil || !ok {
			return false, err
		}

		segment = segment[:0]

		checker.enterOperator(token.text)
	}

	return checker.checkSegment(segment, "")
}

func newCommandPathChecker(
	workingDirectory string,
	matchesRequirement func(string, pathRequirement) (bool, error),
) *commandPathChecker {
	return &commandPathChecker{
		matchesRequirement: matchesRequirement,
		created:            map[string]bool{},
		locations:          []shellLocation{{directory: workingDirectory, known: true}},
	}
}

func (c *commandPathChecker) checkSegment(segment []commandToken, terminator string) (bool, error) {
	if len(segment) == 0 {
		return true, nil
	}

	location := c.location()
	result := extractPathCandidates(segment, location)

	for _, candidate := range result.candidates {
		ok, err := c.checkCandidate(candidate, location)
		if err != nil || !ok {
			return false, err
		}
	}

	for _, created := range result.created {
		c.markCreated(created, location)
	}

	if result.directoryChange != nil && !isAsynchronousTerminator(terminator) {
		c.locations[len(c.locations)-1] = nextShellLocation(*result.directoryChange, location)
	}

	return true, nil
}

func (c *commandPathChecker) enterOperator(operator string) {
	switch operator {
	case "(":
		c.locations = append(c.locations, c.location())
	case ")":
		if len(c.locations) > 1 {
			c.locations = c.locations[:len(c.locations)-1]
		}
	}
}

func (c *commandPathChecker) location() shellLocation {
	return c.locations[len(c.locations)-1]
}

func (c *commandPathChecker) checkCandidate(
	candidate pathCandidate,
	location shellLocation,
) (bool, error) {
	if isShellDevicePath(candidate.value) {
		return true, nil
	}

	resolvedPath, resolved, err := resolveCandidatePath(candidate, location)
	if err != nil {
		return false, fmt.Errorf("resolving path candidate %q: %w", candidate.value, err)
	}

	if !resolved || c.createdSatisfies(resolvedPath, candidate.requirement) {
		return true, nil
	}

	exists, err := c.matchesRequirement(resolvedPath, candidate.requirement)
	if err != nil {
		return false, fmt.Errorf("checking path candidate %q: %w", candidate.value, err)
	}

	return exists, nil
}

func (c *commandPathChecker) createdSatisfies(path string, requirement pathRequirement) bool {
	switch requirement {
	case pathRequirementUnspecified:
		return false
	case pathRequirementParentMustExist:
		return c.created[path] || c.created[filepath.Dir(path)]
	case pathRequirementMustExist:
		return c.created[path]
	}

	return false
}

func (c *commandPathChecker) markCreated(created createdPath, location shellLocation) {
	resolvedPath, resolved, err := resolveCandidatePath(created.candidate, location)
	if err != nil || !resolved {
		return
	}

	c.created[resolvedPath] = true
	if !created.withParents {
		return
	}

	for child := resolvedPath; filepath.Dir(child) != child; child = filepath.Dir(child) {
		c.created[filepath.Dir(child)] = true
	}
}

func nextShellLocation(change directoryChange, current shellLocation) shellLocation {
	if !change.resolvable {
		return shellLocation{directory: "", known: false}
	}

	resolvedPath, resolved, err := resolveCandidatePath(change.target, current)
	if err != nil || !resolved {
		return shellLocation{directory: "", known: false}
	}

	return shellLocation{directory: resolvedPath, known: true}
}

func isAsynchronousTerminator(operator string) bool {
	return operator == "|" || operator == "|&" || operator == "&"
}

func extractPathCandidates(tokens []commandToken, location shellLocation) segmentPaths {
	commandName, commandIndex := primaryCommand(commandTokenTexts(tokens))
	extractor := newPathExtractor(tokens, location, commandName, commandIndex)

	for index, token := range tokens {
		extractor.consume(index, token)
	}

	return extractor.result()
}

func newPathExtractor(
	tokens []commandToken,
	location shellLocation,
	commandName string,
	commandIndex int,
) *pathExtractor {
	operands := commandOperandIndexes(tokens, commandIndex)
	lastOperandIndex := -1
	directoryTargetIndex := -1

	if len(operands) > 0 {
		lastOperandIndex = operands[len(operands)-1]

		if isDirectoryChangeCommand(commandName) {
			directoryTargetIndex = operands[0]
		}
	}

	return &pathExtractor{
		tokens:               tokens,
		location:             location,
		commandName:          commandName,
		commandIndex:         commandIndex,
		spec:                 argumentSpecFor(commandName),
		gitSubcommand:        "",
		gitOperands:          nil,
		afterDoubleDash:      false,
		programConsumed:      false,
		argumentsEnded:       ignoresPathArguments(commandName),
		createsParents:       commandName == "mkdir" && hasParentsOption(tokens, commandIndex),
		lastOperandIndex:     lastOperandIndex,
		directoryTargetIndex: directoryTargetIndex,
		token:                zeroCommandToken(),
		pending: pendingArgument{
			kind: pendingNone, requirement: pathRequirementUnspecified, remaining: 0,
		},
		seen:    map[pathCandidateKey]pathRequirement{},
		created: nil,
	}
}

func (e *pathExtractor) consume(index int, token commandToken) {
	text := strings.TrimSpace(token.text)
	if text == "" {
		return
	}

	e.token = token

	if e.consumePending(text) ||
		e.consumeRedirection() ||
		e.argumentsEnded ||
		e.consumeDoubleDash(index, text) ||
		e.consumeCommandToken(index, text) ||
		e.consumeOption(index, text) ||
		e.consumeGitOperand(text) ||
		e.shouldSkipOperand(index, text) ||
		e.consumeContextualPath(index, text) {
		return
	}

	if isPathLike(text) {
		e.add(text, pathRequirementMustExist)
	}
}

func (e *pathExtractor) result() segmentPaths {
	candidates := make([]pathCandidate, 0, len(e.seen))
	for key, requirement := range e.seen {
		candidates = append(candidates, pathCandidate{
			value:       key.value,
			requirement: requirement,
			expandEnv:   key.expandEnv,
		})
	}

	e.created = append(e.created, e.gitCreatedPaths()...)

	return segmentPaths{
		candidates:      candidates,
		created:         e.created,
		directoryChange: e.directoryChange(),
	}
}

func (e *pathExtractor) consumePending(text string) bool {
	if e.pending.remaining == 0 {
		return false
	}

	pending := e.pending

	e.pending.remaining--
	if e.pending.remaining == 0 {
		e.pending = pendingArgument{
			kind: pendingNone, requirement: pathRequirementUnspecified, remaining: 0,
		}
	}

	switch pending.kind {
	case pendingNone, pendingSkip:
	case pendingPath:
		e.add(text, pending.requirement)
	case pendingOutput:
		e.addOutput(text)
	case pendingDescriptorOutput:
		e.consumeDescriptorOutput(text)
	case pendingCode:
		e.endArgumentsAfterCode()
	}

	return true
}

func (e *pathExtractor) consumeRedirection() bool {
	redir, ok := parseRedirectionToken(e.token)
	if !ok {
		return false
	}

	target := redir.target

	switch redir.operator {
	case "<<<", "<<", "<<-", "<&":
		if target == "" {
			e.expect(pendingSkip, pathRequirementMustExist, 1)
		}
	case "<":
		if target == "" {
			e.expect(pendingPath, pathRequirementMustExist, 1)
		} else {
			e.add(target, pathRequirementMustExist)
		}
	case ">&":
		if target == "" {
			e.expect(pendingDescriptorOutput, pathRequirementParentMustExist, 1)
		} else {
			e.consumeDescriptorOutput(target)
		}
	default:
		if target == "" {
			e.expect(pendingOutput, pathRequirementParentMustExist, 1)
		} else {
			e.addOutput(target)
		}
	}

	return true
}

func (e *pathExtractor) consumeDescriptorOutput(target string) {
	if !isFileDescriptorTarget(target) {
		e.addOutput(target)
	}
}

func (e *pathExtractor) consumeDoubleDash(index int, text string) bool {
	if text != "--" || e.afterDoubleDash || index <= e.commandIndex {
		return false
	}

	e.afterDoubleDash = true

	return true
}

func (e *pathExtractor) consumeCommandToken(index int, text string) bool {
	if index == e.commandIndex {
		if isOptionToken(text) {
			return false
		}

		if isPathLike(text) {
			e.add(text, pathRequirementMustExist)
		}

		return true
	}

	if e.commandName == "git" && index > e.commandIndex && e.gitSubcommand == "" &&
		!e.afterDoubleDash {
		return e.consumeGitGlobalArgument(text)
	}

	return false
}

func (e *pathExtractor) consumeGitGlobalArgument(text string) bool {
	switch text {
	case "-c", "--config-env", "--namespace", "--super-prefix":
		e.expect(pendingSkip, pathRequirementMustExist, 1)

		return true
	case "-C", "--git-dir", "--work-tree":
		e.expect(pendingPath, pathRequirementMustExist, 1)

		return true
	}

	if isOptionToken(text) {
		return false
	}

	e.gitSubcommand = text

	return true
}

func (e *pathExtractor) consumeOption(index int, text string) bool {
	if e.afterDoubleDash || !isOptionToken(text) {
		return false
	}

	if index < e.commandIndex {
		return true
	}

	if e.spec != nil && e.consumeSpecOption(text) {
		return true
	}

	e.consumeFlagPath(text)

	return true
}

func (e *pathExtractor) consumeSpecOption(text string) bool {
	if strings.HasPrefix(text, "--") || e.spec.usesSingleDashLongOptions {
		name, value, hasValue := strings.Cut(text, "=")

		kind, ok := e.spec.options[name]
		if !ok {
			return false
		}

		e.applyOption(kind, value, hasValue)

		return true
	}

	for index := 1; index < len(text); index++ {
		kind, ok := e.spec.options["-"+text[index:index+1]]
		if !ok {
			continue
		}

		value := text[index+1:]
		e.applyOption(kind, value, value != "")

		return true
	}

	return false
}

func (e *pathExtractor) applyOption(kind optionKind, value string, hasValue bool) {
	switch kind {
	case optionUnspecified:
	case optionValue:
		if !hasValue {
			e.expect(pendingSkip, pathRequirementMustExist, 1)
		}
	case optionValuePair:
		remaining := optionValuePairLength
		if hasValue {
			remaining--
		}

		e.expect(pendingSkip, pathRequirementMustExist, remaining)
	case optionCode:
		e.programConsumed = true
		if hasValue {
			e.endArgumentsAfterCode()
		} else {
			e.expect(pendingCode, pathRequirementMustExist, 1)
		}
	case optionProgramFile:
		e.programConsumed = true
		if hasValue {
			e.add(value, pathRequirementMustExist)
		} else {
			e.expect(pendingPath, pathRequirementMustExist, 1)
		}
	}
}

func (e *pathExtractor) consumeFlagPath(text string) {
	if value, requirement, ok := e.flagAssignmentPath(text); ok {
		e.add(value, requirement)

		return
	}

	directory, ok := directoryFlagValue(e.commandName, text)
	if !ok {
		return
	}

	if directory != "" {
		e.add(directory, pathRequirementMustExist)

		return
	}

	e.expect(pendingPath, pathRequirementMustExist, 1)
}

func (e *pathExtractor) flagAssignmentPath(text string) (string, pathRequirement, bool) {
	name, value, found := strings.Cut(text, "=")

	value = strings.TrimSpace(value)
	if !found || value == "" {
		return "", pathRequirementUnspecified, false
	}

	if requirement, ok := pathRequirementForFlag(name); ok {
		return value, requirement, true
	}

	if e.skipsBareOperands() && !hasExplicitPathPrefix(value) {
		return "", pathRequirementUnspecified, false
	}

	if isPathLike(value) || e.bareTokenResolvesToExistingPath(value) {
		return value, pathRequirementMustExist, true
	}

	return "", pathRequirementUnspecified, false
}

func (e *pathExtractor) consumeGitOperand(text string) bool {
	if e.commandName != "git" || e.gitSubcommand == "" {
		return false
	}

	if !isGitCreatorSubcommand(e.gitSubcommand) {
		return shouldSkipGitRefToken(e.commandName, e.gitSubcommand, text, e.afterDoubleDash)
	}

	if candidate, ok := e.candidate(text, pathRequirementParentMustExist); ok {
		e.gitOperands = append(e.gitOperands, candidate)
	}

	if hasExplicitPathPrefix(text) {
		e.add(text, pathRequirementParentMustExist)
	}

	return true
}

func (e *pathExtractor) shouldSkipOperand(index int, text string) bool {
	if index <= e.commandIndex {
		return false
	}

	if e.spec != nil && e.spec.hasPositionalProgram && !e.programConsumed {
		e.programConsumed = true

		return true
	}

	if !skipsBareOperandCommand(e.commandName) {
		return false
	}

	if !hasExplicitPathPrefix(text) {
		return true
	}

	if hostPath, _, found := strings.Cut(text, ":"); found && !hasWindowsDrivePrefix(text) {
		e.add(hostPath, pathRequirementParentMustExist)

		return true
	}

	return false
}

func (e *pathExtractor) consumeContextualPath(index int, text string) bool {
	if text == "-" || index <= e.commandIndex {
		return false
	}

	if index == e.directoryTargetIndex {
		if !strings.HasPrefix(text, "+") {
			e.add(text, pathRequirementMustExist)
		}

		return true
	}

	if isCreatorCommand(e.commandName) {
		e.recordCreated(text, e.createsParents)

		if !e.createsParents {
			e.add(text, pathRequirementParentMustExist)
		}

		return true
	}

	requirement, ok := e.operandPathRequirement(index)
	if ok {
		e.add(text, requirement)
	}

	return ok
}

func (e *pathExtractor) operandPathRequirement(index int) (pathRequirement, bool) {
	switch {
	case isEditorCommand(e.commandName):
		return pathRequirementParentMustExist, true
	case e.spec != nil && e.spec.hasInputOperands && e.programConsumed:
		return pathRequirementMustExist, true
	case isBareFileReaderCommand(e.commandName):
		return pathRequirementMustExist, true
	case isCopyOrMoveCommand(e.commandName):
		return copyOrMovePathRequirement(index, e.lastOperandIndex), true
	default:
		return pathRequirementUnspecified, false
	}
}

func (e *pathExtractor) expect(kind pendingKind, requirement pathRequirement, remaining int) {
	e.pending = pendingArgument{kind: kind, requirement: requirement, remaining: remaining}
}

func (e *pathExtractor) endArgumentsAfterCode() {
	if e.spec != nil && e.spec.codeEndsArguments {
		e.argumentsEnded = true
	}
}

func (e *pathExtractor) skipsBareOperands() bool {
	return e.commandName == "git" || skipsBareOperandCommand(e.commandName)
}

func (e *pathExtractor) candidate(value string, requirement pathRequirement) (pathCandidate, bool) {
	return tokenPathCandidate(e.token, value, requirement)
}

func (e *pathExtractor) add(value string, requirement pathRequirement) {
	candidate, ok := e.candidate(value, requirement)
	if !ok {
		return
	}

	key := pathCandidateKey{value: candidate.value, expandEnv: candidate.expandEnv}
	if existing, exists := e.seen[key]; exists && existing >= requirement {
		return
	}

	e.seen[key] = requirement
}

func (e *pathExtractor) addOutput(value string) {
	e.add(value, pathRequirementParentMustExist)
	e.recordCreated(value, false)
}

func (e *pathExtractor) recordCreated(value string, withParents bool) {
	if candidate, ok := e.candidate(value, pathRequirementParentMustExist); ok {
		e.created = append(e.created, createdPath{candidate: candidate, withParents: withParents})
	}
}

func (e *pathExtractor) bareTokenResolvesToExistingPath(token string) bool {
	if token == "" ||
		token == "-" ||
		strings.HasPrefix(token, "-") ||
		strings.ContainsRune(token, '=') ||
		strings.ContainsRune(token, ':') ||
		strings.ContainsRune(token, ',') {
		return false
	}

	candidate, ok := e.candidate(token, pathRequirementMustExist)
	if !ok {
		return false
	}

	resolvedPath, resolved, err := resolveCandidatePath(candidate, e.location)
	if err != nil || !resolved {
		return false
	}

	exists, err := commandPathExists(resolvedPath)

	return err == nil && exists
}

func (e *pathExtractor) gitCreatedPaths() []createdPath {
	created := []createdPath{}

	switch e.gitSubcommand {
	case "clone":
		if target, ok := cloneTargetPath(e.gitOperands); ok {
			created = append(created, createdPath{candidate: target, withParents: false})
		}
	case "init", "worktree":
		for _, operand := range e.gitOperands {
			if e.gitSubcommand == "init" || hasExplicitPathPrefix(operand.value) {
				created = append(created, createdPath{candidate: operand, withParents: false})
			}
		}
	}

	return created
}

func (e *pathExtractor) directoryChange() *directoryChange {
	switch e.commandName {
	case "cd", "pushd":
	case "popd":
		return &directoryChange{target: zeroPathCandidate(), resolvable: false}
	default:
		return nil
	}

	if e.directoryTargetIndex < 0 {
		home := pathCandidate{value: "~", requirement: pathRequirementMustExist, expandEnv: false}

		return &directoryChange{target: home, resolvable: e.commandName == "cd"}
	}

	token := e.tokens[e.directoryTargetIndex]
	text := strings.TrimSpace(token.text)

	target, ok := tokenPathCandidate(token, text, pathRequirementMustExist)
	if !ok || text == "-" || strings.HasPrefix(text, "+") {
		return &directoryChange{target: zeroPathCandidate(), resolvable: false}
	}

	return &directoryChange{target: target, resolvable: true}
}

func tokenPathCandidate(
	token commandToken,
	value string,
	requirement pathRequirement,
) (pathCandidate, bool) {
	value = strings.TrimSpace(value)
	if value == "" || token.dynamic || hasBraceExpansion(value) ||
		(token.hasLiteralDollar && token.hasExpandableDollar) {
		return pathCandidate{}, false
	}

	return pathCandidate{
		value:       value,
		requirement: requirement,
		expandEnv:   !token.hasLiteralDollar,
	}, true
}

func cloneTargetPath(operands []pathCandidate) (pathCandidate, bool) {
	if len(operands) == 0 {
		return pathCandidate{}, false
	}

	last := operands[len(operands)-1]
	if len(operands) > 1 && !looksLikeRepositorySource(last.value) {
		return last, true
	}

	name := repositoryDirectoryName(last.value)
	if name == "" {
		return pathCandidate{}, false
	}

	return pathCandidate{
		value:       name,
		requirement: last.requirement,
		expandEnv:   last.expandEnv,
	}, true
}

func looksLikeRepositorySource(source string) bool {
	source = strings.TrimRight(source, `/\`)

	return strings.Contains(source, "://") ||
		looksLikeRemotePath(source) ||
		strings.HasSuffix(source, ".git")
}

func repositoryDirectoryName(source string) string {
	source = strings.TrimSuffix(strings.TrimRight(source, `/\`), ".git")
	name := source[strings.LastIndexAny(source, `/\:`)+1:]

	if name == "." || name == ".." {
		return ""
	}

	return name
}

func resolveCandidatePath(candidate pathCandidate, location shellLocation) (string, bool, error) {
	value := candidate.value

	if candidate.expandEnv {
		expanded, ok := expandCommandPathVariables(value)
		if !ok {
			return "", false, nil
		}

		value = expanded
	}

	if !location.known && !isAbsoluteCommandPath(value) {
		return "", false, nil
	}

	resolvedPath, err := resolveCommandPath(value, location.directory)
	if err != nil {
		return "", false, err
	}

	return resolvedPath, true, nil
}

func expandCommandPathVariables(value string) (string, bool) {
	resolved := true
	expanded := os.Expand(value, func(name string) string {
		variable, ok := os.LookupEnv(name)
		if !ok {
			resolved = false
		}

		return variable
	})

	return expanded, resolved
}

func isAbsoluteCommandPath(path string) bool {
	return strings.HasPrefix(path, "~") || isRootedCommandPath(path)
}

// Windows treats a leading separator as the root of the current drive, which
// [filepath.IsAbs] rejects because it lacks a volume name.
func isRootedCommandPath(path string) bool {
	return hasWindowsDrivePrefix(path) || filepath.IsAbs(path) ||
		(path != "" && os.IsPathSeparator(path[0]))
}

// Shells provide these names in redirections even where no such file exists on disk.
func isShellDevicePath(path string) bool {
	if slices.Contains(shellDevicePaths, path) {
		return true
	}

	return slices.ContainsFunc(shellDevicePathPrefixes, func(prefix string) bool {
		return strings.HasPrefix(path, prefix)
	})
}

func isPathLike(path string) bool {
	if path == "" || shouldIgnorePathLikeToken(path) {
		return false
	}

	if hasExplicitPathPrefix(path) {
		return true
	}

	if looksLikeNonPathArgument(path) {
		return false
	}

	return strings.ContainsRune(path, '/') || strings.ContainsRune(path, '\\')
}

func shouldIgnorePathLikeToken(path string) bool {
	return strings.Contains(path, "://") ||
		looksLikeRemotePath(path) ||
		looksLikeSedScript(path) ||
		looksLikeCompositeOptionValue(path) ||
		isGoPackagePattern(path) ||
		isEnvironmentAssignment(path)
}

func looksLikeNonPathArgument(path string) bool {
	return strings.ContainsFunc(path, unicode.IsSpace) ||
		strings.HasPrefix(path, "@") ||
		mediaTypePattern.MatchString(path) ||
		portProtocolPattern.MatchString(path) ||
		numericSlashPattern.MatchString(path) ||
		domainSegmentPattern.MatchString(path) ||
		versionSuffixPattern.MatchString(path) ||
		imageTagPattern.MatchString(path) ||
		isNetworkPrefix(path) ||
		hasBackslashEscape(path)
}

func hasExplicitPathPrefix(path string) bool {
	return strings.HasPrefix(path, "/") ||
		strings.HasPrefix(path, "./") ||
		strings.HasPrefix(path, `.\`) ||
		strings.HasPrefix(path, "../") ||
		strings.HasPrefix(path, `..\`) ||
		strings.HasPrefix(path, "~/") ||
		strings.HasPrefix(path, `~\`) ||
		path == "." ||
		path == ".." ||
		hasWindowsDrivePrefix(path)
}

func looksLikeRemotePath(path string) bool {
	if hasWindowsDrivePrefix(path) {
		return false
	}

	colonIndex := strings.IndexRune(path, ':')
	if colonIndex <= 0 || colonIndex >= len(path)-1 {
		return false
	}

	prefix := path[:colonIndex]
	if strings.ContainsRune(prefix, '/') || strings.ContainsRune(prefix, '\\') {
		return false
	}

	remainder := path[colonIndex+1:]

	return strings.ContainsRune(remainder, '/') || strings.ContainsRune(remainder, '\\')
}

func looksLikeSedScript(path string) bool {
	if len(path) < minSedScriptLength || (path[0] != 's' && path[0] != 'y') {
		return false
	}

	delimiter := path[1:2]

	return strings.Contains(sedScriptDelimiters, delimiter) && strings.Count(path, delimiter) >= 3
}

func looksLikeCompositeOptionValue(path string) bool {
	return strings.ContainsRune(path, ',') && strings.ContainsRune(path, '=')
}

func isGoPackagePattern(path string) bool {
	return path == "..." ||
		strings.HasSuffix(path, "/...") ||
		strings.HasSuffix(path, `\...`) ||
		strings.Contains(path, "/.../")
}

func isNetworkPrefix(path string) bool {
	_, _, err := net.ParseCIDR(path)

	return err == nil
}

func hasBackslashEscape(path string) bool {
	for index := 0; index+1 < len(path); index++ {
		if path[index] == '\\' && strings.IndexByte(backslashEscapeRunes, path[index+1]) >= 0 {
			return true
		}
	}

	return false
}

func hasBraceExpansion(path string) bool {
	for index := range len(path) {
		if path[index] != '{' || (index > 0 && path[index-1] == '$') {
			continue
		}

		closeIndex := strings.IndexByte(path[index:], '}')
		if closeIndex < 0 {
			return false
		}

		inner := path[index+1 : index+closeIndex]
		if strings.Contains(inner, ",") || strings.Contains(inner, "..") {
			return true
		}
	}

	return false
}

func commandOperandIndexes(tokens []commandToken, commandIndex int) []int {
	operands := []int{}
	afterDoubleDash := false

	for index := commandIndex + 1; index < len(tokens); index++ {
		text := strings.TrimSpace(tokens[index].text)

		switch {
		case text == "":
		case afterDoubleDash:
			operands = append(operands, index)
		case text == "--":
			afterDoubleDash = true
		case isOptionToken(text):
		default:
			if redir, ok := parseRedirectionToken(tokens[index]); ok {
				if redir.target == "" {
					index++
				}

				continue
			}

			operands = append(operands, index)
		}
	}

	return operands
}

func hasParentsOption(tokens []commandToken, commandIndex int) bool {
	for _, token := range tokens[commandIndex+1:] {
		text := strings.TrimSpace(token.text)

		switch {
		case text == "--":
			return false
		case text == "--parents":
			return true
		case isOptionToken(text) && !strings.HasPrefix(text, "--") &&
			strings.ContainsRune(text[1:], 'p'):
			return true
		}
	}

	return false
}

func isOptionToken(text string) bool {
	return len(text) > 1 && text[0] == '-'
}

func isFileDescriptorTarget(target string) bool {
	return target == "-" || (target != "" && strings.Trim(target, decimalDigits) == "")
}

func parseRedirectionToken(token commandToken) (redirection, bool) {
	if token.isOperator || token.leadingQuoted {
		return redirection{}, false
	}

	return parseRedirection(strings.TrimSpace(token.text))
}

func parseRedirection(text string) (redirection, bool) {
	if after, ok := strings.CutPrefix(text, "&>"); ok {
		if target, hasAppend := strings.CutPrefix(after, ">"); hasAppend {
			return redirection{operator: "&>>", target: strings.TrimSpace(target)}, true
		}

		return redirection{operator: "&>", target: strings.TrimSpace(after)}, true
	}

	rest := strings.TrimLeft(text, decimalDigits)
	for _, operator := range redirectionOperators {
		if target, ok := strings.CutPrefix(rest, operator); ok {
			return redirection{operator: operator, target: strings.TrimSpace(target)}, true
		}
	}

	return redirection{}, false
}

func primaryCommand(tokens []string) (string, int) {
	for index := 0; index < len(tokens); index++ {
		token := strings.TrimSpace(tokens[index])
		if token == "" || isEnvironmentAssignment(token) || isShellPrefixWord(token) {
			continue
		}

		if redir, ok := parseRedirection(token); ok {
			if redir.target == "" {
				index++
			}

			continue
		}

		switch token {
		case "sudo":
			index = skipWrapperOptions(tokens, index+1, sudoOptionTakesValue)
			continue
		case "env":
			index = skipEnvPrelude(tokens, index+1)
			continue
		case "time":
			index = skipWrapperOptions(tokens, index+1, timeOptionTakesValue)
			continue
		}

		return filepath.Base(token), index
	}

	return "", -1
}

func isShellPrefixWord(token string) bool {
	switch token {
	case "command", "builtin", "nohup", "exec",
		"!", "{", "}", "if", "then", "else", "elif", "do", "while", "until":
		return true
	default:
		return false
	}
}

func skipWrapperOptions(tokens []string, index int, optionTakesValue func(string) bool) int {
	for index < len(tokens) {
		token := strings.TrimSpace(tokens[index])
		if token == "" {
			index++
			continue
		}

		if token == "--" {
			return index
		}

		if !strings.HasPrefix(token, "-") || token == "-" {
			break
		}

		if optionTakesValue(token) && !strings.Contains(token, "=") {
			index++
		}

		index++
	}

	return index - 1
}

func skipEnvPrelude(tokens []string, index int) int {
	index = skipWrapperOptions(tokens, index, envOptionTakesValue) + 1
	for index < len(tokens) {
		token := strings.TrimSpace(tokens[index])
		if token == "" || isEnvironmentAssignment(token) {
			index++
			continue
		}

		break
	}

	return index - 1
}

func sudoOptionTakesValue(option string) bool {
	if strings.HasPrefix(option, "--") {
		return sudoLongOptionTakesValue(option)
	}

	if len(option) == shortOptionLength {
		return strings.ContainsAny(option[1:], "CDghpRrtTUu")
	}

	return false
}

func sudoLongOptionTakesValue(option string) bool {
	switch option {
	case "--close-from", "--chdir", "--group", "--host", "--prompt", "--role", "--type", "--user":
		return true
	default:
		return false
	}
}

func envOptionTakesValue(option string) bool {
	switch option {
	case "-0", "-i", "--ignore-environment", "--null":
		return false
	case "-C", "-S", "-u", "--chdir", "--split-string", "--unset":
		return true
	default:
		return len(option) == 2 && strings.ContainsAny(option[1:], "CSu")
	}
}

func timeOptionTakesValue(option string) bool {
	switch option {
	case "-p":
		return false
	case "-f", "-o", "--format", "--output":
		return true
	default:
		return len(option) == 2 && strings.ContainsAny(option[1:], "fo")
	}
}

func isEnvironmentAssignment(token string) bool {
	if token == "" || strings.HasPrefix(token, "=") {
		return false
	}

	name, _, found := strings.Cut(token, "=")
	if !found || name == "" {
		return false
	}

	for index, char := range name {
		if index == 0 {
			if !unicode.IsLetter(char) && char != '_' {
				return false
			}

			continue
		}

		if !unicode.IsLetter(char) && !unicode.IsDigit(char) && char != '_' {
			return false
		}
	}

	return true
}

func directoryFlagValue(commandName string, token string) (string, bool) {
	if token == "--directory" {
		return "", true
	}

	if after, ok := strings.CutPrefix(token, "--directory="); ok {
		return strings.TrimSpace(after), true
	}

	if !usesShortDirectoryFlag(commandName) {
		return "", false
	}

	if after, ok := strings.CutPrefix(token, "-C"); ok {
		return after, true
	}

	return "", false
}

func usesShortDirectoryFlag(commandName string) bool {
	switch commandName {
	case "make", "gmake", "bmake", "ninja", "tar", "bsdtar", "gtar", "pnpm":
		return true
	default:
		return false
	}
}

func pathRequirementForFlag(name string) (pathRequirement, bool) {
	switch name {
	case "--dir", "--directory", "--file", "--input", "--path":
		return pathRequirementMustExist, true
	case "--output", "--out":
		return pathRequirementParentMustExist, true
	default:
		return pathRequirementUnspecified, false
	}
}

func shouldSkipGitRefToken(
	commandName string,
	gitSubcommand string,
	token string,
	afterDoubleDash bool,
) bool {
	if commandName != "git" || afterDoubleDash {
		return false
	}

	return isGitRefSubcommand(gitSubcommand) && !hasExplicitPathPrefix(token)
}

func isGitRefSubcommand(subcommand string) bool {
	switch subcommand {
	case "checkout", "switch", "push", "pull", "fetch", "merge", "rebase", "reset", "diff",
		"log", "branch", "cherry-pick", "show", "rev-parse", "tag", "revert", "rev-list",
		"merge-base", "shortlog", "describe", "remote", "ls-remote", "format-patch",
		"range-diff", "bisect", "reflog", "whatchanged", "ls-tree", "cat-file", "name-rev",
		"for-each-ref", "update-ref", "symbolic-ref", "difftool":
		return true
	default:
		return false
	}
}

func isGitCreatorSubcommand(subcommand string) bool {
	return subcommand == "clone" || subcommand == "init" || subcommand == "worktree"
}

func skipsBareOperandCommand(commandName string) bool {
	switch commandName {
	case "docker", "podman", "nerdctl", "kubectl", "helm", "gh", "glab", "go",
		"npm", "npx", "pnpm", "yarn", "bun", "bunx", "pip", "pip3", "pipx", "uv", "uvx",
		"cargo", "brew":
		return true
	default:
		return false
	}
}

func ignoresPathArguments(commandName string) bool {
	return commandName == "[" || commandName == "[[" || commandName == "test"
}

func copyOrMovePathRequirement(index int, lastOperandIndex int) pathRequirement {
	if index == lastOperandIndex {
		return pathRequirementParentMustExist
	}

	return pathRequirementMustExist
}

func isDirectoryChangeCommand(commandName string) bool {
	return commandName == "cd" || commandName == "pushd"
}

func isBareFileReaderCommand(commandName string) bool {
	switch commandName {
	case "cat":
		return true
	default:
		return false
	}
}

func isEditorCommand(commandName string) bool {
	switch commandName {
	case "code", "emacs", "nano", "nvim", "vi", "vim":
		return true
	default:
		return false
	}
}

func isCreatorCommand(commandName string) bool {
	switch commandName {
	case "mkdir", "tee", "touch":
		return true
	default:
		return false
	}
}

func isCopyOrMoveCommand(commandName string) bool {
	return commandName == "cp" || commandName == "mv"
}

func argumentSpecFor(commandName string) *argumentSpec {
	if spec, ok := argumentSpecs[commandName]; ok {
		return spec
	}

	for _, interpreter := range []string{"python", "pypy"} {
		if version, ok := strings.CutPrefix(commandName, interpreter); ok &&
			strings.Trim(version, decimalDigits+".") == "" {
			return argumentSpecs["python"]
		}
	}

	return nil
}

func newArgumentSpecs() map[string]*argumentSpec {
	specs := map[string]*argumentSpec{}
	register := func(spec *argumentSpec, names ...string) {
		for _, name := range names {
			specs[name] = spec
		}
	}

	register(patternSearchArgumentSpec(), "grep", "egrep", "fgrep", "zgrep")
	register(ripgrepArgumentSpec(), "rg")
	register(&argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionCode:        {"-e", "--source"},
			optionProgramFile: {"-f", "--file"},
			optionValue: {
				"-F", "--field-separator", "-v", "--assign", "-i", "--include", "-l", "--load",
			},
		}),
		hasPositionalProgram:      true,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: false,
		hasInputOperands:          false,
	}, "awk", "gawk", "mawk", "nawk")
	register(&argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionCode:        {"-e", "--expression"},
			optionProgramFile: {"-f", "--file"},
			optionValue:       {"-l", "--line-length"},
		}),
		hasPositionalProgram:      true,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: false,
		hasInputOperands:          true,
	}, "sed", "gsed")
	register(&argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionProgramFile: {"-f", "--from-file"},
			optionValue:       {"--indent", "-L"},
			optionValuePair:   {"--arg", "--argjson", "--slurpfile", "--rawfile"},
		}),
		hasPositionalProgram:      true,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: false,
		hasInputOperands:          false,
	}, "jq", "gojq")
	register(findArgumentSpec(), "find", "gfind")
	register(gitArgumentSpec(), "git")
	registerInterpreterArgumentSpecs(register)

	return specs
}

func registerInterpreterArgumentSpecs(register func(*argumentSpec, ...string)) {
	interpreter := func(code []string, values []string, singleDashLong bool) *argumentSpec {
		return &argumentSpec{
			options: optionKinds(map[optionKind][]string{
				optionCode:  code,
				optionValue: values,
			}),
			hasPositionalProgram:      false,
			codeEndsArguments:         true,
			usesSingleDashLongOptions: singleDashLong,
			hasInputOperands:          false,
		}
	}

	register(interpreter([]string{"-c"}, []string{"-m", "-W", "-X"}, false), "python")
	register(interpreter(
		[]string{"-e", "--eval", "-p", "--print"},
		[]string{"-r", "--require", "--import", "--loader", "--input-type", "-C", "--conditions"},
		false,
	), "node", "nodejs")
	register(interpreter([]string{"-e"}, []string{"-r", "-I", "-C"}, false), "ruby")
	register(interpreter([]string{"-e", "-E"}, []string{"-I", "-M", "-m"}, false), "perl")
	register(interpreter([]string{"-r"}, []string{"-c", "-d"}, false), "php")
	register(
		interpreter([]string{"-c", "--command"}, []string{"-o", "-O"}, false),
		"sh", "bash", "zsh", "dash", "ksh", "mksh", "fish",
	)
	register(
		interpreter(
			[]string{"-c", "-C", "-command", "-Command"},
			[]string{"-ExecutionPolicy"},
			true,
		),
		"pwsh",
		"powershell",
	)
}

func patternSearchArgumentSpec() *argumentSpec {
	return &argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionCode:        {"-e", "--regexp"},
			optionProgramFile: {"-f", "--file"},
			optionValue: {
				"-m", "--max-count", "-A", "--after-context", "-B", "--before-context",
				"-C", "--context", "-d", "--directories", "-D", "--devices", "--label",
				"--include", "--exclude", "--exclude-dir", "--exclude-from", "--binary-files",
				"--group-separator",
			},
		}),
		hasPositionalProgram:      true,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: false,
		hasInputOperands:          false,
	}
}

func ripgrepArgumentSpec() *argumentSpec {
	return &argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionCode:        {"-e", "--regexp"},
			optionProgramFile: {"-f", "--file"},
			optionValue: {
				"-g", "--glob", "--iglob", "-t", "--type", "-T", "--type-not", "--type-add",
				"--type-clear", "-m", "--max-count", "-A", "--after-context", "-B",
				"--before-context", "-C", "--context", "-j", "--threads", "-M", "--max-columns",
				"-E", "--encoding", "-r", "--replace", "-d", "--max-depth", "--max-filesize",
				"--sort", "--sortr", "--pre", "--pre-glob", "--path-separator", "--colors",
				"--engine", "--context-separator", "--ignore-file", "--dfa-size-limit",
				"--regex-size-limit",
			},
		}),
		hasPositionalProgram:      true,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: false,
		hasInputOperands:          false,
	}
}

func findArgumentSpec() *argumentSpec {
	return &argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionValue: {
				"-name", "-iname", "-path", "-ipath", "-wholename", "-iwholename", "-regex",
				"-iregex", "-lname", "-ilname", "-regextype", "-type", "-xtype", "-maxdepth",
				"-mindepth", "-perm", "-size", "-user", "-group", "-uid", "-gid", "-mtime",
				"-mmin", "-atime", "-amin", "-ctime", "-cmin", "-newer", "-printf", "-fstype",
				"-links", "-inum",
			},
		}),
		hasPositionalProgram:      false,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: true,
		hasInputOperands:          false,
	}
}

func gitArgumentSpec() *argumentSpec {
	return &argumentSpec{
		options: optionKinds(map[optionKind][]string{
			optionValue: {
				"-m", "--message", "-b", "-B", "--branch", "--depth", "--origin", "-j", "--jobs",
				"--filter", "--reference", "--template", "--separate-git-dir", "--config",
				"--shallow-since", "--shallow-exclude", "--author", "--grep",
			},
		}),
		hasPositionalProgram:      false,
		codeEndsArguments:         false,
		usesSingleDashLongOptions: false,
		hasInputOperands:          false,
	}
}

func optionKinds(groups map[optionKind][]string) map[string]optionKind {
	kinds := map[string]optionKind{}

	for kind, names := range groups {
		for _, name := range names {
			kinds[name] = kind
		}
	}

	return kinds
}

func hasWindowsDrivePrefix(path string) bool {
	if len(path) < windowsDrivePrefixLength {
		return false
	}

	letter := path[0]
	if (letter < 'a' || letter > 'z') && (letter < 'A' || letter > 'Z') {
		return false
	}

	if path[1] != ':' {
		return false
	}

	return path[2] == '\\' || path[2] == '/'
}

func resolveCommandPath(rawPath string, workingDirectory string) (string, error) {
	expandedPath, err := paths.ExpandTilde(rawPath)
	if err != nil {
		return "", fmt.Errorf("expanding home directory in path %q: %w", rawPath, err)
	}

	if hasWindowsDrivePrefix(expandedPath) || filepath.IsAbs(expandedPath) {
		return filepath.Clean(expandedPath), nil
	}

	if isRootedCommandPath(expandedPath) {
		return filepath.Clean(filepath.VolumeName(workingDirectory) + expandedPath), nil
	}

	if workingDirectory == "" {
		workingDirectory = "."
	}

	return filepath.Clean(filepath.Join(workingDirectory, expandedPath)), nil
}

func commandPathMatchesRequirement(path string, requirement pathRequirement) (bool, error) {
	if requirement == pathRequirementParentMustExist {
		parent := filepath.Dir(path)

		return commandPathExists(parent)
	}

	return commandPathExists(path)
}

func commandPathExists(path string) (bool, error) {
	if hasGlobMeta(path) {
		matches, err := filepath.Glob(path)
		if err != nil {
			return false, fmt.Errorf("expanding glob path %q: %w", path, err)
		}

		return len(matches) > 0, nil
	}

	if hasForbiddenNameCharacter(path) {
		return false, nil
	}

	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}

	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}

	return false, fmt.Errorf("stating path %q: %w", path, err)
}

func hasGlobMeta(path string) bool {
	return strings.ContainsAny(path, "*?[")
}

func splitCommandTokens(command string) ([]string, error) {
	tokens, err := tokenizeCommand(command, false)

	return commandTokenTexts(tokens), err
}

func tokenizeShellCommand(command string) ([]commandToken, error) {
	return tokenizeCommand(command, true)
}

func tokenizeCommand(command string, shellSyntax bool) ([]commandToken, error) {
	runes := []rune(command)
	tokenizer := newCommandTokenizer(runes, shellSyntax)
	tokenizer.tokens = make([]commandToken, 0, len(runes))

	for index := 0; index < len(runes); {
		index += tokenizer.consumeRune(index)
	}

	if tokenizer.escaped {
		tokenizer.write('\\')
	}

	tokenizer.appendToken()

	if tokenizer.inSingleQuote {
		return tokenizer.tokens, errUnterminatedSingleQuote
	}

	if tokenizer.inDoubleQuote {
		return tokenizer.tokens, errUnterminatedDoubleQuote
	}

	return tokenizer.tokens, nil
}

func newCommandTokenizer(runes []rune, shellSyntax bool) commandTokenizer {
	return commandTokenizer{
		runes:                  runes,
		tokens:                 nil,
		current:                strings.Builder{},
		token:                  zeroCommandToken(),
		shellSyntax:            shellSyntax,
		inSingleQuote:          false,
		inDoubleQuote:          false,
		inBacktick:             false,
		inComment:              false,
		escaped:                false,
		hasToken:               false,
		parenDepth:             0,
		heredocs:               nil,
		expectHeredocDelimiter: false,
		heredocStripTabs:       false,
	}
}

func commandTokenTexts(tokens []commandToken) []string {
	texts := make([]string, len(tokens))
	for index, token := range tokens {
		texts[index] = token.text
	}

	return texts
}

func (t *commandTokenizer) consumeRune(index int) int {
	char := t.runes[index]

	switch {
	case t.inComment:
		if char == '\n' {
			t.inComment = false

			return t.consumeUnquotedRune(index)
		}
	case t.escaped:
		t.consumeEscapedRune(char)
	case t.inSingleQuote:
		t.consumeSingleQuotedRune(char)
	case t.inBacktick:
		return t.consumeBacktickRune(index)
	case t.inDoubleQuote:
		return t.consumeDoubleQuotedRune(index)
	default:
		return t.consumeUnquotedRune(index)
	}

	return 1
}

func (t *commandTokenizer) consumeEscapedRune(char rune) {
	t.escaped = false

	if t.shellSyntax && char == '\n' {
		return
	}

	if char == '$' {
		t.token.hasLiteralDollar = true
	}

	if t.keepEscapeBackslash(char) {
		t.current.WriteRune('\\')
	}

	t.write(char)
}

func (t *commandTokenizer) keepEscapeBackslash(char rune) bool {
	if t.inDoubleQuote {
		return char != '\\' && char != '"' && char != '$' && char != '`'
	}

	return !unicode.IsSpace(char) && char != '\\' && char != '\'' && char != '"'
}

func (t *commandTokenizer) consumeSingleQuotedRune(char rune) {
	if char == '\'' {
		t.inSingleQuote = false

		return
	}

	if char == '$' {
		t.token.hasLiteralDollar = true
	}

	t.write(char)
}

func (t *commandTokenizer) consumeBacktickRune(index int) int {
	char := t.runes[index]
	t.write(char)

	if char == '\\' && index+1 < len(t.runes) {
		t.write(t.runes[index+1])

		return twoRuneOperatorLength
	}

	t.inBacktick = char != '`'

	return 1
}

func (t *commandTokenizer) consumeDoubleQuotedRune(index int) int {
	char := t.runes[index]

	switch char {
	case '\\':
		t.escaped = true
	case '"':
		t.inDoubleQuote = false
	default:
		t.markDollar(index)
		t.write(char)

		if !t.shellSyntax {
			return 1
		}

		// Quotes inside a substitution do not pair with the enclosing quote.
		if char == '$' && t.peek(index) == '(' {
			t.write('(')

			return twoRuneOperatorLength + t.consumeSubstitution(index+twoRuneOperatorLength)
		}

		t.inBacktick = char == '`'
	}

	return 1
}

// consumeSubstitution copies an open substitution through its closing parenthesis. A nested
// tokenizer finds that parenthesis so quotes, comments, and heredocs cannot misplace it.
func (t *commandTokenizer) consumeSubstitution(start int) int {
	body := newCommandTokenizer(t.runes, true)

	end := start
	for end < len(t.runes) && body.parenDepth >= 0 {
		end += body.consumeRune(end)
	}

	t.current.WriteString(string(t.runes[start:end]))
	t.token.dynamic = true

	return end - start
}

func (t *commandTokenizer) consumeUnquotedRune(index int) int {
	if t.shellSyntax {
		if consumed := t.consumeShellSyntaxRune(index); consumed > 0 {
			return consumed
		}
	}

	char := t.runes[index]
	if unicode.IsSpace(char) {
		t.appendToken()

		return 1
	}

	switch char {
	case '\\':
		t.hasToken = true
		t.escaped = true
	case '\'':
		t.startQuote()
		t.inSingleQuote = true
	case '"':
		t.startQuote()
		t.inDoubleQuote = true
	default:
		t.markDollar(index)
		t.write(char)
	}

	return 1
}

func (t *commandTokenizer) consumeShellSyntaxRune(index int) int {
	char := t.runes[index]

	switch char {
	case '#':
		if !t.hasToken {
			t.inComment = true

			return 1
		}
	case '\n':
		t.emitOperator("\n")

		return 1 + t.skipHeredocBodies(index+1)
	case ';':
		return t.emitOperatorRun(index, ";", map[rune]string{';': ";;"})
	case '|':
		if t.extendsRedirection(">") {
			return 0
		}

		return t.emitOperatorRun(index, "|", map[rune]string{'|': "||", '&': "|&"})
	case '&':
		return t.consumeAmpersand(index)
	case '<', '>':
		if !t.extendsRedirection("") {
			t.appendToken()
		}
	case '(', ')', '`', '$':
		return t.consumeGroupingRune(index)
	}

	return 0
}

func (t *commandTokenizer) consumeAmpersand(index int) int {
	if t.extendsRedirection(">") || t.extendsRedirection("<") {
		return 0
	}

	if t.peek(index) == '>' {
		t.appendToken()
		t.write('&')

		return 1
	}

	return t.emitOperatorRun(index, "&", map[rune]string{'&': "&&"})
}

func (t *commandTokenizer) consumeGroupingRune(index int) int {
	char := t.runes[index]

	switch {
	case char == '`':
		t.write(char)
		t.inBacktick = true
		t.token.dynamic = true

		return 1
	case char == '$' && t.peek(index) == '(':
		t.write('$')
		t.write('(')

		return twoRuneOperatorLength + t.consumeSubstitution(index+twoRuneOperatorLength)
	case char == '(' && t.hasToken && !t.token.quoted &&
		(t.current.String() == "<" || t.current.String() == ">"):
		t.write(char)

		return 1 + t.consumeSubstitution(index+1)
	case char == '(':
		t.parenDepth++
		t.emitOperator("(")

		return 1
	case char == ')':
		t.parenDepth--
		t.emitOperator(")")

		return 1
	default:
		return 0
	}
}

func (t *commandTokenizer) emitOperatorRun(index int, single string, doubles map[rune]string) int {
	if double, ok := doubles[t.peek(index)]; ok {
		t.emitOperator(double)

		return twoRuneOperatorLength
	}

	t.emitOperator(single)

	return 1
}

func (t *commandTokenizer) extendsRedirection(suffix string) bool {
	if t.token.quoted || t.token.dynamic {
		return false
	}

	text := t.current.String()
	if !strings.HasSuffix(text, suffix) {
		return false
	}

	return strings.Trim(strings.TrimLeft(text, decimalDigits), redirectionRunes) == ""
}

func (t *commandTokenizer) markDollar(index int) {
	char := t.runes[index]
	if char == '`' || (char == '$' && t.peek(index) == '(') {
		t.token.dynamic = true
	} else if char == '$' {
		t.token.hasExpandableDollar = true
	}
}

func (t *commandTokenizer) peek(index int) rune {
	if index+1 < len(t.runes) {
		return t.runes[index+1]
	}

	return 0
}

func (t *commandTokenizer) startQuote() {
	if !t.hasToken {
		t.token.leadingQuoted = true
	}

	t.token.quoted = true
	t.hasToken = true
}

func (t *commandTokenizer) write(char rune) {
	t.current.WriteRune(char)
	t.hasToken = true
}

func (t *commandTokenizer) emitOperator(operator string) {
	t.appendToken()
	t.tokens = append(t.tokens, commandToken{
		text:                operator,
		isOperator:          true,
		quoted:              false,
		leadingQuoted:       false,
		hasLiteralDollar:    false,
		hasExpandableDollar: false,
		dynamic:             false,
	})
}

func (t *commandTokenizer) appendToken() {
	if !t.hasToken {
		return
	}

	token := t.token
	token.text = t.current.String()
	t.tokens = append(t.tokens, token)
	t.current.Reset()
	t.token = zeroCommandToken()
	t.hasToken = false

	if t.shellSyntax {
		t.trackHeredoc(token)
	}
}

func (t *commandTokenizer) trackHeredoc(token commandToken) {
	if t.expectHeredocDelimiter {
		t.expectHeredocDelimiter = false
		t.heredocs = append(
			t.heredocs,
			heredoc{delimiter: token.text, stripTabs: t.heredocStripTabs},
		)

		return
	}

	if token.leadingQuoted {
		return
	}

	rest, ok := strings.CutPrefix(strings.TrimLeft(token.text, decimalDigits), "<<")
	if !ok || strings.HasPrefix(rest, "<") {
		return
	}

	rest, stripTabs := strings.CutPrefix(rest, "-")
	if rest == "" {
		t.expectHeredocDelimiter = true
		t.heredocStripTabs = stripTabs

		return
	}

	t.heredocs = append(t.heredocs, heredoc{delimiter: rest, stripTabs: stripTabs})
}

func (t *commandTokenizer) skipHeredocBodies(start int) int {
	index := start

	for _, document := range t.heredocs {
		for index < len(t.runes) {
			end := index
			for end < len(t.runes) && t.runes[end] != '\n' {
				end++
			}

			line := string(t.runes[index:end])
			if document.stripTabs {
				line = strings.TrimLeft(line, "\t")
			}

			index = min(end+1, len(t.runes))

			if line == document.delimiter {
				break
			}
		}
	}

	t.heredocs = nil

	return index - start
}

func zeroCommandToken() commandToken {
	return commandToken{
		text:                "",
		isOperator:          false,
		quoted:              false,
		leadingQuoted:       false,
		hasLiteralDollar:    false,
		hasExpandableDollar: false,
		dynamic:             false,
	}
}

func zeroPathCandidate() pathCandidate {
	return pathCandidate{
		value:       "",
		requirement: pathRequirementUnspecified,
		expandEnv:   false,
	}
}
