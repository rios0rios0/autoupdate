package python_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pyUpdater "github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/python"
)

// The tests in this file guard one property: an upgrade leaves `.pdm-python`, PDM's record
// of the interpreter it picked, exactly as the repository had it. PDM points that file at
// a virtual environment it creates inside the clone when the runner's interpreter does
// not satisfy the project's `requires-python`, so committing it ships a path that exists
// on one machine for the length of one run.

const (
	pdmInterpreterFile = ".pdm-python"
	snapshotMarker     = "PDM_PYTHON_SNAPSHOT=$(mktemp)"
	restoreMarker      = "Leave .pdm-python as it was"
)

func TestPDMInterpreterGuardPlacement(t *testing.T) {
	t.Parallel()

	t.Run("should bracket pdm update in the batch script", func(t *testing.T) {
		t.Parallel()

		// given / when
		script := pyUpdater.BuildBatchPythonScript(false, true, true, true, true)

		// then
		assertBracketsPDMUpdate(t, script)
	})

	t.Run("should bracket pdm update in the local script", func(t *testing.T) {
		t.Parallel()

		// given
		params := pyUpdater.LocalUpgradeParamsExported{
			BranchName:   "chore/upgrade-python-deps",
			Project:      pyUpdater.NewPythonProject(false, true, true, true),
			PythonBinary: "/usr/bin/python3",
		}

		// when
		script := pyUpdater.BuildLocalUpgradeScript(params)

		// then
		assertBracketsPDMUpdate(t, script)
	})

	t.Run("should bracket pdm update in the clone-based script", func(t *testing.T) {
		t.Parallel()

		// given
		params := pyUpdater.UpgradeParamsExported{
			Project:      pyUpdater.NewPythonProject(false, true, true, true),
			PythonBinary: "/usr/bin/python3",
		}

		// when
		script := pyUpdater.BuildUpgradeScript(params, t.TempDir())

		// then
		assertBracketsPDMUpdate(t, script)
	})

	t.Run("should not touch .pdm-python on the pip path", func(t *testing.T) {
		t.Parallel()

		// given / when
		script := pyUpdater.BuildBatchPythonScript(true, false, false, false, true)

		// then
		assert.NotContains(t, script, pdmInterpreterFile)
	})
}

func TestPDMInterpreterGuardBehaviour(t *testing.T) {
	t.Parallel()

	t.Run("should remove a .pdm-python the upgrade created", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()

		// when
		output := runPDMInterpreterGuard(t, repoDir, pointAtProjectVenv)

		// then
		assert.NoFileExists(t, filepath.Join(repoDir, pdmInterpreterFile))
		assert.Contains(t, output, "Removing .pdm-python")
	})

	t.Run("should put back a .pdm-python the upgrade rewrote, byte for byte", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		original := "/opt/python/3.11/bin/python" // no trailing newline, which must survive too
		writeFile(t, repoDir, pdmInterpreterFile, original)

		// when
		output := runPDMInterpreterGuard(t, repoDir, pointAtProjectVenv)

		// then
		assert.Equal(t, original, readFile(t, repoDir, pdmInterpreterFile))
		assert.Contains(t, output, "Restoring .pdm-python")
	})

	t.Run("should put back a .pdm-python the upgrade deleted", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, pdmInterpreterFile, "/opt/python/3.11/bin/python\n")

		// when
		runPDMInterpreterGuard(t, repoDir, "rm -f .pdm-python\n")

		// then
		assert.Equal(t, "/opt/python/3.11/bin/python\n", readFile(t, repoDir, pdmInterpreterFile))
	})

	t.Run("should say nothing about a .pdm-python the upgrade left alone", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, pdmInterpreterFile, "/opt/python/3.11/bin/python\n")

		// when
		output := runPDMInterpreterGuard(t, repoDir, "")

		// then
		assert.Equal(t, "/opt/python/3.11/bin/python\n", readFile(t, repoDir, pdmInterpreterFile))
		assert.NotContains(t, output, pdmInterpreterFile)
	})

	t.Run("should create nothing when PDM writes no .pdm-python", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()

		// when
		output := runPDMInterpreterGuard(t, repoDir, "")

		// then
		assert.NoFileExists(t, filepath.Join(repoDir, pdmInterpreterFile))
		assert.NotContains(t, output, pdmInterpreterFile)
	})

	t.Run("should leave a .pdm-python that is not a regular file alone", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(repoDir, pdmInterpreterFile), 0o700)) // nosemgrep

		// when
		runPDMInterpreterGuard(t, repoDir, "")

		// then
		assert.DirExists(t, filepath.Join(repoDir, pdmInterpreterFile))
	})
}

func TestPDMInterpreterGuardInBatchScript(t *testing.T) {
	t.Parallel()

	t.Run("should leave .pdm-python out of the tree the batch upgrade leaves behind", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "pyproject.toml", "[project]\nname = \"demo\"\nrequires-python = \"==3.11.*\"\n")
		writeFile(t, repoDir, "pdm.lock", "# lock\n")
		stubs := pythonToolchainStubs(t)
		script := pyUpdater.BuildBatchPythonScript(false, true, true, true, true)

		// when
		output := runScript(t, repoDir, script,
			"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
			"PYTHON_BINARY="+filepath.Join(stubs, "python3"),
		)

		// then
		assert.NoFileExists(t, filepath.Join(repoDir, pdmInterpreterFile))
		assert.Equal(t, "# lock\n# relocked\n", readFile(t, repoDir, "pdm.lock"))
		assert.Contains(t, output, "Removing .pdm-python")
	})
}

// --- helpers ---

// pointAtProjectVenv is what PDM does when it cannot use the active interpreter: create a
// virtual environment inside the project and record its interpreter in .pdm-python.
const pointAtProjectVenv = "mkdir -p .venv/bin\nprintf '%s\\n' \"$PWD/.venv/bin/python\" > .pdm-python\n"

// assertBracketsPDMUpdate fails unless the script records .pdm-python before it runs
// `pdm update` and puts it back after.
func assertBracketsPDMUpdate(t *testing.T, script string) {
	t.Helper()

	snapshot := strings.Index(script, snapshotMarker)
	update := strings.Index(script, "pdm update")
	restore := strings.Index(script, restoreMarker)

	require.NotEqual(t, -1, snapshot, "the script never records .pdm-python")
	require.NotEqual(t, -1, update, "the script never runs pdm update")
	require.NotEqual(t, -1, restore, "the script never puts .pdm-python back")
	assert.Less(t, snapshot, update, ".pdm-python must be recorded before pdm update runs")
	assert.Less(t, update, restore, ".pdm-python must be put back after pdm update ran")
}

// runPDMInterpreterGuard executes the snapshot/restore pair the PDM path emits, with
// `upgrade` standing in for what `pdm update` did to the working tree in between.
func runPDMInterpreterGuard(t *testing.T, repoDir, upgrade string) string {
	t.Helper()

	var sb strings.Builder
	sb.WriteString("#!/bin/bash\nset -euo pipefail\n\n")
	pyUpdater.WritePDMInterpreterSnapshot(&sb)
	sb.WriteString(upgrade)
	pyUpdater.WritePDMInterpreterRestore(&sb)

	return runScript(t, repoDir, sb.String())
}

// runScript writes script outside repoDir and runs it there through bash.
func runScript(t *testing.T, repoDir, script string, env ...string) string {
	t.Helper()

	scriptPath := filepath.Join(t.TempDir(), "script.sh")
	require.NoError(t, os.WriteFile(scriptPath, []byte(script), 0o700)) // nosemgrep

	cmd := exec.CommandContext(t.Context(), "bash", scriptPath)
	cmd.Dir = repoDir
	cmd.Env = append(os.Environ(), env...)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "script failed:\n%s", output)

	return string(output)
}

// pythonToolchainStubs lays out stand-ins for the commands the batch script runs: a
// `python3` whose `-m venv` creates an environment that activates and deactivates, a
// `pip` that installs nothing, and a `pdm` that relocks the way PDM does on a runner
// whose interpreter the project does not accept -- writing .pdm-python as it goes.
func pythonToolchainStubs(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()
	stubs := map[string]string{
		"python3": "#!/bin/bash\n" +
			"if [ \"$1\" = \"-m\" ] && [ \"$2\" = \"venv\" ]; then\n" +
			"    mkdir -p \"$3/bin\"\n" +
			"    printf 'deactivate() { :; }\\n' > \"$3/bin/activate\"\n" +
			"fi\n",
		"pip": "#!/bin/bash\nexit 0\n",
		"pdm": "#!/bin/bash\n" + pointAtProjectVenv + "printf '# relocked\\n' >> pdm.lock\n",
	}
	for name, body := range stubs {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700)) // nosemgrep
	}

	return dir
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()

	data, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)

	return string(data)
}
