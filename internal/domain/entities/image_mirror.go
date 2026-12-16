package entities

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// ErrInvalidImageMirror is returned for an image_mirrors rule that cannot be used.
var ErrInvalidImageMirror = errors.New("invalid image mirror rule")

// ImageMirrorRule says that the image references starting with a path prefix are served by a
// pull-through cache of another registry: `mirror/dockerhub/library/busybox:1.34` is
// `busybox:1.34` from Docker Hub, pulled through a cache the cluster reaches under that
// prefix. The tags of such a pin are read from the registry the prefix mirrors, and the pin
// keeps its prefix when it moves.
//
// The rules are the operator's, as image_registries are: they decide which hosts the run
// asks about the pins of the repositories it updates.
type ImageMirrorRule struct {
	// Prefix is the start of the references the cache serves, up to a `/`: `mirror/dockerhub`
	// or, for references written with the cache's host, `registry.example.com/cache/ghcr`.
	// It is matched against the reference as written, whole path segments only.
	Prefix string `yaml:"prefix"`

	// Registry is the host of the registry the prefix mirrors: `docker.io`, `ghcr.io`,
	// `quay.io`. The rest of the reference is the image's repository there; on Docker Hub a
	// one-segment name is an official image, under `library/`.
	Registry string `yaml:"registry"`

	// Repositories limits the rule to the repositories these patterns match, read the way
	// `exclude_repos` reads its patterns. Empty means every repository.
	Repositories []string `yaml:"repositories"`

	// Paths limits the rule to the files these patterns match, read the way image_registries
	// reads its paths. Empty means every file.
	Paths []string `yaml:"paths"`
}

// Covers reports whether the rule applies to the file at filePath in repo.
func (r ImageMirrorRule) Covers(repo Repository, filePath string) bool {
	return coversFile(r.Repositories, r.Paths, repo, filePath)
}

// Upstream returns the repository name maps to under the rule's prefix, without the prefix,
// and whether the prefix matches at all. A name the prefix spells out whole names nothing.
func (r ImageMirrorRule) Upstream(name string) (string, bool) {
	prefix := strings.Trim(r.Prefix, "/") + "/"
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok || rest == "" {
		return "", false
	}
	return rest, true
}

// ImageMirrorFor returns the first rule, in configuration order, that covers the file at
// filePath in repo and whose prefix starts name.
func ImageMirrorFor(rules []ImageMirrorRule, repo Repository, filePath, name string) (ImageMirrorRule, string, bool) {
	for _, rule := range rules {
		if !rule.Covers(repo, filePath) {
			continue
		}
		if upstream, ok := rule.Upstream(name); ok {
			return rule, upstream, true
		}
	}
	return ImageMirrorRule{}, "", false
}

// ConfiguredImageMirrors returns the operator's image_mirrors rules, or nothing when there
// are no settings at all.
func ConfiguredImageMirrors(settings *Settings) []ImageMirrorRule {
	if settings == nil {
		return nil
	}
	return settings.ImageMirrors
}

// ValidateImageMirrors checks every image_mirrors rule before a run relies on it. A rule that
// cannot be read is an error rather than a rule that matches nothing, so a typo is found when
// the configuration is loaded instead of as pins that silently never move.
func ValidateImageMirrors(rules []ImageMirrorRule) error {
	for i, rule := range rules {
		if err := validateImageMirrorRule(rule); err != nil {
			return fmt.Errorf("image_mirrors[%d]: %w", i, err)
		}
	}
	return nil
}

// validateImageMirrorRule checks one rule.
func validateImageMirrorRule(rule ImageMirrorRule) error {
	prefix := strings.Trim(rule.Prefix, "/")
	if !validMirrorPrefix(prefix) {
		return fmt.Errorf(
			"%w: prefix %q must be path components, optionally after a registry host",
			ErrInvalidImageMirror, rule.Prefix,
		)
	}

	if !registryHostPattern.MatchString(rule.Registry) {
		return fmt.Errorf(
			"%w: registry %q must be a host name with an optional port, without a scheme or a path",
			ErrInvalidImageMirror, rule.Registry,
		)
	}

	for _, pattern := range rule.Repositories {
		if _, err := path.Match(strings.TrimSpace(pattern), "probe"); err != nil {
			return fmt.Errorf("%w: repositories pattern %q: %w", ErrInvalidImageMirror, pattern, err)
		}
	}

	for _, pattern := range rule.Paths {
		if err := validatePathGlob(pattern); err != nil {
			return fmt.Errorf("%w: paths pattern %q: %w", ErrInvalidImageMirror, pattern, err)
		}
	}

	return nil
}

// validMirrorPrefix reports whether prefix is a repository path, its first segment allowed to
// be a registry host instead.
func validMirrorPrefix(prefix string) bool {
	if prefix == "" {
		return false
	}
	first, rest, _ := strings.Cut(prefix, "/")
	if !namespacePattern.MatchString(first) && !registryHostPattern.MatchString(first) {
		return false
	}
	return rest == "" || namespacePattern.MatchString(rest)
}

// coversFile reports whether a rule limited to the given repository and path patterns applies
// to the file at filePath in repo. An empty list of either places no limit.
func coversFile(repositories, paths []string, repo Repository, filePath string) bool {
	if len(repositories) > 0 {
		if matched, _ := MatchesExcludePattern(repo, repositories); !matched {
			return false
		}
	}
	if len(paths) == 0 {
		return true
	}

	name := normalizeRepositoryPath(filePath)
	for _, pattern := range paths {
		if matchPathGlob(normalizeRepositoryPath(pattern), name) {
			return true
		}
	}
	return false
}
