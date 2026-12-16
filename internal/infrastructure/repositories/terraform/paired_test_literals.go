package terraform

import (
	"context"
	"maps"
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

// imageEdits lists the image references tasks move in .tf files, as the literals are written
// between the quotes: name, any mirror prefix, tag and digest. A digest appears only when the
// tag moves with it, since a pin whose tag stays is never planned. A pin in a Terragrunt file
// has no module tests to follow it.
func imageEdits(tasks []upgradeTask) []appliedEdit {
	var edits []appliedEdit
	for _, task := range tasks {
		if task.kind != depKindRegistryImage || task.image == nil || !strings.HasSuffix(task.dep.FilePath, ".tf") {
			continue
		}
		pin := task.image.pin
		edits = append(edits, appliedEdit{
			file: task.dep.FilePath,
			old:  pin.written(),
			new:  pin.rewritten(task.newVersion, task.image.digest),
		})
	}
	return edits
}

// pinLiteral is what a scanned pin holds between its quotes, as an edit names it: the whole
// reference for an image pinned in full, the version for any other pin.
func pinLiteral(dc depWithContent) string {
	if dc.Kind == depKindRegistryImage && dc.Image != nil {
		return dc.Image.written()
	}
	return dc.Dependency.CurrentVer
}

// taskLiteral is what a task writes between a pin's quotes, as an edit names it.
func taskLiteral(task upgradeTask) string {
	if task.kind == depKindRegistryImage && task.image != nil {
		return task.image.pin.rewritten(task.newVersion, task.image.digest)
	}
	return task.newVersion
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
		moving[pinKey(task.dep)] = taskLiteral(task)
	}

	kept := pairableEdits(edits, pins, moving)
	if len(kept) == 0 {
		return
	}
	moves := testFileMoves(kept, tests.list())
	for _, testPath := range slices.Sorted(maps.Keys(moves)) {
		content, ok := contents[testPath]
		if !ok {
			if content, ok = tests.read(testPath); !ok {
				continue
			}
		}
		// One pass per file, so a literal one edit writes is never read again by another.
		replaced := strings.NewReplacer(moves[testPath]...).Replace(content)
		if replaced != content {
			logger.Debugf("[terraform] %s: moved the versions of the module's pins", testPath)
			contents[testPath] = replaced
		}
	}
}

// testFileMoves pairs each test file under the tests directory of an edit's module with the
// quoted old and new versions to replace in it, as [strings.NewReplacer] takes them. An old
// version two edits move to different versions in the same file is left there, and logged.
func testFileMoves(edits []appliedEdit, paths []string) map[string][]string {
	targets := make(map[string]map[string]string)
	conflicting := make(map[string]map[string]bool)
	for _, edit := range edits {
		prefix := path.Join(path.Dir(edit.file), "tests") + "/"
		for _, testPath := range paths {
			if !strings.HasPrefix(testPath, prefix) {
				continue
			}
			if targets[testPath] == nil {
				targets[testPath] = make(map[string]string)
				conflicting[testPath] = make(map[string]bool)
			}
			if current, seen := targets[testPath][edit.old]; seen && current != edit.new {
				logger.Infof(
					"[terraform] %s: leaving %q: it moves to both %q and %q",
					testPath,
					edit.old,
					current,
					edit.new,
				)
				conflicting[testPath][edit.old] = true
			}
			targets[testPath][edit.old] = edit.new
		}
	}

	moves := make(map[string][]string, len(targets))
	for testPath, versions := range targets {
		for _, old := range slices.Sorted(maps.Keys(versions)) {
			if !conflicting[testPath][old] {
				moves[testPath] = append(moves[testPath], strconv.Quote(old), strconv.Quote(versions[old]))
			}
		}
	}
	return moves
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
		if path.Dir(dep.FilePath) != dir || pinLiteral(pins[index]) != edit.old {
			continue
		}
		if newVersion, ok := moving[pinKey(*dep)]; !ok || newVersion != edit.new {
			return dep
		}
	}
	return nil
}
