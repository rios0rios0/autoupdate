package dockerfile

import (
	"context"
	"fmt"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
)

const (
	branchAptSingleFmt = "chore/upgrade-%s-%s"
	branchAptBatchFmt  = "chore/upgrade-%d-apt-packages"
	branchMixedFmt     = "chore/upgrade-%d-docker-images-and-%d-apt-packages"
)

// dockerfilePlan is everything one run changes in a repository's Dockerfiles:
// base image tags and apt package pins.
type dockerfilePlan struct {
	images []upgradeTask
	apt    []aptUpgrade
}

// determinePlan resolves the base image and apt pin upgrades of a set of
// Dockerfiles, the base images through images, the registry client the updater
// is built with.
func determinePlan(
	ctx context.Context,
	files []dockerfileSource,
	images repositories.ImageManifestRepository,
	opts entities.UpdateOptions,
	repo entities.Repository,
) dockerfilePlan {
	var plan dockerfilePlan
	if refs := scanImageRefs(files); len(refs) > 0 {
		plan.images = newImagePlanner(images, opts, repo).determine(ctx, refs)
	}
	plan.apt = determineAptUpgrades(ctx, files, opts.AllowMajorUpdates)
	return plan
}

func (p dockerfilePlan) empty() bool { return len(p.images) == 0 && len(p.apt) == 0 }

func (p dockerfilePlan) logDryRun() {
	for _, up := range p.images {
		logger.Infof(
			"[dockerfile] [DRY RUN] Would upgrade %s: %s -> %s in %s",
			up.parsed.FullName(), up.dep.CurrentVer, up.newTag, up.dep.FilePath,
		)
	}
	for _, up := range p.apt {
		logger.Infof(
			"[dockerfile] [DRY RUN] Would upgrade apt package %s: %s -> %s in %s",
			up.pin.pkg, up.pin.current, up.target, up.pin.filePath,
		)
	}
}

// The text of a plan that moves base images only is exactly what this updater
// wrote before it read apt pins, so its branches and pull requests are found
// again by the same names.

func (p dockerfilePlan) branchName() string {
	switch {
	case len(p.apt) == 0:
		return generateBranchName(p.images)
	case len(p.images) > 0:
		return fmt.Sprintf(branchMixedFmt, len(p.images), len(p.apt))
	case len(p.apt) == 1:
		return fmt.Sprintf(branchAptSingleFmt, p.apt[0].pin.pkg, branchSafe(p.apt[0].target))
	default:
		return fmt.Sprintf(branchAptBatchFmt, len(p.apt))
	}
}

func (p dockerfilePlan) commitMessage() string {
	switch {
	case len(p.apt) == 0:
		return generateCommitMessage(p.images)
	case len(p.images) == 0 && len(p.apt) == 1:
		return fmt.Sprintf(
			"chore(deps): upgraded apt package `%s` from `%s` to `%s`",
			p.apt[0].pin.pkg, p.apt[0].pin.current, p.apt[0].target,
		)
	default:
		return "chore(deps): upgraded " + p.counted()
	}
}

func (p dockerfilePlan) title() string {
	switch {
	case len(p.apt) == 0:
		return generatePRTitle(p.images)
	case len(p.images) == 0 && len(p.apt) == 1:
		return fmt.Sprintf("chore(deps): updated apt package `%s` to `%s`", p.apt[0].pin.pkg, p.apt[0].target)
	default:
		return "chore(deps): updated " + p.counted()
	}
}

// counted names how many base images and apt packages the plan moves.
func (p dockerfilePlan) counted() string {
	var parts []string
	switch len(p.images) {
	case 0:
	case 1:
		parts = append(parts, "1 Docker base image")
	default:
		parts = append(parts, fmt.Sprintf("%d Docker base images", len(p.images)))
	}
	if len(p.apt) == 1 {
		parts = append(parts, "1 apt package")
	} else {
		parts = append(parts, fmt.Sprintf("%d apt packages", len(p.apt)))
	}
	return strings.Join(parts, " and ")
}

func (p dockerfilePlan) description() string {
	if len(p.apt) == 0 {
		return generatePRDescription(p.images)
	}

	var sb strings.Builder
	if len(p.images) > 0 {
		imageText := generatePRDescription(p.images)
		imageText, _, _ = strings.Cut(imageText, "\n---\n")
		sb.WriteString(imageText)
		sb.WriteString("\n")
	} else {
		sb.WriteString("## Summary\n\n")
	}
	sb.WriteString(aptDescription(p.apt))
	sb.WriteString("\n---\n")
	sb.WriteString("*This PR was automatically created by [autoupdate](https://github.com/rios0rios0/autoupdate)*\n")
	return sb.String()
}

func (p dockerfilePlan) changelogEntries() []string {
	return append(changelogEntries(p.images), aptChangelogEntries(p.apt)...)
}

func (p dockerfilePlan) dependencyChanges() []entities.DependencyChange {
	return append(dependencyChanges(p.images), aptDependencyChanges(p.apt)...)
}
