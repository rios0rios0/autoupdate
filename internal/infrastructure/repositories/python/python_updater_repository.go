package python

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/cmdrunner"
	"github.com/rios0rios0/autoupdate/internal/support"
	langPython "github.com/rios0rios0/langforge/pkg/infrastructure/languages/python"
)

const (
	// pythonVersionVar is the shell variable carrying the fetched version into
	// the generated script.
	pythonVersionVar = "PYTHON_VERSION"

	updaterName = "python"
	// runtimeName is how the runtime is spelled in log lines, commit subjects
	// and pull request text.
	runtimeName      = "Python"
	pyVersionTimeout = 15 * time.Second
	scriptFileMode   = 0o700

	// Branch name patterns for Python updates. One format is used when the
	// Python runtime version itself is being bumped; the other is used when
	// only pip dependencies are being refreshed.
	branchPyVersionFmt = "chore/upgrade-python-%s"
	branchPyDepsFmt    = "chore/upgrade-python-deps"

	// Commit/PR messages and changelog entries used across remote and local modes.
	pyCommitMsgDeps      = "chore(deps): updated Python dependencies"
	pyChangelogEntryDeps = "- changed the Python dependencies to their latest versions"

	// Toolchain identifiers. A repository is upgraded either through PDM (when
	// it is PDM-managed) or through plain pip, and the two produce different
	// commands, changelog wording and PR descriptions.
	toolchainPDM = "pdm"
	toolchainPip = "pip"
)

// defaultRunner is the package-level command runner for remote-mode functions.
var defaultRunner cmdrunner.Runner = cmdrunner.NewDefaultRunner() //nolint:gochecknoglobals // test override

// UpdaterRepository implements repositories.UpdaterRepository for Python dependencies.
// It clones the repository locally, runs pip commands to update
// dependencies, pushes the changes, and creates a PR via the provider API.
type UpdaterRepository struct {
	versionFetcher VersionFetcher
	cmdRunner      cmdrunner.Runner
}

// NewUpdaterRepository creates a new Python updater with default dependencies.
func NewUpdaterRepository() repositories.UpdaterRepository {
	return &UpdaterRepository{
		versionFetcher: NewHTTPPythonVersionFetcher(&http.Client{Timeout: pyVersionTimeout}),
		cmdRunner:      cmdrunner.NewDefaultRunner(),
	}
}

// NewUpdaterRepositoryWithDeps creates a Python updater with injected dependencies (for testing).
func NewUpdaterRepositoryWithDeps(vf VersionFetcher) repositories.UpdaterRepository {
	return &UpdaterRepository{versionFetcher: vf, cmdRunner: cmdrunner.NewDefaultRunner()}
}

func (u *UpdaterRepository) Name() string { return updaterName }

// Detect returns true if the repository has Python marker files (e.g. pyproject.toml, requirements.txt).
func (u *UpdaterRepository) Detect(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) bool {
	found, err := support.DetectRemote(ctx, &langPython.Detector{}, provider, repo)
	if err != nil {
		logger.Warnf("[python] detection error for %s/%s: %v", repo.Organization, repo.Name, err)
		return false
	}
	return found
}

// CreateUpdatePRs clones the repo, upgrades Python dependencies,
// and creates a PR.
func (u *UpdaterRepository) CreateUpdatePRs(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) ([]entities.PullRequest, error) {
	logger.Infof("[python] Processing %s/%s", repo.Organization, repo.Name)

	latestPyVersion := support.LatestVersion(
		support.VersionFeed{LogPrefix: updaterName, Runtime: runtimeName, Release: "stable Python"},
		func() (string, error) { return u.versionFetcher.FetchLatestVersion(ctx) },
	)

	vCtx := resolveVersionContext(ctx, provider, repo, latestPyVersion)

	return support.RunRemoteUpgradeRun(ctx, provider, repo, opts, support.RemoteUpgradeRun{
		LogPrefix:  updaterName,
		BranchName: vCtx.BranchName,
		DryRun:     func() { logDryRun(vCtx, repo) },
		Changelog:  changelogEntries(vCtx),
		Upgrade: func(ctx context.Context, target support.CloneTarget) (support.UpgradeOutcome, error) {
			return cloneAndUpgrade(ctx, provider, repo, vCtx, target, opts.AllowMajorUpdates)
		},
	})
}

// logDryRun logs what would happen without actually performing the upgrade.
func logDryRun(vCtx *versionContext, repo entities.Repository) {
	support.LogRemoteDryRun(updaterName, repo, support.DryRunPlan{
		Runtime:         runtimeName,
		Version:         vCtx.LatestVersion,
		UpgradesVersion: vCtx.NeedsVersionUpgrade,
		Dependencies:    "Python dependencies",
	})
}

// cloneAndUpgrade clones the repository into target, runs the upgrade script,
// and describes the pull request the upgrade earned.
func cloneAndUpgrade(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	vCtx *versionContext,
	target support.CloneTarget,
	allowMajorUpdates bool,
) (support.UpgradeOutcome, error) {
	project := detectRemoteProject(ctx, provider, repo)

	pythonBinary, err := findPythonBinary()
	if err != nil {
		return support.UpgradeOutcome{}, fmt.Errorf("python binary not found: %w", err)
	}

	result, err := upgradeRepo(ctx, upgradeParams{
		CloneTarget:   target,
		PythonVersion: vCtx.LatestVersion,
		Project:       project,
		PythonBinary:  pythonBinary,

		AllowMajorUpdates: allowMajorUpdates,
	})
	if err != nil {
		return support.UpgradeOutcome{}, fmt.Errorf("failed to upgrade: %w", err)
	}

	return support.UpgradeOutcome{
		Pushed: result.HasChanges,
		Title:  upgradeSubject(vCtx.LatestVersion, result.PythonVersionUpdated),
		Description: GeneratePRDescription(
			vCtx.LatestVersion, project.Toolchain(), result.PythonVersionUpdated,
		),
	}, nil
}

// upgradeSubject is the one-line summary of what the run changed, used as both
// the commit subject and the pull request title.
func upgradeSubject(pyVersion string, pyVersionUpdated bool) string {
	if pyVersionUpdated {
		return fmt.Sprintf(
			"chore(deps): updated Python to `%s` and dependencies",
			pyVersion,
		)
	}

	return pyCommitMsgDeps
}

// ApplyUpdates implements repositories.LocalUpdater. It runs language-specific
// Python upgrade operations on a locally cloned repository, without performing
// any git clone, branch, commit, or push operations.
func (u *UpdaterRepository) ApplyUpdates(
	ctx context.Context,
	repoDir string,
	_ repositories.ProviderRepository,
	repo entities.Repository,
	opts entities.UpdateOptions,
) (*repositories.LocalUpdateResult, error) {
	logger.Infof("[python] Processing local clone of %s/%s", repo.Organization, repo.Name)

	// resolveLocalVersionContext (from local.go) handles fetching + comparison
	vCtx := resolveLocalVersionContext(ctx, repoDir)

	project := detectLocalProject(repoDir)

	pythonBinary, binErr := findPythonBinary()
	if binErr != nil {
		return nil, fmt.Errorf("python binary not found: %w", binErr)
	}

	env := append(support.ScriptEnv(opts.ToolingDir, opts.SharedToolingDir), "PYTHON_BINARY="+pythonBinary)
	if vCtx.LatestVersion != "" {
		env = append(env, pythonVersionVar+"="+vCtx.LatestVersion)
	}

	outputStr, runErr := cmdrunner.RunScript(ctx, u.cmdRunner, cmdrunner.ScriptRun{
		Body:        buildBatchPythonScript(project, opts.AllowMajorUpdates),
		TempPattern: "autoupdate-python-local-*",
		Dir:         repoDir,
		Env:         env,
		LogPrefix:   updaterName,
		Verbose:     true,
	})
	if runErr != nil {
		return nil, runErr
	}

	pyVersionUpdated := strings.Contains(outputStr, pythonVersionVar+"_UPDATED=true")

	// Return early if the upgrade script made no filesystem changes
	if !support.HasUncommittedChanges(ctx, repoDir) {
		logger.Infof("[python] No filesystem changes detected after upgrade script")
		return nil, repositories.ErrNoUpdatesNeeded
	}

	// Record the upgrade in the repository's changelog, naming what moved.
	support.RecordObservedDependencyChanges(
		ctx, repoDir, observePackageChanges,
		changelogEntry(pyVersionUpdated, vCtx.LatestVersion, project.Toolchain()), pyChangelogSummary,
	)

	commitMsg := upgradeSubject(vCtx.LatestVersion, pyVersionUpdated)

	return &repositories.LocalUpdateResult{
		BranchName:    vCtx.BranchName,
		CommitMessage: commitMsg,
		PRTitle:       commitMsg,
		PRDescription: GeneratePRDescription(vCtx.LatestVersion, project.Toolchain(), pyVersionUpdated),
	}, nil
}

// buildBatchPythonScript generates a bash script with only language-specific
// operations (no git clone, branch, commit, or push) for the batch pipeline.
func buildBatchPythonScript(project pythonProject, allowMajorUpdates bool) string {
	var sb strings.Builder

	sb.WriteString("#!/bin/bash\n")
	sb.WriteString("set -euo pipefail\n\n")

	writePythonUpgradeCommands(&sb, upgradeParams{ //nolint:exhaustruct // only these reach the script
		Project:           project,
		AllowMajorUpdates: allowMajorUpdates,
	})
	writeEggInfoGitignore(&sb)
	writeDockerfileUpdate(&sb)

	return sb.String()
}

// --- internal types ---

type versionContext struct {
	LatestVersion       string
	NeedsVersionUpgrade bool
	BranchName          string
}

type upgradeParams struct {
	// CloneTarget identifies the repository the script clones and how it
	// authenticates against it, and carries the staged changelog.
	support.CloneTarget

	PythonVersion string
	// Project carries the manifests the repository has and the dependency
	// manager selected from them.
	Project      pythonProject
	PythonBinary string
	// AllowMajorUpdates raises the bounds pyproject.toml declares rather than
	// resolving inside them. The zero value is the restrictive case.
	AllowMajorUpdates bool
}

type upgradeResult struct {
	HasChanges           bool
	PythonVersionUpdated bool
	Toolchain            string
	Output               string
}

// pyprojectUsesPDM reports whether a pyproject.toml belongs to a PDM-managed
// project. PDM keeps its own configuration under a [tool.pdm] table, and the
// pdm-backend build backend is only ever declared by PDM projects, so either
// marker identifies the project without needing a TOML parser.
//
// Comments are discarded before matching, so a marker named only in prose does
// not select the PDM upgrade path. The table match is anchored to [tool.pdm]
// and its sub-tables so an unrelated table such as [tool.pdmx] is not mistaken
// for one of PDM's.
func pyprojectUsesPDM(content string) bool {
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(stripTOMLComment(line))
		if trimmed == "" {
			continue
		}
		if trimmed == "[tool.pdm]" || strings.HasPrefix(trimmed, "[tool.pdm.") {
			return true
		}
		if strings.Contains(trimmed, "pdm.backend") || strings.Contains(trimmed, "pdm-backend") {
			return true
		}
	}
	return false
}

// stripTOMLComment removes an inline comment from a TOML line. A '#' carried
// inside a quoted value is part of that value rather than the start of a
// comment, so quoting is tracked while scanning; basic (double-quoted) strings
// additionally honour backslash escapes, while literal (single-quoted) strings
// have none. This is a best-effort scan, which is all the marker matching above
// needs — it never has to interpret the values themselves.
func stripTOMLComment(line string) string {
	var quote rune
	escaped := false

	for i, r := range line {
		switch {
		case escaped:
			escaped = false
		case quote == '"' && r == '\\':
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '#':
			return line[:i]
		}
	}

	return line
}

// detectPDMRemote reports which of PDM's markers the remote repository carries.
// A committed pdm.lock settles the toolchain on its own, so the pyproject.toml
// is only read when there is none.
//
// hasPyproject is the caller's already-established answer for that file. A
// provider's HasFile is itself a file fetch, so re-reading a pyproject.toml the
// caller has just found to be absent would spend a second request per
// repository to learn nothing — wasted against the provider's rate limit on
// every requirements.txt-only project, which is the common pip layout. The
// pdm.lock probe still runs, so a stray lock is reported and warned about.
func detectPDMRemote(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	hasPyproject bool,
) pdmMarkers {
	markers := pdmMarkers{lock: provider.HasFile(ctx, repo, "pdm.lock")}

	if markers.lock || !hasPyproject {
		return markers
	}

	content, err := provider.GetFileContent(ctx, repo, "pyproject.toml")
	if err != nil {
		return markers
	}
	markers.declared = pyprojectUsesPDM(content)

	return markers
}

// detectPDMLocal reports which of PDM's markers a checked-out repository
// carries, using the same rules as [detectPDMRemote].
func detectPDMLocal(repoDir string) pdmMarkers {
	markers := pdmMarkers{lock: fileExists(filepath.Join(repoDir, "pdm.lock"))}

	if markers.lock {
		return markers
	}

	content, err := os.ReadFile(filepath.Clean(filepath.Join(repoDir, "pyproject.toml")))
	if err != nil {
		return markers
	}
	markers.declared = pyprojectUsesPDM(string(content))

	return markers
}

// parsePythonVersionFile extracts the Python version from a .python-version
// file content. The file typically contains just a version string like "3.12.8".
func parsePythonVersionFile(content string) string {
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return ""
}

// --- version context ---

// resolveVersionContext reads the remote .python-version to find the current
// Python version and picks the right branch-name pattern.
func resolveVersionContext(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	latestPyVersion string,
) *versionContext {
	needsVersionUpgrade := false

	if latestPyVersion != "" && provider.HasFile(ctx, repo, ".python-version") {
		content, err := provider.GetFileContent(ctx, repo, ".python-version")
		if err == nil {
			currentVersion := parsePythonVersionFile(content)
			needsVersionUpgrade = support.IsNewerVersion(currentVersion, latestPyVersion)
			logger.Infof(
				"[python] Current .python-version: %s (upgrade needed: %v)",
				currentVersion, needsVersionUpgrade,
			)
		}
	}

	branchName := branchPyDepsFmt
	if needsVersionUpgrade {
		branchName = fmt.Sprintf(branchPyVersionFmt, latestPyVersion)
	}

	return &versionContext{
		LatestVersion:       latestPyVersion,
		NeedsVersionUpgrade: needsVersionUpgrade,
		BranchName:          branchName,
	}
}

// changelogEntries renders the Keep a Changelog bullet describing the
// upgrade. The staging helpers turn it into a chlog fragment when the
// target repository uses that format instead.
func changelogEntries(vCtx *versionContext) []string {
	return []string{changelogEntry(vCtx.NeedsVersionUpgrade, vCtx.LatestVersion, toolchainPip)}
}

// changelogEntry is the generic statement for an upgrade, naming no package. It
// is what a run records when its manifests cannot be compared, and what the
// legacy clone-and-push flow records, since it never sees the upgraded tree.
func changelogEntry(pyVersionUpdated bool, pyVersion, toolchain string) string {
	if pyVersionUpdated {
		return fmt.Sprintf(
			"- changed the Python version to `%s` and updated all %s dependencies", pyVersion, toolchain,
		)
	}
	return pyChangelogEntryDeps
}

// --- clone + upgrade ---

func upgradeRepo(
	ctx context.Context,
	params upgradeParams,
) (*upgradeResult, error) {
	run, err := cmdrunner.RunUpgradeScript(ctx, defaultRunner, cmdrunner.UpgradeScriptRun{
		VersionMarker: pythonVersionVar,
		Body:          buildUpgradeScript(params, ""),
		TempPattern:   "autoupdate-python-*",
		Env:           func(repoDir string) []string { return buildEnv(params, repoDir) },
		Secrets:       []string{params.AuthToken},
	})
	if err != nil {
		return nil, err
	}

	return &upgradeResult{
		HasChanges:           run.HasChanges,
		PythonVersionUpdated: run.VersionUpdated,
		Toolchain:            params.Project.Toolchain(),
		Output:               run.Output,
	}, nil
}

func buildUpgradeScript(
	params upgradeParams,
	repoDir string,
) string {
	_ = repoDir // used via env vars in the script

	var sb strings.Builder

	sb.WriteString("#!/bin/bash\n")
	sb.WriteString("set -euo pipefail\n\n")

	// Set up git credentials based on provider, then clone onto the branch.
	writeGitAuth(&sb, params)
	sb.WriteString(support.RemoteCloneScript())

	// Python upgrade commands
	writePythonUpgradeCommands(&sb, params)

	// Keep generated build metadata out of the commit
	writeEggInfoGitignore(&sb)

	// Update Dockerfile python image tags
	writeDockerfileUpdate(&sb)

	// Copy in the staged changelog: an edited CHANGELOG.md, or a chlog
	// fragment when the target repository uses that format.
	sb.WriteString(support.ChangelogUpdateScript())

	// Check for changes and commit/push
	writeCommitAndPush(&sb)

	return sb.String()
}

func writeGitAuth(sb *strings.Builder, params upgradeParams) {
	sb.WriteString(support.GitAuthScript(params.ProviderName))
}

// writePythonVersionPin emits the .python-version rewrite, guarded so the pin
// only ever moves forwards: the feed reports the newest *stable* series, so a
// repository tracking a newer pre-release series is ahead of it and keeps its
// pin rather than being rolled back.
func writePythonVersionPin(sb *strings.Builder) {
	sb.WriteString(support.VersionPinUpdateScript(support.VersionPinUpdate{
		File:       ".python-version",
		Subject:    runtimeName,
		VersionVar: pythonVersionVar,
		CurrentVar: "CURRENT_PY_VERSION",
		ChangedVar: "PYTHON_VERSION_CHANGED",
		MarkerVar:  pythonVersionVar,
	}))
}

func writePythonUpgradeCommands(sb *strings.Builder, params upgradeParams) {
	writePythonVersionPin(sb)

	// Create virtual environment and upgrade dependencies
	sb.WriteString("# Create virtual environment for dependency upgrade\n")
	sb.WriteString("VENV_DIR=$(mktemp -d)\n")
	sb.WriteString("\"$PYTHON_BINARY\" -m venv \"$VENV_DIR\"\n")
	sb.WriteString("# shellcheck disable=SC1091\n")
	sb.WriteString("source \"$VENV_DIR/bin/activate\"\n")
	sb.WriteString("pip install --upgrade pip 2>&1 || echo \"WARNING: pip upgrade had some errors\"\n\n")

	// A PDM-managed project is upgraded exclusively through PDM: pip has no
	// view of the PDM lock file, so running both would leave the lock stale
	// while still producing the local-install artefacts pip leaves behind.
	if params.Project.UsesPDM() {
		writePDMInterpreterSnapshot(sb)
		writePDMUpgradeCommands(sb, params.AllowMajorUpdates)
		writePDMInterpreterRestore(sb)
		sb.WriteString("deactivate 2>/dev/null || true\n")
		sb.WriteString("rm -rf \"$VENV_DIR\"\n\n")
		return
	}

	writeManifestSnapshot(sb)

	if params.Project.HasRequirements {
		sb.WriteString("# Upgrade dependencies from requirements.txt\n")
		sb.WriteString("if [ -f \"requirements.txt\" ]; then\n")
		sb.WriteString("    echo \"Installing current requirements...\"\n")
		sb.WriteString("    pip install -r requirements.txt 2>&1 || echo \"WARNING: pip install had some errors\"\n\n")
		sb.WriteString("    echo \"Upgrading all packages...\"\n")
		sb.WriteString(
			"    pip install --upgrade -r requirements.txt 2>&1 || echo \"WARNING: pip upgrade had some errors\"\n\n",
		)
		sb.WriteString("    echo \"Freezing updated requirements...\"\n")
		sb.WriteString("    pip freeze | sed '/@\\s*file:\\/\\//d' > requirements.txt\n")
		sb.WriteString("fi\n\n")
	}

	if params.Project.HasPyproject {
		sb.WriteString("# Upgrade dependencies from pyproject.toml\n")
		sb.WriteString("if [ -f \"pyproject.toml\" ]; then\n")
		sb.WriteString("    echo \"Upgrading pyproject.toml dependencies...\"\n")
		sb.WriteString(
			"    pip install --upgrade . 2>&1 || echo \"WARNING: pip install --upgrade . had some errors\"\n",
		)
		sb.WriteString("    if [ -f \"requirements.txt\" ]; then\n")
		sb.WriteString("        pip freeze | sed '/@\\s*file:\\/\\//d' > requirements.txt\n")
		sb.WriteString("    fi\n")
		sb.WriteString("fi\n\n")
	}

	sb.WriteString("deactivate 2>/dev/null || true\n")
	sb.WriteString("rm -rf \"$VENV_DIR\"\n\n")

	writeManifestRestore(sb)
}

// writeManifestSnapshot records which dependency manifests the repository
// carried before the upgrade ran. It is emitted only on the pip path, and is
// read back by [writeManifestRestore].
//
// The `if` form is deliberate: `[ -f x ] && VAR=true` exits non-zero when the
// file is absent, which under `set -e` would abort the whole script.
func writeManifestSnapshot(sb *strings.Builder) {
	sb.WriteString("# Record the dependency manifests present before the upgrade.\n")
	sb.WriteString("PYPROJECT_EXISTED=false\n")
	sb.WriteString("if [ -f \"pyproject.toml\" ]; then\n")
	sb.WriteString("    PYPROJECT_EXISTED=true\n")
	sb.WriteString("fi\n")
	sb.WriteString("PDM_LOCK_EXISTED=false\n")
	sb.WriteString("if [ -f \"pdm.lock\" ]; then\n")
	sb.WriteString("    PDM_LOCK_EXISTED=true\n")
	sb.WriteString("fi\n\n")
}

// writeManifestRestore discards a dependency manifest the upgrade itself
// created. The dependency manager is chosen from the manifests a repository
// already carries, so an upgrade must never introduce a different one: a
// pyproject.toml or a pdm.lock appearing in a pip/requirements.txt repository
// would migrate it to another package manager inside what was only ever meant
// to be a dependency bump, and the pull request would carry that migration
// without anyone having asked for it.
//
// Only files that were absent before the upgrade are removed, so a manifest the
// repository owns is never touched.
func writeManifestRestore(sb *strings.Builder) {
	sb.WriteString("# Discard any dependency manifest the upgrade itself introduced, so a\n")
	sb.WriteString("# pip-managed repository is never migrated to another package manager.\n")
	sb.WriteString("if [ \"$PYPROJECT_EXISTED\" = \"false\" ] && [ -f \"pyproject.toml\" ]; then\n")
	sb.WriteString(
		"    echo \"WARNING: the upgrade created pyproject.toml in a pip-managed repository, removing it\"\n",
	)
	sb.WriteString("    rm -f \"pyproject.toml\"\n")
	sb.WriteString("fi\n")
	sb.WriteString("if [ \"$PDM_LOCK_EXISTED\" = \"false\" ] && [ -f \"pdm.lock\" ]; then\n")
	sb.WriteString("    echo \"WARNING: the upgrade created pdm.lock in a pip-managed repository, removing it\"\n")
	sb.WriteString("    rm -f \"pdm.lock\"\n")
	sb.WriteString("fi\n\n")
}

// writePDMUpgradeCommands emits the upgrade step for a PDM-managed project.
//
// `--no-sync` keeps the run to a dependency resolution: the updated pdm.lock is
// the only artefact worth committing, and skipping the sync also avoids
// building the project locally — the build is what leaves a *.egg-info
// directory behind for `git add -A` to sweep into the commit.
//
// The `-G :all` form covers every optional-dependency group; projects that
// declare none reject it, so the plain form is retried before giving up.
// writePDMUpgradeCommands emits the PDM upgrade.
//
// Without --unconstrained, `pdm update` resolves inside the constraints
// pyproject.toml already declares, so a caret or tilde bound keeps the project
// on its current major however allow_major_updates is set. --unconstrained is
// PDM's own way of raising those bounds, which makes it the direct counterpart
// of Dart's --major-versions and npm-check-updates.
func writePDMUpgradeCommands(sb *strings.Builder, allowMajorUpdates bool) {
	unconstrained := ""
	if allowMajorUpdates {
		unconstrained = " --unconstrained"
	}

	sb.WriteString("# Upgrade dependencies with PDM (project is PDM-managed)\n")
	sb.WriteString("if ! command -v pdm > /dev/null 2>&1; then\n")
	sb.WriteString("    echo \"Installing PDM into the temporary virtual environment...\"\n")
	sb.WriteString("    pip install --upgrade pdm 2>&1 || echo \"WARNING: PDM installation had some errors\"\n")
	sb.WriteString("fi\n")
	fmt.Fprintf(sb, "echo \"Running pdm update%s...\"\n", unconstrained)
	// The -G :all form is tried first and falls back, so both variants carry the
	// flag: dropping it from the fallback would silently downgrade the upgrade
	// on exactly the projects where the first form fails.
	fmt.Fprintf(sb, "pdm update --update-all --no-sync -G :all%s 2>&1 \\\n", unconstrained)
	fmt.Fprintf(sb, "    || pdm update --update-all --no-sync%s 2>&1 \\\n", unconstrained)
	sb.WriteString("    || echo \"WARNING: pdm update had some errors (continuing anyway)\"\n\n")
}

// writePDMInterpreterSnapshot records `.pdm-python` as the repository has it before PDM
// runs, and [writePDMInterpreterRestore] puts it back afterwards.
//
// `.pdm-python` is where PDM saves the interpreter it picked for a project, and PDM's own
// documentation says it is not to be committed. PDM writes it whenever it picks one
// itself. When the interpreter this script activated does not satisfy the project's
// `requires-python` -- a project pinning an older minor, such as `==3.11.*`, on a runner
// whose `python3` is newer -- PDM creates a virtual environment inside the project and
// points the file at it: a path into this run's clone, which no other machine has and
// `git add -A` would commit. What the file says depends on the machine running the
// upgrade, never on the project.
//
// The file is copied rather than only checked for. A repository that already tracks it
// would otherwise have it rewritten with a new temporary path on every run, which alone
// is enough to open a pull request. Only a regular file is copied; anything else at that
// path is left exactly as it is.
func writePDMInterpreterSnapshot(sb *strings.Builder) {
	sb.WriteString("# Record .pdm-python, PDM's record of the interpreter it picked, as the repository has it.\n")
	sb.WriteString("PDM_PYTHON_EXISTED=false\n")
	sb.WriteString("PDM_PYTHON_SNAPSHOT=\"\"\n")
	sb.WriteString("if [ -e \".pdm-python\" ] || [ -L \".pdm-python\" ]; then\n")
	sb.WriteString("    PDM_PYTHON_EXISTED=true\n")
	sb.WriteString("    if [ -f \".pdm-python\" ]; then\n")
	sb.WriteString("        PDM_PYTHON_SNAPSHOT=$(mktemp)\n")
	sb.WriteString("        cp \".pdm-python\" \"$PDM_PYTHON_SNAPSHOT\"\n")
	sb.WriteString("    fi\n")
	sb.WriteString("fi\n\n")
}

// writePDMInterpreterRestore leaves `.pdm-python` byte for byte as
// [writePDMInterpreterSnapshot] found it: the recorded contents are written back, and a
// file the upgrade created is removed. A file that existed is never removed, so a
// developer's own selection survives `autoupdate .` too.
func writePDMInterpreterRestore(sb *strings.Builder) {
	sb.WriteString("# Leave .pdm-python as it was: what PDM wrote names an interpreter on this machine only.\n")
	sb.WriteString("if [ -n \"$PDM_PYTHON_SNAPSHOT\" ]; then\n")
	sb.WriteString("    if ! cmp -s \"$PDM_PYTHON_SNAPSHOT\" \".pdm-python\"; then\n")
	sb.WriteString("        echo \"Restoring .pdm-python, which PDM rewrote during the upgrade\"\n")
	sb.WriteString("    fi\n")
	sb.WriteString("    cat \"$PDM_PYTHON_SNAPSHOT\" > \".pdm-python\"\n")
	sb.WriteString("    rm -f \"$PDM_PYTHON_SNAPSHOT\"\n")
	sb.WriteString(
		"elif [ \"$PDM_PYTHON_EXISTED\" = \"false\" ] && { [ -e \".pdm-python\" ] || [ -L \".pdm-python\" ]; }; then\n",
	)
	sb.WriteString("    echo \"Removing .pdm-python, which PDM created during the upgrade\"\n")
	sb.WriteString("    rm -f \".pdm-python\"\n")
	sb.WriteString("fi\n\n")
}

// writeEggInfoGitignore appends the setuptools build-metadata pattern to
// .gitignore when the upgrade left an *.egg-info directory behind. Those files
// are generated, so without the entry they are untracked-but-not-ignored and
// the `git add -A` further down commits them as though they were a dependency
// change. The entry is only added when such a directory actually exists, so
// repositories that never build the project keep their .gitignore untouched.
func writeEggInfoGitignore(sb *strings.Builder) {
	sb.WriteString("# Ignore setuptools build metadata so it is never committed as a change.\n")
	sb.WriteString("if ls -d ./*.egg-info > /dev/null 2>&1; then\n")
	sb.WriteString("    if ! grep -qE '^\\*\\.egg-info/?$' .gitignore 2>/dev/null; then\n")
	sb.WriteString("        echo \"Adding *.egg-info/ to .gitignore...\"\n")
	// A .gitignore whose last line lacks a trailing newline would otherwise
	// have the new pattern appended onto the end of that line.
	sb.WriteString("        if [ -s .gitignore ] && [ -n \"$(tail -c1 .gitignore)\" ]; then\n")
	sb.WriteString("            echo \"\" >> .gitignore\n")
	sb.WriteString("        fi\n")
	sb.WriteString("        echo \"*.egg-info/\" >> .gitignore\n")
	sb.WriteString("    fi\n")
	sb.WriteString("fi\n\n")
}

func writeDockerfileUpdate(sb *strings.Builder) {
	sb.WriteString(support.DockerfileTagUpdateScript(support.DockerfileTagUpdate{
		ChangedVar: "PYTHON_VERSION_CHANGED",
		VersionVar: pythonVersionVar,
		Subject:    runtimeName,
		Images:     []support.DockerfileImage{{Name: updaterName}},
	}))
}

func writeCommitAndPush(sb *strings.Builder) {
	sb.WriteString(support.CommitAndPushScript(support.CommitAndPush{
		UpgradedWhen: `[ "$PYTHON_VERSION_CHANGED" = "true" ]`,
		UpgradeMessage: "chore(deps): upgraded Python to `$PYTHON_VERSION` " +
			"and updated all dependencies",
		DepsMessage: pyCommitMsgDeps,
	}))
}

func buildEnv(params upgradeParams, repoDir string) []string {
	env := append(support.CloneEnv(params.CloneTarget, repoDir),
		"PYTHON_BINARY="+params.PythonBinary,
	)
	if params.PythonVersion != "" {
		env = append(env, pythonVersionVar+"="+params.PythonVersion)
	}

	return env
}

func findPythonBinary() (string, error) {
	// Try python3 first, then python
	for _, name := range []string{"python3", "python"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}

	commonPaths := []string{
		"/usr/bin/python3",
		"/usr/local/bin/python3",
		"/usr/bin/python",
		"/usr/local/bin/python",
	}

	home, _ := os.UserHomeDir()
	if home != "" {
		commonPaths = append(commonPaths,
			filepath.Join(home, ".pyenv", "shims", "python3"),
			filepath.Join(home, ".pyenv", "shims", "python"),
		)
	}

	for _, p := range commonPaths {
		if _, statErr := os.Stat(p); statErr == nil {
			return p, nil
		}
	}

	return "", errors.New("python binary not found in PATH or common locations")
}

// GeneratePRDescription builds a markdown PR description for a Python
// dependency upgrade. Exported so that the local-mode CLI handler can
// reuse the same description format. The toolchain ("pdm" or "pip") selects
// the commands and the review target named in the body, so the description
// always reports what the run actually did.
func GeneratePRDescription(pyVersion, toolchain string, pyVersionUpdated bool) string {
	var sb strings.Builder
	sb.WriteString("## Summary\n\n")
	if pyVersionUpdated {
		sb.WriteString(
			"This PR upgrades the Python version to **" + pyVersion +
				"** and updates all " + toolchain + " dependencies.\n\n",
		)
	} else {
		sb.WriteString(
			"This PR updates all Python " + toolchain + " dependencies to their latest versions.\n\n",
		)
	}
	sb.WriteString("### Changes\n\n")
	if pyVersionUpdated {
		sb.WriteString("- Updated `.python-version` to `" + pyVersion + "`\n")
	}
	if toolchain == toolchainPDM {
		sb.WriteString("- Ran `pdm update --update-all --no-sync` to resolve the latest dependency versions\n")
	} else {
		sb.WriteString("- Ran `pip install --upgrade -r requirements.txt` to update all dependencies\n")
		sb.WriteString("- Ran `pip freeze` to capture updated versions\n")
	}
	sb.WriteString("\n### Review Checklist\n\n")
	sb.WriteString("- [ ] Verify build passes\n")
	sb.WriteString("- [ ] Verify tests pass\n")
	if toolchain == toolchainPDM {
		sb.WriteString("- [ ] Review dependency changes in `pdm.lock`\n")
	} else {
		sb.WriteString("- [ ] Review dependency changes in `requirements.txt`\n")
	}
	sb.WriteString("\n---\n")
	sb.WriteString("*This PR was automatically created by [autoupdate](https://github.com/rios0rios0/autoupdate)*\n")
	return sb.String()
}
