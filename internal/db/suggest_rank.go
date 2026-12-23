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

	halfLifeShortMS      = 12 * msPerHour
	halfLifeMediumMS     = 14 * msPerDay
	halfLifeLongMS       = 90 * msPerDay
	halfLifeSessionMS    = 2 * msPerHour
	halfLifeTransitionMS = 30 * msPerDay

	freshnessWeightShort  = 0.45
	freshnessWeightMedium = 0.40
	freshnessWeightLong   = 0.15

	scopeWeightCWD              = 4.0
	scopeWeightSession          = 3.0
	scopeWeightRepo             = 2.2
	scopeWeightGlobal           = 1.0
	scopeWeightTransitionDir    = 2.5
	scopeWeightTransitionGlobal = 1.2

	transitionDecayFloor = 0.30
	transitionDecaySpan  = 0.70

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

	globalRuns       int
	globalSuccesses  int
	globalLastTSMS   int64
	globalLastOKTSMS int64
	globalLastExit   int

	cwdRuns       int
	cwdSuccesses  int
	cwdLastTSMS   int64
	cwdLastOKTSMS int64

	repoRuns       int
	repoSuccesses  int
	repoLastTSMS   int64
	repoLastOKTSMS int64

	sessionRuns     int
	sessionLastTSMS int64

	transitionDirCount       int
	transitionDirLastTSMS    int64
	transitionGlobalCount    int
	transitionGlobalLastTSMS int64
}

type rankedSuggestion struct {
	command  string
	score    float64
	lastTSMS int64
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
			command:  candidate.command,
			score:    scoreSuggestCandidate(candidate, refMS),
			lastTSMS: candidateEffectiveTSMS(candidate),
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
	var maxTSMS int64
	for _, c := range candidates {
		if ts := candidateEffectiveTSMS(c); ts > maxTSMS {
			maxTSMS = ts
		}
	}

	if maxTSMS < realEpochThresholdMS {
		return maxTSMS
	}

	if nowMS <= 0 {
		nowMS = time.Now().UnixMilli()
	}

	return max(nowMS, maxTSMS)
}

func candidateEffectiveTSMS(c *suggestCandidate) int64 {
	best := max(c.globalLastOKTSMS, c.cwdLastOKTSMS, c.repoLastOKTSMS, c.sessionLastTSMS)
	if best == 0 || c.globalSuccesses > 0 || isCleanTerminationExit(c.globalLastExit) {
		best = max(best, c.cwdLastTSMS, c.repoLastTSMS, c.globalLastTSMS)
	}

	return best
}

func scoreSuggestCandidate(c *suggestCandidate, refMS int64) float64 {
	var score float64

	if c.cwdRuns > 0 {
		ts := max(c.cwdLastTSMS, c.cwdLastOKTSMS)
		score += scopeWeightCWD * scopeFrecency(c.cwdRuns, saturatingAgeMS(refMS, ts))
	}

	if c.repoRuns > 0 {
		ts := max(c.repoLastTSMS, c.repoLastOKTSMS)
		score += scopeWeightRepo * scopeFrecency(c.repoRuns, saturatingAgeMS(refMS, ts))
	}

	if c.sessionRuns > 0 {
		ageMS := saturatingAgeMS(refMS, c.sessionLastTSMS)
		score += scopeWeightSession * (1.0 + math.Log1p(float64(c.sessionRuns))) * recencyDecay(
			ageMS,
			halfLifeSessionMS,
		)
	}

	if c.globalRuns > 0 {
		ts := c.globalLastOKTSMS
		if ts == 0 {
			ts = c.globalLastTSMS
		}

		score += scopeWeightGlobal * scopeFrecency(c.globalRuns, saturatingAgeMS(refMS, ts))
	}

	if c.transitionDirCount > 0 {
		ageMS := saturatingAgeMS(refMS, c.transitionDirLastTSMS)
		score += scopeWeightTransitionDir * math.Log1p(float64(c.transitionDirCount)) *
			(transitionDecayFloor + transitionDecaySpan*recencyDecay(ageMS, halfLifeTransitionMS))
	}

	if c.transitionGlobalCount > 0 {
		ageMS := saturatingAgeMS(refMS, c.transitionGlobalLastTSMS)
		score += scopeWeightTransitionGlobal * math.Log1p(float64(c.transitionGlobalCount)) *
			(transitionDecayFloor + transitionDecaySpan*recencyDecay(ageMS, halfLifeTransitionMS))
	}

	if c.globalRuns == 1 {
		ageMS := saturatingAgeMS(refMS, candidateEffectiveTSMS(c))
		if ageMS > oneOffStaleAgeMS {
			score *= oneOffStaleMultiplier
		} else if ageMS > oneOffGraceAgeMS {
			score *= oneOffWarmMultiplier
		}

		if ageMS > oneOffGraceAgeMS && hasEphemeralPath(c.command) {
			score *= ephemeralMultiplier
		}
	}

	if c.globalSuccesses == 0 && c.cwdSuccesses == 0 && c.repoSuccesses == 0 {
		score *= signalOnlyMultiplier
	}

	return score
}

func saturatingAgeMS(refMS int64, tsMS int64) int64 {
	if tsMS >= refMS {
		return 0
	}

	if tsMS < 0 && refMS > math.MaxInt64+tsMS {
		return math.MaxInt64
	}

	return refMS - tsMS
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

	if a.lastTSMS != b.lastTSMS {
		return cmp.Compare(b.lastTSMS, a.lastTSMS)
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
	case strings.HasPrefix(target, "~"):
		// Only the shell can expand forms such as ~user.
		return false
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
