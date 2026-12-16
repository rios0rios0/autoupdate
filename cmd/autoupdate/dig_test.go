package main

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal"
	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

func TestInjectApp(t *testing.T) {
	t.Parallel()

	t.Run("should build both roots from one container", func(t *testing.T) {
		t.Parallel()

		// given / when
		appContext, localController := injectApp()

		// then
		require.NotNil(t, appContext)
		require.NotNil(t, localController)
		assert.NotEmpty(t, appContext.GetControllers())
	})
}

func TestBuildRootCommand(t *testing.T) {
	t.Parallel()

	t.Run("should create the root command with its persistent flags", func(t *testing.T) {
		t.Parallel()

		// given
		_, localController := injectApp()

		// when
		cmd := buildRootCommand(localController)

		// then
		require.NotNil(t, cmd)
		assert.Equal(t, "autoupdate [path]", cmd.Use)
		assert.NotNil(t, cmd.PersistentFlags().Lookup("config"))
		assert.NotNil(t, cmd.PersistentFlags().Lookup("verbose"))
		assert.NotNil(t, cmd.PersistentFlags().Lookup("skip-cleanup"))
	})
}

func TestAddSubcommands(t *testing.T) {
	t.Parallel()

	t.Run("should register run, version and self-update", func(t *testing.T) {
		t.Parallel()

		// given
		appContext, localController := injectApp()
		rootCmd := buildRootCommand(localController)

		// when
		addSubcommands(rootCmd, appContext, localController)

		// then
		for _, name := range []string{"run", "version", "self-update"} {
			subCmd, _, err := rootCmd.Find([]string{name})
			require.NoError(t, err)
			require.NotNil(t, subCmd)
			assert.Equal(t, name, subCmd.Name())
		}
	})

	t.Run("should keep local hidden and deprecated", func(t *testing.T) {
		t.Parallel()

		// given -- `local` was removed, but registering nothing in its place is worse than a
		// deprecation notice: the bare word would fall through to the root command's
		// positional argument and be read as a path, so `autoupdate local` would report that
		// ./local does not exist rather than that the command is gone.
		//
		// Asserted on the command's name rather than on an error, because cobra's Find
		// returns the deepest match it has rather than failing on an unknown name.
		appContext, localController := injectApp()
		rootCmd := buildRootCommand(localController)
		addSubcommands(rootCmd, appContext, localController)

		// when
		localCmd, _, err := rootCmd.Find([]string{"local"})

		// then
		require.NoError(t, err)
		require.NotNil(t, localCmd)
		assert.Equal(t, "local", localCmd.Name())
		assert.True(t, localCmd.Hidden, "it must not appear in --help")
	})

	t.Run("should give --shard to run and to no other command", func(t *testing.T) {
		t.Parallel()

		// given
		appContext, localController := injectApp()
		rootCmd := buildRootCommand(localController)

		// when
		addSubcommands(rootCmd, appContext, localController)

		// then
		runCmd, _, err := rootCmd.Find([]string{"run"})
		require.NoError(t, err)
		assert.NotNil(t, runCmd.Flags().Lookup("shard"))
		localCmd, _, err := rootCmd.Find([]string{"local"})
		require.NoError(t, err)
		assert.Nil(t, localCmd.Flags().Lookup("shard"), "a local run has no organization to split")
		assert.Nil(t, rootCmd.Flags().Lookup("shard"))
		assert.Nil(t, rootCmd.PersistentFlags().Lookup("shard"), "no subcommand may inherit it")
	})

	t.Run("should fail run on a malformed --shard before it starts", func(t *testing.T) {
		t.Parallel()

		// given -- the missing configuration is a guard: had the value been accepted, the run
		// would stop at reading it rather than go on to the operator's providers
		appContext, localController := injectApp()
		rootCmd := buildRootCommand(localController)
		addSubcommands(rootCmd, appContext, localController)
		missingConfig := filepath.Join(t.TempDir(), "missing.yaml")
		rootCmd.SetArgs([]string{"run", "--shard", "0/4", "--config", missingConfig})
		rootCmd.SetOut(io.Discard)
		rootCmd.SetErr(io.Discard)

		// when
		err := rootCmd.Execute()

		// then
		require.ErrorIs(t, err, entities.ErrInvalidShard, "main exits non-zero on this error")
	})

	t.Run("should return a subcommand's failure without the usage when the command fails", func(t *testing.T) {
		t.Parallel()

		// given
		runErr := errors.New("the run failed with 2 error(s)")
		rootCmd, output := newRootWithFailingSubcommand(runErr, "failing")

		// when
		err := rootCmd.Execute()

		// then -- main logs it and exits non-zero; cobra adds nothing of its own
		require.ErrorIs(t, err, runErr, "main exits non-zero on this error")
		assert.Empty(t, output.String())
	})

	t.Run("should still print the usage when the command line is wrong", func(t *testing.T) {
		t.Parallel()

		// given
		rootCmd, output := newRootWithFailingSubcommand(errors.New("never reached"), "failing", "--no-such-flag")

		// when
		err := rootCmd.Execute()

		// then
		require.Error(t, err)
		assert.Contains(t, output.String(), "Usage:")
	})
}

func TestRuntimeFailure(t *testing.T) {
	t.Parallel()

	t.Run("should keep cobra from printing the usage and the error when the controller failed", func(t *testing.T) {
		t.Parallel()

		// given
		command := &cobra.Command{Use: "run"}
		failure := errors.New("the run failed with 1 error(s)")

		// when
		err := runtimeFailure(command, failure)

		// then
		require.ErrorIs(t, err, failure)
		assert.True(t, command.SilenceUsage)
		assert.True(t, command.SilenceErrors)
	})

	t.Run("should leave the command as it was when the controller succeeded", func(t *testing.T) {
		t.Parallel()

		// given
		command := &cobra.Command{Use: "run"}

		// when
		err := runtimeFailure(command, nil)

		// then
		require.NoError(t, err)
		assert.False(t, command.SilenceUsage)
		assert.False(t, command.SilenceErrors)
	})
}

// failingController is a subcommand whose every run fails with err.
type failingController struct {
	use string
	err error
}

func (c failingController) GetBind() entities.ControllerBind {
	return entities.ControllerBind{Use: c.use, Short: "", Long: ""}
}

func (c failingController) Execute(*cobra.Command, []string) error { return c.err }

// newRootWithFailingSubcommand builds the root command with one subcommand, named use, that fails
// with err, given args, and returns it with the buffer everything cobra prints goes to.
func newRootWithFailingSubcommand(err error, use string, args ...string) (*cobra.Command, *bytes.Buffer) {
	_, localController := injectApp()
	rootCmd := buildRootCommand(localController)
	controllers := []entities.Controller{failingController{use: use, err: err}}
	addSubcommands(rootCmd, internal.NewAppInternal(&controllers), localController)

	output := &bytes.Buffer{}
	rootCmd.SetOut(output)
	rootCmd.SetErr(output)
	rootCmd.SetArgs(append([]string{use}, args...))
	return rootCmd, output
}
