package dockerfile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/rios0rios0/autoupdate/internal/support/imagetag"
)

const (
	registryTimeout = 15 * time.Second
	maxTagPages     = 5 // fetch up to 5 pages of tags (500 tags)
)

// parsedImageRef represents a parsed Docker FROM clause image reference.
type parsedImageRef struct {
	Namespace string // "" for official images, "bitnami" for bitnami/redis, etc.
	Image     string // "golang", "python", "alpine", etc.
	Tag       string // full tag: "1.25.7", "3.13-slim-bullseye"
	Version   string // parsed version part: "1.25.7", "3.13"
	Suffix    string // parsed suffix part: "", "-slim-bullseye"
	Precision int    // number of version parts: 2 for MAJOR.MINOR, 3 for MAJOR.MINOR.PATCH

	// Digest is the immutable manifest the clause pins alongside the tag
	// ("python:3.13-slim@sha256:..."), or "" when it pins the tag alone. It is
	// what Docker actually resolves, so a rewrite that moves the tag and leaves
	// this behind changes nothing except the label on the line.
	Digest string
}

// registryTag is one published tag as the registry reports it: the name the
// upgrade search runs over, and the manifest that name currently resolves to.
//
// The digest comes from the same listing that answers whether the tag exists at
// all, so re-pinning a digest costs no extra request.
type registryTag struct {
	Name   string
	Digest string
}

// FullName returns the fully qualified image name (e.g., "golang" or "bitnami/redis").
func (p *parsedImageRef) FullName() string {
	if p.Namespace == "" {
		return p.Image
	}
	return p.Namespace + "/" + p.Image
}

// --- Docker Hub API ---

type dockerTagResult struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

type dockerTagsResponse struct {
	Results []dockerTagResult `json:"results"`
	Next    string            `json:"next"`
}

// fetchTags queries Docker Hub for available tags of an image.
// It paginates through up to maxTagPages pages of results.
func fetchTags(ctx context.Context, ref *parsedImageRef) ([]registryTag, error) {
	var apiURL string
	if ref.Namespace == "" {
		apiURL = fmt.Sprintf(
			"https://hub.docker.com/v2/repositories/library/%s/tags/?page_size=100&ordering=last_updated",
			ref.Image,
		)
	} else {
		apiURL = fmt.Sprintf(
			"https://hub.docker.com/v2/repositories/%s/%s/tags/?page_size=100&ordering=last_updated",
			ref.Namespace, ref.Image,
		)
	}

	client := &http.Client{Timeout: registryTimeout}
	var tags []registryTag

	for page := 0; page < maxTagPages && apiURL != ""; page++ {
		pageTags, nextURL, err := fetchTagPage(ctx, client, apiURL)
		if err != nil {
			return nil, err
		}
		tags = append(tags, pageTags...)
		apiURL = nextURL
	}

	return tags, nil
}

// fetchTagPage fetches a single page of tags from Docker Hub.
func fetchTagPage(
	ctx context.Context,
	client *http.Client,
	apiURL string,
) ([]registryTag, string, error) {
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

	var tagsResp dockerTagsResponse
	if decodeErr := json.NewDecoder(resp.Body).Decode(&tagsResp); decodeErr != nil {
		return nil, "", fmt.Errorf("failed to parse tags response: %w", decodeErr)
	}

	tags := make([]registryTag, 0, len(tagsResp.Results))
	for _, result := range tagsResp.Results {
		tags = append(tags, registryTag(result))
	}

	return tags, tagsResp.Next, nil
}

// --- tag parsing ---

// parseTag splits a Docker tag into version and suffix components; the rule is shared with
// the Terraform updater's image pins (imagetag.ParseTag).
func parseTag(tag string) (string, string, int, bool) {
	return imagetag.ParseTag(tag)
}

// findBestUpgrade picks the newest tag that is a valid replacement for current, by the rule
// the Terraform updater's image pins share (imagetag.FindBestUpgrade).
func findBestUpgrade(
	current *parsedImageRef, availableTags []string, allowMajorUpdates bool,
) string {
	shape := imagetag.Shape{Version: current.Version, Suffix: current.Suffix, Precision: current.Precision}
	return imagetag.FindBestUpgrade(shape, availableTags, allowMajorUpdates)
}
