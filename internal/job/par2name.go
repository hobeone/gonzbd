package job

import (
	"regexp"
	"strconv"
	"strings"
)

// recoveryVolumePattern matches the .volNNN+MM.par2 / .volNNN-MM.par2 / .vol-MM.par2
// component of a par2 recovery-volume filename anywhere in the string.
// The index par2 (e.g. "movie.par2", no .vol block/volume suffix) does NOT
// match — it carries the per-file checksums and is never deferred.
//
// In the "+" form the number is a block count, so ".vol000+00.par2" declares
// no recovery blocks and does not match: it is classified as content, which is
// always fetched and never counted as capacity. In the "-" form the trailing
// number is a volume index (with an optional base block count before "-"), so
// "-00" carries no such implication.
//
// The one capture group is the "+" form's block count; RecoveryVolumeBlocks
// reads it, so volume detection and block counting cannot disagree about
// which names are volumes.
//
// Decoupled from internal/par2 to simplify imports.
var recoveryVolumePattern = regexp.MustCompile(`(?i)\.vol(?:\d*-\d+|\d+\+(0*[1-9]\d*))\.par2(?:[^a-zA-Z0-9.]|$)`)

// IsRecoveryVolume reports whether filename names a par2 recovery volume.
func IsRecoveryVolume(filename string) bool {
	return recoveryVolumePattern.MatchString(filename)
}

// MaxVolumeBlocks is the PAR2 limit on the recovery blocks of one volume:
// recovery exponents are 16-bit. A name declaring more is untrusted input, not
// a count.
const MaxVolumeBlocks = 65535

// RecoveryVolumeBlocks returns the recovery block count a volume's name
// declares, the MM of ".volNN+MM.par2". ok is false for a name that is not a
// recovery volume, for the "-" forms (".volNN-MM.par2" and ".vol-MM.par2"),
// whose trailing number is a volume index rather than a count, and for a count
// above MaxVolumeBlocks. The name is the only source of a held volume's count,
// since a held volume has not been downloaded.
func RecoveryVolumeBlocks(filename string) (blocks int, ok bool) {
	m := recoveryVolumePattern.FindStringSubmatch(filename)
	if m == nil {
		return 0, false
	}
	// The "-" form leaves the group empty, which Atoi rejects, as it does a
	// count too large for an int.
	n, err := strconv.Atoi(m[1])
	if err != nil || n > MaxVolumeBlocks {
		return 0, false
	}
	return n, true
}

// IsPar2File reports whether subject names a par2 file (index or recovery volume).
func IsPar2File(subject string) bool {
	return isPar2File(subject)
}

var (
	// volDashVolPattern matches a recovery volume whose base name itself ends
	// in ".vol-NN" (e.g. "Manga.Vol-01.vol00+01.par2"), proving that
	// "Manga.Vol-01.par2" is an index file rather than a recovery volume.
	volDashVolPattern = regexp.MustCompile(`(?i)\.vol-\d+\.vol(?:\d*-\d+|\d+\+\d+)\.par2(?:[^a-zA-Z0-9.]|$)`)
	volDashIdxPattern = regexp.MustCompile(`(?i)\.vol-\d+\.par2(?:[^a-zA-Z0-9.]|$)`)
)

func volDashTokenStart(s string, idx int) int {
	for i := idx - 1; i >= 0; i-- {
		switch s[i] {
		case '"', '\'', '/', '\\':
			return i + 1
		}
	}
	return 0
}

func volDashIndexStems(files []fileEntry) map[string]struct{} {
	var stems map[string]struct{}
	for _, f := range files {
		loc := volDashVolPattern.FindStringIndex(f.subject)
		if loc == nil {
			continue
		}
		start := volDashTokenStart(f.subject, loc[0])
		match := f.subject[start:loc[1]]
		if dot := strings.LastIndex(strings.ToLower(match), ".vol"); dot > 0 {
			if stems == nil {
				stems = make(map[string]struct{})
			}
			stems[strings.ToLower(strings.TrimSpace(match[:dot]))] = struct{}{}
		}
	}
	return stems
}

// reclassifyVolDashIndexes clears isPar2Recovery for entries named
// "X.vol-NN.par2" when the job also contains a recovery volume
// "X.vol-NN.vol....par2" proving that X.vol-NN is a set index rather than a
// single-number recovery volume.
func reclassifyVolDashIndexes(files []fileEntry) {
	stems := volDashIndexStems(files)
	if len(stems) == 0 {
		return
	}
	for i := range files {
		if !files[i].isPar2Recovery {
			continue
		}
		loc := volDashIdxPattern.FindStringIndex(files[i].subject)
		if loc == nil {
			continue
		}
		start := volDashTokenStart(files[i].subject, loc[0])
		match := files[i].subject[start:loc[1]]
		if par2 := strings.LastIndex(strings.ToLower(match), ".par2"); par2 > 0 {
			stem := strings.ToLower(strings.TrimSpace(match[:par2]))
			if _, ok := stems[stem]; ok {
				files[i].isPar2Recovery = false
			}
		}
	}
}
