package dockerfile_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/dockerfile"
)

func TestCompareDebVersions(t *testing.T) {
	t.Parallel()

	// Every row was checked against `dpkg --compare-versions`. The first rows
	// are the epoch, upstream and revision cases of dpkg's own test suite; the
	// tilde rows are the ordering example of the Debian Policy Manual (5.6.12):
	// `~~` < `~~a` < `~` < the empty part < `a`.
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{name: "equal versions", a: "0:0-0", b: "0:0-0", want: 0},
		{name: "epoch difference", a: "0:0-0", b: "1:0-0", want: -1},
		{name: "upstream difference", a: "0:0-0", b: "0:1-0", want: -1},
		{name: "revision difference", a: "0:0-0", b: "0:0-1", want: -1},
		{name: "missing revision equals zero", a: "1.0", b: "1.0-0", want: 0},
		{name: "tilde sorts before release", a: "1.0~rc1", b: "1.0", want: -1},
		{name: "double tilde before tilde letter", a: "1.0~~", b: "1.0~~a", want: -1},
		{name: "tilde letter before single tilde", a: "1.0~~a", b: "1.0~", want: -1},
		{name: "tilde before end", a: "1.0~", b: "1.0", want: -1},
		{name: "end before letter", a: "1.0", b: "1.0a", want: -1},
		{name: "letter before other characters", a: "1.0a", b: "1.0+", want: -1},
		{name: "numbers compare numerically", a: "1.2", b: "1.10", want: -1},
		{name: "leading zeros are ignored", a: "1.002", b: "1.2", want: 0},
		{name: "epoch wins over upstream", a: "1:1.0", b: "2.0", want: 1},
		{name: "higher epoch wins", a: "2:0.1", b: "1:9.9", want: 1},
		{name: "revisions compare", a: "1.0-1", b: "1.0-2", want: -1},
		{name: "longer revision is newer", a: "1.0-1", b: "1.0-1.1", want: -1},
		{name: "plus suffix is newer", a: "1.0+dfsg-1", b: "1.0-1", want: 1},
		{name: "backport sorts before release", a: "1.0-1~bpo12+1", b: "1.0-1", want: -1},
		{name: "two-digit minor", a: "5:27.9.0-1~debian.12~bookworm", b: "5:27.10.1-1~debian.12~bookworm", want: -1},
		{
			name: "missing epoch is lower",
			a:    "27.1.2-1~debian.12~bookworm",
			b:    "5:27.1.2-1~debian.12~bookworm",
			want: -1,
		},
		{name: "security update suffix", a: "7.88.1-10+deb12u5", b: "7.88.1-10+deb12u15", want: -1},
		{name: "tilde in a later release", a: "20230311", b: "20250419~deb12u2", want: -1},
		{name: "letters in a revision", a: "1.7.1-3build1", b: "1.7.1-3ubuntu0.24.04.3", want: -1},
		{name: "tilde after letter", a: "1.0a~", b: "1.0a", want: -1},
	}

	for _, test := range tests {
		t.Run("should order "+test.name, func(t *testing.T) {
			t.Parallel()

			// given
			a, b := test.a, test.b

			// when
			forward, forwardValid := dockerfile.CompareDebVersions(a, b)
			backward, backwardValid := dockerfile.CompareDebVersions(b, a)

			// then
			require.True(t, forwardValid)
			require.True(t, backwardValid)
			assert.Equal(t, test.want, sign(forward))
			assert.Equal(t, -test.want, sign(backward))
		})
	}

	t.Run("should refuse versions dpkg would not accept", func(t *testing.T) {
		t.Parallel()

		for _, version := range []string{"a1.0", "x:1.0", "1.0-", "", ":1.0"} {
			// given / when
			_, valid := dockerfile.CompareDebVersions(version, "1.0")

			// then
			assert.False(t, valid, version)
		}
	})
}

func sign(value int) int {
	switch {
	case value < 0:
		return -1
	case value > 0:
		return 1
	default:
		return 0
	}
}
