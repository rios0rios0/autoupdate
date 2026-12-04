package repositories

import (
	"context"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
)

// ChartIndexRepository reads which versions of a Helm chart a chart repository publishes.
type ChartIndexRepository interface {
	// ListChartVersions returns every version of chart the repository at repositoryURL
	// publishes, in no particular order: the entries of its `index.yaml` for an `https://`
	// repository, the tags of the chart's repository for an `oci://` one. A repository that
	// publishes no chart by that name answers an empty list and no error.
	//
	// An error means the repository could not be read -- unreachable, refusing the request,
	// answering something that is not an index -- and a caller must never read it as "there
	// is no newer version": that would turn an outage into a decision.
	ListChartVersions(ctx context.Context, repositoryURL, chart string) ([]entities.ChartVersion, error)
}
