package javascript_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/cmdrunner"
	jsUpdater "github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/javascript"
	"github.com/rios0rios0/autoupdate/test/infrastructure/repositorydoubles"
)

// The tests in this file guard one property of the yarn and pnpm upgrades: a
// dependency they cannot raise never stops the others, and is named.
//
// The scripts run for real, with stand-ins for `yarn` and `pnpm` on PATH. Each
// records its arguments, one call per line, and refuses to raise
// `@unknown/one` and `unknown-two` in the words the real program uses.

const (
	berryUnresolved = `for name in '@unknown/one' 'unknown-two'; do
    case " $* " in *" $name "*)
        printf '\033[31mYN0027\033[0m: \033[36m%s\033[39m@\033[36m^1.0.0\033[39m can'"'"'t be resolved to a satisfying range\n' "$name"
        failed=1 ;;
    esac
done
exit ${failed:-0}
`
	classicUnresolved = `if [ $# = 2 ]; then echo 'error Error: https://registry.example/@unknown%2fone: Not found' >&2; exit 1; fi
case " $* " in *' unknown-two '*) echo 'error Error: https://registry.example/unknown-two: Not found' >&2; exit 1 ;; esac
`
	pnpmUnresolved = `case " $* " in *' !@unknown/one '*) ;; *)
    echo ' ERR_PNPM_FETCH_404  GET https://registry.example/@unknown%2Fone: Not Found - 404'; exit 1 ;; esac
case " $* " in *' !unknown-two '*) ;; *)
    echo ' ERR_PNPM_FETCH_404  GET https://registry.example/unknown-two: Not Found - 404'; exit 1 ;; esac
`
	unknownManifest = `{"dependencies":{"react":"^18.0.0","@unknown/one":"^1.0.0"},"devDependencies":{"unknown-two":"^1.0.0"}}`
)

func TestLeftOutDependencies(t *testing.T) {
	t.Parallel()

	t.Run("should raise only plain versions when Yarn Berry upgrades the project", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "package.json", `{
			"name": "demo",
			"type": "module",
			"dependencies": {
				"react": "^18.0.0", "lodash": "4.17.0", "semver": ">=6 <8", "ms": "npm:~2.0.0", "chalk": "*",
				"prettier": "~3.0.0",
				"@typescript/native": "npm:typescript@^7.0.0", "typescript": "npm:@typescript/typescript6@^6.0.0",
				"library": "workspace:*", "sibling": "^1.0.0", "a-file": "file:./a", "a-link": "link:./a",
				"a-portal": "portal:./a", "a-patch": "patch:is-odd@npm%3A3.0.1#./odd.patch", "a-tag": "latest",
				"a-git": "git+ssh://git@github.com/user/repo.git", "a-shorthand": "user/repo#v1", "a-catalog": "catalog:"
			},
			"peerDependencies": {"a-peer": "^1.0.0"},
			"resolutions": {"glob": "10.0.0"}
		}`)
		// a directory needs the execute bit to be entered
		// nosemgrep: go.lang.correctness.permissions.file_permission.incorrect-default-permission
		require.NoError(t, os.MkdirAll(filepath.Join(repoDir, "packages", "sibling"), 0o700))
		writeFile(
			t,
			repoDir,
			"packages/sibling/package.json",
			`{"name":"sibling","devDependencies":{"jest":"^29.0.0","prettier":"^3.0.0","lodash":"^4.0.0","chalk":"npm:chalk-next@^1.0.0"}}`,
		)
		stubs := yarnStub(t, "4.18.0", "")

		// when
		output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), managerEnv(stubs, "yarn")...)

		// then
		require.NoError(t, err, "script failed:\n%s", output)
		assert.Equal(
			t,
			"up --exact lodash\nup --tilde ms prettier\nup react semver jest\n",
			readFile(t, stubs, "calls"),
			"an exact version stays exact and a tilde a tilde, the strictest where workspaces differ",
		)
		leftOut := jsUpdater.LeftOutDependencies(output)
		assert.Len(t, leftOut, 13)
		assert.Contains(t, leftOut, "`@typescript/native` (not declared as a plain version)")
		assert.Contains(t, leftOut, "`sibling` (a workspace of this project)")
		assert.NotContains(t, output, "git@github.com", "a repository address may hold a credential")
	})

	for _, testCase := range []struct {
		name, manager, version, refuses, lastCall string
	}{
		{
			name:    "should raise the others when Yarn Berry cannot resolve two packages",
			manager: "yarn", version: "4.18.0", refuses: berryUnresolved, lastCall: "up react",
		},
		{
			name:    "should raise the others when Yarn Classic cannot resolve two packages",
			manager: "yarn", version: "1.22.22", refuses: classicUnresolved, lastCall: "upgrade --latest react",
		},
		{
			name:    "should raise the others when pnpm cannot resolve two packages",
			manager: "pnpm", refuses: pnpmUnresolved, lastCall: "update --latest !@unknown/one !unknown-two",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			writeFile(t, repoDir, "package.json", unknownManifest)
			stubs := yarnStub(t, testCase.version, testCase.refuses)
			if testCase.manager == "pnpm" {
				writeExecutable(t, stubs, "pnpm", recordCall(stubs)+testCase.refuses)
			}

			// when
			output, err := runJSScript(
				t, repoDir, jsUpdater.BuildBatchJSScript(true), managerEnv(stubs, testCase.manager)...,
			)

			// then
			require.NoError(t, err, "script failed:\n%s", output)
			calls := strings.Split(strings.TrimSpace(readFile(t, stubs, "calls")), "\n")
			assert.Equal(t, testCase.lastCall, calls[len(calls)-1])
			assert.NotContains(t, output, "WARNING")
			assert.Equal(t, []string{
				"`@unknown/one` (" + testCase.manager + " could not resolve it)",
				"`unknown-two` (" + testCase.manager + " could not resolve it)",
			}, jsUpdater.LeftOutDependencies(output))
		})
	}

	t.Run("should warn and stop when the command fails for another reason", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "package.json", unknownManifest)
		stubs := yarnStub(t, "4.18.0", "echo 'YN0001: RequestError: the network is down'; exit 1\n")

		// when
		output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), managerEnv(stubs, "yarn")...)

		// then
		require.NoError(t, err, "script failed:\n%s", output)
		assert.Equal(t, "up react @unknown/one unknown-two\n", readFile(t, stubs, "calls"))
		assert.Contains(t, output, "the network is down")
		assert.Contains(t, output, "WARNING: the upgrade had some errors (continuing anyway)")
		assert.Empty(t, jsUpdater.LeftOutDependencies(output))
	})

	t.Run("should name a package npm-check-updates could not find", func(t *testing.T) {
		t.Parallel()

		// given
		output := " react  ^18.0.0  →  ^19.0.0\n" +
			" @unknown/one  404 Not Found - GET https://registry.example/@unknown%2Fone. All 3 retry attempts failed.\n" +
			"npm error 404 Not Found - GET https://registry.example/@unknown%2fone - Not found\n"

		// when
		leftOut := jsUpdater.LeftOutDependencies(output)

		// then
		assert.Equal(t, []string{"`@unknown/one` (the registry does not know it)"}, leftOut)
	})
}

func TestApplyUpdatesLeftOut(t *testing.T) {
	t.Parallel()

	t.Run("should name what was left out in the pull request when the rest is upgraded", func(t *testing.T) {
		t.Parallel()

		// given
		repoDir := t.TempDir()
		writeFile(t, repoDir, "package.json", `{"dependencies":{"react":"^18.0.0"}}`)
		git(t, repoDir, "init", "--initial-branch=main")
		git(t, repoDir, "add", ".")
		git(t, repoDir, "commit", "-m", "initial commit")
		writeFile(t, repoDir, "package.json", `{"dependencies":{"react":"^19.0.0"}}`)
		runner := repositorydoubles.NewStubCommandRunner(cmdrunner.RunResult{
			Output: "JS_DEPENDENCY_LEFT_OUT=`typescript` (not declared as a plain version)\n",
		})
		updater := jsUpdater.NewUpdaterRepositoryWithDepsExported(&repositorydoubles.StubVersionFetcher{}, runner)

		// when
		result, err := updater.ApplyUpdates(
			t.Context(), repoDir, nil, entities.Repository{}, entities.UpdateOptions{},
		)

		// then
		require.NoError(t, err)
		assert.Contains(t, result.PRDescription, "### Left out")
		assert.Contains(t, result.PRDescription, "- `typescript` (not declared as a plain version)\n")
	})
}

// yarnStub lays out a `yarn` of the given version that records what it is asked
// to raise and then runs refuses. It returns the directory holding it, which is
// also where it writes the calls.
func yarnStub(t *testing.T, version, refuses string) string {
	t.Helper()

	dir := t.TempDir()
	writeExecutable(t, dir, "yarn", `#!/bin/bash
case "$1" in
    --version) echo '`+version+`'; exit 0 ;;
    workspaces)
        echo '{"location":".","name":"demo"}'
        if [ -d packages/sibling ]; then echo '{"location":"packages/sibling","name":"sibling"}'; fi
        exit 0 ;;
esac
`+recordCall(dir)+refuses)

	return dir
}

// recordCall is the start of a stand-in: it writes its arguments to dir.
func recordCall(dir string) string {
	return "#!/bin/bash\necho \"$*\" >> \"" + filepath.Join(dir, "calls") + "\"\n"
}

// managerEnv is stubEnv for another package manager.
func managerEnv(stubs, manager string) []string {
	return append(stubEnv(stubs), "PACKAGE_MANAGER="+manager)
}
