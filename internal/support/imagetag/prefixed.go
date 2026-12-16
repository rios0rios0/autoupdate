package imagetag

import (
	"strings"

	"golang.org/x/mod/semver"
)

// versionPrefix is the letter some images write before their version: `v0.15.0`.
const versionPrefix = "v"

// Pinned is a tag read with the leading `v` some images version with: the prefix, if any, and
// the shape of what follows it.
type Pinned struct {
	Shape

	Prefix string
}

// ParsePinned reads tag as a version, optionally preceded by `v`, and optionally followed by a
// suffix: `1.34`, `v0.15.0`, `0.5.0-pg14-bookworm`. A tag that is not -- `latest`, `stable`,
// `pg16`, a four-part version -- is not a version this package can compare.
func ParsePinned(tag string) (Pinned, bool) {
	prefix := ""
	rest := tag
	if after, ok := strings.CutPrefix(tag, versionPrefix); ok {
		prefix, rest = versionPrefix, after
	}

	version, suffix, precision, ok := ParseTag(rest)
	if !ok {
		return Pinned{}, false
	}
	return Pinned{Prefix: prefix, Version: version, Suffix: suffix, Precision: precision}, true
}

// BestUpgradeFor returns the newest of tags a pin at current may move to, or "" when there is
// none. It is FindBestUpgrade with the leading `v` taken into account: a candidate must be
// written with the same prefix as the pin, `v0.15.0` moving only to another `v` tag, and the
// rule then reads what follows it.
func BestUpgradeFor(current Pinned, tags []string, allowMajorUpdates bool) string {
	stripped := make([]string, 0, len(tags))
	for _, tag := range tags {
		rest, ok := strings.CutPrefix(tag, current.Prefix)
		if !ok || (current.Prefix == "" && strings.HasPrefix(tag, versionPrefix)) {
			continue
		}
		stripped = append(stripped, rest)
	}

	best := FindBestUpgrade(current.Shape, stripped, allowMajorUpdates)
	if best == "" {
		return ""
	}
	return current.Prefix + best
}

// SameMajor reports whether tag is a version on the same major as the pin.
func (p Pinned) SameMajor(tag string) bool {
	other, ok := ParsePinned(tag)
	if !ok {
		return false
	}
	return semver.Major(NormalizeToSemver(p.Version)) == semver.Major(NormalizeToSemver(other.Version))
}
