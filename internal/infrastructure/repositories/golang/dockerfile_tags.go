package golang

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	logger "github.com/sirupsen/logrus"
	"golang.org/x/mod/semver"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/support"
)

const (
	dockerHubTimeout      = 15 * time.Second
	dockerHubMaxPages     = 5   // fetch up to 5 pages of tags (500 tags)
	dockerHubPageSize     = 100 // Docker Hub max page size
	golangImage           = "golang"
	golangVersionMinParts = 3 // MAJOR.MINOR.PATCH after padding
)

// golangFromPattern matches the tag of an official `golang` base image in a
// Dockerfile FROM clause, e.g. `FROM golang:1.24-alpine`. Group 1 is the
// literal prefix up to and including `golang:`; group 2 is the tag; group 3 is
// an optional `@sha256:...` digest. Only the official Docker Hub `golang` image
// is matched — a registry- or namespace-qualified `.../golang:` is
// intentionally excluded because its tags cannot be verified against Docker
// Hub's `library` namespace.
var golangFromPattern = regexp.MustCompile(
	`(?im)^(FROM\s+(?:--platform=\S+\s+)?golang:)([A-Za-z0-9][A-Za-z0-9._-]*)(@[A-Za-z0-9]+:[A-Za-z0-9]+)?`,
)

// golangVersionPattern splits a golang tag into its leading version and the
// remaining suffix, e.g. `1.24.5-alpine3.20` -> (`1.24.5`, `-alpine3.20`).
var golangVersionPattern = regexp.MustCompile(`^(\d+(?:\.\d+)*)(.*)$`)

// golangAlpineSuffixPattern matches a suffix pinning an Alpine release, e.g.
// `-alpine3.23`. Group 1 is the Alpine major, group 2 the minor. Only these
// suffixes form a family: a tag missing from `-alpine3.23` may be published
// under `-alpine3.24`, and the two differ only in the Alpine release beneath
// the same Go toolchain. Every other suffix (`-bookworm`, `-trixie`, `-alpine`,
// Windows variants) is an opaque string the resolver never swaps for another.
var golangAlpineSuffixPattern = regexp.MustCompile(`^-alpine(\d+)\.(\d+)$`)

// golangTagLister returns the published `golang` tags from a registry. It is a
// function type so callers inject the Docker Hub adapter and tests inject a
// hand-rolled lister without touching global state.
type golangTagLister func(ctx context.Context) ([]string, error)

// onceGolangTagLister returns a lister that asks listTags at most once and
// hands every later caller the same answer, error included. A run consults
// the tag list twice -- before the upgrade script, to decide which Go version
// the builder images can carry, and after it, to rewrite them -- and both
// must see the same registry state.
func onceGolangTagLister(listTags golangTagLister) golangTagLister {
	var (
		once sync.Once
		tags []string
		err  error
	)
	return func(ctx context.Context) ([]string, error) {
		once.Do(func() { tags, err = listTags(ctx) })
		return tags, err
	}
}

// golangBuilderClause is one official `golang:` FROM clause of a Dockerfile.
type golangBuilderClause struct {
	file, tag, digest string
}

// capGoVersionToBuilders returns the Go version a run may write to go.mod:
// goVersion itself, unless an official `golang:` builder image in one of the
// repository's Dockerfiles cannot be moved to it. Such a clause is left as it
// is by the rewrite, so a go directive above the Go it ships would fail every
// image build that runs with `GOTOOLCHAIN=local` (`go.mod requires go >=
// 1.27.5 (running go 1.27.4)`). The version returned is then the lowest Go
// those clauses provide, and the script's own guard keeps the directive where
// it is when that is not newer. When the tag list cannot be fetched no clause
// can be verified, so every pinned clause below goVersion caps it.
//
// Lowering the version can block a clause that could reach the original one
// (`1.27.5-alpine3.23` published, `1.27.2-alpine3.23` not), so the clauses are
// judged again against each new cap until it stops moving. It only ever
// decreases, so this ends.
func capGoVersionToBuilders(
	ctx context.Context,
	repoDir, goVersion string,
	listTags golangTagLister,
) string {
	clauses := collectGolangBuilderClauses(repoDir)
	if len(clauses) == 0 {
		return goVersion
	}

	available, listErr := listTags(ctx)
	verified := listErr == nil
	if !verified {
		logger.Warnf(
			"[golang] Failed to fetch golang tags, so no builder image can be verified for Go %s: %v",
			goVersion, listErr,
		)
	}

	capped := goVersion
	for {
		lowest := capped
		for _, clause := range clauses {
			provided, blocked := blockedBuilderVersion(clause.tag, clause.digest, capped, available, verified)
			if !blocked {
				continue
			}
			logger.Warnf(
				"[golang] %s: golang:%s%s %s; leaving golang:%s unchanged "+
					"and keeping the go directive at or below Go %s, the version it provides",
				clause.file, capped, builderSuffix(clause.tag), unpublishedReason(verified), clause.tag, provided,
			)
			if semver.Compare(normalizeGoVersion(provided), normalizeGoVersion(lowest)) < 0 {
				lowest = provided
			}
		}
		if lowest == capped {
			break
		}
		capped = lowest
	}

	if capped != goVersion {
		logger.Infof(
			"[golang] Capping the Go version at %s instead of %s, so no builder image is left below go.mod",
			capped, goVersion,
		)
	}
	return capped
}

// collectGolangBuilderClauses returns every official `golang:` FROM clause in
// the Dockerfiles under repoDir.
func collectGolangBuilderClauses(repoDir string) []golangBuilderClause {
	files, err := support.WalkFilesByPredicate(repoDir, isDockerfileName)
	if err != nil {
		logger.Warnf("[golang] Failed to walk Dockerfiles: %v", err)
		return nil
	}

	var clauses []golangBuilderClause
	for _, rel := range files {
		data, readErr := os.ReadFile(filepath.Join(repoDir, rel))
		if readErr != nil {
			logger.Warnf("[golang] Failed to read %s: %v", rel, readErr)
			continue
		}
		for _, groups := range golangFromPattern.FindAllStringSubmatch(string(data), -1) {
			clauses = append(clauses, golangBuilderClause{file: rel, tag: groups[2], digest: groups[3]})
		}
	}
	return clauses
}

// unpublishedReason words why a builder tag cannot be used.
func unpublishedReason(verified bool) string {
	if verified {
		return "is not published, nor for a newer release of its family"
	}
	return "could not be verified against the registry"
}

// blockedBuilderVersion reports whether the builder pinned by tag cannot be
// moved to goVersion, and if so the Go version it provides. Clauses the
// rewrite never touches -- digest-pinned, unversioned (`latest`, `alpine`) --
// do not block. A clause already at or above goVersion does not either.
func blockedBuilderVersion(
	tag, digest, goVersion string,
	available []string,
	verified bool,
) (string, bool) {
	if digest != "" {
		return "", false
	}
	currentVersion, suffix, ok := parseGolangTag(tag)
	if !ok {
		return "", false
	}
	if semver.Compare(normalizeGoVersion(currentVersion), normalizeGoVersion(goVersion)) >= 0 {
		return "", false
	}
	if verified {
		if _, resolved := resolveGolangTag(available, goVersion, suffix); resolved {
			return "", false
		}
	}
	return providedGoVersion(currentVersion, suffix, available), true
}

// providedGoVersion returns the Go version a builder pinned at currentVersion
// with suffix actually ships. A full MAJOR.MINOR.PATCH pin ships exactly that
// version. A floating pin such as `1.27-alpine3.23` ships the newest published
// patch of that minor under the same suffix; when the tag list does not show
// one, the minor's first release (`1.27.0`) is returned, which every image of
// that minor ships at least, so the go directive stays a full version.
func providedGoVersion(currentVersion, suffix string, available []string) string {
	if strings.Count(currentVersion, ".") >= golangVersionMinParts-1 {
		return currentVersion
	}

	minor := semver.MajorMinor(normalizeGoVersion(currentVersion))
	best := strings.TrimPrefix(minor, "v") + ".0"
	for _, tag := range available {
		version, tagSuffix, ok := parseGolangTag(tag)
		if !ok || tagSuffix != suffix || strings.Count(version, ".") < golangVersionMinParts-1 {
			continue
		}
		norm := normalizeGoVersion(version)
		if semver.MajorMinor(norm) == minor && semver.Compare(norm, normalizeGoVersion(best)) > 0 {
			best = version
		}
	}
	return best
}

// builderSuffix returns the suffix of a golang tag, or "" when the tag carries
// no leading version.
func builderSuffix(tag string) string {
	_, suffix, _ := parseGolangTag(tag)
	return suffix
}

// updateDockerfileGolangTags scans every Dockerfile under repoDir and rewrites
// each official `golang:` base image to a published tag for exactly goVersion,
// verified against Docker Hub (see resolveGolangTag). A clause no published
// tag can carry to goVersion is left untouched, so the build is never pointed
// at a non-existent image; capGoVersionToBuilders, run before go.mod is
// touched, is what keeps go.mod from moving past such a clause. Returns
// whether any file was changed.
func updateDockerfileGolangTags(
	ctx context.Context,
	repoDir, goVersion string,
	listTags golangTagLister,
) (bool, error) {
	files, err := support.WalkFilesByPredicate(repoDir, isDockerfileName)
	if err != nil {
		return false, fmt.Errorf("failed to walk Dockerfiles: %w", err)
	}

	var available []string
	fetched := false
	var changes []entities.FileChange

	for _, rel := range files {
		data, readErr := os.ReadFile(filepath.Join(repoDir, rel))
		if readErr != nil {
			logger.Warnf("[golang] Failed to read %s: %v", rel, readErr)
			continue
		}
		content := string(data)
		if !golangFromPattern.MatchString(content) {
			continue
		}

		// Fetch the tag list lazily — only when a Dockerfile actually
		// references the official golang image.
		if !fetched {
			available, err = listTags(ctx)
			if err != nil {
				return false, fmt.Errorf("failed to fetch golang tags: %w", err)
			}
			fetched = true
		}

		if updated := rewriteGolangTags(content, goVersion, available, rel); updated != content {
			changes = append(changes, entities.FileChange{
				Path:       rel,
				Content:    updated,
				ChangeType: "edit",
			})
		}
	}

	if len(changes) == 0 {
		return false, nil
	}

	if writeErr := support.WriteFileChanges(repoDir, changes); writeErr != nil {
		return false, writeErr
	}
	return true, nil
}

// rewriteGolangTags replaces every official `golang:` tag in content with a
// published tag for goVersion, keeping the original suffix or moving to a
// newer suffix of its family, and never downgrading. Clauses whose target
// image does not exist are left untouched.
func rewriteGolangTags(content, goVersion string, available []string, relPath string) string {
	return golangFromPattern.ReplaceAllStringFunc(content, func(match string) string {
		groups := golangFromPattern.FindStringSubmatch(match)
		prefix, currentTag, digest := groups[1], groups[2], groups[3]

		// Skip digest-pinned images (`golang:<tag>@sha256:...`): rewriting only
		// the tag would leave the digest — which pins the exact image — pointing
		// at a different version, a misleading and effectively no-op change.
		if digest != "" {
			return match
		}

		currentVersion, suffix, ok := parseGolangTag(currentTag)
		if !ok {
			return match // not a pinned numeric tag (e.g. "latest", "alpine")
		}

		// Never downgrade: only rewrite when the target is newer than the
		// version currently pinned in the Dockerfile.
		if semver.Compare(normalizeGoVersion(goVersion), normalizeGoVersion(currentVersion)) <= 0 {
			return match
		}

		newTag, resolved := resolveGolangTag(available, goVersion, suffix)
		if !resolved {
			logger.Warnf(
				"[golang] %s: no published golang image for Go %s with suffix %q or a newer one of its family; "+
					"leaving golang:%s unchanged",
				relPath, goVersion, suffix, currentTag,
			)
			return match
		}

		logger.Infof("[golang] %s: upgrading golang:%s -> golang:%s", relPath, currentTag, newTag)
		return prefix + newTag
	})
}

// resolveGolangTag returns a published golang tag carrying exactly goVersion.
// It prefers `goVersion+suffix`. When that image is not published and suffix
// pins an Alpine release (`-alpine3.23`), it moves to the newest Alpine release
// of the same major that carries goVersion (`-alpine3.25`); it never moves to
// an older Alpine release, and no other suffix has a family to move within.
// It never resolves to a lower Go patch: a builder below the go directive the
// same run writes fails every build that runs with `GOTOOLCHAIN=local`. It
// returns ("", false) when no such tag exists, signalling the caller to leave
// the Dockerfile clause unchanged.
func resolveGolangTag(available []string, goVersion, suffix string) (string, bool) {
	desired := goVersion + suffix
	if slices.Contains(available, desired) {
		return desired, true
	}

	alpineMajor, alpineMinor, isAlpine := parseAlpineSuffix(suffix)
	if !isAlpine {
		return "", false
	}

	bestTag := ""
	bestMinor := alpineMinor
	for _, tag := range available {
		version, tagSuffix, ok := parseGolangTag(tag)
		if !ok || version != goVersion {
			continue
		}
		major, minor, tagIsAlpine := parseAlpineSuffix(tagSuffix)
		if !tagIsAlpine || major != alpineMajor || minor <= bestMinor {
			continue
		}
		bestTag, bestMinor = tag, minor
	}

	if bestTag != "" {
		return bestTag, true
	}
	return "", false
}

// parseAlpineSuffix splits an `-alpine<major>.<minor>` suffix into its
// numeric parts, compared as numbers so `3.9` sorts below `3.23`.
func parseAlpineSuffix(suffix string) (int, int, bool) {
	m := golangAlpineSuffixPattern.FindStringSubmatch(suffix)
	if m == nil {
		return 0, 0, false
	}
	major, majorErr := strconv.Atoi(m[1])
	minor, minorErr := strconv.Atoi(m[2])
	if majorErr != nil || minorErr != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// parseGolangTag splits a golang tag into its leading version and suffix,
// returning ok=false when the tag is not version-pinned (e.g. "latest").
func parseGolangTag(tag string) (string, string, bool) {
	m := golangVersionPattern.FindStringSubmatch(tag)
	if m == nil { // tag has no leading numeric version (e.g. "latest")
		return "", "", false
	}

	version, suffix := m[1], m[2]
	if !semver.IsValid(normalizeGoVersion(version)) {
		return "", "", false
	}
	return version, suffix, true
}

// normalizeGoVersion turns a bare version like "1.25" into valid semver
// ("v1.25.0") so golang.org/x/mod/semver can compare it.
func normalizeGoVersion(version string) string {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	for len(parts) < golangVersionMinParts {
		parts = append(parts, "0")
	}
	return "v" + strings.Join(parts, ".")
}

// isDockerfileName returns true if a file's base name looks like a Dockerfile.
func isDockerfileName(name string) bool {
	return name == "Dockerfile" ||
		strings.HasPrefix(name, "Dockerfile.") ||
		strings.HasSuffix(name, ".Dockerfile")
}

// --- Docker Hub tag fetching ---

type dockerHubTagResult struct {
	Name string `json:"name"`
}

type dockerHubTagsResponse struct {
	Results []dockerHubTagResult `json:"results"`
	Next    string               `json:"next"`
}

// fetchGolangTags queries Docker Hub for the published tags of the official
// `golang` image, paginating through up to dockerHubMaxPages pages.
func fetchGolangTags(ctx context.Context) ([]string, error) {
	apiURL := fmt.Sprintf(
		"https://hub.docker.com/v2/repositories/library/%s/tags/?page_size=%d&ordering=last_updated",
		golangImage, dockerHubPageSize,
	)

	client := &http.Client{Timeout: dockerHubTimeout}
	var tags []string

	for page := 0; page < dockerHubMaxPages && apiURL != ""; page++ {
		pageTags, next, err := fetchGolangTagPage(ctx, client, apiURL)
		if err != nil {
			return nil, err
		}
		tags = append(tags, pageTags...)
		apiURL = next
	}

	return tags, nil
}

// fetchGolangTagPage fetches a single page of golang tags from Docker Hub.
func fetchGolangTagPage(
	ctx context.Context,
	client *http.Client,
	apiURL string,
) ([]string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("failed to fetch tags: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	var body dockerHubTagsResponse
	if decErr := json.NewDecoder(resp.Body).Decode(&body); decErr != nil {
		return nil, "", fmt.Errorf("failed to parse tags response: %w", decErr)
	}

	tags := make([]string, 0, len(body.Results))
	for _, result := range body.Results {
		tags = append(tags, result.Name)
	}

	return tags, body.Next, nil
}
