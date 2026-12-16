package controllers_test

import (
	"errors"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/infrastructure/controllers"
	"github.com/rios0rios0/autoupdate/test/domain/commanddoubles"
)

func TestLocalControllerExecute(t *testing.T) {
	t.Parallel()

	t.Run("should return the update's failure when the local update fails", func(t *testing.T) {
		t.Parallel()

		// given
		pushErr := errors.New("failed to push branch chore/upgrade-go-deps")
		command := &commanddoubles.StubLocalCommand{ExecuteErr: pushErr}
		controller := controllers.NewLocalControllerWithFetch(command, offlineFetch)
		repoDir := t.TempDir()

		// when
		err := controller.Execute(newLocalCommandLine(t), []string{repoDir})

		// then
		require.ErrorIs(t, err, pushErr)
		assert.Equal(t, 1, command.ExecuteCallCount)
		assert.Equal(t, repoDir, command.LastOpts.RepoDir)
	})

	t.Run("should return no error when the local update succeeds", func(t *testing.T) {
		t.Parallel()

		// given
		command := &commanddoubles.StubLocalCommand{}
		controller := controllers.NewLocalControllerWithFetch(command, offlineFetch)

		// when
		err := controller.Execute(newLocalCommandLine(t), []string{t.TempDir()})

		// then
		require.NoError(t, err)
		assert.Equal(t, 1, command.ExecuteCallCount)
	})
}

// newLocalCommandLine is a command line for local mode whose --config names a file of the test's
// own, so the operator's configuration in $HOME is never read.
func newLocalCommandLine(t *testing.T) *cobra.Command {
	t.Helper()

	cmd := &cobra.Command{Use: "autoupdate"}
	cmd.Flags().String("config", writeConfig(t, t.TempDir(), providerSettings), "")
	return cmd
}
