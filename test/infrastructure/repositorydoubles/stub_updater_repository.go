package repositorydoubles

import (
	"context"
	"sync"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// SpyUpdaterRepository implements repositories.UpdaterRepository as a configurable spy.
// The recorder slices are guarded by mu because the run command processes
// repositories concurrently, so Detect/CreateUpdatePRs may be called from
// multiple goroutines against the same shared spy.
type SpyUpdaterRepository struct {
	mu sync.Mutex

	// --- identity ---
	UpdaterName string

	// --- Detect ---
	DetectResult  bool
	DetectedRepos []entities.Repository

	// --- CreateUpdatePRs ---
	PRs            []entities.PullRequest
	CreatePRsErr   error
	CreatePRsCalls []CreatePRsCall
	// CreatePRsErrByRepo, keyed by repository name, fails CreateUpdatePRs for the repositories it
	// names and leaves the others to PRs and CreatePRsErr, so a test can fail one repository of a
	// run and not the rest.
	CreatePRsErrByRepo map[string]error
}

// CreatePRsCall records a single invocation of CreateUpdatePRs.
type CreatePRsCall struct {
	Repo entities.Repository
	Opts entities.UpdateOptions
}

var _ repositories.UpdaterRepository = (*SpyUpdaterRepository)(nil)

func (u *SpyUpdaterRepository) Name() string { return u.UpdaterName }

func (u *SpyUpdaterRepository) Detect(
	_ context.Context, _ repositories.ProviderRepository, repo entities.Repository,
) bool {
	u.mu.Lock()
	u.DetectedRepos = append(u.DetectedRepos, repo)
	u.mu.Unlock()
	return u.DetectResult
}

func (u *SpyUpdaterRepository) CreateUpdatePRs(
	_ context.Context,
	_ repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) ([]entities.PullRequest, error) {
	u.mu.Lock()
	u.CreatePRsCalls = append(u.CreatePRsCalls, CreatePRsCall{Repo: repo, Opts: opts})
	u.mu.Unlock()
	if err, failed := u.CreatePRsErrByRepo[repo.Name]; failed {
		return nil, err
	}
	return u.PRs, u.CreatePRsErr
}

// DummyUpdaterRepository is a no-op implementation of repositories.UpdaterRepository.
type DummyUpdaterRepository struct{}

var _ repositories.UpdaterRepository = (*DummyUpdaterRepository)(nil)

func (d *DummyUpdaterRepository) Name() string { return "dummy" }

func (d *DummyUpdaterRepository) Detect(
	_ context.Context, _ repositories.ProviderRepository, _ entities.Repository,
) bool {
	return false
}

func (d *DummyUpdaterRepository) CreateUpdatePRs(
	_ context.Context,
	_ repositories.ProviderRepository,
	_ entities.Repository,
	_ entities.UpdateOptions,
) ([]entities.PullRequest, error) {
	return nil, nil
}
