package javascript

import (
	_ "embed"
	"regexp"
	"strings"

	logger "github.com/sirupsen/logrus"
)

// raiseRangesProgram is the Node.js program that runs yarn and pnpm, leaving out
// the dependencies that would end the command for all the others.
//
//go:embed raise_ranges.js
var raiseRangesProgram string

// leftOutPattern finds the dependencies a run left at the range they declare:
// the markers raise_ranges.js prints, and the 404 lines of npm-check-updates,
// which skips such a package by itself.
var leftOutPattern = regexp.MustCompile(
	`(?m)^(?:JS_DEPENDENCY_LEFT_OUT=(.+)| (\S+)\s+404 Not Found - GET .*)$`,
)

// raiseRangesCommand is the bash command raising the declared ranges with
// manager: "berry", "classic" or "pnpm".
func raiseRangesCommand(manager string) string {
	return "node - " + manager + " <<'AUTOUPDATE_JS' || " +
		"echo \"WARNING: the upgrade had some errors (continuing anyway)\"\n" +
		raiseRangesProgram + "AUTOUPDATE_JS\n"
}

// leftOutDependencies reads from the output of the upgrade script which
// dependencies it left out, each with the reason, and logs them.
func leftOutDependencies(output string) []string {
	var leftOut []string
	for _, match := range leftOutPattern.FindAllStringSubmatch(output, -1) {
		dependency := match[1]
		if dependency == "" {
			dependency = "`" + match[2] + "` (the registry does not know it)"
		}
		leftOut = append(leftOut, dependency)
	}
	if len(leftOut) > 0 {
		logger.Warnf("[javascript] Dependencies left out of the upgrade: %s", strings.Join(leftOut, ", "))
	}
	return leftOut
}
