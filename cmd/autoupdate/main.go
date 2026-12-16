package main

import (
	"os"

	logger "github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"github.com/rios0rios0/autoupdate/internal"
	"github.com/rios0rios0/autoupdate/internal/domain/commands"
	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/controllers"
	credentialsInfra "github.com/rios0rios0/gitforge/v4/pkg/credentials/infrastructure"
	gitInfra "github.com/rios0rios0/gitforge/v4/pkg/git/infrastructure"
)

var version = "dev"

func buildRootCommand(localController *controllers.LocalController) *cobra.Command {
	//nolint:exhaustruct // Minimal Command initialization with required fields only
	cmd := &cobra.Command{
		Use:   "autoupdate [path]",
		Short: "Multi-provider dependency update engine",
		Long: `A self-hosted Dependabot alternative that automatically discovers repositories,
detects outdated dependencies across multiple ecosystems (Terraform, Go, Python, JavaScript,
Dart/Flutter, Ruby, Java, C#, Dockerfile, CI/CD pipelines),
and creates Pull Requests to upgrade them.

Supports GitHub, GitLab, and Azure DevOps as Git hosting providers.

Usage modes:
  autoupdate .              Update the current local repository
  autoupdate /path/to/repo  Update a specific local repository
  autoupdate run            Batch mode using a config file (cronjob)`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if len(args) == 0 {
				return command.Help()
			}
			return runtimeFailure(command, localController.Execute(command, args))
		},
	}

	// Global persistent flags
	cmd.PersistentFlags().StringP("config", "c", "",
		"Path to config file (default: auto-detect)")
	cmd.PersistentFlags().String("token", "",
		"Auth token for the Git provider (overrides the environment variables and the gh/az CLI)")
	cmd.PersistentFlags().Bool("dry-run", false,
		"Show what would be done without making changes")
	cmd.PersistentFlags().BoolP("verbose", "v", false,
		"Enable verbose output")
	cmd.PersistentFlags().Bool("skip-cleanup", false,
		"Keep the dated branches from previous runs instead of deleting them and closing their PRs")

	return cmd
}

func addSubcommands(
	rootCmd *cobra.Command,
	appContext *internal.AppInternal,
	localController *controllers.LocalController,
) {
	for _, controller := range appContext.GetControllers() {
		bind := controller.GetBind()
		ctrl := controller // capture for closure
		//nolint:exhaustruct // Minimal Command initialization with required fields only
		subCmd := &cobra.Command{
			Use:   bind.Use,
			Short: bind.Short,
			Long:  bind.Long,
			RunE: func(command *cobra.Command, arguments []string) error {
				return runtimeFailure(command, ctrl.Execute(command, arguments))
			},
		}

		// Add controller-specific flags
		if rc, ok := ctrl.(*controllers.RunController); ok {
			rc.AddFlags(subCmd)
		}
		if sc, ok := ctrl.(*controllers.SelfUpdateController); ok {
			sc.AddFlags(subCmd)
		}

		rootCmd.AddCommand(subCmd)
	}

	// `local` is gone, but leaving nothing in its place is worse than a deprecation notice:
	// the bare word would fall through to the root command's positional argument and be
	// treated as a path, so `autoupdate local` would report that ./local does not exist
	// rather than that the command was removed.
	//nolint:exhaustruct // Minimal Command initialization with required fields only
	localCmd := &cobra.Command{
		Use:    "local",
		Short:  "Deprecated: use 'autoupdate [path]' instead",
		Hidden: true,
		Args:   cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			logger.Warn("'local' was removed in 1.0.0, use 'autoupdate [path]' instead")
			return runtimeFailure(cmd, localController.Execute(cmd, args))
		},
	}

	rootCmd.AddCommand(localCmd)
}

// runtimeFailure hands a controller's failure to main, which logs it and exits non-zero. Cobra
// had accepted the command line before the controller ran, so the failure is no misuse of it:
// cobra is told not to answer it with the usage, nor to print it on top of main's log line.
func runtimeFailure(command *cobra.Command, err error) error {
	if err != nil {
		command.SilenceUsage = true
		command.SilenceErrors = true
	}
	return err
}

func main() {
	//nolint:exhaustruct // Minimal TextFormatter initialization with required fields only
	logger.SetFormatter(&logger.TextFormatter{
		ForceColors:   true,
		FullTimestamp: true,
	})
	if os.Getenv("DEBUG") == "true" {
		logger.SetLevel(logger.DebugLevel)
	}

	// Bridge build-time version to domain package
	commands.AutoupdateVersion = version //nolint:reassign // intentional cross-package assignment of build-time version

	// go-git never runs the ssh binary, so an SSH push would otherwise ignore the operator's
	// SSH client configuration. gitforge's transport makes every SSH connection dial the
	// HostName and Port a host alias names in ssh_config (under WSL, the Windows profile's
	// too when git runs ssh.exe), offer the keys its IdentityFile names, and verify hosts
	// against the known_hosts discovery, Windows profiles included, asking only for the host
	// key types it records.
	gitInfra.InstallSSHTransport()
	installGitLabCIServerHostReader()

	// Inject controllers via DIG
	appContext, localController := injectApp()
	cobraRoot := buildRootCommand(localController)

	// Add all subcommands
	addSubcommands(cobraRoot, appContext, localController)

	if err := cobraRoot.Execute(); err != nil {
		logger.Fatalf("Error executing 'autoupdate': %s", err)
	}
}

// installGitLabCIServerHostReader tells the settings how to learn the GitLab server
// a CI job runs on, which decides where batch mode may send CI_JOB_TOKEN: gitforge's
// GitLabCIServerHost, which reads only the job's own CI_SERVER_* variables.
func installGitLabCIServerHostReader() {
	entities.SetGitLabCIServerHostReader(func() (string, error) {
		return credentialsInfra.GitLabCIServerHost(nil)
	})
}
