package db

import (
	"cmp"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	exitCodeSIGINT  = 130
	exitCodeSIGTERM = 143

	realEpochThresholdMS = int64(1_000_000_000_000)

	msPerHour = float64(time.Hour / time.Millisecond)
	msPerDay  = 24 * msPerHour

	halfLifeShortMS   = 12 * msPerHour
	halfLifeMediumMS  = 14 * msPerDay
	halfLifeLongMS    = 90 * msPerDay
	halfLifeSessionMS = 2 * msPerHour
	halfLifeTransMS   = 30 * msPerDay

	freshnessWeightShort  = 0.45
	freshnessWeightMedium = 0.40
	freshnessWeightLong   = 0.15

	scopeWeightCWD         = 4.0
	scopeWeightSession     = 3.0
	scopeWeightRepo        = 2.2
	scopeWeightGlobal      = 1.0
	scopeWeightTransDir    = 2.5
	scopeWeightTransGlobal = 1.2

	transDecayFloor = 0.30
	transDecaySpan  = 0.70

	oneOffGraceAgeMS      = int64(time.Hour / time.Millisecond)
	oneOffStaleAgeMS      = int64(24 * time.Hour / time.Millisecond)
	oneOffWarmMultiplier  = 0.40
	oneOffStaleMultiplier = 0.25
	ephemeralMultiplier   = 0.50
	signalOnlyMultiplier  = 0.85

	cdCommandPrefixSpace = "cd "
	cdCommandPrefixTab   = "cd\t"
)

//exhaustruct:optional
type suggestCandidate struct {
	command string

	globalRuns      int
	globalSuccesses int
	globalLastTS    int64
	globalLastOKTS  int64
	globalLastExit  int

	cwdRuns      int
	cwdSuccesses int
	cwdLastTS    int64
	cwdLastOKTS  int64

	repoRuns      int
	repoSuccesses int
	repoLastTS    int64
	repoLastOKTS  int64

	sessionRuns   int
	sessionLastTS int64

	transDirCount     int
	transDirLastTS    int64
	transGlobalCount  int
	transGlobalLastTS int64
}

type rankedSuggestion struct {
	command string
	score   float64
	lastTS  int64
}

func rankSuggestCandidates(
	candidates map[string]*suggestCandidate,
	opts SuggestOptions,
	excludeGlobal []*regexp.Regexp,
) []string {
	if len(candidates) == 0 || opts.Limit <= 0 {
		return nil
	}

	refMS := referenceTimestampMS(candidates, opts.NowMS)
	cwdExists := directoryExistsOnDisk(opts.CWD)
	homeDir, _ := os.UserHomeDir()

	ranked := make([]rankedSuggestion, 0, len(candidates))

	for _, candidate := range candidates {
		if !isCandidateEligible(candidate, opts, excludeGlobal, cwdExists, homeDir) {
			continue
		}

		ranked = append(ranked, rankedSuggestion{
			command: candidate.command,
			score:   scoreSuggestCandidate(candidate, refMS),
			lastTS:  candidateEffectiveTS(candidate),
		})
	}

	if len(ranked) == 0 {
		return nil
	}

	slices.SortFunc(ranked, compareRankedSuggestions)

	count := min(len(ranked), opts.Limit)
	results := make([]string, count)

	for i := range count {
		results[i] = ranked[i].command
	}

	return results
}

func isCandidateEligible(
	c *suggestCandidate,
	opts SuggestOptions,
	excludeGlobal []*regexp.Regexp,
	cwdExists bool,
	homeDir string,
) bool {
	if c.command == "" {
		return false
	}

	if opts.SkipExact && c.command == opts.Prefix {
		return false
	}

	if opts.SingleLine && strings.ContainsAny(c.command, "\r\n") {
		return false
	}

	if ExceedsCommandLength(c.command, opts.MaxLength) {
		return false
	}

	if !hasSuccessfulOrSignalRun(c) {
		return false
	}

	if c.cwdRuns == 0 && matchesAnyCommandGlob(c.command, excludeGlobal) {
		return false
	}

	if cwdExists && isMissingCDTarget(c.command, opts.CWD, homeDir) {
		return false
	}

	return true
}

func hasSuccessfulOrSignalRun(c *suggestCandidate) bool {
	return c.globalSuccesses > 0 ||
		c.cwdSuccesses > 0 ||
		c.repoSuccesses > 0 ||
		isCleanTerminationExit(c.globalLastExit)
}

func isCleanTerminationExit(exitCode int) bool {
	return exitCode == exitCodeSIGINT || exitCode == exitCodeSIGTERM
}

func referenceTimestampMS(candidates map[string]*suggestCandidate, nowMS int64) int64 {
	var maxTS int64
	for _, c := range candidates {
		if ts := candidateEffectiveTS(c); ts > maxTS {
			maxTS = ts
		}
	}

	if maxTS < realEpochThresholdMS {
		return maxTS
	}

	if nowMS <= 0 {
		nowMS = time.Now().UnixMilli()
	}

	return max(nowMS, maxTS)
}

func candidateEffectiveTS(c *suggestCandidate) int64 {
	best := max(c.globalLastOKTS, c.cwdLastOKTS, c.repoLastOKTS, c.sessionLastTS)
	if best == 0 || c.globalSuccesses > 0 || isCleanTerminationExit(c.globalLastExit) {
		best = max(best, c.cwdLastTS, c.repoLastTS, c.globalLastTS)
	}

	return best
}

func scoreSuggestCandidate(c *suggestCandidate, refMS int64) float64 {
	var score float64

	if c.cwdRuns > 0 {
		ts := max(c.cwdLastTS, c.cwdLastOKTS)
		score += scopeWeightCWD * scopeFrecency(c.cwdRuns, refMS-ts)
	}

	if c.repoRuns > 0 {
		ts := max(c.repoLastTS, c.repoLastOKTS)
		score += scopeWeightRepo * scopeFrecency(c.repoRuns, refMS-ts)
	}

	if c.sessionRuns > 0 {
		age := max(refMS-c.sessionLastTS, 0)
		score += scopeWeightSession * (1.0 + math.Log1p(float64(c.sessionRuns))) * recencyDecay(
			age,
			halfLifeSessionMS,
		)
	}

	if c.globalRuns > 0 {
		ts := c.globalLastOKTS
		if ts == 0 {
			ts = c.globalLastTS
		}

		score += scopeWeightGlobal * scopeFrecency(c.globalRuns, refMS-ts)
	}

	if c.transDirCount > 0 {
		age := max(refMS-c.transDirLastTS, 0)
		score += scopeWeightTransDir * math.Log1p(float64(c.transDirCount)) *
			(transDecayFloor + transDecaySpan*recencyDecay(age, halfLifeTransMS))
	}

	if c.transGlobalCount > 0 {
		age := max(refMS-c.transGlobalLastTS, 0)
		score += scopeWeightTransGlobal * math.Log1p(float64(c.transGlobalCount)) *
			(transDecayFloor + transDecaySpan*recencyDecay(age, halfLifeTransMS))
	}

	if c.globalRuns == 1 {
		age := max(refMS-candidateEffectiveTS(c), 0)
		if age > oneOffStaleAgeMS {
			score *= oneOffStaleMultiplier
		} else if age > oneOffGraceAgeMS {
			score *= oneOffWarmMultiplier
		}

		if age > oneOffGraceAgeMS && hasEphemeralPath(c.command) {
			score *= ephemeralMultiplier
		}
	}

	if c.globalSuccesses == 0 && c.cwdSuccesses == 0 && c.repoSuccesses == 0 {
		score *= signalOnlyMultiplier
	}

	return score
}

func scopeFrecency(runs int, ageMS int64) float64 {
	return (1.0 + math.Log1p(float64(runs))) * multiHorizonFreshness(ageMS)
}

func multiHorizonFreshness(ageMS int64) float64 {
	if ageMS <= 0 {
		return 1.0
	}

	return freshnessWeightShort*recencyDecay(ageMS, halfLifeShortMS) +
		freshnessWeightMedium*recencyDecay(ageMS, halfLifeMediumMS) +
		freshnessWeightLong*recencyDecay(ageMS, halfLifeLongMS)
}

func recencyDecay(ageMS int64, halfLifeMS float64) float64 {
	if ageMS <= 0 {
		return 1.0
	}

	return math.Exp(-math.Ln2 * float64(ageMS) / halfLifeMS)
}

func compareRankedSuggestions(a rankedSuggestion, b rankedSuggestion) int {
	if a.score != b.score {
		return cmp.Compare(b.score, a.score)
	}

	if a.lastTS != b.lastTS {
		return cmp.Compare(b.lastTS, a.lastTS)
	}

	return cmp.Compare(a.command, b.command)
}

func hasEphemeralPath(command string) bool {
	return strings.Contains(command, "/.cache/") || strings.Contains(command, "/tmp/")
}

func directoryExistsOnDisk(dir string) bool {
	if dir == "" {
		return false
	}

	info, err := os.Stat(dir)

	return err == nil && info.IsDir()
}

func isMissingCDTarget(command string, cwd string, homeDir string) bool {
	target, ok := extractSimpleCDTarget(command)
	if !ok {
		return false
	}

	resolved := target
	switch {
	case target == "~":
		if homeDir == "" {
			return false
		}

		resolved = homeDir
	case strings.HasPrefix(target, "~/"):
		if homeDir == "" {
			return false
		}

		resolved = filepath.Join(homeDir, target[2:])
	case !filepath.IsAbs(target):
		resolved = filepath.Join(cwd, target)
	}

	info, err := os.Stat(resolved)

	return err != nil || !info.IsDir()
}

func extractSimpleCDTarget(command string) (string, bool) {
	var rest string

	switch {
	case strings.HasPrefix(command, cdCommandPrefixSpace):
		rest = strings.TrimSpace(command[len(cdCommandPrefixSpace):])
	case strings.HasPrefix(command, cdCommandPrefixTab):
		rest = strings.TrimSpace(command[len(cdCommandPrefixTab):])
	default:
		return "", false
	}

	if rest == "" || strings.HasPrefix(rest, "-") {
		return "", false
	}

	if strings.ContainsAny(rest, "&;|`$*?[]><\r\n") {
		return "", false
	}

	if (strings.HasPrefix(rest, `"`) && strings.HasSuffix(rest, `"`)) ||
		(strings.HasPrefix(rest, `'`) && strings.HasSuffix(rest, `'`)) {
		if len(rest) < 2 {
			return "", false
		}

		inner := rest[1 : len(rest)-1]
		if strings.ContainsAny(inner, `"'`) {
			return "", false
		}

		return inner, inner != ""
	}

	if strings.ContainsAny(rest, " \t\"'\\") {
		return "", false
	}

	return rest, true
}
