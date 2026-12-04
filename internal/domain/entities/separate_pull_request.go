package entities

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// ErrInvalidSeparatePullRequest is returned for a separate_pull_requests entry that cannot be used.
var ErrInvalidSeparatePullRequest = errors.New("invalid separate pull request")

const (
	// MaxSeparatePullRequests is how many separate pull requests one configuration may ask for.
	// Every one is a branch and a pull request per repository and per day, so a list that grew
	// past a handful would be a configuration describing directories rather than reviews.
	MaxSeparatePullRequests = 10

	// maxSeparatePullRequestNameLength caps a name, which becomes part of a branch name.
	maxSeparatePullRequestNameLength = 40
)

// separatePullRequestNamePattern is what a name may be: lowercase letters and digits, in runs joined by
// a single `-`, `_` or `.`. Lowercase because Azure DevOps compares branch names without regard to case,
// so two names differing only in case would name one branch there.
var separatePullRequestNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*$`)

// SeparatePullRequest sends the upgrades to some of a repository's files to a pull request of their
// own.
//
// A run opens one pull request per repository, with every upgrade in it. Some files are reviewed
// differently from the rest -- the files that deploy, against the modules they deploy -- and an entry
// names them: the run then opens a second pull request for the upgrades to those files, from a branch
// of its own, and leaves them out of the first.
//
// Only the updaters that find the files they rewrite by walking the tree can be told to leave some of
// them alone (repositories.PathScoper): Terraform, Dockerfile and the CI/CD pipelines. A package
// manager upgrades a whole project at a time, so the other updaters stay in the first pull request.
type SeparatePullRequest struct {
	// Name names the pull request's branch, `<aggregate_branch_prefix><name>-<date>`, and the pull
	// request itself: lowercase letters and digits, joined by single `-`, `_` or `.`.
	Name string `yaml:"name"`

	// Paths are the files the pull request carries, relative to the repository root, matched the way
	// image_registries matches its paths: `*`, `?` and `[...]` within one directory, and a `**`
	// segment across any number of them, none included. A pattern matches a whole path, so
	// `environments/**` is every file under `environments`, and `environments` alone is only a file
	// of that name.
	Paths []string `yaml:"paths"`

	// Repositories limits the entry to the repositories these patterns match, read the way
	// `exclude_repos` reads its patterns. Empty means every repository.
	Repositories []string `yaml:"repositories"`
}

// AppliesTo reports whether the entry is for repo.
func (s SeparatePullRequest) AppliesTo(repo Repository) bool {
	if len(s.Repositories) == 0 {
		return true
	}
	matched, _ := MatchesExcludePattern(repo, s.Repositories)
	return matched
}

// Covers reports whether the file at filePath, relative to the repository root, is one the pull
// request carries.
func (s SeparatePullRequest) Covers(filePath string) bool {
	name := normalizeRepositoryPath(filePath)
	for _, pattern := range s.Paths {
		if matchPathGlob(normalizeRepositoryPath(pattern), name) {
			return true
		}
	}
	return false
}

// DirectoryPatterns returns the patterns that hold no wildcard at all, normalized. Such a pattern
// matches one file, and an operator who wrote a directory's name meant the files inside it, so a
// caller that can see the repository warns when one of them is a directory.
func (s SeparatePullRequest) DirectoryPatterns() []string {
	var literal []string
	for _, pattern := range s.Paths {
		normalized := normalizeRepositoryPath(pattern)
		if normalized != "" && !strings.ContainsAny(normalized, "*?[") {
			literal = append(literal, normalized)
		}
	}
	return literal
}

// SeparatePullRequestsFor returns the separate_pull_requests entries that apply to repo, in
// configuration order, or nothing when there are no settings at all.
func SeparatePullRequestsFor(settings *Settings, repo Repository) []SeparatePullRequest {
	if settings == nil {
		return nil
	}

	var applying []SeparatePullRequest
	for _, entry := range settings.SeparatePullRequests {
		if entry.AppliesTo(repo) {
			applying = append(applying, entry)
		}
	}
	return applying
}

// ValidateSeparatePullRequests checks every separate_pull_requests entry before a run relies on it.
//
// An entry that cannot be read is an error rather than one that matches nothing: the operator wrote
// it to keep some upgrades out of a pull request, and a typo that silently disabled it would put them
// straight back in.
func ValidateSeparatePullRequests(entries []SeparatePullRequest) error {
	if len(entries) > MaxSeparatePullRequests {
		return fmt.Errorf("%w: %d entries, at most %d are allowed",
			ErrInvalidSeparatePullRequest, len(entries), MaxSeparatePullRequests)
	}

	names := make(map[string]struct{}, len(entries))
	for i, entry := range entries {
		if err := validateSeparatePullRequest(entry); err != nil {
			return fmt.Errorf("separate_pull_requests[%d]: %w", i, err)
		}
		if _, duplicate := names[entry.Name]; duplicate {
			return fmt.Errorf("separate_pull_requests[%d]: %w: the name %q is used twice",
				i, ErrInvalidSeparatePullRequest, entry.Name)
		}
		names[entry.Name] = struct{}{}
	}
	return nil
}

// validateSeparatePullRequest checks one entry.
func validateSeparatePullRequest(entry SeparatePullRequest) error {
	if !separatePullRequestNamePattern.MatchString(entry.Name) || len(entry.Name) > maxSeparatePullRequestNameLength {
		return fmt.Errorf(
			"%w: name %q must be at most %d lowercase letters and digits, joined by single `-`, `_` or `.`",
			ErrInvalidSeparatePullRequest, entry.Name, maxSeparatePullRequestNameLength,
		)
	}

	if len(entry.Paths) == 0 {
		return fmt.Errorf("%w: %q names no paths, so it would carry nothing",
			ErrInvalidSeparatePullRequest, entry.Name)
	}
	for _, pattern := range entry.Paths {
		if err := validatePathGlob(pattern); err != nil {
			return fmt.Errorf("%w: paths pattern %q: %w", ErrInvalidSeparatePullRequest, pattern, err)
		}
	}

	for _, pattern := range entry.Repositories {
		if _, err := path.Match(strings.TrimSpace(pattern), "probe"); err != nil {
			return fmt.Errorf("%w: repositories pattern %q: %w", ErrInvalidSeparatePullRequest, pattern, err)
		}
	}

	return nil
}

// PathScope is the part of a repository one pull request of a run carries.
//
// With separate_pull_requests, a run opens a pull request for every entry that applies to the
// repository and one for the rest of it, and every file belongs to exactly one of them: the first
// entry, in configuration order, whose paths match it, or the rest when none does. So two entries
// that overlap never carry the same file, and no file is left out.
//
// The zero value is the whole repository. A run without the setting works with it, and so does
// local mode, which never splits.
type PathScope struct {
	separate []SeparatePullRequest
	name     string
}

// NewPathScope returns the scope of the pull request for the entry called name among separate, or of
// the rest of the repository when name is empty.
func NewPathScope(separate []SeparatePullRequest, name string) PathScope {
	return PathScope{separate: separate, name: name}
}

// Name names the separate pull request the scope is for; it is empty for the rest of the repository.
func (s PathScope) Name() string {
	return s.name
}

// IsWholeRepository reports whether the scope includes every file.
func (s PathScope) IsWholeRepository() bool {
	return len(s.separate) == 0
}

// Includes reports whether the file at filePath, relative to the repository root, belongs to the pull
// request the scope is for.
func (s PathScope) Includes(filePath string) bool {
	for _, entry := range s.separate {
		if entry.Covers(filePath) {
			return entry.Name == s.name
		}
	}
	return s.name == ""
}

// Filter returns the paths among filePaths the scope includes, in their order.
func (s PathScope) Filter(filePaths []string) []string {
	if s.IsWholeRepository() {
		return filePaths
	}

	included := make([]string, 0, len(filePaths))
	for _, filePath := range filePaths {
		if s.Includes(filePath) {
			included = append(included, filePath)
		}
	}
	return included
}
