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

func TestSelfUpdateControllerExecute(t *testing.T) {
	t.Parallel()

	t.Run("should return the update's failure when the self-update fails", func(t *testing.T) {
		t.Parallel()

		// given
		downloadErr := errors.New("failed to download the release")
		command := &commanddoubles.StubSelfUpdateCommand{ExecuteErr: downloadErr}
		controller := controllers.NewSelfUpdateController(command)

		// when
		err := controller.Execute(newSelfUpdateCommandLine(controller), nil)

		// then
		require.ErrorIs(t, err, downloadErr)
		assert.Equal(t, 1, command.ExecuteCallCount)
	})

	t.Run("should return no error when the self-update succeeds", func(t *testing.T) {
		t.Parallel()

		// given
		command := &commanddoubles.StubSelfUpdateCommand{}
		controller := controllers.NewSelfUpdateController(command)

		// when
		err := controller.Execute(newSelfUpdateCommandLine(controller), nil)

		// then
		require.NoError(t, err)
		assert.Equal(t, 1, command.ExecuteCallCount)
	})
}

// newSelfUpdateCommandLine is the `self-update` command line: its own flags and the root's
// --dry-run.
func newSelfUpdateCommandLine(controller *controllers.SelfUpdateController) *cobra.Command {
	cmd := &cobra.Command{Use: "self-update"}
	cmd.Flags().Bool("dry-run", false, "")
	controller.AddFlags(cmd)
	return cmd
}
