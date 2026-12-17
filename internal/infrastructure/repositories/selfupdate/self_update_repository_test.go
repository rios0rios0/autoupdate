package selfupdate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/selfupdate"
)

// repositoryRoot is the repository's root, seen from this package's directory.
func repositoryRoot() string {
	return filepath.Join("..", "..", "..", "..")
}

// installScriptValue is the value install.sh assigns to variable, read from its source, whose
// lines may end in CRLF where a Windows checkout converted them.
func installScriptValue(t *testing.T, variable string) string {
	t.Helper()
	script, err := os.ReadFile(filepath.Join(repositoryRoot(), "install.sh"))
	require.NoError(t, err)
	match := regexp.MustCompile(`(?m)^` + variable + `="([^"]*)"\r?$`).FindSubmatch(script)
	require.NotNil(t, match, "install.sh assigns no %s", variable)
	return string(match[1])
}

func TestAttestation(t *testing.T) {
	t.Parallel()

	t.Run("should trust the signer workflow install.sh trusts", func(t *testing.T) {
		t.Parallel()
		// given
		want := installScriptValue(t, "SIGNER_WORKFLOW")

		// when
		policy := selfupdate.Attestation()

		// then
		assert.Equal(t, want, policy.SignerWorkflow)
	})

	t.Run("should trust the workflow that releases autoupdate", func(t *testing.T) {
		t.Parallel()
		// given
		workflow, err := os.ReadFile(filepath.Join(repositoryRoot(), ".github", "workflows", "default.yaml"))
		require.NoError(t, err)

		// when
		policy := selfupdate.Attestation()

		// then
		assert.Contains(t, string(workflow), "uses: '"+policy.SignerWorkflow+"@")
	})

	t.Run("should expect attestation.jsonl from the release install.sh expects it from", func(t *testing.T) {
		t.Parallel()
		// given
		want := installScriptValue(t, "BUNDLED_SINCE")

		// when
		policy := selfupdate.Attestation()

		// then
		assert.Equal(t, want, policy.BundledSince)
	})
}
