package golang

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/cmdrunner"
	"github.com/rios0rios0/autoupdate/internal/support"
	langGolang "github.com/rios0rios0/langforge/pkg/infrastructure/languages/golang"
)

const (
	updaterName       = "golang"
	goVersionTimeout  = 15 * time.Second
	scriptFileMode    = 0o600 // bash reads the upgrade script by path, so it needs no execute bit
	goDirectiveFields = 2     // expected number of fields in "go <version>"

	// goVersionMarker is the variable the upgrade script spells its
	// "the go directive moved" marker after.
	goVersionMarker = "GO_VERSION"

	// Branch name patterns for Go updates. One format is used when the Go
	// version (go directive) itself is being bumped; the other is used when
	// the go directive is already at the desired version and only module
	// dependencies are being refreshed.
	branchGoVersionFmt = "chore/upgrade-go-%s"
	branchGoDepsFmt    = "chore/upgrade-go-deps"

	// Commit/PR messages and changelog entries used across remote and local modes.
	goCommitMsgDeps      = "chore(deps): updated Go module dependencies"
	goChangelogEntryDeps = "- changed the Go module dependencies to their latest versions"
)

// goBuildMemory is the memory a run sets aside for each Go build it lets run beside
// another (see AcquireBuildSlot). One package of a large generated SDK client takes the
// compiler into the gigabytes on its own, and the go command compiles one package per
// CPU at a time.
const goBuildMemory = 4 << 30

// defaultRunner is the package-level command runner for remote-mode functions.
var defaultRunner cmdrunner.Runner = cmdrunner.NewDefaultRunner() //nolint:gochecknoglobals // test override

// UpdaterRepository implements repositories.UpdaterRepository for Go module dependencies.
// It clones the repository locally, runs go commands to update
// dependencies, pushes the changes, and creates a PR via the provider API.
type UpdaterRepository struct {
	versionFetcher VersionFetcher
	cmdRunner      cmdrunner.Runner
	// builds limits the Go builds a batch run has going at once; see AcquireBuildSlot.
	builds *support.BuildSlots
	// golangTags lists the published `golang` image tags the Dockerfile builders
	// are checked against. Nil means Docker Hub.
	golangTags golangTagLister
}

var _ repositories.BuildLimiter = (*UpdaterRepository)(nil)

// NewUpdaterRepository creates a new Go updater with default dependencies.
func NewUpdaterRepository() repositories.UpdaterRepository {
	return &UpdaterRepository{
		versionFetcher: NewHTTPGoVersionFetcher(&http.Client{Timeout: goVersionTimeout}),
		cmdRunner:      cmdrunner.NewDefaultRunner(),
		builds:         newGoBuildSlots(),
	}
}

// NewUpdaterRepositoryWithDeps creates a Go updater with injected dependencies (for testing).
func NewUpdaterRepositoryWithDeps(vf VersionFetcher) repositories.UpdaterRepository {
	return &UpdaterRepository{
		versionFetcher: vf,
		cmdRunner:      cmdrunner.NewDefaultRunner(),
		builds:         newGoBuildSlots(),
	}
}

// newGoBuildSlots sizes the pool of Go builds to the machine the run is on.
func newGoBuildSlots() *support.BuildSlots {
	return support.NewBuildSlots("Go", support.BuildSlotsForMachine(goBuildMemory))
}

func (u *UpdaterRepository) Name() string { return updaterName }

// AcquireBuildSlot waits until the run may start one more Go build, and returns the
// function that frees the slot again (see repositories.BuildLimiter).
//
// Applying this updater is a build. The compile guard type-checks every module it
// upgrades (`go vet ./...`, up to three times a module), and so does every major
// migration it prepares, which compiles every package the module and its tests import.
// The go command already compiles one package per CPU, so on a small machine a second
// build beside the first gains little and needs the memory of two. Worse, modules that
// share a large dependency graph are all upgraded to the same versions: one after the
// other, the later ones find the graph compiled in the shared build cache; side by
// side, each compiles all of it. A batch run that reached several such modules at
// once took a small CI agent past its memory, until the agent stopped answering.
//
// How many may run at once follows the machine: one per goBuildMemory of the memory
// the process may use, at most one per CPU, and at least one.
func (u *UpdaterRepository) AcquireBuildSlot(ctx context.Context, repo entities.Repository) (func(), error) {
	return u.builds.Acquire(ctx, updaterName, repo)
}

// Detect returns true if the repository has Go marker files (e.g. go.mod).
// The langforge detector only inspects the repository root, so a repository
// that keeps its module in a subdirectory — such as a Terraform or
// infrastructure repository with a Go test harness nested under it — is
// detected through a full listing of go.mod files instead.
func (u *UpdaterRepository) Detect(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) bool {
	found, err := support.DetectRemote(ctx, &langGolang.Detector{}, provider, repo)
	if err != nil {
		logger.Warnf("[golang] detection error for %s/%s: %v", repo.Organization, repo.Name, err)
	}
	if found {
		return true
	}

	moduleDirs := discoverRemoteModuleDirs(ctx, provider, repo)
	if len(moduleDirs) == 0 {
		return false
	}

	logger.Infof(
		"[golang] %s/%s has no root go.mod but %d nested module(s): %s",
		repo.Organization, repo.Name, len(moduleDirs), strings.Join(moduleDirs, ", "),
	)
	return true
}

// CreateUpdatePRs clones the repo, upgrades Go version and
// dependencies, and creates a PR.
func (u *UpdaterRepository) CreateUpdatePRs(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) ([]entities.PullRequest, error) {
	logger.Infof("[golang] Processing %s/%s", repo.Organization, repo.Name)

	latestGoVersion, err := u.versionFetcher.FetchLatestVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch latest Go version: %w", err)
	}
	logger.Infof("[golang] Latest stable Go version: %s", latestGoVersion)

	vCtx := resolveVersionContext(ctx, provider, repo, latestGoVersion)

	return support.RunRemoteUpgradeRun(ctx, provider, repo, opts, support.RemoteUpgradeRun{
		LogPrefix:  updaterName,
		BranchName: vCtx.BranchName,
		DryRun:     func() { logDryRun(vCtx, repo) },
		Changelog:  changelogEntries(vCtx),
		Upgrade: func(ctx context.Context, target support.CloneTarget) (support.UpgradeOutcome, error) {
			return cloneAndUpgrade(ctx, provider, repo, vCtx, target, opts)
		},
	})
}

// logDryRun logs what would happen without actually performing the upgrade.
func logDryRun(vCtx *versionContext, repo entities.Repository) {
	if vCtx.NeedsVersionUpgrade {
		logger.Infof(
			"[golang] [DRY RUN] Would upgrade Go to %s and update deps for %s/%s",
			vCtx.LatestVersion, repo.Organization, repo.Name,
		)

		return
	}

	logger.Infof(
		"[golang] [DRY RUN] Would update Go module deps for %s/%s (already at Go %s)",
		repo.Organization, repo.Name, vCtx.LatestVersion,
	)
}

// golangTagLister returns the lister of published `golang` image tags for one
// run, asked at most once however many times the run consults it.
func (u *UpdaterRepository) golangTagLister() golangTagLister {
	if u.golangTags != nil {
		return onceGolangTagLister(u.golangTags)
	}
	return onceGolangTagLister(fetchGolangTags)
}

// rewriteDockerfileGoTags rewrites the golang base-image tags in Go, verifying
// each target tag exists on Docker Hub, instead of blindly writing the go.dev
// version -- which may not have a published image yet, or may lack the
// requested Alpine variant.
//
// Best effort by design: a Dockerfile that could not be retagged is worth a
// warning, not a failed upgrade that discards every other change in the run.
// capGoVersionToBuilders has already kept goVersion within what such a
// Dockerfile's builder can build.
func rewriteDockerfileGoTags(ctx context.Context, repoDir, goVersion string, listTags golangTagLister) {
	changed, err := updateDockerfileGolangTags(ctx, repoDir, goVersion, listTags)
	switch {
	case err != nil:
		logger.Warnf("[golang] Failed to update Dockerfile golang image tags: %v", err)
	case changed:
		logger.Infof("[golang] Updated Dockerfile golang base image tags to published tags for Go %s", goVersion)
	}
}

// ApplyUpdates implements repositories.LocalUpdater for the clone-based pipeline.
// It runs Go upgrade commands on the already-cloned repository, updates
// Dockerfiles and CHANGELOG, and returns PR metadata.
func (u *UpdaterRepository) ApplyUpdates(
	ctx context.Context,
	repoDir string,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) (*repositories.LocalUpdateResult, error) {
	logger.Infof("[golang] Processing local clone of %s/%s", repo.Organization, repo.Name)

	latestGoVersion, err := u.versionFetcher.FetchLatestVersion(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch latest Go version: %w", err)
	}
	logger.Infof("[golang] Latest stable Go version: %s", latestGoVersion)

	// Settled before the script writes go.mod: a go directive above the Go a
	// Dockerfile's builder image ships fails every build of that image.
	listTags := u.golangTagLister()
	goVersion := capGoVersionToBuilders(ctx, repoDir, latestGoVersion, listTags)

	vCtx := localResolveVersionContext(repoDir, goVersion)

	hasConfigSH := fileExistsLocally(filepath.Join(repoDir, "config.sh"))

	goBinary, goErr := findGoBinary()
	if goErr != nil {
		return nil, fmt.Errorf("go binary not found: %w", goErr)
	}

	script := buildLocalGoScript(provider.Name(), hasConfigSH, opts.AllowMajorUpdates)
	scriptPath := filepath.Join(repoDir, ".autoupdate-upgrade.sh")
	if writeErr := os.WriteFile(scriptPath, []byte(script), scriptFileMode); writeErr != nil {
		return nil, fmt.Errorf("failed to write script: %w", writeErr)
	}
	defer func() { _ = os.Remove(scriptPath) }()

	runResult, cmdErr := u.cmdRunner.Run(ctx, "bash", []string{scriptPath}, cmdrunner.RunOptions{
		Dir: repoDir,
		Env: append(support.ScriptEnv(opts.ToolingDir, opts.SharedToolingDir),
			"AUTH_TOKEN="+provider.AuthToken(),
			"GIT_HTTPS_TOKEN="+provider.AuthToken(),
			"GO_VERSION="+vCtx.LatestVersion,
			"GO_BINARY="+goBinary,
		),
	})
	outputStr := ""
	if runResult != nil {
		outputStr = support.RedactTokens(runResult.Output, provider.AuthToken())
	}
	logger.Debugf("[golang] Upgrade script output:\n%s", outputStr)

	// Remove the script before checking worktree state so it does not
	// appear as an untracked file in the git status check below.
	_ = os.Remove(scriptPath)
	if cmdErr != nil {
		return nil, fmt.Errorf("upgrade script failed: %w\nOutput:\n%s", cmdErr, outputStr)
	}

	goVersionUpdated := strings.Contains(outputStr, goVersionMarker+"_UPDATED=true")

	if goVersionUpdated {
		rewriteDockerfileGoTags(ctx, repoDir, vCtx.LatestVersion, listTags)
	}

	// Return early if the upgrade script made no filesystem changes
	if !support.HasUncommittedChanges(ctx, repoDir) {
		logger.Infof("[golang] No filesystem changes detected after upgrade script")
		return nil, repositories.ErrNoUpdatesNeeded
	}
	logger.Infof("[golang] Filesystem changes detected, proceeding with commit")

	// Record the upgrade in the repository's changelog, naming what moved.
	support.RecordObservedDependencyChanges(
		ctx, repoDir, observeModuleChanges,
		changelogEntry(goVersionUpdated, vCtx.LatestVersion), goChangelogSummary,
	)

	// The newer majors `go get -u` structurally cannot reach, and a branch
	// carrying each migration, so the reader of this pull request has something
	// to click instead of a chore to schedule. A failure anywhere in there is
	// reported on its own row rather than failing the upgrade that earned it.
	migrations := u.prepareMigrations(
		ctx, repoDir, provider, repo, opts, goBinary, hasConfigSH, outputStr,
	)

	commitMsg := goCommitMsgDeps
	prTitle := commitMsg
	if goVersionUpdated {
		commitMsg = fmt.Sprintf(
			"chore(deps): updated Go version to `%s` and dependencies",
			vCtx.LatestVersion,
		)
		prTitle = commitMsg
	}

	return &repositories.LocalUpdateResult{
		BranchName:    vCtx.BranchName,
		CommitMessage: commitMsg,
		PRTitle:       prTitle,
		PRDescription: GenerateGoPRDescription(
			vCtx.LatestVersion, hasConfigSH, goVersionUpdated, opts.AllowMajorUpdates,
			migrations,
		),
	}, nil
}

// prepareMigrations keeps the optional migration work outside the main upgrade
// lifecycle and preserves its soft-failure boundary.
func (u *UpdaterRepository) prepareMigrations(
	ctx context.Context,
	repoDir string,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
	goBinary string,
	hasConfigSH bool,
	output string,
) []MigrationPrepared {
	return prepareMigrationsForRun(ctx, migrationParams{
		RepoDir:          repoDir,
		ToolingDir:       opts.ToolingDir,
		SharedToolingDir: opts.SharedToolingDir,
		BaseBranch:       baseBranchName(support.TargetBranchRef(repo, opts)),
		ProviderName:     provider.Name(),
		Provider:         provider,
		Repo:             repo,
		AuthToken:        provider.AuthToken(),
		GoBinary:         goBinary,
		HasConfigSH:      hasConfigSH,
		Majors:           ParseMajorsAvailable(output),
		Runner:           u.cmdRunner,
		DryRun:           opts.DryRun,
	}, opts.PrepareMajorMigrations)
}

// localResolveVersionContext reads the local go.mod to determine the version
// context instead of using the provider API.
func localResolveVersionContext(repoDir, latestGoVersion string) *versionContext {
	needsVersionUpgrade := true
	needsUpgrade, sourceDir, found := resolveVersionUpgradeNeed(
		localGoModReader(repoDir),
		func() []string { return discoverLocalModuleDirs(repoDir) },
		latestGoVersion,
	)
	if !found {
		logger.Warnf("[golang] Could not read any local go.mod, assuming version upgrade")
	} else {
		needsVersionUpgrade = needsUpgrade
		logger.Infof(
			"[golang] Go version upgrade needed: %v (decided by %s)",
			needsVersionUpgrade, goModPathFor(sourceDir),
		)
	}

	branchName := branchGoDepsFmt
	if needsVersionUpgrade {
		branchName = fmt.Sprintf(branchGoVersionFmt, latestGoVersion)
	}

	return &versionContext{
		LatestVersion:       latestGoVersion,
		NeedsVersionUpgrade: needsVersionUpgrade,
		BranchName:          branchName,
	}
}

// buildLocalGoScript generates a bash script with only language-specific
// operations (no git clone, branch, commit, or push).
func buildLocalGoScript(providerName string, hasConfigSH, allowMajorUpdates bool) string {
	var sb strings.Builder

	sb.WriteString("#!/bin/bash\n")
	sb.WriteString("set -euo pipefail\n\n")

	// Set up git credentials for `go get` with private modules
	sb.WriteString(support.GitAuthScript(providerName))

	if hasConfigSH {
		sb.WriteString("echo \"Running config.sh...\"\n")
		sb.WriteString("if [ -f \"./config.sh\" ]; then\n")
		sb.WriteString("    source ./config.sh\n")
		sb.WriteString("fi\n\n")
	}

	writeGoUpgradeCommands(&sb, allowMajorUpdates)
	// Dockerfile golang image tags are rewritten in Go (registry-verified) by
	// updateDockerfileGolangTags after this script runs — see ApplyUpdates.

	return sb.String()
}

// fileExistsLocally returns true if the given path exists on the local filesystem.
func fileExistsLocally(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// cloneAndUpgrade clones the repository into target, runs the upgrade script,
// and describes the pull request the upgrade earned.
func cloneAndUpgrade(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	vCtx *versionContext,
	target support.CloneTarget,
	opts entities.UpdateOptions,
) (support.UpgradeOutcome, error) {
	hasConfigSH := provider.HasFile(ctx, repo, "config.sh")

	result, err := upgradeGoRepo(ctx, upgradeParams{
		CloneTarget: target,
		GoVersion:   vCtx.LatestVersion,
		HasConfigSH: hasConfigSH,

		AllowMajorUpdates: opts.AllowMajorUpdates,
	})
	if err != nil {
		return support.UpgradeOutcome{}, fmt.Errorf("failed to upgrade: %w", err)
	}

	return support.UpgradeOutcome{
		Pushed: result.HasChanges,
		Title:  upgradeSubject(vCtx.LatestVersion, result.GoVersionUpdated),
		Description: GenerateGoPRDescription(
			vCtx.LatestVersion, hasConfigSH, result.GoVersionUpdated, opts.AllowMajorUpdates,
			// This flow has no preparation: it pushes a branch inside the
			// upgrade script, before the provider API could be asked to hold
			// anything, so its findings are reported and nothing more.
			unpreparedMigrations(ParseMajorsAvailable(result.Output)),
		),
	}, nil
}

// upgradeSubject is the one-line summary of what the run changed, used as both
// the commit subject and the pull request title.
func upgradeSubject(goVersion string, goVersionUpdated bool) string {
	if goVersionUpdated {
		return fmt.Sprintf(
			"chore(deps): updated Go version to `%s` and dependencies",
			goVersion,
		)
	}

	return goCommitMsgDeps
}

// versionContext holds the pre-resolved Go version information and the
// branch name derived from it.  Extracted from CreateUpdatePRs to keep
// that method within the project's funlen limit.
type versionContext struct {
	LatestVersion       string
	NeedsVersionUpgrade bool
	BranchName          string
}

// resolveVersionContext reads the remote go.mod to find the current go
// directive and picks the right branch-name pattern (version-upgrade vs
// deps-only).  The latest Go version must be provided by the caller so
// that this function stays free of HTTP calls and is fully testable with
// provider test doubles.
func resolveVersionContext(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	latestGoVersion string,
) *versionContext {
	// Read the current go.mod from the remote to decide whether this is a
	// version upgrade or a deps-only refresh — before cloning. When the root
	// holds no go.mod the first nested module answers the same question.
	needsVersionUpgrade := true // safe default when go.mod cannot be read
	needsUpgrade, sourceDir, found := resolveVersionUpgradeNeed(
		func(dir string) (string, error) {
			return provider.GetFileContent(ctx, repo, goModPathFor(dir))
		},
		func() []string { return discoverRemoteModuleDirs(ctx, provider, repo) },
		latestGoVersion,
	)
	if !found {
		logger.Warnf("[golang] Could not read any remote go.mod, assuming version upgrade")
	} else {
		needsVersionUpgrade = needsUpgrade
		logger.Infof(
			"[golang] Go version upgrade needed: %v (decided by %s)",
			needsVersionUpgrade, goModPathFor(sourceDir),
		)
	}

	// Choose the branch name pattern based on the kind of change, following
	// the same dual-branch idea used by the Terraform updater.
	branchName := branchGoDepsFmt
	if needsVersionUpgrade {
		branchName = fmt.Sprintf(branchGoVersionFmt, latestGoVersion)
	}

	return &versionContext{
		LatestVersion:       latestGoVersion,
		NeedsVersionUpgrade: needsVersionUpgrade,
		BranchName:          branchName,
	}
}

// changelogEntries renders the Keep a Changelog bullet describing the upgrade.
// The staging helpers turn it into a chlog fragment when the target repository
// uses that format instead.
func changelogEntries(vCtx *versionContext) []string {
	return []string{changelogEntry(vCtx.NeedsVersionUpgrade, vCtx.LatestVersion)}
}

// changelogEntry is the generic statement for an upgrade, naming no module. It
// is what a run records when the go.mod files cannot be compared, and what the
// legacy clone-and-push flow records, since it never sees the upgraded tree.
func changelogEntry(goVersionUpdated bool, goVersion string) string {
	if goVersionUpdated {
		return fmt.Sprintf("- changed the Go version to `%s` and updated all module dependencies", goVersion)
	}
	return goChangelogEntryDeps
}

// --- internal types ---

type upgradeParams struct {
	// CloneTarget identifies the repository the script clones and how it
	// authenticates against it, and carries the staged changelog.
	support.CloneTarget

	GoVersion   string
	HasConfigSH bool
	// AllowMajorUpdates decides whether the major-version guard is emitted and
	// called at all.
	//
	// The zero value is the *restrictive* case, as on entities.UpdateOptions:
	// resolve it with entities.MajorUpdatesAllowed at the call site rather than
	// relying on a default here. cloneAndUpgrade carries opts.AllowMajorUpdates
	// through for exactly that reason.
	AllowMajorUpdates bool
}

type upgradeResult struct {
	HasChanges       bool
	GoVersionUpdated bool
	Output           string
}

// --- Go version fetching ---

type goRelease struct {
	Version string `json:"version"`
	Stable  bool   `json:"stable"`
}

// parseGoDirective extracts the version from a go.mod's "go" directive.
// For example, given content containing "go 1.25.7", it returns "1.25.7".
func parseGoDirective(goModContent string) string {
	for line := range strings.SplitSeq(goModContent, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "go ") {
			fields := strings.Fields(line)
			if len(fields) >= goDirectiveFields {
				return fields[1]
			}
		}
	}
	return ""
}

// --- clone + upgrade ---

func upgradeGoRepo(
	ctx context.Context,
	params upgradeParams,
) (*upgradeResult, error) {
	goBinary, err := findGoBinary()
	if err != nil {
		return nil, fmt.Errorf("go binary not found: %w", err)
	}

	run, runErr := cmdrunner.RunUpgradeScript(ctx, defaultRunner, cmdrunner.UpgradeScriptRun{
		VersionMarker: goVersionMarker,
		Body:          buildUpgradeScript(params, "", goBinary),
		TempPattern:   "autoupdate-go-*",
		Env:           func(repoDir string) []string { return buildEnv(params, repoDir, goBinary) },
		Secrets:       []string{params.AuthToken},
	})
	if runErr != nil {
		return nil, runErr
	}

	return &upgradeResult{
		HasChanges:       run.HasChanges,
		GoVersionUpdated: run.VersionUpdated,
		Output:           run.Output,
	}, nil
}

func buildUpgradeScript(
	params upgradeParams,
	repoDir, goBinary string,
) string {
	_ = repoDir  // used via env vars in the script
	_ = goBinary // used via env vars in the script

	var sb strings.Builder

	sb.WriteString("#!/bin/bash\n")
	sb.WriteString("set -euo pipefail\n\n")

	// Set up git credentials based on provider, then clone onto the branch.
	sb.WriteString(support.GitAuthScript(params.ProviderName))
	sb.WriteString(support.RemoteCloneScript())

	// Source config.sh if present
	if params.HasConfigSH {
		sb.WriteString("echo \"Running config.sh...\"\n")
		sb.WriteString("if [ -f \"./config.sh\" ]; then\n")
		sb.WriteString("    source ./config.sh\n")
		sb.WriteString("fi\n\n")
	}

	// Go upgrade commands
	writeGoUpgradeCommands(&sb, params.AllowMajorUpdates)

	// NOTE: Dockerfile golang image tags are no longer rewritten from bash.
	// This monolithic clone-and-push flow is legacy (the golang updater
	// implements LocalUpdater, so ApplyUpdates handles live runs and performs
	// the registry-verified Dockerfile rewrite in Go).

	// Copy in the staged changelog: an edited CHANGELOG.md, or a chlog
	// fragment when the target repository uses that format.
	sb.WriteString(support.ChangelogUpdateScript())

	// Check for changes and commit/push
	writeCommitAndPush(&sb)

	return sb.String()
}

// writeGoUpgradeCommands emits the Go upgrade commands for every module in
// the repository. A repository may declare more than one module — for example
// an infrastructure repository whose integration-test harness lives in its own
// module under a subdirectory — and `go get ./...` never crosses a module
// boundary, so each module has to be upgraded in its own directory.
func writeGoUpgradeCommands(sb *strings.Builder, allowMajorUpdates bool) {
	// Defined once, outside the per-module loop that uses them. The major guard is
	// emitted only when it will be called: an unused bash function in a generated
	// script is a thing a reader has to rule out.
	sb.WriteString(support.VersionGuardScript())
	if !allowMajorUpdates {
		sb.WriteString(support.GoMajorGuardScript())
	}
	// Emitted unconditionally, unlike the major guard: it answers a question no
	// version comparison can, so the default path -- majors allowed, major guard
	// absent -- is exactly the path that has nothing else watching it.
	sb.WriteString(support.GoCompileGuardScript())
	// Reports the majors `go get -u` structurally cannot reach, whatever
	// allow_major_updates says: that setting governs the one boundary `-u` does
	// cross, and a `/vN` path is not it.
	sb.WriteString(support.GoMajorAvailableScript())

	writeGoModuleDiscovery(sb)

	sb.WriteString("GO_VERSION_CHANGED=false\n\n")

	// The module list is fed through a heredoc rather than a pipe so the loop
	// body runs in the current shell and GO_VERSION_CHANGED survives it.
	sb.WriteString("while IFS= read -r MODULE_DIR; do\n")
	sb.WriteString("    [ -n \"$MODULE_DIR\" ] || continue\n")
	sb.WriteString("    echo \"=== Upgrading Go module in ${MODULE_DIR} ===\"\n")
	// "./" guards against a directory whose name starts with "-", which bash
	// would otherwise parse as pushd's stack-index option.
	sb.WriteString("    pushd \"./$MODULE_DIR\" > /dev/null\n\n")

	writeGoModuleUpgradeCommands(sb, allowMajorUpdates)

	sb.WriteString("    popd > /dev/null\n")
	// The delimiter is deliberately unquoted so that GO_MODULE_DIRS expands.
	sb.WriteString("done <<GO_MODULE_LIST_END\n")
	sb.WriteString("${GO_MODULE_DIRS}\n")
	sb.WriteString("GO_MODULE_LIST_END\n\n")
}

// writeGoModuleDiscovery emits the discovery of every go.mod in the checkout,
// skipping vendored trees, test fixtures and hidden directories.
func writeGoModuleDiscovery(sb *strings.Builder) {
	sb.WriteString("# Discover every Go module in the repository (root and nested).\n")
	sb.WriteString("# Unreadable subtrees make find exit non-zero; under `set -e` that would\n")
	sb.WriteString("# abort the whole upgrade, so the pipeline result is deliberately ignored\n")
	sb.WriteString("# and the modules that were found are still upgraded.\n")
	sb.WriteString("GO_MODULE_DIRS=$(find . -type f -name go.mod \\\n")
	sb.WriteString("    -not -path '*/vendor/*' \\\n")
	sb.WriteString("    -not -path '*/testdata/*' \\\n")
	sb.WriteString("    -not -path '*/node_modules/*' \\\n")
	sb.WriteString("    -not -path '*/.*/*' \\\n")
	sb.WriteString("    -exec dirname {} \\; 2>/dev/null | sed 's|^\\./||' | sort -u || true)\n")
	sb.WriteString("if [ -z \"$GO_MODULE_DIRS\" ]; then\n")
	sb.WriteString("    echo \"WARNING: no go.mod found in the repository, nothing to upgrade\"\n")
	sb.WriteString("    echo \"GO_VERSION_UPDATED=false\"\n")
	sb.WriteString("    exit 0\n")
	sb.WriteString("fi\n")
	sb.WriteString("echo \"Go modules to upgrade:\"\n")
	sb.WriteString("echo \"$GO_MODULE_DIRS\" | sed 's/^/  - /'\n\n")
}

// writeGoModuleUpgradeCommands emits the upgrade of a single module. It runs
// with the working directory already set to that module's directory, so every
// path stays module-relative.
func writeGoModuleUpgradeCommands(sb *strings.Builder, allowMajorUpdates bool) {
	// Read the current go version from go.mod and compare with the target.
	// "|| true" is required: a go.mod without a go directive makes grep exit 1,
	// which under `set -o pipefail` would abort the script and leave the
	// modules already rewritten in this run only half-upgraded. It also keeps
	// the "no directive" branch below reachable.
	sb.WriteString("    # Read current Go version from go.mod\n")
	sb.WriteString("    CURRENT_GO_VERSION=$(grep -m1 '^go ' go.mod | awk '{print $2}' || true)\n")
	sb.WriteString("    echo \"Current Go version in go.mod: ${CURRENT_GO_VERSION:-<not found>}\"\n")

	// Only update the go directive if the versions differ.
	// Use sed + redirect-and-move instead of "go mod edit -go=" to preserve
	// the full three-part version (e.g. 1.25.7) regardless of the Go binary
	// version running the script — older Go binaries normalise three-part
	// versions to two-part (1.25.7 → 1.25) which is the root cause of the bug.
	// NOTE: we avoid "sed -i" because its syntax is incompatible between
	// GNU sed (-i'') and BSD/macOS sed (-i ''). The redirect-and-move
	// pattern works identically on all POSIX systems.
	//
	// Edge cases handled:
	//   • Missing go directive — warn and let "go mod tidy" insert it later.
	//   • sed no-op (pattern didn't match) — verify the file was actually
	//     modified before setting GO_VERSION_CHANGED.
	sb.WriteString("    if [ -z \"$CURRENT_GO_VERSION\" ]; then\n")
	sb.WriteString("        echo \"WARNING: no go directive found in go.mod, skipping version update\"\n")
	sb.WriteString("        echo \"GO_VERSION_UPDATED=false\"\n")
	sb.WriteString("    elif autoupdate_version_is_newer \"$GO_VERSION\" \"$CURRENT_GO_VERSION\"; then\n")
	sb.WriteString("        echo \"Updating Go version from $CURRENT_GO_VERSION to $GO_VERSION...\"\n")
	sb.WriteString(
		"        sed \"s/^go [0-9][0-9.]*$/go ${GO_VERSION}/\" go.mod > go.mod.tmp && mv go.mod.tmp go.mod\n",
	)
	sb.WriteString("        # Verify the substitution actually took effect\n")
	sb.WriteString("        UPDATED_VERSION=$(grep -m1 '^go ' go.mod | awk '{print $2}' || true)\n")
	sb.WriteString("        if [ \"$UPDATED_VERSION\" = \"$GO_VERSION\" ]; then\n")
	sb.WriteString("            GO_VERSION_CHANGED=true\n")
	sb.WriteString("            echo \"GO_VERSION_UPDATED=true\"\n")
	sb.WriteString("        else\n")
	sb.WriteString("            echo \"WARNING: failed to update go directive (sed pattern did not match)\"\n")
	sb.WriteString("            echo \"GO_VERSION_UPDATED=false\"\n")
	sb.WriteString("        fi\n")
	sb.WriteString("    else\n")
	sb.WriteString(
		"        echo \"Keeping the go directive at $CURRENT_GO_VERSION (not older than $GO_VERSION)\"\n",
	)
	sb.WriteString("        echo \"GO_VERSION_UPDATED=false\"\n")
	sb.WriteString("    fi\n\n")

	// Snapshot the requirements before the upgrade so the major-version guard
	// below has something to compare against. See GoMajorGuardScript: `-u` will
	// not reach for a `/v2` path, but v0 and v1 share the unsuffixed one, so
	// the boundary Go itself calls compatibility-free is the one it crosses.
	//
	// Skipped entirely when majors are allowed, which is the default: there is
	// nothing to compare against if nothing will be held back.
	if !allowMajorUpdates {
		sb.WriteString("    MODULE_VERSIONS_BEFORE=\"$(mktemp)\"\n")
		sb.WriteString(
			"    autoupdate_go_module_versions go.mod > \"$MODULE_VERSIONS_BEFORE\"\n\n",
		)
	}

	// Snapshot the manifests themselves, taken here so the compile guard judges
	// the dependency change alone: the go directive above is already settled, and
	// a revert therefore keeps it. A module with no go.sum is recorded by the
	// snapshot not being there, which is how the restore knows to remove the one
	// the upgrade wrote rather than leave it behind.
	sb.WriteString("    GO_MOD_BEFORE=\"$(mktemp)\"\n")
	sb.WriteString("    GO_SUM_BEFORE=\"$(mktemp)\"\n")
	sb.WriteString("    cp go.mod \"$GO_MOD_BEFORE\"\n")
	sb.WriteString(
		"    if [ -f go.sum ]; then cp go.sum \"$GO_SUM_BEFORE\"; else rm -f \"$GO_SUM_BEFORE\"; fi\n\n",
	)

	sb.WriteString("    echo \"Running go get -u -t ./...\"\n")
	sb.WriteString(
		"    \"$GO_BINARY\" get -u -t ./... 2>&1 || " +
			"echo \"WARNING: go get -u -t had some errors (continuing anyway)\"\n\n",
	)

	sb.WriteString("    echo \"Running go mod tidy...\"\n")
	sb.WriteString(
		"    \"$GO_BINARY\" mod tidy 2>&1 || " +
			"echo \"WARNING: go mod tidy had some errors (continuing anyway)\"\n\n",
	)

	// After tidy, not before: tidy resolves the graph and can settle a
	// requirement on a different version than `go get` first wrote, so
	// comparing any earlier would read a version that is not the one shipping.
	// The guard returns non-zero when it could not resolve something, and the
	// script runs under `set -e`, so the call is branched rather than bare: a
	// guard that found a problem must report it, not abort the run before the
	// safe part of the upgrade is committed.
	if allowMajorUpdates {
		// Said out loud so a reader of the log knows the guard did not merely fail
		// to find anything -- it was not asked to look. Not an early return: the
		// Go-directive re-apply and `go mod vendor` below run either way.
		sb.WriteString(
			"    echo \"Major version upgrades are allowed; not holding any back\"\n\n",
		)
	} else {
		sb.WriteString("    echo \"Checking for major version jumps...\"\n")
		sb.WriteString("    if ! autoupdate_go_hold_major_jumps " +
			"\"$GO_BINARY\" \"$MODULE_VERSIONS_BEFORE\" go.mod; then\n")
		sb.WriteString(
			"        echo \"  WARNING: some major version jumps are unresolved (see above); " +
				"review this module before merging\"\n",
		)
		sb.WriteString("    fi\n")
		sb.WriteString("    rm -f \"$MODULE_VERSIONS_BEFORE\"\n\n")
	}

	writeGoModulePostUpgradeChecks(sb)

	// Re-apply the Go version after go mod tidy, because older Go binaries
	// may normalise the three-part version back to two-part during tidy.
	sb.WriteString("    # Re-apply Go version if go mod tidy normalised it\n")
	sb.WriteString("    AFTER_TIDY_VERSION=$(grep -m1 '^go ' go.mod | awk '{print $2}' || true)\n")
	sb.WriteString(
		"    if autoupdate_version_is_newer \"$GO_VERSION\" \"$AFTER_TIDY_VERSION\"; then\n",
	)
	sb.WriteString("        echo \"Re-applying Go version (go mod tidy changed it to $AFTER_TIDY_VERSION)...\"\n")
	sb.WriteString(
		"        sed \"s/^go [0-9][0-9.]*$/go ${GO_VERSION}/\" go.mod > go.mod.tmp && mv go.mod.tmp go.mod\n",
	)
	sb.WriteString("    fi\n\n")

	sb.WriteString("    if [ -d \"vendor\" ]; then\n")
	sb.WriteString("        echo \"Running go mod vendor...\"\n")
	sb.WriteString("        \"$GO_BINARY\" mod vendor 2>&1 || echo \"WARNING: go mod vendor had some errors\"\n")
	sb.WriteString("    fi\n\n")
}

// writeGoModulePostUpgradeChecks emits the two passes that read the module
// after `go get -u` and `go mod tidy` have settled the graph, and after the
// major hold has run its own tidy -- anything earlier would be reading a
// go.mod that is not the one being committed.
//
// Neither changes the upgrade. The first decides whether an indirect
// requirement has to be held back for the module to compile at all; the second
// only asks the registry a question.
func writeGoModulePostUpgradeChecks(sb *strings.Builder) {
	// Branched rather than bare, for the reason the major guard already is:
	// under `set -e` a bare call would abandon every module queued behind the
	// first one it failed on.
	//
	// A module it could not fix still ships, and the pull request is expected
	// to go red. That is the point -- it removes the breakage nobody chose and
	// leaves the breakage somebody has to decide about.
	sb.WriteString("    echo \"Verifying the module still compiles...\"\n")
	sb.WriteString("    if ! autoupdate_go_hold_breaking_bumps " +
		"\"$GO_BINARY\" \"$GO_MOD_BEFORE\" \"$GO_SUM_BEFORE\"; then\n")
	sb.WriteString(
		"        echo \"  WARNING: ${MODULE_DIR} does not compile with this upgrade; " +
			"the pull request will fail CI so it can be reviewed (see above)\"\n",
	)
	sb.WriteString("    fi\n")
	sb.WriteString("    rm -f \"$GO_MOD_BEFORE\" \"$GO_SUM_BEFORE\"\n\n")

	// Read against the go.mod that is actually going to be committed, so the
	// "in use" version in the report is the one the reader will find there. A
	// registry that cannot be reached costs the run a notice, never the
	// upgrade.
	sb.WriteString("    echo \"Checking for newer majors published under a different path...\"\n")
	sb.WriteString(
		"    autoupdate_go_report_new_majors \"$GO_BINARY\" go.mod \"$MODULE_DIR\" || " +
			"echo \"  WARNING: could not check for newer majors (continuing anyway)\"\n\n",
	)
}

func writeCommitAndPush(sb *strings.Builder) {
	sb.WriteString(support.CommitAndPushScript(support.CommitAndPush{
		UpgradedWhen: `[ "$GO_VERSION_CHANGED" = "true" ]`,
		UpgradeMessage: "chore(deps): upgraded Go version to `$GO_VERSION` " +
			"and updated all dependencies",
		DepsMessage: "chore(deps): updated Go module dependencies",
	}))
}

func buildEnv(params upgradeParams, repoDir, goBinary string) []string {
	return append(support.CloneEnv(params.CloneTarget, repoDir),
		"GO_VERSION="+params.GoVersion,
		"GO_BINARY="+goBinary,
	)
}

func findGoBinary() (string, error) {
	if path, err := exec.LookPath("go"); err == nil {
		return path, nil
	}

	commonPaths := []string{
		"/usr/local/go/bin/go",
		"/usr/bin/go",
		"/snap/bin/go",
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		if goBin, found := findGoBinaryInGVM(home); found {
			return goBin, nil
		}

		goenvBin := filepath.Join(home, ".goenv", "shims", "go")
		commonPaths = append(commonPaths, goenvBin)
	}

	for _, p := range commonPaths {
		if _, statErr := os.Stat(p); statErr == nil {
			return p, nil
		}
	}

	return "", errors.New("go binary not found in PATH or common locations")
}

func findGoBinaryInGVM(home string) (string, bool) {
	gvmDir := filepath.Join(home, ".gvm", "gos")

	entries, err := os.ReadDir(gvmDir)
	if err != nil {
		return "", false
	}

	for _, entry := range slices.Backward(entries) {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "go") {
			goBin := filepath.Join(gvmDir, entry.Name(), "bin", "go")
			if _, statErr := os.Stat(goBin); statErr == nil {
				return goBin, true
			}
		}
	}

	return "", false
}

// GenerateGoPRDescription builds a markdown PR description for a Go
// dependency upgrade.  Exported so that the local-mode CLI handler can
// reuse the same description format.
//
// migrations are the newer majors the run found published under a different
// module path, together with what it did about them. A caller without that
// output passes nil and the section is simply absent -- which is honest,
// because a run that did not look has nothing to report.
func GenerateGoPRDescription(
	goVersion string,
	hasConfigSH, goVersionUpdated, allowMajorUpdates bool,
	migrations []MigrationPrepared,
) string {
	var sb strings.Builder
	sb.WriteString("## Summary\n\n")
	if goVersionUpdated {
		sb.WriteString(
			"This PR upgrades the Go version to **" + goVersion + "** and updates all module dependencies.\n\n",
		)
	} else {
		sb.WriteString(
			"This PR updates all Go module dependencies (Go version is already at **" + goVersion + "**).\n\n",
		)
	}
	sb.WriteString("### Changes\n\n")
	if goVersionUpdated {
		sb.WriteString("- Updated the `go` directive to `" + goVersion + "` in every `go.mod`\n")
	}
	sb.WriteString("- Ran `go get -u -t ./...` in each module directory to update all dependencies\n")
	if allowMajorUpdates {
		sb.WriteString(
			"- Allowed major version upgrades (`allow_major_updates`, on by default), " +
				"so a dependency that moved across a major is in this diff. The checks " +
				"on this pull request are what establish whether the repository still " +
				"builds against it\n",
		)
	} else {
		sb.WriteString(
			"- Held every dependency whose major version moved at its previous version, " +
				"because `allow_major_updates` is off for this repository. A hold can " +
				"fail when an upgraded dependency requires the new major; the run log " +
				"names anything left unresolved, so check it before merging\n",
		)
	}
	sb.WriteString("- Ran `go mod tidy` in each module directory to clean up\n")
	if hasConfigSH {
		sb.WriteString("- `config.sh` was sourced before running Go commands (private package settings)\n")
	}
	writeMajorsAvailableSection(&sb, migrations)
	sb.WriteString("\n### Review Checklist\n\n")
	sb.WriteString("- [ ] Verify build passes\n")
	sb.WriteString("- [ ] Verify tests pass\n")
	sb.WriteString("- [ ] Review dependency changes in `go.sum`\n")
	sb.WriteString("\n---\n")
	sb.WriteString("*This PR was automatically created by [autoupdate](https://github.com/rios0rios0/autoupdate)*\n")
	return sb.String()
}
