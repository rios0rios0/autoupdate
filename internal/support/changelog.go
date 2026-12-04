package support

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

// ChangelogFileName is the Keep a Changelog document autoupdate appends to when
// a repository does not use chlog.
const ChangelogFileName = "CHANGELOG.md"

// ChangelogPaths returns a predicate telling which repository-relative, slash-separated paths
// the changelog writers in this package write to in the repository at repoDir: CHANGELOG.md
// at the root, and, in a chlog repository, the fragments in the unreleased directory its
// .chlog.yaml names.
//
// A batch run that sends some upgrades to a pull request of their own checks what that pull
// request is about to carry against the files it was given, and every updater records what
// it changed in the changelog besides.
func ChangelogPaths(repoDir string) func(filePath string) bool {
	unreleased := ""
	if config, isChlog, err := DetectLocalChlog(repoDir); err == nil && isChlog {
		unreleased = path.Clean(config.UnreleasedPath())
	}

	return func(filePath string) bool {
		if filePath == ChangelogFileName {
			return true
		}
		return unreleased != "" && path.Dir(filePath) == unreleased
	}
}

// StagedChangelog is a changelog payload staged in a temporary file, waiting to
// be copied into a cloned repository by a generated upgrade script.
//
// Only the legacy clone-and-push flow (CreateUpdatePRs) stages a changelog:
// its script does the clone itself, so Go cannot write the file directly and
// hands the pair to bash through the CHANGELOG_FILE and CHANGELOG_DEST
// environment variables. Carrying the destination alongside the content is
// what lets the same script serve both formats: a Keep a Changelog run copies
// to CHANGELOG.md, a chlog run copies to .changes/unreleased/<fragment>.yaml.
// Every other path writes the changelog on disk after the upgrade, which is
// what lets it name the dependencies that moved.
type StagedChangelog struct {
	// TempPath is the host path holding the content, or "" when there is
	// nothing to write.
	TempPath string
	// RepoPath is the repository-relative destination, using forward slashes.
	RepoPath string
}

// IsEmpty reports whether nothing was staged, in which case the script must not
// touch the changelog at all.
func (s StagedChangelog) IsEmpty() bool {
	return s.TempPath == ""
}

// Remove deletes the temporary file. It is safe to call on an empty result.
func (s StagedChangelog) Remove() {
	if s.TempPath != "" {
		_ = os.Remove(s.TempPath)
	}
}

// Env returns the environment entries ChangelogUpdateScript reads. An empty
// result contributes nothing, which leaves CHANGELOG_FILE unset and makes the
// script skip the copy.
func (s StagedChangelog) Env() []string {
	if s.IsEmpty() {
		return nil
	}
	return []string{
		"CHANGELOG_FILE=" + s.TempPath,
		"CHANGELOG_DEST=" + s.RepoPath,
	}
}

// ChangelogUpdateScript is the bash fragment that copies a staged changelog
// into the repository the upgrade script has cloned.
//
// The destination comes from the environment rather than being hard-coded, so
// the same fragment serves both formats: a Keep a Changelog run copies over
// CHANGELOG.md, a chlog run creates a new file under the unreleased directory.
// The copy is skipped when the upgrade produced no other change, which is what
// prevents pull requests that only touch the changelog.
func ChangelogUpdateScript() string {
	return `# Update the changelog only if the upgrade produced actual changes.
# This prevents creating empty PRs that only touch the changelog.
if [ -n "${CHANGELOG_FILE:-}" ] && [ -f "$CHANGELOG_FILE" ]; then
    if [ -n "$(git status --porcelain)" ]; then
        CHANGELOG_DEST="${CHANGELOG_DEST:-` + ChangelogFileName + `}"
        echo "Updating $CHANGELOG_DEST..."
        mkdir -p "$(dirname "$CHANGELOG_DEST")"
        cp "$CHANGELOG_FILE" "$CHANGELOG_DEST"
    else
        echo "No dependency changes detected, skipping the changelog update."
    fi
fi

`
}

// LocalChangelogUpdate records the given Keep a Changelog bullet entries in a
// repository on disk. Returns true when a file was written.
//
// A repository using chlog gets one fragment per entry under its unreleased
// directory; every other repository gets the entries inserted into the
// [Unreleased] section of CHANGELOG.md, as before.
//
// An entry the repository already records as pending is dropped, whichever
// format it uses. See [newChangelogEntries] for why: autoupdate runs on a
// schedule against the same repositories, so without the check it restates
// yesterday's entry verbatim on every run. Entries that name dependencies go
// through [LocalDependencyChangelogUpdate] instead, which merges them.
func LocalChangelogUpdate(repoDir string, entries []string) bool {
	if len(entries) == 0 {
		return false
	}
	return recordLocalChangelog(repoDir, entries, nil)
}

// RemoteChangelogChanges builds the file changes that record the given entries
// in a repository reachable through the provider API, appending them to the
// change set the caller is assembling.
//
// A repository using chlog gets one added fragment per entry; every other
// repository gets an edited CHANGELOG.md. A repository with neither chlog nor a
// changelog gets nothing, leaving the change set untouched. An entry already
// recorded as pending is dropped -- see [newChangelogEntries].
func RemoteChangelogChanges(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	entries []string,
	fileChanges []entities.FileChange,
) []entities.FileChange {
	if len(entries) == 0 {
		return fileChanges
	}

	config, usesChlog, err := DetectRemoteChlog(ctx, provider, repo)
	if err != nil {
		logger.Warnf("Failed to detect chlog in %s, leaving the changelog untouched: %v",
			entities.RepoKey(repo), err)
		return fileChanges
	}

	if usesChlog {
		fresh := newChangelogEntries(
			pendingRemoteChlogEntries(ctx, provider, repo, config), entries)
		if len(fresh) == 0 {
			return fileChanges
		}

		fragments, fragErr := config.NewChlogFragments(fresh, time.Now())
		if fragErr != nil {
			logger.Warnf("Failed to build the chlog fragments: %v", fragErr)
			return fileChanges
		}
		return append(fileChanges, fragments...)
	}

	change, ok := remoteChangelogEdit(ctx, provider, repo, entries)
	if !ok {
		return fileChanges
	}
	return append(fileChanges, change)
}

// remoteChangelogEdit fetches CHANGELOG.md through the provider and returns the
// edited file. The boolean is false when the repository has no changelog, the
// fetch fails, or the insertion changed nothing.
func remoteChangelogEdit(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	entries []string,
) (entities.FileChange, bool) {
	if !provider.HasFile(ctx, repo, ChangelogFileName) {
		return entities.FileChange{}, false
	}

	content, err := provider.GetFileContent(ctx, repo, ChangelogFileName)
	if err != nil {
		logger.Warnf("Failed to read %s: %v", ChangelogFileName, err)
		return entities.FileChange{}, false
	}

	modified := insertChangelogEntries(content, entries)
	if modified == content {
		return entities.FileChange{}, false
	}

	return entities.FileChange{
		Path:       ChangelogFileName,
		Content:    modified,
		ChangeType: "edit",
	}, true
}

// StageRemoteChangelog prepares the changelog payload for a repository that has
// not been cloned yet: the current content is fetched through the provider API,
// and the generated script copies the staged file into the clone it makes
// itself. An entry the repository already records as pending is dropped -- see
// [newChangelogEntries].
//
// The caller must Remove the result once the script has run.
func StageRemoteChangelog(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
	entries []string,
) StagedChangelog {
	if len(entries) == 0 {
		return StagedChangelog{}
	}

	config, usesChlog, err := DetectRemoteChlog(ctx, provider, repo)
	if err != nil {
		logger.Warnf("Failed to detect chlog in %s, leaving the changelog untouched: %v",
			entities.RepoKey(repo), err)
		return StagedChangelog{}
	}
	if usesChlog {
		return stageChlogFragment(
			config, pendingRemoteChlogEntries(ctx, provider, repo, config), entries)
	}

	if !provider.HasFile(ctx, repo, ChangelogFileName) {
		return StagedChangelog{}
	}

	content, err := provider.GetFileContent(ctx, repo, ChangelogFileName)
	if err != nil {
		logger.Warnf("Failed to read %s: %v", ChangelogFileName, err)
		return StagedChangelog{}
	}
	return stageChangelogEdit(content, entries)
}

// stageChlogFragment writes the entries to a temporary fragment file.
//
// The script copies exactly one file, so the entries are merged into a single
// fragment. Every script-driven updater passes a single entry anyway -- the
// per-dependency wording belongs to the updaters that build the change set
// themselves -- so nothing is lost, and a multi-line body is what chlog renders
// as one bullet with its continuation lines.
func stageChlogFragment(
	config *entities.ChlogConfig,
	recorded, entries []string,
) StagedChangelog {
	fresh := newChangelogEntries(recorded, entries)
	if len(fresh) == 0 {
		return StagedChangelog{}
	}

	// The merged body is the text that actually lands in the fragment, so it is
	// checked too: an earlier run that merged the same entries filed exactly
	// this statement, and the per-entry pass above cannot see that.
	body := joinChangelogEntries(fresh)
	if len(newChangelogEntries(recorded, []string{body})) == 0 {
		return StagedChangelog{}
	}

	fragments, err := config.NewChlogFragments([]string{body}, time.Now())
	if err != nil {
		logger.Warnf("Failed to build the chlog fragment: %v", err)
		return StagedChangelog{}
	}
	if len(fragments) == 0 {
		return StagedChangelog{}
	}

	tempPath, err := writeTempChangelog(fragments[0].Content, "autoupdate-chlog-*.yaml")
	if err != nil {
		logger.Warnf("Failed to stage the chlog fragment: %v", err)
		return StagedChangelog{}
	}

	return StagedChangelog{TempPath: tempPath, RepoPath: fragments[0].Path}
}

// stageChangelogEdit writes the edited CHANGELOG.md to a temporary file. An
// insertion that changed nothing stages nothing, so the script does not produce
// a commit that only rewrites the changelog identically.
func stageChangelogEdit(content string, entries []string) StagedChangelog {
	modified := insertChangelogEntries(content, entries)
	if modified == content {
		return StagedChangelog{}
	}

	tempPath, err := writeTempChangelog(modified, "autoupdate-changelog-*.md")
	if err != nil {
		logger.Warnf("Failed to stage %s: %v", ChangelogFileName, err)
		return StagedChangelog{}
	}

	return StagedChangelog{TempPath: tempPath, RepoPath: ChangelogFileName}
}

// joinChangelogEntries collapses multiple bullets into one fragment body,
// keeping each on its own line so chlog renders them as a bullet with nested
// continuation lines.
func joinChangelogEntries(entries []string) string {
	bodies := make([]string, 0, len(entries))
	for _, entry := range entries {
		if body := entities.StripBulletPrefix(entry); body != "" {
			bodies = append(bodies, body)
		}
	}
	return strings.Join(bodies, "\n")
}

// writeTempChangelog writes content to a new temporary file and returns its path.
func writeTempChangelog(content, pattern string) (string, error) {
	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("failed to create the temporary file: %w", err)
	}

	if _, err = file.WriteString(content); err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return "", fmt.Errorf("failed to write the temporary file: %w", err)
	}
	_ = file.Close()

	return file.Name(), nil
}
