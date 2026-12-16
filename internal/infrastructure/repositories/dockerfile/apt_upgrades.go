package dockerfile

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/support"
)

// aptUpgrade is one apt pin moved to a newer version.
type aptUpgrade struct {
	pin    aptPin
	target string
	source string
}

// dockerfileSource is one Dockerfile as read, before anything is rewritten.
type dockerfileSource struct {
	path    string
	content string
}

// aptOutcome is what resolving one pin produced: an upgrade, nothing to do, or
// a reason to leave it alone.
type aptOutcome struct {
	pin     aptPin
	target  string
	source  string
	skipped string
}

// determineAptUpgrades finds the apt pins of every Dockerfile and moves each
// to the newest version its source publishes for every target architecture.
// A pin that cannot be attributed to one source, or whose version cannot be
// confirmed, is logged and left alone.
func determineAptUpgrades(ctx context.Context, files []dockerfileSource, allowMajorUpdates bool) []aptUpgrade {
	var pins []aptPin
	for _, file := range files {
		found, skips := scanAptPins(file.content, file.path)
		for _, skip := range skips {
			logAptSkip(skip.filePath, skip.line, skip.pkg, skip.reason)
		}
		pins = append(pins, found...)
	}
	if len(pins) == 0 {
		return nil
	}

	wanted := make(map[string]bool, len(pins))
	for _, pin := range pins {
		wanted[pin.pkg] = true
	}
	reader := newAptIndexReader(wanted)

	outcomes := make([]aptOutcome, 0, len(pins))
	for _, pin := range pins {
		outcomes = append(outcomes, resolveAptPin(ctx, reader, pin, allowMajorUpdates))
	}

	return collectAptUpgrades(outcomes)
}

func logAptSkip(filePath string, line int, pkg, reason string) {
	subject := "an apt pin"
	if pkg != "" {
		subject = "the apt pin of " + pkg
	}
	logger.Warnf("[dockerfile] %s:%d: leaving %s unchanged: %s", filePath, line, subject, reason)
}

// collectAptUpgrades turns outcomes into upgrades. The pins reading one ARG
// move together or not at all: the default is written once, so every pin it
// feeds must resolve to the same version.
func collectAptUpgrades(outcomes []aptOutcome) []aptUpgrade {
	byArg := map[string][]aptOutcome{}
	for _, outcome := range outcomes {
		if outcome.pin.argName != "" {
			key := argKey(outcome.pin)
			byArg[key] = append(byArg[key], outcome)
		}
	}

	var upgrades []aptUpgrade
	written := map[string]bool{}
	for _, outcome := range outcomes {
		if outcome.pin.argName != "" {
			key := argKey(outcome.pin)
			if written[key] {
				continue
			}
			written[key] = true
			outcome = mergeArgOutcomes(byArg[key])
		}
		if outcome.skipped != "" {
			logAptSkip(outcome.pin.filePath, outcome.pin.line, outcome.pin.pkg, outcome.skipped)
			continue
		}
		if outcome.target != "" {
			upgrades = append(upgrades, aptUpgrade{pin: outcome.pin, target: outcome.target, source: outcome.source})
		}
	}
	return upgrades
}

func argKey(pin aptPin) string { return pin.filePath + "\x00" + strconv.Itoa(pin.start) }

// mergeArgOutcomes reduces the outcomes of the pins one ARG feeds to one.
func mergeArgOutcomes(outcomes []aptOutcome) aptOutcome {
	first := outcomes[0]
	for _, outcome := range outcomes {
		if outcome.skipped != "" {
			return outcome
		}
		if outcome.target != first.target || outcome.source != first.source {
			first.skipped = "the pins reading the ARG " + first.pin.argName + " resolve to different versions"
			return first
		}
	}
	return first
}

// resolveAptPin finds the version one pin moves to.
func resolveAptPin(ctx context.Context, reader *aptIndexReader, pin aptPin, allowMajorUpdates bool) aptOutcome {
	outcome := aptOutcome{pin: pin}
	if pin.holdAll {
		logger.Infof("[dockerfile] %s:%d: an `autoupdate:hold` comment holds the apt pin of %s at %s",
			pin.filePath, pin.line, pin.pkg, pin.current)
		return outcome
	}
	if len(pin.stage.unreadable) > 0 {
		outcome.skipped = "its source cannot be told: " + pin.stage.unreadable[0]
		return outcome
	}

	current, _ := parseDebVersion(pin.current)
	group, versions, reason := attributeAptPin(ctx, reader, pin, current)
	if reason != "" {
		outcome.skipped = reason
		return outcome
	}
	outcome.source = group.label

	archs := groupArchitectures(group, pin.stage)
	common := commonVersions(versions, pin.pkg, archs)
	if len(common) == 0 {
		outcome.skipped = fmt.Sprintf("%s publishes no version of it for every target architecture (%s)",
			group.label, strings.Join(archs, ", "))
		return outcome
	}

	keepMajor := !allowMajorUpdates || pin.holdMajor
	onPrerelease := support.IsDebianPrereleaseVersion(current.upstream)
	best, bestVersion, heldMajor := "", current, false
	for _, candidate := range common {
		parsed, _ := parseDebVersion(candidate)
		if compareDebVersions(parsed, bestVersion) <= 0 {
			continue
		}
		if !onPrerelease && support.IsDebianPrereleaseVersion(parsed.upstream) {
			continue
		}
		if keepMajor && !parsed.sameMajor(current) {
			heldMajor = true
			continue
		}
		best, bestVersion = candidate, parsed
	}
	if heldMajor && pin.holdMajor {
		logger.Infof("[dockerfile] %s:%d: `autoupdate:hold-major` keeps the apt pin of %s on its major",
			pin.filePath, pin.line, pin.pkg)
	}
	outcome.target = best
	return outcome
}

// groupArchitectures returns the architectures a pin must be published for in
// one source: the source's literal `arch=` list, or the build's.
func groupArchitectures(group *aptSourceGroup, stage aptStage) []string {
	if len(group.archs) > 0 {
		return group.archs
	}
	return stage.archs
}

// attributeAptPin finds the one source a pin's package comes from: the source
// publishing the version it is on, or, when no source does and the base image
// fixes every source of the stage, the only source publishing the package.
func attributeAptPin(
	ctx context.Context, reader *aptIndexReader, pin aptPin, current debVersion,
) (*aptSourceGroup, map[string]aptPackageVersions, string) {
	if len(pin.stage.groups) == 0 {
		return nil, nil, "the Dockerfile declares no apt source it can read, and the base image does not fix one"
	}

	var withCurrent, withPackage []int
	published := make([]map[string]aptPackageVersions, len(pin.stage.groups))
	for index, group := range pin.stage.groups {
		byArch := map[string]aptPackageVersions{}
		for _, arch := range groupArchitectures(group, pin.stage) {
			versions, err := reader.groupVersions(ctx, group, arch)
			if err != nil {
				return nil, nil, fmt.Sprintf("cannot read %s: %v", group.label, err)
			}
			byArch[arch] = versions
		}
		published[index] = byArch

		hasPackage, hasCurrent := publishes(byArch, pin.pkg, current)
		if hasCurrent {
			withCurrent = append(withCurrent, index)
		}
		if hasPackage {
			withPackage = append(withPackage, index)
		}
	}

	switch {
	case len(withCurrent) == 1:
		return pin.stage.groups[withCurrent[0]], published[withCurrent[0]], ""
	case len(withCurrent) > 1:
		return nil, nil, "more than one source publishes " + pin.current + ": " + groupLabels(
			pin.stage.groups,
			withCurrent,
		)
	case len(withPackage) == 0:
		return nil, nil, "no source the Dockerfile reads publishes it"
	case pin.stage.distro != nil && len(withPackage) == 1:
		return pin.stage.groups[withPackage[0]], published[withPackage[0]], ""
	case pin.stage.distro == nil:
		return nil, nil, "no source publishes " + pin.current + ", and the base image does not fix the others"
	default:
		return nil, nil, "no source publishes " + pin.current + ", and several publish the package: " +
			groupLabels(pin.stage.groups, withPackage)
	}
}

func publishes(byArch map[string]aptPackageVersions, pkg string, current debVersion) (bool, bool) {
	var hasPackage, hasCurrent bool
	for _, versions := range byArch {
		for _, raw := range versions[pkg] {
			hasPackage = true
			if parsed, valid := parseDebVersion(raw); valid && compareDebVersions(parsed, current) == 0 {
				hasCurrent = true
			}
		}
	}
	return hasPackage, hasCurrent
}

func groupLabels(groups []*aptSourceGroup, indexes []int) string {
	labels := make([]string, 0, len(indexes))
	for _, index := range indexes {
		labels = append(labels, groups[index].label)
	}
	return strings.Join(labels, "; ")
}

// commonVersions returns the versions of a package published for every one of
// archs, each as the index spells it.
func commonVersions(byArch map[string]aptPackageVersions, pkg string, archs []string) []string {
	var common []string
	for index, arch := range archs {
		present := map[string]bool{}
		for _, version := range byArch[arch][pkg] {
			if _, valid := parseDebVersion(version); valid {
				present[version] = true
			}
		}
		if index == 0 {
			for version := range present {
				common = append(common, version)
			}
			continue
		}
		kept := common[:0]
		for _, version := range common {
			if present[version] {
				kept = append(kept, version)
			}
		}
		common = kept
	}
	sort.Strings(common)
	return common
}

// applyAptUpgrades rewrites the version text of every upgrade, from the end of
// each file backwards so that earlier offsets stay valid. A version whose text
// is no longer where the scan found it is left alone.
func applyAptUpgrades(contents map[string]string, upgrades []aptUpgrade) {
	byFile := map[string][]aptUpgrade{}
	for _, upgrade := range upgrades {
		byFile[upgrade.pin.filePath] = append(byFile[upgrade.pin.filePath], upgrade)
	}

	for filePath, fileUpgrades := range byFile {
		sort.Slice(fileUpgrades, func(a, b int) bool { return fileUpgrades[a].pin.start > fileUpgrades[b].pin.start })
		content, found := contents[filePath]
		if !found {
			continue
		}
		previous := -1
		for _, upgrade := range fileUpgrades {
			pin := upgrade.pin
			if pin.start == previous || pin.end > len(content) || content[pin.start:pin.end] != pin.current {
				continue
			}
			content = content[:pin.start] + upgrade.target + content[pin.end:]
			previous = pin.start
		}
		contents[filePath] = content
	}
}

// --- pull request text ---

// aptChangelogEntries renders one Keep a Changelog bullet per apt upgrade.
func aptChangelogEntries(upgrades []aptUpgrade) []string {
	entries := make([]string, 0, len(upgrades))
	for _, upgrade := range upgrades {
		entries = append(entries, fmt.Sprintf(
			"- changed the apt package `%s` from `%s` to `%s`",
			upgrade.pin.pkg, upgrade.pin.current, upgrade.target,
		))
	}
	return entries
}

// aptDependencyChanges states every apt upgrade as a dependency change.
func aptDependencyChanges(upgrades []aptUpgrade) []entities.DependencyChange {
	changes := make([]entities.DependencyChange, 0, len(upgrades))
	for _, upgrade := range upgrades {
		changes = append(changes, entities.DependencyChange{
			Subject: entities.SubjectAptPackage,
			Name:    upgrade.pin.pkg,
			From:    upgrade.pin.current,
			To:      upgrade.target,
		})
	}
	return changes
}

// aptDescription renders the apt upgrades for a pull request description.
func aptDescription(upgrades []aptUpgrade) string {
	var sb strings.Builder
	if len(upgrades) > maxDetailedUpgrades {
		fmt.Fprintf(&sb, "This PR upgrades **%d** apt packages pinned in Dockerfiles.\n", len(upgrades))
	} else {
		sb.WriteString("This PR upgrades the following apt packages pinned in Dockerfiles:\n\n")
		sb.WriteString("| Package | Current Version | New Version | Source | File |\n")
		sb.WriteString("|---------|-----------------|-------------|--------|------|\n")
		for _, upgrade := range upgrades {
			fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s |\n",
				upgrade.pin.pkg, upgrade.pin.current, upgrade.target, upgrade.source, upgrade.pin.filePath)
		}
	}
	sb.WriteString(
		"\nEach version is the newest the package's source publishes for every architecture the image " +
			"is built for, read from the source's package index.\n",
	)
	return sb.String()
}

// branchSafe replaces the characters of a Debian version that a branch name
// cannot carry (`:` and `~`).
func branchSafe(version string) string {
	return strings.NewReplacer(":", "-", "~", "-").Replace(version)
}
