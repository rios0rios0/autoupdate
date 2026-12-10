package javascript_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	jsUpdater "github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/javascript"
)

// The tests in this file guard one property of the npm upgrade: a package.json
// raised by npm-check-updates is only ever committed beside a lockfile npm
// managed to refresh against it. ncu ignores peer-dependency ranges unless asked,
// so it can raise a package past what another one's peer range accepts; npm
// install then fails with ERESOLVE, and a raised package.json committed beside
// the old lockfile breaks the repository's next `npm ci`. When that happens the
// upgrade degrades to the one inside the declared ranges, so the rest of what
// the run upgrades still reaches the repository.
//
// The scripts run for real, with stand-ins for `npx` and `npm` on PATH.

const (
	originalManifest = `{"name":"demo","version":"1.0.0",` +
		`"dependencies":{"peer-host":"^1.0.0","peer-guest":"^1.0.0"}}` + "\n"
	raisedManifest = `{"name":"demo","version":"1.0.0",` +
		`"dependencies":{"peer-host":"^1.0.0","peer-guest":"^2.0.0"}}` + "\n"
	originalLockfile = `{"name":"demo","lockfileVersion":3,"packages":{"node_modules/peer-guest":{"version":"1.0.0"}}}` + "\n"
	// inRangeLock is what `npm update` writes inside the declared ^1.0.0.
	inRangeLock   = `{"name":"demo","lockfileVersion":3,"packages":{"node_modules/peer-guest":{"version":"1.4.0"}}}` + "\n"
	refreshedLock = `{"name":"demo","lockfileVersion":3,"packages":{"node_modules/peer-guest":{"version":"2.0.0"}}}` + "\n"

	lockfileRefreshFailed = "JS_LOCKFILE_REFRESH_FAILED=true"
	upgradeBranch         = "chore/upgrade-js-deps"

	// The Node.js pin a repository holds and the release the feed reports.
	pinnedNodeVersion = "20.11.0"
	latestNodeVersion = "22.12.0"
)

func TestNpmLockfileRefreshInBatchScript(t *testing.T) {
	t.Parallel()

	t.Run(
		"should restore package.json and the lockfile and upgrade within the declared ranges "+
			"when npm install refuses the raised ones",
		func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			writeFile(t, repoDir, "package.json", originalManifest)
			writeFile(t, repoDir, "package-lock.json", originalLockfile)
			stubs := npmToolchainStubs(t, npmStubs{raisesManifest: true, peerConflict: true})

			// when
			output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)

			// then
			require.NoError(t, err, "a conflict between new majors must not fail the updater:\n%s", output)
			assert.JSONEq(t, originalManifest, readFile(t, repoDir, "package.json"))
			assert.JSONEq(t, inRangeLock, readFile(t, repoDir, "package-lock.json"),
				"the update inside the declared ranges must run against the restored files and be kept")
			assert.Contains(t, output, lockfileRefreshFailed)
			assert.Contains(t, output, "npm error ERESOLVE unable to resolve dependency tree")
			assert.Contains(t, output, "last 40 lines of npm install")
			assert.NotContains(t, output, "npm http fetch 1 ", "only the tail of the install output is repeated")
		},
	)

	t.Run(
		"should keep the Node.js version and the Dockerfile tags when npm install refuses the raised ranges",
		func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			writeFile(t, repoDir, "package.json", originalManifest)
			writeFile(t, repoDir, "package-lock.json", originalLockfile)
			writeFile(t, repoDir, ".nvmrc", pinnedNodeVersion+"\n")
			writeFile(t, repoDir, "Dockerfile", "FROM node:"+pinnedNodeVersion+"-alpine\n")
			stubs := npmToolchainStubs(t, npmStubs{raisesManifest: true, peerConflict: true})

			// when
			output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true),
				append(stubEnv(stubs), "NODE_VERSION="+latestNodeVersion)...)

			// then
			require.NoError(t, err, "script failed:\n%s", output)
			assert.Contains(t, output, lockfileRefreshFailed)
			assert.Equal(t, latestNodeVersion+"\n", readFile(t, repoDir, ".nvmrc"))
			assert.Equal(t, "FROM node:"+latestNodeVersion+"-alpine\n", readFile(t, repoDir, "Dockerfile"))
			assert.JSONEq(t, originalManifest, readFile(t, repoDir, "package.json"))
		},
	)

	t.Run("should remove a lockfile the failed install created", func(t *testing.T) {
		t.Parallel()

		// given -- npm fails whatever package.json says, so the update inside the
		// declared ranges writes nothing either and only the restore can remove
		// what the failed install left behind
		repoDir := t.TempDir()
		writeFile(t, repoDir, "package.json", originalManifest)
		stubs := npmToolchainStubs(t, npmStubs{raisesManifest: true, registryUnreachable: true})

		// when
		output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)

		// then
		require.NoError(t, err, "script failed:\n%s", output)
		assert.JSONEq(t, originalManifest, readFile(t, repoDir, "package.json"))
		assert.NoFileExists(t, filepath.Join(repoDir, "package-lock.json"))
		_, afterRestore, restored := strings.Cut(output, lockfileRefreshFailed)
		require.True(t, restored, "the restore must have run:\n%s", output)
		assert.Contains(t, afterRestore, "WARNING: npm update had some errors (continuing anyway)",
			"a failed update inside the declared ranges is warned about, like the one a run refusing majors makes")
	})

	t.Run(
		"should keep the raised package.json and the refreshed lockfile when npm install succeeds",
		func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			writeFile(t, repoDir, "package.json", originalManifest)
			writeFile(t, repoDir, "package-lock.json", originalLockfile)
			stubs := npmToolchainStubs(t, npmStubs{raisesManifest: true})

			// when
			output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)

			// then
			require.NoError(t, err, "script failed:\n%s", output)
			assert.JSONEq(t, raisedManifest, readFile(t, repoDir, "package.json"))
			assert.JSONEq(t, refreshedLock, readFile(t, repoDir, "package-lock.json"))
			assert.NotContains(t, output, lockfileRefreshFailed)
		},
	)

	t.Run("should carry on as before when npm install fails on a package.json nothing raised", func(t *testing.T) {
		t.Parallel()

		// given -- the install was already broken before this run, and failing
		// here would only stop the rest of the upgrade from reaching the repository
		repoDir := t.TempDir()
		writeFile(t, repoDir, "package.json", originalManifest)
		writeFile(t, repoDir, "package-lock.json", originalLockfile)
		stubs := npmToolchainStubs(t, npmStubs{registryUnreachable: true})

		// when
		output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)

		// then
		require.NoError(t, err, "script failed:\n%s", output)
		assert.Contains(t, output, "WARNING: npm install had some errors (continuing anyway)")
		assert.NotContains(t, output, lockfileRefreshFailed)
	})

	t.Run("should carry on as before when the repository has no package.json at its root", func(t *testing.T) {
		t.Parallel()

		// given -- detection also accepts other markers, such as tsconfig.json,
		// and such a repository still gets its Node.js and Dockerfile bumps
		repoDir := t.TempDir()
		writeFile(t, repoDir, "tsconfig.json", "{}\n")
		stubs := npmToolchainStubs(t, npmStubs{registryUnreachable: true})

		// when
		output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)

		// then
		require.NoError(t, err, "script failed:\n%s", output)
		assert.NoFileExists(t, filepath.Join(repoDir, "package.json"))
		assert.NotContains(t, output, lockfileRefreshFailed)
	})
}

func TestNpmLockfileRefreshInCloneScript(t *testing.T) {
	t.Parallel()

	t.Run(
		"should push the upgrade within the declared ranges and the Node.js version "+
			"when npm install refuses the raised ones",
		func(t *testing.T) {
			t.Parallel()

			// given
			remote, defaultBranch := seedRemote(t, map[string]string{".nvmrc": pinnedNodeVersion + "\n"})
			stubs := npmToolchainStubs(t, npmStubs{raisesManifest: true, peerConflict: true})
			cloneDir := filepath.Join(t.TempDir(), "repo")
			params := cloneUpgradeParams(remote, defaultBranch)
			params.NodeVersion = latestNodeVersion

			// when
			output, err := runJSScript(t, t.TempDir(), jsUpdater.BuildUpgradeScript(params, ""),
				append(jsUpdater.BuildEnv(params, cloneDir), stubEnv(stubs)...)...)

			// then
			require.NoError(t, err, "script failed:\n%s", output)
			assert.Contains(t, output, lockfileRefreshFailed)
			assert.Contains(t, output, "CHANGES_PUSHED=true")
			require.True(t, remoteHasBranch(t, remote, upgradeBranch), "the upgrade branch must reach the remote")
			assert.JSONEq(t, originalManifest, gitShow(t, remote, upgradeBranch+":package.json"),
				"a raised package.json its lockfile does not match must never be pushed")
			assert.JSONEq(t, inRangeLock, gitShow(t, remote, upgradeBranch+":package-lock.json"))
			assert.Equal(t, latestNodeVersion+"\n", gitShow(t, remote, upgradeBranch+":.nvmrc"))
		},
	)

	t.Run("should commit and push the raised package.json with its refreshed lockfile", func(t *testing.T) {
		t.Parallel()

		// given
		remote, defaultBranch := seedRemote(t, nil)
		stubs := npmToolchainStubs(t, npmStubs{raisesManifest: true})
		cloneDir := filepath.Join(t.TempDir(), "repo")
		params := cloneUpgradeParams(remote, defaultBranch)

		// when
		output, err := runJSScript(t, t.TempDir(), jsUpdater.BuildUpgradeScript(params, ""),
			append(jsUpdater.BuildEnv(params, cloneDir), stubEnv(stubs)...)...)

		// then
		require.NoError(t, err, "script failed:\n%s", output)
		assert.Contains(t, output, "CHANGES_PUSHED=true")
		require.True(t, remoteHasBranch(t, remote, upgradeBranch), "the upgrade branch must reach the remote")
		assert.JSONEq(t, raisedManifest, gitShow(t, remote, upgradeBranch+":package.json"))
		assert.JSONEq(t, refreshedLock, gitShow(t, remote, upgradeBranch+":package-lock.json"))
	})
}

func TestNpmCheckUpdatesPeerFlag(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		rcFile   string
		rcBody   string
		wantPeer bool
	}{
		{
			name:     "should ask ncu to respect peer ranges when the repository does not configure ncu",
			wantPeer: true,
		},
		{
			name:     "should ask ncu to respect peer ranges when the repository's .ncurc does not mention them",
			rcFile:   ".ncurc.yml",
			rcBody:   "reject:\n  - typescript\n",
			wantPeer: true,
		},
		{
			name:     "should ask ncu to respect peer ranges when the .ncurc only names the peer dependency type",
			rcFile:   ".ncurc.yml",
			rcBody:   "dep: prod,dev,peer\n",
			wantPeer: true,
		},
		{
			name:     "should leave the peer check to a .ncurc that decides it",
			rcFile:   ".ncurc.yml",
			rcBody:   "peer: false\n",
			wantPeer: false,
		},
		{
			name:     "should leave the peer check to a JSON .ncurc that decides it",
			rcFile:   ".ncurc.json",
			rcBody:   `{"peer": true}` + "\n",
			wantPeer: false,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()

			// given
			repoDir := t.TempDir()
			writeFile(t, repoDir, "package.json", originalManifest)
			if testCase.rcFile != "" {
				writeFile(t, repoDir, testCase.rcFile, testCase.rcBody)
			}
			stubs := npmToolchainStubs(t, npmStubs{})

			// when
			output, err := runJSScript(t, repoDir, jsUpdater.BuildBatchJSScript(true), stubEnv(stubs)...)

			// then
			require.NoError(t, err, "script failed:\n%s", output)
			args := strings.Fields(readFile(t, stubs, "npx.args"))
			assert.Contains(t, args, "npm-check-updates")
			if testCase.wantPeer {
				assert.Contains(t, args, "--peer")
			} else {
				assert.NotContains(t, args, "--peer")
			}
		})
	}
}

// --- helpers ---

// npmStubs says how the stand-ins for npx and npm behave.
type npmStubs struct {
	// raisesManifest makes `npx npm-check-updates -u` raise peer-guest to ^2.0.0.
	raisesManifest bool
	// peerConflict makes `npm update` and `npm install` refuse the raised range
	// the way an ERESOLVE does -- install after a long output and a half-written
	// lockfile -- while the declared ranges still resolve.
	peerConflict bool
	// registryUnreachable makes `npm update` and `npm install` fail whatever
	// package.json says, as when the runner cannot reach the registry.
	registryUnreachable bool
}

// npmToolchainStubs lays out an `npx` that records its arguments and plays
// npm-check-updates, and an `npm` that, unless it refuses as configured,
// resolves package.json into a lockfile: `update` within the declared ranges,
// both commands against the raised one. It returns the directory holding them,
// which is also where npx writes npx.args.
func npmToolchainStubs(t *testing.T, stubs npmStubs) string {
	t.Helper()

	dir := t.TempDir()

	npx := "#!/bin/bash\nprintf '%s ' \"$@\" > \"" + filepath.Join(dir, "npx.args") + "\"\n"
	if stubs.raisesManifest {
		npx += "printf '%s' '" + raisedManifest + "' > package.json\n"
	}
	writeExecutable(t, dir, "npx", npx)

	refuses, errorCode, errorText := "false", "ERESOLVE", "ERESOLVE unable to resolve dependency tree"
	switch {
	case stubs.registryUnreachable:
		refuses, errorCode, errorText = "true", "E401", "Unable to authenticate"
	case stubs.peerConflict:
		refuses = "raised"
	}

	writeExecutable(t, dir, "npm", "#!/bin/bash\n"+
		"raised() { grep -qF '\"peer-guest\":\"^2.0.0\"' package.json 2>/dev/null; }\n"+
		"refuses() { "+refuses+"; }\n"+
		"case \"$1\" in\n"+
		"    update)\n"+
		"        if refuses; then echo 'npm error code "+errorCode+"'; exit 1; fi\n"+
		"        if raised; then printf '%s' '"+refreshedLock+"' > package-lock.json\n"+
		"        elif [ -f package.json ]; then printf '%s' '"+inRangeLock+"' > package-lock.json; fi\n"+
		"        ;;\n"+
		"    install)\n"+
		"        if refuses; then\n"+
		"            for i in $(seq 1 80); do echo \"npm http fetch $i \"; done\n"+
		"            echo '{\"half\":' > package-lock.json\n"+
		"            echo 'npm error code "+errorCode+"'\n"+
		"            echo 'npm error "+errorText+"'\n"+
		"            exit 1\n"+
		"        fi\n"+
		"        if raised; then printf '%s' '"+refreshedLock+"' > package-lock.json; fi\n"+
		"        ;;\n"+
		"    *) exit 0 ;;\n"+
		"esac\n")

	return dir
}

// stubEnv puts the stubs first on PATH and gives git a home of its own, so a
// developer's signing or hooks configuration never reaches the commits the
// scripts make.
func stubEnv(stubs string) []string {
	return []string{
		"PATH=" + stubs + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + filepath.Join(stubs, "home"),
		"GIT_CONFIG_NOSYSTEM=1",
		"PACKAGE_MANAGER=npm",
	}
}

// runJSScript writes script outside dir and runs it there through bash,
// returning its combined output and exit error. Later entries of env override
// earlier ones, as os/exec keeps the last value of a repeated variable.
func runJSScript(t *testing.T, dir, script string, env ...string) (string, error) {
	t.Helper()

	scriptPath := filepath.Join(t.TempDir(), "script.sh")
	require.NoError(t, os.WriteFile(scriptPath, []byte(script), 0o700)) // nosemgrep

	cmd := exec.CommandContext(t.Context(), "bash", scriptPath)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	output, err := cmd.CombinedOutput()

	return string(output), err
}

// seedRemote creates a bare repository holding package.json, its lockfile and
// the extra files on its default branch, and returns its file:// URL and that
// branch's name.
func seedRemote(t *testing.T, extra map[string]string) (string, string) {
	t.Helper()

	seed := t.TempDir()
	writeFile(t, seed, "package.json", originalManifest)
	writeFile(t, seed, "package-lock.json", originalLockfile)
	for name, content := range extra {
		writeFile(t, seed, name, content)
	}
	git(t, seed, "init", "--initial-branch=main")
	git(t, seed, "add", ".")
	git(t, seed, "commit", "-m", "initial commit")

	bare := filepath.Join(t.TempDir(), "remote.git")
	git(t, seed, "clone", "--bare", seed, bare)

	return "file://" + bare, "main"
}

// cloneUpgradeParams describes an npm upgrade, majors allowed, of the remote.
func cloneUpgradeParams(remote, defaultBranch string) jsUpdater.UpgradeParams {
	return jsUpdater.UpgradeParams{
		CloneURL:          remote,
		DefaultBranch:     defaultBranch,
		BranchName:        upgradeBranch,
		PackageManager:    "npm",
		AllowMajorUpdates: true,
	}
}

func remoteHasBranch(t *testing.T, remote, branch string) bool {
	t.Helper()

	return strings.TrimSpace(git(t, strings.TrimPrefix(remote, "file://"),
		"branch", "--list", branch)) != ""
}

func gitShow(t *testing.T, remote, object string) string {
	t.Helper()

	return git(t, strings.TrimPrefix(remote, "file://"), "show", object)
}

// git runs a git command in dir and returns its standard output. It runs with a
// home and an identity of its own, so a developer's signing, hooks or global
// configuration never reach the repositories the tests build.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"HOME="+t.TempDir(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@test.com",
	)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, output)

	return string(output)
}

func writeExecutable(t *testing.T, dir, name, body string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700)) // nosemgrep
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
}

func readFile(t *testing.T, dir, name string) string {
	t.Helper()

	content, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)

	return string(content)
}
