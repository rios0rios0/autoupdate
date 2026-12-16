package terraform

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/support"
)

// notListed stands for a version a pull request cannot name.
const notListed = "—"

// chartHoldReason says why a chart pin was left where it is.
type chartHoldReason int

const (
	// chartHeldByComment is a pin whose chain carries the hold marker.
	chartHeldByComment chartHoldReason = iota
	// chartHeldOnMajorByComment is a newer version on another major, while the pin's chain
	// carries the marker keeping it on its major.
	chartHeldOnMajorByComment
	// chartHeldMajor is a newer version on another major, while majors are not allowed.
	chartHeldMajor
	// chartHeldUnreadable is a repository that could not be read.
	chartHeldUnreadable
	// chartHeldNotPublished is a repository that publishes no chart by that name.
	chartHeldNotPublished
	// chartHeldByCaller is a chain a module call sets in a way the scan cannot follow.
	chartHeldByCaller
)

// heldChart is a chart pin left where it is, the newer version it was not moved to, and why.
type heldChart struct {
	dep entities.Dependency
	pin *chartPin
	// candidate is the newer version left out, or "" when none is known.
	candidate string
	reason    chartHoldReason
}

// describe says why the pin was left where it is, for the pull request.
func (h heldChart) describe() string {
	switch h.reason {
	case chartHeldByComment:
		return heldByCommentReason
	case chartHeldOnMajorByComment:
		return heldOnMajorByCommentReason
	case chartHeldMajor:
		return "it is on another major, and `allow_major_updates` is off"
	case chartHeldUnreadable:
		return "`" + redactedURL(h.pin.repository) + "` could not be read"
	case chartHeldNotPublished:
		return "`" + redactedURL(h.pin.repository) + "` does not publish it"
	case chartHeldByCaller:
		return h.pin.blocked
	}
	return ""
}

// chartUpgrade is what moving a chart pin moves besides the chart: the application the chart
// deploys.
type chartUpgrade struct {
	pin            *chartPin
	fromAppVersion string
	toAppVersion   string
}

// chartPlanner decides which version each chart pin moves to.
type chartPlanner struct {
	index      repositories.ChartIndexRepository
	allowMajor bool
}

// plan decides where a chart pin moves, if anywhere, and what newer version it leaves out. A
// chain the scan could not follow is reported without asking its repository anything.
func (p chartPlanner) plan(ctx context.Context, dc depWithContent) (*upgradeTask, *heldChart) {
	dep, pin := dc.Dependency, dc.Chart
	if pin == nil {
		return nil, nil
	}
	if pin.blocked != "" {
		return nil, &heldChart{dep: dep, pin: pin, candidate: "", reason: chartHeldByCaller}
	}
	if p.index == nil {
		return nil, nil
	}

	versions, err := p.index.ListChartVersions(ctx, pin.repository, pin.chart)
	if err != nil {
		logger.Warnf("[terraform] %s: could not read the versions of the chart %s: %v", dep.FilePath, pin.chart, err)
		return nil, &heldChart{dep: dep, pin: pin, candidate: "", reason: chartHeldUnreadable}
	}
	if len(versions) == 0 {
		return nil, &heldChart{dep: dep, pin: pin, candidate: "", reason: chartHeldNotPublished}
	}

	choice := chooseChartVersion(dep.CurrentVer, versions, p.allowMajor && pin.hold != holdMajor)
	if pin.hold == holdAll {
		if choice.newest == nil {
			return nil, nil
		}
		return nil, &heldChart{dep: dep, pin: pin, candidate: choice.newest.Version, reason: chartHeldByComment}
	}

	// Both picks walk the same candidates in the same order, so they differ only when the
	// newest version is on a major the pin may not take. The marker keeping the pin on its
	// major is the reason given even when the run refuses majors as well: one row, naming
	// what holds the pin whatever the run's settings.
	var held *heldChart
	if choice.newest != nil && choice.newest != choice.chosen {
		reason := chartHeldMajor
		if pin.hold == holdMajor {
			reason = chartHeldOnMajorByComment
		}
		held = &heldChart{dep: dep, pin: pin, candidate: choice.newest.Version, reason: reason}
	}
	if choice.chosen == nil {
		return nil, held
	}

	upgrade := chartUpgrade{pin: pin, fromAppVersion: "", toAppVersion: choice.chosen.AppVersion}
	if choice.current != nil {
		upgrade.fromAppVersion = choice.current.AppVersion
	}
	return &upgradeTask{
		dep:         dep,
		newVersion:  choice.chosen.Version,
		fileContent: dc.FileContent,
		kind:        depKindChart,
		chart:       &upgrade,
	}, held
}

// chartChoice is what the versions of a chart offer a pin.
type chartChoice struct {
	// chosen is the newest version the run may move the pin to.
	chosen *entities.ChartVersion
	// newest is the newest version of all, whether or not the run may take it.
	newest *entities.ChartVersion
	// current is the release the pin names, for the application version it deploys.
	current *entities.ChartVersion
}

// chooseChartVersion picks, among the versions a repository publishes, the newest one a pin
// may move to.
//
// Versions are ordered by SemVer precedence alone. Neither the order an index lists them in
// nor their `created` date says which is newer: a repository maintaining two release lines
// publishes a fix to the older one after the newer one exists. A version that is not exact
// SemVer is never a candidate, a pre-release is one only when the pin is itself a
// pre-release, and nothing older than the pin ever is.
func chooseChartVersion(current string, versions []entities.ChartVersion, allowMajor bool) chartChoice {
	var choice chartChoice
	takePrerelease := isChartPrerelease(current)
	for index := range versions {
		candidate := &versions[index]
		if !chartVersionPattern.MatchString(candidate.Version) {
			continue
		}
		if !support.IsNewerVersion(current, candidate.Version) {
			if candidate.Version == current ||
				(choice.current == nil && !support.IsNewerVersion(candidate.Version, current)) {
				choice.current = candidate
			}
			continue
		}
		if isChartPrerelease(candidate.Version) && !takePrerelease {
			continue
		}

		if outranks(candidate, choice.newest) {
			choice.newest = candidate
		}
		if support.AcceptsUpgrade(current, candidate.Version, allowMajor) && outranks(candidate, choice.chosen) {
			choice.chosen = candidate
		}
	}
	return choice
}

// outranks reports whether candidate is to be preferred to best: it is newer, or, between two
// versions of the same precedence -- `1.2.0` and `v1.2.0` -- it sorts after, so the choice
// never depends on the order of the index.
func outranks(candidate, best *entities.ChartVersion) bool {
	if best == nil || support.IsNewerVersion(best.Version, candidate.Version) {
		return true
	}
	return !support.IsNewerVersion(candidate.Version, best.Version) && candidate.Version > best.Version
}

// isChartPrerelease reports whether version is a SemVer pre-release, read by SemVer's own
// marker: a hyphen after the version core.
func isChartPrerelease(version string) bool {
	match := chartVersionPattern.FindStringSubmatch(version)
	return match != nil && match[1] != ""
}

// applyChartUpgrades rewrites the chart versions of tasks where the scan found them.
//
// Each file's versions are rewritten from its end backwards, before any other rewrite of the
// file, so every position the scan recorded is still exact when it is used: an edit only ever
// moves the text after it.
func applyChartUpgrades(contents map[string]string, tasks []upgradeTask) {
	var charts []upgradeTask
	for _, task := range tasks {
		if task.kind == depKindChart && task.chart != nil {
			charts = append(charts, task)
		}
	}
	slices.SortFunc(charts, func(a, b upgradeTask) int {
		if order := cmp.Compare(a.dep.FilePath, b.dep.FilePath); order != 0 {
			return order
		}
		return cmp.Compare(b.chart.pin.offset, a.chart.pin.offset)
	})

	for _, task := range charts {
		contents[task.dep.FilePath] = applyChartVersionUpgrade(contents[task.dep.FilePath], task)
	}
}

// applyChartVersionUpgrade replaces the quoted version at the task's position. A file that
// no longer holds the version there is returned as it is.
func applyChartVersionUpgrade(content string, task upgradeTask) string {
	start := task.chart.pin.offset
	end := start + len(task.dep.CurrentVer)
	if start < 1 || end >= len(content) || content[start-1] != '"' || content[end] != '"' ||
		content[start:end] != task.dep.CurrentVer {
		logger.Warnf("[terraform] %s: the version of the chart %s is no longer where it was read, leaving it",
			task.dep.FilePath, task.dep.Name)
		return content
	}
	return content[:start] + task.newVersion + content[end:]
}

// chartUpgradesSection renders the chart upgrades as a table, with the version of the
// application each release deploys, or "" when there are none. It is never folded into a
// count: what a chart release deploys is what a reviewer needs to see.
func chartUpgradesSection(tasks []upgradeTask, intro string) string {
	var sb strings.Builder
	unlisted := false
	for _, task := range tasks {
		if task.kind != depKindChart || task.chart == nil {
			continue
		}
		if sb.Len() == 0 {
			sb.WriteString(intro)
			sb.WriteString("| Chart | File | Chart version | App version |\n")
			sb.WriteString("|-------|------|---------------|-------------|\n")
		}
		appVersions := versionChange(task.chart.fromAppVersion, task.chart.toAppVersion)
		unlisted = unlisted || strings.Contains(appVersions, notListed)
		fmt.Fprintf(&sb, "| `%s` | %s | %s | %s |\n",
			task.dep.Name, chartPinFile(task.dep, task.chart.pin),
			versionChange(task.dep.CurrentVer, task.newVersion), appVersions)
	}
	if unlisted {
		sb.WriteString(
			"\n" + notListed + ": the chart repository does not list the application version of that release.\n",
		)
	}
	return sb.String()
}

// heldChartsTable renders the chart pins a newer version was left out of, or "" when there
// are none. A pin held back from another major may still have moved within its own, so the
// table names the version left out rather than claiming the pin stayed.
func heldChartsTable(held []heldChart) string {
	if len(held) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(
		"These chart pins have a newer version that this pull request leaves out, or could not be checked:\n\n",
	)
	sb.WriteString("| Chart | File | In use | Newer version | Why |\n")
	sb.WriteString("|-------|------|--------|---------------|-----|\n")
	for _, h := range held {
		candidate := notListed
		if h.candidate != "" {
			candidate = "`" + h.candidate + "`"
		}
		fmt.Fprintf(&sb, "| `%s` | %s | %s | %s | %s |\n",
			h.dep.Name, chartPinFile(h.dep, h.pin), quotedVersion(h.dep.CurrentVer), candidate, h.describe())
	}
	return sb.String()
}

// logHeldCharts warns about every chart pin left where it is.
func logHeldCharts(repo entities.Repository, held []heldChart) {
	for _, h := range held {
		current := ""
		if h.dep.CurrentVer != "" {
			current = " at " + h.dep.CurrentVer
		}
		newer := ""
		if h.candidate != "" {
			newer = " although " + h.candidate + " is newer"
		}
		logger.Warnf("[terraform] %s/%s: left the chart %s%s in %s%s: %s",
			repo.Organization, repo.Name, h.dep.Name, current, h.dep.FilePath,
			newer, strings.ReplaceAll(h.describe(), "`", ""))
	}
}

// chartPinFile names the file holding a pin, and the variable whose default it is, the
// module call whose argument it is, or the Terragrunt input it is written for.
func chartPinFile(dep entities.Dependency, pin *chartPin) string {
	switch {
	case pin == nil:
		return dep.FilePath
	case pin.variable != "":
		return dep.FilePath + " (`var." + pin.variable + "`)"
	case pin.module != "":
		return dep.FilePath + " (`module." + pin.module + "`)"
	case pin.input != "":
		return dep.FilePath + " (`inputs." + pin.input + "`)"
	}
	return dep.FilePath
}

// versionChange renders a move from one version to another; a side that is not known is
// shown as such, and nothing is shown when neither is.
func versionChange(from, to string) string {
	if from == "" && to == "" {
		return notListed
	}
	return quotedVersion(from) + " → " + quotedVersion(to)
}

// quotedVersion renders a version as code, or as not listed when it is empty.
func quotedVersion(version string) string {
	if version == "" {
		return notListed
	}
	return "`" + version + "`"
}

// redactedURL renders a repository URL without the password it may carry.
func redactedURL(raw string) string {
	location, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return location.Redacted()
}
