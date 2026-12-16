package commanddoubles

import (
	"github.com/rios0rios0/autoupdate/internal/domain/commands"
)

// StubSelfUpdateCommand is a stub implementation of commands.SelfUpdate.
type StubSelfUpdateCommand struct {
	ExecuteCallCount int
	ExecuteErr       error
}

var _ commands.SelfUpdate = (*StubSelfUpdateCommand)(nil)

func (s *StubSelfUpdateCommand) Execute(_, _ bool) error {
	s.ExecuteCallCount++
	return s.ExecuteErr
}
