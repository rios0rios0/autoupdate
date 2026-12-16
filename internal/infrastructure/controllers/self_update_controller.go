package controllers

import (
	"fmt"

	"github.com/rios0rios0/autoupdate/internal/domain/commands"
	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/spf13/cobra"
)

type SelfUpdateController struct {
	command commands.SelfUpdate
}

func NewSelfUpdateController(command commands.SelfUpdate) *SelfUpdateController {
	return &SelfUpdateController{command: command}
}

func (it *SelfUpdateController) GetBind() entities.ControllerBind {
	return entities.ControllerBind{
		Use:   "self-update",
		Short: "Update autoupdate to the latest version",
		Long:  "Download and install the latest version of autoupdate from GitHub releases.",
	}
}

// AddFlags adds the self-update-specific flags to the given Cobra command.
func (it *SelfUpdateController) AddFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("force", false, "Skip confirmation prompts")
}

// Execute runs the self-update. It returns the update's failure, so the process exits non-zero
// when the binary could not be replaced.
func (it *SelfUpdateController) Execute(cmd *cobra.Command, _ []string) error {
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	force, _ := cmd.Flags().GetBool("force")

	if err := it.command.Execute(dryRun, force); err != nil {
		return fmt.Errorf("self-update failed: %w", err)
	}
	return nil
}
