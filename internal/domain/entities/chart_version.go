package entities

// ChartVersion is one release of a Helm chart, as the chart repository that publishes it
// describes it.
//
// A chart release ships the application it deploys, so moving a chart pin moves that
// application too. AppVersion is what lets a pull request say so.
type ChartVersion struct {
	// Version is the chart's own version, spelled exactly as the repository spells it: a
	// pin is rewritten to this string, `v` prefix and all.
	Version string

	// AppVersion is the version of the application the release deploys, or empty when the
	// repository does not say: an OCI registry lists a chart's versions without it.
	AppVersion string
}
