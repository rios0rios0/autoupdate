package repositorydoubles

import (
	"context"
	"slices"
	"sync"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// StubChartIndexRepository implements repositories.ChartIndexRepository with canned answers,
// and records every lookup it is asked for.
type StubChartIndexRepository struct {
	mu sync.Mutex

	// Charts is what each repository publishes, by repository URL and then by chart name. A
	// repository or a chart it does not list answers an empty list, as a repository that
	// publishes no such chart does.
	Charts map[string]map[string][]entities.ChartVersion
	// Errs makes every lookup in a repository fail.
	Errs map[string]error
	// Lookups records every "<repository> <chart>" asked for, in order.
	Lookups []string
}

var _ repositories.ChartIndexRepository = (*StubChartIndexRepository)(nil)

// ListChartVersions returns the canned answer for the chart of the repository.
func (s *StubChartIndexRepository) ListChartVersions(
	_ context.Context, repositoryURL, chart string,
) ([]entities.ChartVersion, error) {
	s.mu.Lock()
	s.Lookups = append(s.Lookups, repositoryURL+" "+chart)
	s.mu.Unlock()

	if err, ok := s.Errs[repositoryURL]; ok {
		return nil, err
	}
	return slices.Clone(s.Charts[repositoryURL][chart]), nil
}
