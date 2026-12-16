package dockerfile

import (
	"strconv"
	"strings"
)

// debVersion is a Debian package version split the way dpkg splits it:
// [epoch:]upstream[-revision]. The epoch defaults to 0 and the revision to "".
type debVersion struct {
	epoch    int
	upstream string
	revision string
}

// parseDebVersion splits a version string into its epoch, upstream version and
// revision, reporting false for a string dpkg would reject: an epoch that is not
// a number, an empty upstream version, or one that does not start with a digit.
func parseDebVersion(raw string) (debVersion, bool) {
	version := debVersion{}
	rest := raw

	if epoch, upstream, found := strings.Cut(rest, ":"); found {
		number, err := strconv.Atoi(epoch)
		if err != nil || number < 0 {
			return debVersion{}, false
		}
		version.epoch = number
		rest = upstream
	}

	if index := strings.LastIndex(rest, "-"); index >= 0 {
		version.revision = rest[index+1:]
		rest = rest[:index]
		if version.revision == "" {
			return debVersion{}, false
		}
	}

	if rest == "" || !isDigit(rest[0]) {
		return debVersion{}, false
	}
	version.upstream = rest

	return version, true
}

// upstreamMajor is the leading run of digits of the upstream version, which is
// what `autoupdate:hold-major` and `allow_major_updates: false` keep a pin on.
func (v debVersion) upstreamMajor() string {
	end := 0
	for end < len(v.upstream) && isDigit(v.upstream[end]) {
		end++
	}
	return strings.TrimLeft(v.upstream[:end], "0")
}

// sameMajor reports whether two versions share their epoch and upstream major.
// An epoch change is a major change: it exists to reset the ordering.
func (v debVersion) sameMajor(other debVersion) bool {
	return v.epoch == other.epoch && v.upstreamMajor() == other.upstreamMajor()
}

// compareDebVersions orders two parsed versions as dpkg does: by epoch, then
// upstream version, then revision. It returns a negative number, zero or a
// positive number as a is lower than, equal to or higher than b.
func compareDebVersions(a, b debVersion) int {
	if a.epoch != b.epoch {
		if a.epoch < b.epoch {
			return -1
		}
		return 1
	}
	if result := verrevcmp(a.upstream, b.upstream); result != 0 {
		return result
	}
	return verrevcmp(a.revision, b.revision)
}

// verrevcmp is dpkg's comparison of an upstream version or a revision
// (lib/dpkg/version.c). The string is read as alternating runs of non-digits
// and digits: non-digit runs compare character by character, with letters
// before everything else, `~` before everything including the end of the
// string; digit runs compare as numbers.
func verrevcmp(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		var result int
		if i, j, result = compareNonDigitRun(a, b, i, j); result != 0 {
			return result
		}
		if i, j, result = compareDigitRun(a, b, i, j); result != 0 {
			return result
		}
	}
	return 0
}

// compareNonDigitRun compares the non-digit runs starting at a[i] and b[j],
// returning where each ends and the result, 0 when they are equal.
func compareNonDigitRun(a, b string, i, j int) (int, int, int) {
	for (i < len(a) && !isDigit(a[i])) || (j < len(b) && !isDigit(b[j])) {
		ac, bc := charOrder(a, i), charOrder(b, j)
		if ac != bc {
			return i, j, ac - bc
		}
		i++
		j++
	}
	return i, j, 0
}

// compareDigitRun compares the digit runs starting at a[i] and b[j] as
// numbers, returning where each ends and the result, 0 when they are equal.
func compareDigitRun(a, b string, i, j int) (int, int, int) {
	for i < len(a) && a[i] == '0' {
		i++
	}
	for j < len(b) && b[j] == '0' {
		j++
	}

	firstDiff := 0
	for i < len(a) && j < len(b) && isDigit(a[i]) && isDigit(b[j]) {
		if firstDiff == 0 {
			firstDiff = int(a[i]) - int(b[j])
		}
		i++
		j++
	}

	switch {
	case i < len(a) && isDigit(a[i]):
		return i, j, 1
	case j < len(b) && isDigit(b[j]):
		return i, j, -1
	default:
		return i, j, firstDiff
	}
}

// charOrder is dpkg's weight of the character at index in s: the end of the
// string and digits weigh 0, `~` sorts below them, letters by their code, and
// every other character after all letters.
func charOrder(s string, index int) int {
	if index >= len(s) {
		return 0
	}
	char := s[index]
	switch {
	case isDigit(char):
		return 0
	case isLetter(char):
		return int(char)
	case char == '~':
		return -1
	default:
		return int(char) + 256 //nolint:mnd // dpkg: non-letters sort after every letter
	}
}

func isDigit(char byte) bool { return char >= '0' && char <= '9' }

func isLetter(char byte) bool {
	return (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z')
}
