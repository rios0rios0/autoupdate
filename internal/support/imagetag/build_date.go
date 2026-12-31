package imagetag

import (
	"regexp"
	"strings"
	"time"
)

const (
	// suffixSeparator sets the parts of a suffix apart: `-<date>-standard-trixie`.
	suffixSeparator = "-"
	// buildDateLayout is how a build date is written: the minute of the build, `YYYYMMDDHHMM`.
	buildDateLayout = "200601021504"
	// buildDateMark stands for the build date in the variant SplitBuildDate returns. No tag can
	// hold it, so a suffix with a date never equals one written without.
	buildDateMark = "@"
)

// buildDatePattern matches twelve digits that begin with a year of this century.
var buildDatePattern = regexp.MustCompile(`^20\d{10}$`)

// SplitBuildDate reads the build date apart from the rest of a suffix. CloudNativePG tags its
// PostgreSQL images `18.7-202612210809-standard-trixie`, where the date says when the image
// was built, while the rest says which image the pin chose.
//
// It returns the variant, which is the suffix with a mark where the date was, and the date,
// which sorts as text in the order of time. Two suffixes have the same variant when they differ
// by their date alone. The date is a whole part of the suffix, between dashes or at its end,
// and only the first one counts. A suffix without a date is its own variant, and so is one
// whose twelve digits name no real minute (month 13, 30 February).
func SplitBuildDate(suffix string) (string, string) {
	parts := strings.Split(suffix, suffixSeparator)
	for index, part := range parts {
		if !isBuildDate(part) {
			continue
		}
		parts[index] = buildDateMark
		return strings.Join(parts, suffixSeparator), part
	}
	return suffix, ""
}

// isBuildDate reports whether text is a build date.
func isBuildDate(text string) bool {
	if !buildDatePattern.MatchString(text) {
		return false
	}
	_, err := time.Parse(buildDateLayout, text)
	return err == nil
}
