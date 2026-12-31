// Package imagetag holds the rule that decides which tag a container image pin may move to:
// a tag written with the same suffix and to the same number of version parts, newer than the
// pin, and on the same major unless majors are allowed. A build date in the suffix is not part
// of that comparison: it orders the builds of one version, so a newer build of the pinned
// version is newer than the pin. The Dockerfile updater and the image pins of Terraform and
// Terragrunt files share the rule, so one image is never upgraded by two different rules.
package imagetag

import (
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

// versionPartPattern matches the leading version digits in a tag.
var versionPartPattern = regexp.MustCompile(`^(\d+(?:\.\d+)*)(.*)$`)

// Shape is what a tag says about the choice a pin made: the version it pins, what follows the
// version (`-slim-bullseye`, `-alpine`, or nothing) and how many version parts it is written
// with -- 2 for MAJOR.MINOR, 3 for MAJOR.MINOR.PATCH.
type Shape struct {
	Version   string
	Suffix    string
	Precision int
}

// ParseTag splits a Docker tag into version and suffix components.
// For example: "3.13-slim-bullseye" -> ("3.13", "-slim-bullseye", 2, true).
func ParseTag(tag string) (string, string, int, bool) {
	m := versionPartPattern.FindStringSubmatch(tag)
	if len(m) < 3 { //nolint:mnd // need full match + 2 capture groups
		return "", "", 0, false
	}

	version := m[1]
	suffix := m[2]
	precision := len(strings.Split(version, "."))

	// Validate that the version part is semver-like
	normalized := NormalizeToSemver(version)

	if !semver.IsValid(normalized) {
		return "", "", 0, false
	}

	return version, suffix, precision, true
}

// FindBestUpgrade picks the newest tag that is a valid replacement for current: the highest
// version, and among the builds of that version the one with the latest build date.
//
// allowMajorUpdates is threaded through rather than assumed. The Dockerfile updater used to
// refuse every major unconditionally, which made it the strictest of the ten and the only one
// whose answer no configuration could change: a Dockerfile on `node:20` stayed on 20 for
// ever, including past its end of life.
func FindBestUpgrade(current Shape, availableTags []string, allowMajorUpdates bool) string {
	var bestVersion, bestDate, bestTag string
	curNorm := NormalizeToSemver(current.Version)

	for _, tag := range availableTags {
		version, ok := CompatibleUpgradeVersion(tag, current, curNorm, allowMajorUpdates)
		if !ok {
			continue
		}

		date := buildDateOf(tag)
		if bestVersion == "" ||
			isNewerBuild(NormalizeToSemver(version), date, NormalizeToSemver(bestVersion), bestDate) {
			bestVersion, bestDate, bestTag = version, date, tag
		}
	}

	return bestTag
}

// CompatibleUpgradeVersion checks if a tag is a valid upgrade candidate for the current image.
// Returns the version string and true if compatible, empty and false otherwise.
//
// The suffix and precision must always match: `python:3.13-slim` may only become another
// `-slim` tag written to the same number of parts, because those encode what the pin chose
// rather than how far behind it is. The build date a suffix may hold is the exception
// (SplitBuildDate): it says when the image was built, so it only has to be there in both tags
// or in neither, and at the same version the tag must be the later build.
//
// The version *distance* rules are what allowMajorUpdates governs. With majors refused the
// tag must stay on the same major, and a patch-pinned reference (three parts) must also stay
// on the same minor. With majors allowed both fall away: crossing a major implies crossing a
// minor, so keeping the second rule would leave a three-part pin unable to move at all and
// the setting quietly inert for it.
func CompatibleUpgradeVersion(
	tag string, current Shape, curNorm string, allowMajorUpdates bool,
) (string, bool) {
	version, tagSuffix, tagPrecision, ok := ParseTag(tag)
	if !ok || tagPrecision != current.Precision {
		return "", false
	}

	variant, date := SplitBuildDate(tagSuffix)
	curVariant, curDate := SplitBuildDate(current.Suffix)
	if variant != curVariant {
		return "", false
	}

	newNorm := NormalizeToSemver(version)
	if !semver.IsValid(curNorm) || !semver.IsValid(newNorm) {
		return "", false
	}

	if !isNewerBuild(newNorm, date, curNorm, curDate) {
		return "", false
	}

	if allowMajorUpdates {
		return version, true
	}

	if semver.Major(newNorm) != semver.Major(curNorm) {
		return "", false
	}

	// For patch-pinned versions (3 parts), stay within same minor.
	if current.Precision >= 3 { //nolint:mnd // 3-part = patch-pinned
		curMinor := semver.Major(curNorm) + "." + ExtractMinor(curNorm)
		newMinor := semver.Major(newNorm) + "." + ExtractMinor(newNorm)
		if curMinor != newMinor {
			return "", false
		}
	}

	return version, true
}

// isNewerBuild reports whether an image is newer than another: a higher version, or the same
// version built later. Versions are normalized, and dates are "" for tags without one.
func isNewerBuild(version, date, otherVersion, otherDate string) bool {
	if order := semver.Compare(version, otherVersion); order != 0 {
		return order > 0
	}
	return date > otherDate
}

// buildDateOf returns the build date a tag holds, or "" when it holds none.
func buildDateOf(tag string) string {
	_, suffix, _, _ := ParseTag(tag)
	_, date := SplitBuildDate(suffix)
	return date
}

// NormalizeToSemver ensures a version string is valid semver by prepending "v"
// and padding to 3 parts if needed.
func NormalizeToSemver(version string) string {
	v := version
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}

	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	for len(parts) < 3 {
		parts = append(parts, "0")
	}

	return "v" + strings.Join(parts, ".")
}

// ExtractMinor extracts the minor version number from a semver string.
func ExtractMinor(v string) string {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) >= 2 { //nolint:mnd // need at least major.minor
		return parts[1]
	}
	return "0"
}
