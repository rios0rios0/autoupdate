package imagetag_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/support/imagetag"
)

func TestParseTag(t *testing.T) {
	t.Parallel()

	t.Run("should split a tag into its version, suffix and precision", func(t *testing.T) {
		t.Parallel()

		// given
		tag := "3.13-slim-bullseye"

		// when
		version, suffix, precision, ok := imagetag.ParseTag(tag)

		// then
		require.True(t, ok)
		assert.Equal(t, "3.13", version)
		assert.Equal(t, "-slim-bullseye", suffix)
		assert.Equal(t, 2, precision)
	})

	t.Run("should not read a four-part version, which is not SemVer once padded", func(t *testing.T) {
		t.Parallel()

		// given
		tag := "24.3.2.1"

		// when
		_, _, _, ok := imagetag.ParseTag(tag)

		// then
		assert.False(t, ok)
	})
}

func TestFindBestUpgrade(t *testing.T) {
	t.Parallel()

	t.Run("should keep the suffix and the precision of the current tag", func(t *testing.T) {
		t.Parallel()

		// given
		current := imagetag.Shape{Version: "1.25.4", Suffix: "-alpine", Precision: 3}
		tags := []string{"1.26.2", "1.26.2-alpine", "1.26-alpine", "1.32.0-perl", "1.25.4-alpine"}

		// when
		best := imagetag.FindBestUpgrade(current, tags, true)

		// then
		assert.Equal(t, "1.26.2-alpine", best)
	})

	t.Run("should keep a patch-pinned tag on its minor when majors are refused", func(t *testing.T) {
		t.Parallel()

		// given
		current := imagetag.Shape{Version: "0.5.0", Suffix: "-pg14", Precision: 3}
		tags := []string{"0.5.3-pg14", "0.6.0-pg14", "1.0.0-pg14"}

		// when
		best := imagetag.FindBestUpgrade(current, tags, false)

		// then
		assert.Equal(t, "0.5.3-pg14", best)
	})
}

func TestParsePinned(t *testing.T) {
	t.Parallel()

	t.Run("should read the leading v apart from the version", func(t *testing.T) {
		t.Parallel()

		// given
		tag := "v0.15.0"

		// when
		pinned, ok := imagetag.ParsePinned(tag)

		// then
		require.True(t, ok)
		assert.Equal(t, "v", pinned.Prefix)
		assert.Equal(t, imagetag.Shape{Version: "0.15.0", Suffix: "", Precision: 3}, pinned.Shape)
	})

	t.Run("should not read a word as a version", func(t *testing.T) {
		t.Parallel()

		// given
		tags := []string{"latest", "stable", "pg16", "distroless-v1.40.2"}

		for _, tag := range tags {
			// when
			_, ok := imagetag.ParsePinned(tag)

			// then
			assert.False(t, ok, tag)
		}
	})
}

func TestBestUpgradeFor(t *testing.T) {
	t.Parallel()

	t.Run("should move a v tag only to another v tag", func(t *testing.T) {
		t.Parallel()

		// given
		current, _ := imagetag.ParsePinned("v0.15.0")
		tags := []string{"0.99.0", "v0.18.1", "v0.14.0", "v0.18.1-arm64"}

		// when
		best := imagetag.BestUpgradeFor(current, tags, true)

		// then
		assert.Equal(t, "v0.18.1", best)
	})

	t.Run("should move a tag without a prefix only to another tag without one", func(t *testing.T) {
		t.Parallel()

		// given
		current, _ := imagetag.ParsePinned("1.34")
		tags := []string{"v9.9", "1.35", "1.35.1"}

		// when
		best := imagetag.BestUpgradeFor(current, tags, true)

		// then
		assert.Equal(t, "1.35", best)
	})

	t.Run("should answer nothing when no tag is newer", func(t *testing.T) {
		t.Parallel()

		// given
		current, _ := imagetag.ParsePinned("3.1.2")
		tags := []string{"3.1.2", "3.1.1", "latest"}

		// when
		best := imagetag.BestUpgradeFor(current, tags, true)

		// then
		assert.Empty(t, best)
	})
}

func TestPinnedSameMajor(t *testing.T) {
	t.Parallel()

	t.Run("should compare the majors of tags written with a suffix", func(t *testing.T) {
		t.Parallel()

		// given
		pin, _ := imagetag.ParsePinned("1.25.4-alpine")

		// when
		same := pin.SameMajor("1.26.2-alpine")
		other := pin.SameMajor("2.0.0-alpine")

		// then
		assert.True(t, same)
		assert.False(t, other)
	})
}

func TestSplitBuildDate(t *testing.T) {
	t.Parallel()

	t.Run("should read the build date apart from the rest of the suffix", func(t *testing.T) {
		t.Parallel()

		// given
		suffixes := []string{"-202612210809-standard-trixie", "beta1-202612210809-standard-trixie", "-202612210809"}

		for _, suffix := range suffixes {
			// when
			variant, date := imagetag.SplitBuildDate(suffix)

			// then
			assert.Equal(t, "202612210809", date, suffix)
			assert.NotContains(t, variant, "202612210809")
		}
	})

	t.Run("should keep where the date is written as part of the variant", func(t *testing.T) {
		t.Parallel()

		// given
		dated, sameVariant := "-202612210809-standard", "-202612280809-standard"
		others := []string{"-standard", "-standard-202612210809", "-202612210809-minimal"}

		// when
		variant, _ := imagetag.SplitBuildDate(dated)
		same, _ := imagetag.SplitBuildDate(sameVariant)

		// then
		assert.Equal(t, variant, same)
		for _, suffix := range others {
			other, _ := imagetag.SplitBuildDate(suffix)
			assert.NotEqual(t, variant, other, suffix)
		}
	})

	t.Run("should not read a number that is not a date as one", func(t *testing.T) {
		t.Parallel()

		// given
		suffixes := []string{
			"",
			"-alpine",
			"-202613210809-standard", // month 13
			"-202602300809-standard", // 30 February
			"-202612212409-standard", // hour 24
			"-202612210860-standard", // minute 60
			"-100012210809-standard", // year 1000
			"-20261221-standard",     // no time of day
			"-20261221080910",        // seconds
			"-1766304540-standard",   // Unix time
			"-build202612210809",     // part of a word
			"_202612210809",          // not set apart by a dash
		}

		for _, suffix := range suffixes {
			// when
			variant, date := imagetag.SplitBuildDate(suffix)

			// then
			assert.Empty(t, date, suffix)
			assert.Equal(t, suffix, variant)
		}
	})
}

func TestBestUpgradeForDatedTags(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name        string
		current     string
		tags        []string
		allowMajors bool
		want        string
	}{
		{
			name:    "should take the newest build of the newest version",
			current: "18.6-202611090812-standard-trixie",
			tags: []string{
				"18.8-202612210809-standard-trixie",
				"18.8-202612280809-standard-trixie",
				"18.8-202612240809-standard-trixie",
				"18.7-202612290809-standard-trixie",
			},
			allowMajors: true,
			want:        "18.8-202612280809-standard-trixie",
		},
		{
			name:        "should prefer a newer version whose build is older than the pin's",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.7-202612280809-standard-trixie", "18.8-202612010809-standard-trixie"},
			allowMajors: true,
			want:        "18.8-202612010809-standard-trixie",
		},
		{
			name:        "should move to a newer build of the same version",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.7-202612210809-standard-trixie", "18.7-202612280809-standard-trixie"},
			allowMajors: true,
			want:        "18.7-202612280809-standard-trixie",
		},
		{
			name:        "should not move to an older build of the same version",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.7-202612210809-standard-trixie", "18.7-202612140810-standard-trixie"},
			allowMajors: true,
			want:        "",
		},
		{
			name:        "should not move to a lower version however new its build",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.6-202612280809-standard-trixie", "17.9-202612280809-standard-trixie"},
			allowMajors: true,
			want:        "",
		},
		{
			name:    "should keep the flavour, the distribution and the precision",
			current: "18.7-202612210809-standard-trixie",
			tags: []string{
				"18.8-202612280809-minimal-trixie",
				"18.8-202612280809-standard-bookworm",
				"18.8.1-202612280809-standard-trixie",
				"19-202612280809-standard-trixie",
				"19beta1-202612280809-standard-trixie",
			},
			allowMajors: true,
			want:        "",
		},
		{
			name:        "should not move a dated pin to a tag without a date",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.8-standard-trixie", "19.0-standard-trixie", "18.8-202613210809-standard-trixie"},
			allowMajors: true,
			want:        "",
		},
		{
			name:        "should not move a pin without a date to a dated tag",
			current:     "18.7-standard-trixie",
			tags:        []string{"18.7-202612280809-standard-trixie", "18.8-202612280809-standard-trixie"},
			allowMajors: true,
			want:        "",
		},
		{
			name:        "should cross a major between two builds when majors are allowed",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.8-202612280809-standard-trixie", "19.0-202612280809-standard-trixie"},
			allowMajors: true,
			want:        "19.0-202612280809-standard-trixie",
		},
		{
			name:        "should stay on the major when majors are refused",
			current:     "18.7-202612210809-standard-trixie",
			tags:        []string{"18.8-202612280809-standard-trixie", "19.0-202612280809-standard-trixie"},
			allowMajors: false,
			want:        "18.8-202612280809-standard-trixie",
		},
		{
			name:        "should take a rebuild of a patch-pinned tag when majors are refused",
			current:     "v1.2.3-202612210809",
			tags:        []string{"v1.2.3-202612280809", "v1.3.0-202612280809", "1.2.4-202612280809"},
			allowMajors: false,
			want:        "v1.2.3-202612280809",
		},
		{
			name:    "should compare a number that is not a date as part of the suffix",
			current: "18.7-202613210809-standard",
			tags: []string{
				"18.8-202613280809-standard",
				"18.7-202613280809-standard",
				"18.9-202613210809-standard",
			},
			allowMajors: true,
			want:        "18.9-202613210809-standard",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			current, ok := imagetag.ParsePinned(testCase.current)
			require.True(t, ok)
			reversed := slices.Clone(testCase.tags)
			slices.Reverse(reversed)

			// when
			best := imagetag.BestUpgradeFor(current, testCase.tags, testCase.allowMajors)
			bestReversed := imagetag.BestUpgradeFor(current, reversed, testCase.allowMajors)

			// then -- whatever order the registry lists its tags in
			assert.Equal(t, testCase.want, best)
			assert.Equal(t, testCase.want, bestReversed)
		})
	}
}
