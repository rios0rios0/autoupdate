package terraform

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	logger "github.com/sirupsen/logrus"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/domain/repositories"
	"github.com/rios0rios0/autoupdate/internal/support"
)

// pairedTestSuffixes are the Terraform test and mock files a module's tests directory holds.
//
//nolint:gochecknoglobals // read-only lookup table
var pairedTestSuffixes = []string{".tftest.hcl", ".tfmock.hcl"}

// appliedEdit is one pin the upgrade moved in a .tf file: the version it held and the one it
// now holds, as written between the quotes.
type appliedEdit struct {
	file string
	old  string
	new  string
}

// testFileSource lists the Terraform test and mock files of a repository and reads them.
// A nil source has none.
type testFileSource struct {
	// list returns the test and mock files, relative to the repository's root. It is called
	// only when a pin of a .tf file moved.
	list func() []string
	// read returns a file's content, or false when it cannot be read.
	read func(filePath string) (string, bool)
}

// isPairedTestFile reports whether filePath is a test or mock file under a tests directory.
func isPairedTestFile(filePath string) bool {
	if !strings.HasPrefix(filePath, "tests/") && !strings.Contains(filePath, "/tests/") {
		return false
	}
	return slices.ContainsFunc(pairedTestSuffixes, func(suffix string) bool {
		return strings.HasSuffix(filePath, suffix)
	})
}

// localTestFiles lists the test and mock files of a local clone that scope includes.
func localTestFiles(repoDir string, scope entities.PathScope) *testFileSource {
	return &testFileSource{
		list: func() []string {
			files, err := support.WalkFilesByExtension(repoDir, ".hcl")
			if err != nil {
				logger.Warnf("[terraform] Failed to walk .hcl files for tests: %v", err)
			}
			var paths []string
			for _, relPath := range scope.Filter(files) {
				if isPairedTestFile(relPath) {
					paths = append(paths, relPath)
				}
			}
			return paths
		},
		read: func(filePath string) (string, bool) {
			data, readErr := os.ReadFile(filepath.Join(repoDir, filePath))
			if readErr != nil {
				logger.Warnf("[terraform] Failed to read %s: %v", filePath, readErr)
				return "", false
			}
			return string(data), true
		},
	}
}

// remoteTestFiles lists the test and mock files of a repository through its provider. Only
// the files a moved pin's module holds are ever read.
func remoteTestFiles(
	ctx context.Context,
	provider repositories.ProviderRepository,
	repo entities.Repository,
) *testFileSource {
	return &testFileSource{
		list: func() []string {
			files, err := provider.ListFiles(ctx, repo, ".hcl")
			if err != nil {
				logger.Warnf("[terraform] Failed to list .hcl files for tests: %v", err)
			}
			var paths []string
			for _, file := range files {
				if !file.IsDir && isPairedTestFile(file.Path) {
					paths = append(paths, file.Path)
				}
			}
			return paths
		},
		read: func(filePath string) (string, bool) {
			content, readErr := provider.GetFileContent(ctx, repo, filePath)
			if readErr != nil {
				logger.Warnf("[terraform] Failed to read %s: %v", filePath, readErr)
				return "", false
			}
			return content, true
		},
	}
}

// chartEdits lists the chart pins tasks move in .tf files, once for the module that writes
// the version and once for each module whose release reads it, since the tests of either can
// assert it. A pin in a Terragrunt file has no module tests to follow it.
func chartEdits(tasks []upgradeTask) []appliedEdit {
	var edits []appliedEdit
	for _, task := range tasks {
		if task.kind != depKindChart || !strings.HasSuffix(task.dep.FilePath, ".tf") {
			continue
		}
		edits = append(edits, appliedEdit{file: task.dep.FilePath, old: task.dep.CurrentVer, new: task.newVersion})
		if task.chart == nil {
			continue
		}
		for _, release := range task.chart.pin.releases {
			edits = append(edits, appliedEdit{file: release, old: task.dep.CurrentVer, new: task.newVersion})
		}
	}
	return edits
}

// pinKey identifies a scanned pin.
func pinKey(dep entities.Dependency) string {
	return strings.Join([]string{dep.FilePath, strconv.Itoa(dep.Line), dep.Name, dep.CurrentVer}, "\x00")
}

// pairTestLiterals moves, in the tests directory of each module an edit moved a pin of, every
// quoted literal identical to the version the pin held, so the module's tests keep asserting
// what it deploys. Only an exact "old" becomes "new". An edit is left out, and logged, when the
// old version is also held by another pin of the same module that does not move to the same
// version: the literal could be that pin's. contents holds the files the upgrade already
// rewrites, and gains the test files it rewrites.
func pairTestLiterals(
	contents map[string]string,
	edits []appliedEdit,
	pins []depWithContent,
	tasks []upgradeTask,
	tests *testFileSource,
) {
	if tests == nil || len(edits) == 0 {
		return
	}

	moving := make(map[string]string, len(tasks))
	for _, task := range tasks {
		moving[pinKey(task.dep)] = task.newVersion
	}

	kept := pairableEdits(edits, pins, moving)
	if len(kept) == 0 {
		return
	}
	paths := tests.list()
	for _, edit := range kept {
		prefix := path.Join(path.Dir(edit.file), "tests") + "/"
		for _, testPath := range paths {
			if !strings.HasPrefix(testPath, prefix) {
				continue
			}
			content, ok := contents[testPath]
			if !ok {
				if content, ok = tests.read(testPath); !ok {
					continue
				}
			}
			replaced := strings.ReplaceAll(content, strconv.Quote(edit.old), strconv.Quote(edit.new))
			if replaced != content {
				logger.Debugf("[terraform] %s: moved %q to %q with %s", testPath, edit.old, edit.new, edit.file)
				contents[testPath] = replaced
			}
		}
	}
}

// pairableEdits drops the edits whose old version another pin of the same module holds
// without moving to the same new version, and folds those a module repeats.
func pairableEdits(edits []appliedEdit, pins []depWithContent, moving map[string]string) []appliedEdit {
	var kept []appliedEdit
	seen := make(map[string]bool)
	for _, edit := range edits {
		dir := path.Dir(edit.file)
		key := dir + "\x00" + edit.old + "\x00" + edit.new
		if seen[key] {
			continue
		}
		seen[key] = true

		if other := conflictingPin(dir, edit, pins, moving); other != nil {
			logger.Infof(
				"[terraform] %s: leaving %q in the module's tests: %s:%d also holds it and does not move to %q",
				edit.file, edit.old, other.FilePath, other.Line, edit.new,
			)
			continue
		}
		kept = append(kept, edit)
	}
	return kept
}

// conflictingPin returns a pin of the module in dir that holds the edit's old version and
// does not move to its new one, or nil when there is none.
func conflictingPin(
	dir string,
	edit appliedEdit,
	pins []depWithContent,
	moving map[string]string,
) *entities.Dependency {
	for index := range pins {
		dep := &pins[index].Dependency
		if path.Dir(dep.FilePath) != dir || dep.CurrentVer != edit.old {
			continue
		}
		if newVersion, ok := moving[pinKey(*dep)]; !ok || newVersion != edit.new {
			return dep
		}
	}
	return nil
}
