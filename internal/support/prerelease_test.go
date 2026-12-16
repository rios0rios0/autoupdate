package support_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/support"
)

// prereleaseCases covers the shapes that reach a dependency version in the
// wild. The true rows beginning `3.0.0-beta3`, `7.1.0-M1`, `5.5-beta2` and
// `5.7-alpha1` are the four versions a single Maven run wrote into one
// `pom.xml`; the first of them dropped `log4j-api` back to a transitive 2.24.1
// and reintroduced three CVEs the pinned version existed to remediate.
//
// The false rows are the ones that matter just as much: a filter that also
// caught `2.26.1` or `33.7.1-jre` would stop the updater doing its job.
func prereleaseCases() []struct {
	name    string
	version string
	pre     bool
} {
	return []struct {
		name    string
		version string
		pre     bool
	}{
		{"maven beta with a trailing digit", "3.0.0-beta3", true},
		{"spring milestone", "7.1.0-M1", true},
		{"two-segment beta", "5.5-beta2", true},
		{"alpha", "5.7-alpha1", true},
		{"release candidate", "1.2.3-rc1", true},
		{"dotted release candidate", "1.0.0-rc.1", true},
		{"maven snapshot", "2.0.0-SNAPSHOT", true},
		{"uppercase alpha", "1.0.0-ALPHA", true},
		{"maven cr qualifier", "1.0.0-cr1", true},
		{"spelled-out milestone", "1.0.0-milestone2", true},
		{"no separator", "1.0.0beta", true},
		{"preview build", "21.0.1-preview", true},

		{"plain release", "2.26.1", false},
		{"plain release with two segments", "5.5", false},
		{"guava classifier", "33.7.1-jre", false},
		{"leading v", "v1.0.0", false},
		{"four segments", "1.2.3.4", false},
		{"build metadata only", "1.0.0+build.1", false},
		{"classifier that merely contains no qualifier", "1.0.0-android", false},

		// A qualifier appearing *inside* another word is not a pre-release, and
		// the short ones are where an unanchored pattern goes wrong: "cr" sits in
		// "incremental", "macro" and "secretive", "pre" in "compressed". Each of
		// these is a finished release an over-broad filter would refuse, which
		// stops the updater doing its job just as surely as no filter at all.
		{"cr inside incremental", "1.0.0-incremental", false},
		{"cr inside macro", "2.0.0-macro", false},
		{"cr inside secretive", "1.0.0-secretive", false},
		{"pre inside compressed", "1.0.0-compressed", false},
		{"dev inside devtools classifier", "1.0.0-sdevtools", false},
		{"empty", "", false},
		{"not a version", "latest", false},
	}
}

func TestIsPrereleaseVersion(t *testing.T) {
	t.Parallel()

	for _, testCase := range prereleaseCases() {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			version := testCase.version

			// when
			pre := support.IsPrereleaseVersion(version)

			// then
			assert.Equal(t, testCase.pre, pre, "IsPrereleaseVersion(%q)", version)
		})
	}
}

func TestMavenVersionIgnore(t *testing.T) {
	t.Parallel()

	// The plugin splits the value on commas and matches each expression against
	// the whole version, so the test compiles them the same way rather than
	// asserting on the string. A pattern that is correct as text but does not
	// compile would be dropped silently by Maven and filter nothing.
	compile := func(t *testing.T) []*regexp.Regexp {
		t.Helper()

		value := support.MavenVersionIgnore()
		require.NotEmpty(t, value)

		patterns := make([]*regexp.Regexp, 0)
		for raw := range strings.SplitSeq(value, ",") {
			compiled, err := regexp.Compile(raw)
			require.NoError(t, err, "pattern %q does not compile", raw)
			patterns = append(patterns, compiled)
		}

		return patterns
	}

	matchesAny := func(patterns []*regexp.Regexp, version string) bool {
		for _, pattern := range patterns {
			if pattern.MatchString(version) {
				return true
			}
		}

		return false
	}

	t.Run("should filter exactly what IsPrereleaseVersion calls a pre-release", func(t *testing.T) {
		t.Parallel()

		// given
		patterns := compile(t)

		for _, testCase := range prereleaseCases() {
			if testCase.version == "" || testCase.version == "latest" {
				// Not versions Maven would offer as candidates at all.
				continue
			}

			// when
			ignored := matchesAny(patterns, testCase.version)

			// then -- the two sides must agree, or a qualifier filtered from a
			// changelog entry would still be written into the pom
			assert.Equal(t, testCase.pre, ignored,
				"maven.version.ignore vs IsPrereleaseVersion disagree on %q (%s)",
				testCase.version, testCase.name)
		}
	})

	t.Run("should never contain a single quote", func(t *testing.T) {
		t.Parallel()

		// given -- the value is embedded in the generated script wrapped in
		// single quotes, which is what stops the shell splitting and
		// glob-expanding the `.*` and `(?i)` it carries
		value := support.MavenVersionIgnore()

		// when
		quoted := strings.Contains(value, "'")

		// then
		assert.False(t, quoted, "a single quote would break out of the shell quoting")
	})

	t.Run("should not filter the releases the pom actually pins", func(t *testing.T) {
		t.Parallel()

		// given -- every stable version from the rest-arch pom that the broken
		// run either kept or should have kept
		patterns := compile(t)
		kept := []string{
			"2.26.1", "6.2.19", "5.4.3", "5.6.4",
			"1.6.3", "2.22.2", "5.5.0", "2.14.3", "33.7.1-jre", "11.0.25",
		}

		for _, version := range kept {
			// when
			ignored := matchesAny(patterns, version)

			// then
			assert.False(t, ignored, "%q must remain a candidate", version)
		}
	})
}

func TestIsDebianPrereleaseVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		upstream string
		pre      bool
	}{
		{name: "should read a release candidate after a tilde", upstream: "1.10.0~rc1", pre: true},
		{name: "should read a beta after a tilde", upstream: "2.0.0~beta1", pre: true},
		{name: "should read a bare alpha at the end", upstream: "3.0~alpha", pre: true},
		{name: "should not read a finished release", upstream: "1.9.0", pre: false},
		{name: "should not read a Debian stable update", upstream: "20230311~deb12u1", pre: false},
		{name: "should not read a backport", upstream: "1.2.3~bpo12", pre: false},
		{name: "should not read an Ubuntu build suffix", upstream: "4.5~ubuntu22.04", pre: false},
		{name: "should not read a codename that starts like a qualifier", upstream: "1.2~precise1", pre: false},
		{name: "should not read a qualifier without a tilde", upstream: "1.0rc1", pre: false},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			upstream := testCase.upstream

			// when
			pre := support.IsDebianPrereleaseVersion(upstream)

			// then
			assert.Equal(t, testCase.pre, pre, "IsDebianPrereleaseVersion(%q)", upstream)
		})
	}
}
