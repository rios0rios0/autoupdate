// Package scriptrunner executes a fragment of a generated upgrade script
// against a temporary repository, so that a property of the emitted bash is
// proven by running it rather than by matching its text.
//
// The updaters that rewrite a version pin do it from bash, inside a clone the
// Go side never sees. A test that only asserts on the script's source proves
// that a guard was written, not that the guard answers correctly — which is the
// half that matters when the question is whether a pin gets downgraded.
package scriptrunner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	// scriptMode is read and write for the owner alone: the interpreter reads the
	// fragment by path, so it needs no execute bit.
	scriptMode = 0o600
	// stubMode makes a stub executable, as a command found on PATH must be.
	stubMode = 0o700
	// dirMode keeps the scratch directories owner-only: everything the runner
	// creates lives under t.TempDir() and is read by this process alone, so the
	// group bit would grant access nothing asks for.
	dirMode  = 0o700
	fileMode = 0o600
)

// Options configures one run of a script fragment.
type Options struct {
	// Env holds the variables the fragment reads. The generated scripts run
	// under `set -u`, so every variable a fragment dereferences must be here.
	Env map[string]string

	// Stubs names commands to shadow with a no-op on PATH, keeping the run
	// hermetic when a fragment shells out to a package manager.
	Stubs []string
}

// Run writes fragment as a bash script, executes it with repoDir as the working
// directory, and returns its combined output. A failing script fails the test:
// the fragments under test are expected to tolerate the tools they call being
// absent, so a non-zero exit is a defect rather than an environment problem.
func Run(t *testing.T, repoDir, fragment string, opts Options) string {
	t.Helper()

	workDir := t.TempDir()
	scriptPath := filepath.Join(workDir, "fragment.sh")
	script := "#!/bin/bash\nset -euo pipefail\n\n" + fragment

	require.NoError(t, os.WriteFile(scriptPath, []byte(script), scriptMode))

	// #nosec G204 -- both arguments are produced here: the interpreter is
	// resolved by this process and the script is a file this package just wrote
	// into t.TempDir(). Naming the shell by an absolute path is what keeps the
	// stub directory below from ever standing in for it.
	cmd := exec.CommandContext(t.Context(), interpreter(t), scriptPath)
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), environment(t, workDir, opts)...)

	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "script fragment failed:\n%s\n--- script ---\n%s", output, script)

	return string(output)
}

// interpreter resolves the shell to an absolute path in the parent process,
// rather than leaving the bare name for the child to resolve.
//
// This package deliberately puts a writable directory at the front of the PATH
// the fragment runs with, because shadowing a package manager is how the run is
// kept hermetic. The interpreter itself must never be reachable that way, so it
// is looked up once, here, against the PATH the test binary was started with.
func interpreter(t *testing.T) string {
	t.Helper()

	resolved, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not available on this platform")
	}

	absolute, err := filepath.Abs(resolved)
	require.NoError(t, err)

	return absolute
}

// environment renders the requested variables and puts the stub directory ahead
// of everything else on PATH.
func environment(t *testing.T, workDir string, opts Options) []string {
	t.Helper()

	env := make([]string, 0, len(opts.Env)+1)
	for name, value := range opts.Env {
		env = append(env, name+"="+value)
	}

	if len(opts.Stubs) > 0 {
		env = append(env, "PATH="+writeStubs(t, workDir, opts.Stubs)+":"+os.Getenv("PATH"))
	}

	return env
}

// writeStubs materialises a no-op executable for each named command and returns
// the directory holding them.
func writeStubs(t *testing.T, workDir string, names []string) string {
	t.Helper()

	stubDir := filepath.Join(workDir, "stubs")
	// 0600 is not a usable mode for a directory — without the execute bit nothing
	// can traverse into it — so 0700 is the least privilege one can be created
	// with, and everything here lives under t.TempDir(). The rule compares the
	// mode against 0600 regardless of the kind of node being created.
	// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
	require.NoError(t, os.MkdirAll(stubDir, dirMode))

	for _, name := range names {
		path := filepath.Join(stubDir, name)
		body := "#!/bin/sh\necho \"stub " + name + " $*\"\nexit 0\n"
		// #nosec G306 -- a stub stands in for a command found on PATH, so it has to be
		// executable; it is the owner's alone, under t.TempDir().
		require.NoError(t, os.WriteFile(path, []byte(body), stubMode))
	}

	return stubDir
}

// ReadFile returns the contents of a file inside the repository under test.
func ReadFile(t *testing.T, repoDir, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(repoDir, name)) // #nosec G304 -- test-owned temporary path
	require.NoError(t, err)

	return string(content)
}

// WriteFile creates a file inside the repository under test, creating any
// parent directories it needs.
func WriteFile(t *testing.T, repoDir, name, content string) {
	t.Helper()

	path := filepath.Join(repoDir, name)
	// 0600 is not a usable mode for a directory — without the execute bit nothing
	// can traverse into it — so 0700 is the least privilege one can be created
	// with, and everything here lives under t.TempDir(). The rule compares the
	// mode against 0600 regardless of the kind of node being created.
	// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
	require.NoError(t, os.MkdirAll(filepath.Dir(path), dirMode))
	require.NoError(t, os.WriteFile(path, []byte(content), fileMode))
}

// Trimmed returns the contents of a file with surrounding whitespace removed,
// which is how a version pin file is read by the scripts themselves.
func Trimmed(t *testing.T, repoDir, name string) string {
	t.Helper()

	return strings.TrimSpace(ReadFile(t, repoDir, name))
}

// PinCase is one expectation about a version pin file: what the repository has
// pinned, and what the emitted fragment must leave behind.
//
// The eight ecosystems assert the same contract — a pin ahead of the fetched
// release survives, a pin behind it is raised — so they share these helpers
// rather than restating the arrange/act/assert around each one.
type PinCase struct {
	// Name completes "should ..." in the subtest description.
	Name string

	// File is the pin file's name, relative to the repository root.
	File string

	// Pinned is what the repository has in that file before the run.
	Pinned string

	// Want is the content expected afterwards. Equal to Pinned for every case
	// that must not be rewritten.
	Want string

	// Marker is a substring the fragment's output must contain, normally the
	// `<LANG>_VERSION_UPDATED=` line.
	Marker string
}

// AssertVersionPin runs fragment against a repository holding the case's pin
// file and checks both the file and the reported outcome.
func AssertVersionPin(t *testing.T, fragment string, opts Options, testCase PinCase) {
	t.Helper()

	// given
	repoDir := t.TempDir()
	WriteFile(t, repoDir, testCase.File, testCase.Pinned+"\n")

	// when
	output := Run(t, repoDir, fragment, opts)

	// then
	require.Equal(t, testCase.Want, Trimmed(t, repoDir, testCase.File),
		"%s was rewritten to the wrong version", testCase.File)
	if testCase.Marker != "" {
		require.Contains(t, output, testCase.Marker)
	}
}

// ImageCase is one expectation about the base images in a Dockerfile.
type ImageCase struct {
	// Name completes "should ..." in the subtest description.
	Name string

	// Dockerfile is the file's content before the run.
	Dockerfile string

	// Want lists substrings the rewritten file must contain. A case that must
	// not be rewritten lists the original clauses.
	Want []string
}

// AssertDockerfileTags runs fragment against a repository holding the case's
// Dockerfile and checks what survived.
func AssertDockerfileTags(t *testing.T, fragment string, opts Options, testCase ImageCase) {
	t.Helper()

	// given
	repoDir := t.TempDir()
	WriteFile(t, repoDir, "Dockerfile", testCase.Dockerfile)

	// when
	Run(t, repoDir, fragment, opts)

	// then
	content := ReadFile(t, repoDir, "Dockerfile")
	for _, want := range testCase.Want {
		require.Contains(t, content, want)
	}
}
