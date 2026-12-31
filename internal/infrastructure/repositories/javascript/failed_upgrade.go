package javascript

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	logger "github.com/sirupsen/logrus"
)

// errPackageManagerFailed is returned when the package manager stopped with an
// error, so the dependencies were not upgraded.
var errPackageManagerFailed = errors.New("the package manager failed, so the dependencies were not upgraded")

// scriptWarningPattern finds what the upgrade script warned about.
var scriptWarningPattern = regexp.MustCompile(`(?m)^WARNING: .*$`)

// packageManagerFailed ends the warning the script prints when a package manager
// stopped with an error and nothing after it made up for that. The script goes
// on, because the Node.js pin and the Dockerfile tags may still move.
const packageManagerFailed = "had some errors (continuing anyway)"

// failureTailLines is how much of the output a failure repeats: the package
// manager explains itself right before the warning, after a long progress report.
const failureTailLines = 40

// upgradeFailure logs every warning in the output of the upgrade script, and
// returns an error holding the end of it when the package manager failed.
func upgradeFailure(output string) error {
	failed := false
	for _, warning := range scriptWarningPattern.FindAllString(output, -1) {
		logger.Warnf("[javascript] %s", strings.TrimPrefix(warning, "WARNING: "))
		failed = failed || strings.HasSuffix(warning, packageManagerFailed)
	}
	if !failed {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	tail := strings.Join(lines[max(0, len(lines)-failureTailLines):], "\n")
	return fmt.Errorf("%w\nEnd of the output:\n%s", errPackageManagerFailed, tail)
}
