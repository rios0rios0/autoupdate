package entities

import "github.com/spf13/cobra"

// Controller is the interface that all CLI controllers must implement.
// Controllers bridge the Cobra CLI framework with domain commands.
//
// Execute returns the command's failure, which makes the process exit non-zero.
type Controller interface {
	GetBind() ControllerBind
	Execute(command *cobra.Command, arguments []string) error
}

// ControllerBind holds the Cobra command metadata for a controller.
type ControllerBind struct {
	Use   string
	Short string
	Long  string
}
