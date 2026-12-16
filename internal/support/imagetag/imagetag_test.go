package imagetag_test

import (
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
