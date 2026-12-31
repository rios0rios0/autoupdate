# AGENTS.md

This file provides guidance to AI coding agents (Claude Code, Codex, Cursor, GitHub Copilot) when working with code in this repository.

## What This Project Does

AutoUpdate is a self-hosted Dependabot alternative. It discovers repositories across Git providers (GitHub, GitLab, Azure DevOps), detects outdated dependencies, and creates Pull Requests with version upgrades. Supports Terraform, Go, Python, JavaScript, Dart/Flutter, Ruby, Java, C#, Dockerfile, and CI/CD Pipeline ecosystems.

Three modes: **local** (`autoupdate [path]`) updates a single repo, **batch** (`autoupdate run`) reads a config file and processes multiple repos/providers, **self-update** (`autoupdate self-update`) downloads the latest release and installs it once its checksums match and, with `gh`, its build provenance is verified (`AUTOUPDATE_ATTESTATION`). A `version` command prints the current build version.

## Build and Test Commands

```bash
make build                    # Build binary to bin/autoupdate (~35s first time, <1s cached)
make debug                    # Debug build (no optimizations)
make install                  # Build and copy to ~/.local/bin/autoupdate
make run                      # Run via go run
make lint                     # Lint via pipelines scripts
make test                     # Test via pipelines scripts
make sast                     # Security scanning via pipelines scripts

go test ./...                 # Run all unit tests
go test -run TestFunctionName ./internal/domain/commands/  # Run a single test
go fmt ./...                  # Format code
go vet ./...                  # Static analysis
go mod tidy                   # Clean up dependencies
```

`make lint`, `make test` and `make sast` come from the shared
[rios0rios0/pipelines](https://github.com/rios0rios0/pipelines) makefiles, which the `Makefile`
`-include`s from `SCRIPTS_DIR` (default `~/Development/github.com/rios0rios0/pipelines`). Without
that checkout the targets do not exist; pass `SCRIPTS_DIR=<path>` to point at another one.

Unit tests carry **no build tag**, so plain `go test ./...` runs them. Reserve
`//go:build integration` for tests that need real infrastructure; this repository has none
today.

A test that cannot run in parallel says so in a comment above it, and the reason is usually
`t.Setenv` or `t.Chdir` — which Go refuses anywhere under a parallel ancestor.

## Architecture

Clean Architecture with `domain`/`infrastructure` split, wired via `go.uber.org/dig` dependency injection.

### Layer Flow

```
Cobra CLI (controllers) -> Commands (domain logic) -> Repositories (ports/adapters)
```

- **Entry point**: `cmd/autoupdate/main.go` builds Cobra commands, `cmd/autoupdate/dig.go` wires the DI container
- **Exit status**: a controller's `Execute` returns its command's failure (`entities.Controller`, and `LocalController` alike), every command runs it through `RunE` and `runtimeFailure`, and `main` logs the error and exits non-zero. `runtimeFailure` silences cobra's usage and its own `Error:` line for such a failure only: the command line was already accepted, so a mistake in it still prints the usage. A failure a controller only logs exits 0, which is how `autoupdate run` hid broken repositories from the job that ran it
- **DI registration**: `internal/container.go` registers all layers bottom-up (repos -> entities -> commands -> controllers)
- **Domain commands**: `internal/domain/commands/` — `LocalCommand` (single repo), `RunCommand` (batch mode), `SelfUpdateCommand`, and `VersionCommand`
- **Domain ports**: `internal/domain/repositories/` — `UpdaterRepository`, `LocalUpdater`, `PathScoper`, `BuildLimiter`, `ProviderRepository` and `CredentialResolver` (aliases of gitforge's), `GitCredentialResolver`, `OriginRepository`, `APITokenProvider`, `ImageRegistryRepository`, `ImageManifestRepository`, `ChartIndexRepository`, and `SelfUpdateRepository`
- **Infrastructure adapters**: `internal/infrastructure/repositories/` — updater implementations per ecosystem, plus `cmdrunner` (shared command execution), `gitlocal` (go-git operations for local and batch modes), `ociregistry` (container registry tag lists through the OCI Distribution API, with the Docker configuration's credentials), `helmchart` (the versions a Helm chart repository publishes: an `https://` repository's `index.yaml` or an `oci://` chart's tags, read anonymously and once per run), and `selfupdate`
- **Support utilities**: `internal/support/` — filesystem helpers (including the shared repository walkers, see below), remote file checker bridging `langforge` with `gitforge`, repo config loader for per-repo opt-out, and the shared changelog writer (see below)
- **Registries**: `provider_registry.go` (abstract factory for Git providers) and `updater_registry.go` (holds all updater implementations)

### Key External Libraries

- **gitforge** (`rios0rios0/gitforge`): Abstraction over GitHub/GitLab/Azure DevOps APIs. Domain entities (`Repository`, `PullRequest`, `FileChange`) are re-exported as type aliases from gitforge; `Dependency` and `DependencyChange` are autoupdate's own.
- **langforge** (`rios0rios0/langforge`): Language/ecosystem detection and shared version fetchers.
- **cliforge** (`rios0rios0/cliforge`): Shared CLI utilities including the self-update mechanism.
- **testkit** (`rios0rios0/testkit`): Base builder pattern for test data construction.

### Adding a New Updater

1. Create a new package under `internal/infrastructure/repositories/<ecosystem>/`
2. Implement `UpdaterRepository` (`Name()`, `Detect()`, `CreateUpdatePRs()`) and `LocalUpdater`
   (`ApplyUpdates()`); without `LocalUpdater`, `autoupdate run` falls back to the legacy
   per-updater `CreateUpdatePRs` clone instead of the clone-once batch pipeline
3. Register in `internal/infrastructure/repositories/container.go`
4. Add the ecosystem's default entry (`enabled`, `auto_complete`) to `configs/autoupdate.yaml`,
   the built-in defaults layer
5. Local mode (`autoupdate .`) picks the updater up through `LocalUpdater` with nothing more to
   do: `LocalCommand` runs every registered updater that implements it, is enabled and detects its
   ecosystem in the checkout (see "Every Ecosystem (Local Mode)" below). Add the ecosystem to
   `updaterNameForLanguage` in `internal/domain/commands/local_command.go` when langforge has a
   `Language` for it, and to `localUpgradeHandlers`/`prContentGenerators` only when it gets a
   dedicated local upgrade, as Go, JavaScript, Python and Dart have
6. Implement `repositories.PathScoper` only when `ApplyUpdates` finds the files it rewrites by
   walking the tree, and then filter what it walks through `opts.PathScope.Filter` before reading
   anything (see "Separate Pull Requests (Batch Mode)" below). An updater driving a package
   manager upgrades a whole project at a time and must not implement it

### Shared Updater Scaffolding

An updater owns what is specific to its ecosystem; everything the ten of them do
identically lives in one place, so a new updater is written by calling into it
rather than by copying a sibling.

- **Clone-and-push flow** (`internal/support/remote_upgrade.go`):
  `RunRemoteUpgradeRun` is what an updater calls -- it stages the changelog, hands
  the upgrade the `CloneTarget` it works on, removes the staged changelog whatever
  the outcome, and turns the `UpgradeOutcome` into the pull request.
  `RunRemoteUpgrade` underneath it skips a branch that already has a pull request
  open, honours a dry run and opens the pull request; `LogRemoteDryRun` prints the
  dry run.
- **Clone identity** (`internal/support/remote_clone.go`): `CloneTargetFor` builds
  the `CloneTarget` an updater embeds in its `upgradeParams`; `RemoteCloneScript`
  emits the bash that clones onto the upgrade branch and `CloneEnv` the
  environment it reads. The generated script never spells the clone itself.
- **Script execution** (`internal/infrastructure/repositories/cmdrunner`):
  `RunScript` writes and runs a generated script outside the repository;
  `RunCloneScript` adds the throwaway directory the clone-based flow works in and
  scrubs the auth token from a failed run's output; `RunUpgradeScript` wraps it
  and reads the markers the script echoes back -- `CHANGES_PUSHED` and the
  updater's own `<VERSION_VAR>_UPDATED`.
- **Commit block** (`internal/support/commit_script.go`): `CommitAndPushScript`
  closes every clone-based script -- commit under one of two subjects, push, and
  report `CHANGES_PUSHED`. It escapes the backticks around the version, which
  bash would otherwise read as command substitution.
- **Pull requests** (`internal/support/pull_request.go`): `PullRequestOpen`,
  `OpenPullRequest` and `PushChangesAndOpenPullRequest` -- the last for the
  updaters that commit through the provider API instead of a clone.
- **Release feeds** (`internal/support/version_feed.go`): `LatestVersion` reports
  the newest release or the empty string, which is how every updater says "the
  feed was unreachable, refresh the dependencies but leave the pin alone".
- **git** (`internal/support/git_command.go`): `GitCommand` is the only place this
  program looks git up on `PATH`, resolved with `exec.LookPath` on every call
  and deliberately not cached.
- **Script environment** (`internal/support/tooling_env.go`): `ScriptEnv` is what
  every `ApplyUpdates` builds its script environment from, never `os.Environ()`
  directly -- it moves the package managers' caches into the repository's
  workspace, and the Go caches into the cache the run shares between repositories
  (see "Per-Repository Workspace" below).

### Commit Signing

When `commit.gpgsign=true` is set in git config, commits are automatically signed using GPG or SSH (based on `gpg.format`). The signing key is read from `user.signingkey`. GPG passphrase is read from `GPG_PASSPHRASE` env var.

### Push Transport (Local Mode)

Push transport is auto-detected from the origin remote URL:
- **SSH** (`git@...`): Pushes through gitforge's `PushChangesSSH` with the SSH agent (`SSH_AUTH_SOCK`). go-git never runs the `ssh` binary, so `main.go` calls gitforge's `InstallSSHTransport()`, which makes every SSH connection honour the operator's ssh_config — the `HostName` and `Port` a host alias names, and the keys its `IdentityFile` names, honouring `IdentitiesOnly`; under WSL the Windows profile's `.ssh/config` too when git runs `ssh.exe` — and verify hosts against the known_hosts discovery (Windows profiles under WSL included), asking only for the host key types it records. Change that behaviour in gitforge, not here
- **HTTPS** (`https://...`): Uses gitforge's adapter pattern — resolves the provider from the URL, creates a token-enabled instance, and pushes with auth method retry

The `PushAuthResolver` interface in `gitlocal` abstracts the `ProviderRegistry` to avoid import cycles. Which token git and the provider API each get is decided once, before the upgrade runs (below).

### Credentials (Local Mode)

`LocalCommand` takes three ports beside the provider registry, which
`internal/infrastructure/repositories/container.go` binds:

- `repositories.CredentialResolver` (an alias of gitforge's `pkg/credentials` contract) ->
  `NewDefaultCredentialResolver()`, for the provider API's token: the forge's environment
  variables (`GH_TOKEN` before `GITHUB_TOKEN`, declined while `GITHUB_SERVER_URL`, `GITHUB_API_URL` or a `*.ghe.com` `GH_HOST` names another GitHub server; `AZURE_DEVOPS_EXT_PAT`, `SYSTEM_ACCESSTOKEN`,
  `GITLAB_TOKEN`, `GL_TOKEN`; a GitLab token is declined while a variable names a GitLab server
  other than gitlab.com: glab's `GITLAB_HOST`, `GITLAB_URI`, `GL_HOST`, `GITLAB_API_HOST` and
  `GITLAB_REPO`, semantic-release's `GL_URL`/`GITLAB_URL`, Lerna's `GL_API_URL`, Terraform's
  `GITLAB_BASE_URL`, or a GitLab CI job's `CI_SERVER_*`/`CI_API_V4_URL`, gitforge's
  `CheckGitLabTokenServer`), then its CLI (`gh auth token --hostname github.com`,
  `az account get-access-token` for the Azure DevOps resource; GitLab has none).
- Batch mode's git auth (`gitlocal.CollectBatchAuthMethods`) adds a GitLab CI job's
  `CI_JOB_TOKEN` only for a clone URL on the server that issued it (`jobTokenAccepted`):
  `Settings.GitLabCIServerHost`, which `FinalizeSettings` reads through the reader `main.go`
  installs (`entities.SetGitLabCIServerHostReader`, gitforge's `GitLabCIServerHost`: only the job's
  own `CI_SERVER_*` variables, failing when they are missing, unreadable or disagree, as when a job
  variable overrides `CI_SERVER_HOST`); with no server known, or no reader installed, it is not sent
  at all. gitforge matches GitLab by a substring of the URL (`gitlab.company.com` is
  GitLab too), so without that check a self-managed runner's job token reached gitlab.com, or a
  gitlab.com job's token another server.
- `repositories.GitCredentialResolver` -> `NewEnvCredentialResolver()`, for git's token: the same
  reading of the same variables, and never a CLI. One implementation reads both tokens, so they
  agree on order, trimming and the GitLab host check.
- `repositories.OriginRepository` -> `gitlocal.OriginRepository`: origin's push URLs as go-git
  reads them, and the server a remote URL reaches, an SSH alias resolved through
  `kevinburke/ssh_config`.

Before anything touches the checkout, `Execute` settles what it will upgrade -- the primary
language's dedicated upgrade (`detectPrimaryUpgrade`) and every other ecosystem's updater
(`localUpdatersFor`), both read from disk -- so a checkout nothing applies to stops the run before
gh or az runs. It then reads
origin's push URLs (a checkout go-git cannot read -- a subdirectory, a linked worktree -- is an
error, never a guess from what git printed, because the push reads them through go-git too), and
then calls `resolveLocalTokens` (`internal/domain/commands/local_credentials.go`):

- A GitLab origin whose server (`OriginRepository.HostName`) is not gitlab.com fails with
  `ErrSelfManagedGitLab`, `--token` or not: gitforge's parser takes any SSH host containing
  `gitlab` for GitLab, and its provider only talks to gitlab.com. `altssh.gitlab.com`, where
  gitlab.com serves SSH on port 443 (GitLab's documented `Host gitlab.com` stanza), counts as
  gitlab.com (`onGitLabDotCom`, matched case-insensitively).
- `--token` is the operator's explicit choice and serves both git and the API.
- Otherwise `localTokens.Git` is `GitCredentialResolver`'s token, or empty. When it is empty and
  **any** of origin's push URLs is http(s), the run fails with `ErrNoPushToken`. Any, not the
  first: go-git's URL list is every `url` followed by every `pushurl`, it pushes to the last one,
  and `collectAuthMethods` picks its adapter from the first. The check reads the push URLs, not
  `git remote get-url`, which applies global `insteadOf` rules the push never sees.
- The API's credential is asked for once here to fail fast (an empty token counts as none), and
  `localTokens.API(ctx)` asks again each time the token is used: right before
  `createLocalPRForProject`, and in `localMigrationProvider`, which the Go upgrade calls through
  `LocalUpgradeOptions.MigrationProvider` only after the push, when a newer major is waiting. An
  Azure CLI token lasts about an hour, and az can hand out a cached one with minutes left.
- `API` only reaches gitforge's provider calls, which talk to fixed API hosts. `Git` reaches
  everything git does: the HTTPS push (`gitlocal.collectAuthMethods`), the scripts' `AUTH_TOKEN`
  rewrites, and the migration's `FileGitAuthConfig`. Never hand `API` to any of those. The push
  picks its adapter by a **substring** of origin's first URL (`MatchesURL` is
  `strings.Contains(url, "github.com")`) and then pushes to origin's last URL, so the token git
  holds goes to whatever host that last URL names: a lookalike such as `github.com.example.net`,
  or, with a `pushurl` or a second `url` behind a URL that contains `github.com`, any host at
  all. `--token` and the environment's token have always been exposed that way (gitforge is
  narrowing it on the push side); a token the operator never exported must not be.
- Migration notes are redacted with both tokens (`migrationParams.secrets`), because a provider
  error can carry the API's token into the pull request description and the commit message.
- The request names `Organization` (from origin) only on Azure DevOps, so `az` issues the token in
  that organization's Entra tenant.
- One INFO line names `Credential.Source` ("gh CLI", "GITHUB_TOKEN environment variable",
  "--token flag"); the token is never logged. A failure names the forge and wraps the chain's
  error, which lists every source tried and matches `credentialEntities.ErrNoCredential`. A dry
  run logs a credential failure as a warning and goes on.

`autoupdate run` never consults these resolvers: `providers[].token` stays required. Tests stub
both resolvers with gitforge's `test/doubles.CredentialResolverStub`, or use gitforge's real
`EnvCredentialResolver` over a `Lookup` map or its real chain over `CLIRunnerStub`, never the
bound chain, which would run the real `gh` and `az`; `gitlocal.OriginRepository{SSHHostName: ...}`
keeps the operator's SSH configuration out of them. `initRepoWithoutCommits` in
`local_credentials_test.go` gives `Execute` a Go repository with no commit, so a test stops at
`detectDefaultBranch`, right after the credentials and before any upgrade reaches the network.

### Every Ecosystem (Local Mode)

`autoupdate .` upgrades every ecosystem the checkout uses, as `autoupdate run` upgrades the
repository (`internal/domain/commands/local_ecosystems.go`):

- **What runs.** `detectPrimaryUpgrade` reads the primary language through langforge and takes its
  dedicated upgrade from `localUpgradeHandlers` (Go, JavaScript, Python, Dart), which keeps the
  credential rules above and, for Go, prepares the major migrations after its push.
  `localUpdatersFor` then takes, in name order, every registered updater that implements
  `LocalUpdater`, is enabled, and detects its ecosystem, leaving out the one the dedicated upgrade
  covers. Detection calls each updater's own `Detect` against a `support.CheckoutProvider` built
  without an API, which answers `HasFile`, `ListFiles` and `GetFileContent` from disk the way the
  forges answer them (a regular file; a suffix match over the whole tree the shared walker
  enters), so it finds what batch mode finds in the same tree: Terraform below the root, a nested
  Go module, a Dockerfile, a pipeline.
- **One branch, one pull request.** A checkout whose only ecosystem is the primary language's, and
  that language has a dedicated upgrade, runs exactly as before (`runDedicatedUpgrade`): that
  upgrade's own branch, commit, push and pull request. Anything else runs `upgradeEveryEcosystem`
  on the branch `buildAggregateBranchName` names, and stops when a pull request from it is
  already open. The dedicated upgrade goes first, told the branch through `LocalOptions.branchName`
  (each dedicated upgrade's `LocalUpgradeOptions.BranchName`); the others then run through the
  batch helper `runUpdatersOnBranch`, and `FlattenOnto` folds their snapshots into a second commit,
  pushed through `LocalGitContext.StageCommitAndPush` and therefore signed with the operator's git
  configuration. The aggregate title and description builders name every contributor. A dedicated
  upgrade that returns an error ends the run; one that sets `localPRInfo.Failure`, as the JavaScript
  one does when its package manager failed, does not: the others still run, the pull request is
  opened for what changed, and the run returns the failure at its end.
- **The operator's work.** The run stashes uncommitted work once, before the dedicated upgrade, so
  that upgrade's own `PrepareBranch` finds a clean tree and stays on the branch; the work is put
  back on the starting branch at the end, as `PrepareBranch` does when it stashed.
- **Rollback in a checkout.** go-git's hard reset deletes every file its index does not list,
  ignored ones included: harmless in batch mode's throwaway clone, data loss in a checkout (a
  `.terraform` cache, an `.env`). `gitlocal.OpenCheckout` opens the checkout for the snapshots, and
  its `RestoreSnapshot` resets through git itself (`git reset --hard`, then `git clean -d` without
  `-x`). Never roll a checkout back through a `BatchGitContext` opened any other way.
  `TestOpenCheckoutRestoreSnapshot` pins it.
- **Tokens.** The updaters get a `support.CheckoutProvider` built over the API provider
  (`localTokens.API`) and git's token (`localTokens.Git`). API calls carry the API's token;
  `AuthToken()` answers git's, because an updater hands it to git -- the Go updater writes it into
  its script as `AUTH_TOKEN` and `GIT_HTTPS_TOKEN` -- and `APIToken()` names the API's, which
  `support.ProviderTokens` adds to whatever redacts with a provider's tokens (the Go migration
  notes). Of the updaters' `ApplyUpdates`, only the Go one reads `AuthToken()` today.
- **Caches and cleanup.** No tooling directory and no shared cache: `ScriptEnv("")` leaves the
  operator's own package-manager caches in place, as the dedicated upgrades always did. Local mode
  never removes stale aggregate branches; that stays `autoupdate run`'s.

### Config System

Configuration is **layered**: built-in defaults (`configs/autoupdate.yaml`, embedded via
`go:embed` in `configs/embed.go`) -> published defaults (the same file fetched from `main`,
best effort) -> the operator's file (`--config`, else `~/` or `~/.config/`) -> the target
repository's own `.autoupdate.yaml`. Each layer overrides only the keys its document
declares. `internal/domain/entities/config_layers.go` is the engine; `configLoader` in
`internal/infrastructure/controllers/config_helpers.go` assembles the first three, and
`ApplyRepoOverlay` folds the fourth per repository.

The mechanism is `yaml.v3` decoding into a *non-zero* struct: only the keys the document
carries are assigned, so absent-versus-`false` needs no pointer fields -- `ExcludeForks`,
`ExcludeArchived` and `Concurrency` stay value types. Maps are the exception (each value
decodes into a fresh zero element), so `Updaters` is blanked before the decode and re-merged
with `MergeUpdatersConfig` afterwards. Apply is atomic, and a comments-only document returns
`io.EOF`, which is a layer with nothing to say rather than a broken one.

Only the operator's layer is `ScopeOperator`. The other three decode through
`RestrictedConfig`, which has **no field** for `providers`, any credential,
`aggregate_branch_prefix`, `concurrency`, `image_registries` or `image_mirrors` -- enforcement by schema, not by
a check that has to run at the right moment. `operatorOnlyKeys` only reports what was ignored. One field it *does*
have is accepted in one direction only: `cleanup_stale_branches` may be switched **off** by
a restricted layer and never on (`acceptSwitchOff`). Off can only ever remove an action, and
`applySkipCleanupFlag` is applied in the controller *before* this layer is folded, so
honouring an enable would override `--skip-cleanup`. The working directory is never
searched, and finding no configuration is not an error: the built-in defaults are the base
of every run. `ApplyRepoOverlay` also tolerates nil settings, which is the state
`LocalController` deliberately keeps working in.

`ValidateSettings(settings, batch)` mirrors AutoBump's: `batch=true` requires a provider,
`batch=false` does not, because `autoupdate .` takes its provider from the repository's own
`origin` remote. `aggregate_branch_prefix` is operator-only *and* validated
(`ValidateAggregateBranchPrefix`): it aims a destructive operation, so it must name a branch
git accepts, contain a `/`, and not stop at one -- `chore/` would match AutoBump's
`chore/bump-*` branches.

**Repository exclusions:**
- **Global**: `exclude_repos` in the operator's config -- right-anchored glob list matched
  against `<org>/<repo>` (or `<org>/<project>/<repo>` on Azure DevOps).
- **Per-repo**: `.autoupdate.yaml` in the target repository's root. `skip: true` (with an
  optional `reason`) opts out entirely; the same file is also the project settings layer.
  `narrowToProjectSchema` prunes it to the keys the layer may carry before it is applied.
- `entities.ExcludesSelf` is the shared predicate. `filterRepositories` calls it
  organization-wide, and `loadRepoSettings`/`resolveLocalSettings` call it again once the
  repository's own file has been folded in -- which is the only pass in which a repository's
  own `exclude_*` keys can act, since the first ran before that file existed to be read.

### Changelog Writing (Keep a Changelog and chlog)

Every updater records its entries through `internal/support` — never write `CHANGELOG.md` or a
fragment directly from an updater. The helpers detect the target repository's format and pick the
destination, so the two formats cannot drift apart:

- `RecordObservedDependencyChanges(ctx, repoDir, observe, fallback, summary)` — what a script-driven
  updater calls once its package manager has run. The updater's `DependencyObserver` reads what moved
  and the call writes it (rules below). The observers live beside their updaters:
  `golang/module_changes.go`, `python/package_changes.go`, `dart/package_changes.go`,
  `ruby/gem_changes.go`, `java/artifact_changes.go`, `csharp/package_changes.go` and
  `javascript/package_changes.go` (lockfile resolvers in `javascript/lockfile_versions.go`, picked from a
  map keyed by lockfile name), each reading its
  manifests through `support.ReadModifiedFiles` and comparing them with `support.DiffDeclaredVersions`
  (names matched the way the subject matches them — PEP 503 for Python) and `support.PinChanges`.
- `LocalDependencyChangelogUpdate(repoDir, changes)` — for the updaters that compute their upgrades in
  Go (`terraform`, `dockerfile`, `pipeline`), fed by each one's `dependencyChanges(upgrades)`.
- `LocalChangelogUpdate(repoDir, entries)` — plain bullets, on disk. Every production path writes on
  disk: `autoupdate run` reaches each updater through `ApplyUpdates` on a go-git clone, and
  `autoupdate .` works in the user's checkout.
- `RemoteChangelogChanges`, `StageRemoteChangelog` and `ChangelogUpdateScript()` serve only the legacy
  `CreateUpdatePRs` paths, which `autoupdate run` no longer reaches because every updater implements
  `LocalUpdater`; they keep the generic sentences, since the clone-based script never lets Go see the
  upgraded tree. Every standalone (`autoupdate .`) flow writes the changelog in Go after its script, so
  nothing is staged before an upgrade any more — which is also why the JavaScript cosmetic-lockfile
  check runs before the changelog is written and has no fragment of its own to undo.

**Statements about dependencies name them.** They are written in one grammar
(`internal/domain/entities/dependency_change.go`): ``changed the <subject> `name` from `old` to
`new`, … and `name` from `old` to `new` `` — at most `MaxDependenciesPerEntry` (five) per line,
singular subject for one item — or ``changed the Go version from `old` to `new` `` for a version pin.
The subjects are a closed registry (`dependency_subjects.go`), and parsing accepts nothing else, so a
maintainer's sentence that merely mentions a version is never read as one to rewrite. The
per-upgrade Terraform and Dockerfile statements written before this grammar parse as one-item lists,
and a small recogniser maps the old pipeline shape onto the new subjects.

An observer compares `HEAD` with the working tree (`support.ModifiedPaths`, `support.HeadFileContent`).
That isolates exactly one updater's changes in batch mode, where `HEAD` is the previous updater's
snapshot commit, and the upgrade in local mode, where it is the commit the branch was cut from. It
names the dependencies the repository *declares* — for Go every requirement, `// indirect` ones
included, because `go.mod` declares them; elsewhere the packages a manifest names, at the version the
lockfile resolves — and never transitive packages only a lockfile lists. A Gradle build's versions are
never rewritten and its dependency locks are transitive, so only the wrapper version is named there.
pdm.lock and pyproject.toml are read with line scanners rather than a TOML parser, following
`pyprojectUsesPDM`; the pyproject's quoted requirements only ever *filter* what the lock resolved. It
returns `(nil, nil)` only when everything it owns parsed and nothing declared moved; a format it cannot
read is an error, which records the updater's generic `fallback` sentence rather than nothing. A panic
is recovered for the same reason, and because it would otherwise end the batch run's errgroup.

`mergeDependencyChanges` (`internal/support/changelog_merge.go`) folds a run into what is pending,
**updating a dependency in place** rather than naming it twice. The surviving mention keeps the lowest
`from` any mention records (the version the last release shipped) and takes this run's `to` — even
when it is lower, because a Go hold cascade or a revert really moved it down. Other mentions lose the
item and a statement left naming nothing is removed; a dependency ending where it started is dropped.
A mention filed outside the default bucket (`### Security`, a chlog kind other than `Changed`) wins,
because a maintainer put it there. New names only ever go into new lines, and statements about
dependencies this run did not move stay byte-identical, so merging the same run twice changes nothing.
Never mentions: prose, the generic sentences, nested bullets, multi-line fragment bodies, `.yml`
fragments (chlog never compiles them), fragments with keys other than `kind`/`body`/`time` (`breaking`
would be lost), and symlinked fragments, which are never followed because the repository is untrusted
input in batch mode. A rewritten fragment keeps its path, kind and time, since chlog orders by time.

When nothing declared moved, nothing is written — unless nothing is pending at all, in which case the
updater's `summary` sentence is. The shared pipelines' `basic-checks` fail a `chore/autoupdate-*` pull
request that adds no changelog change while none is pending, so a transitive-only run straight after a
release would otherwise open a pull request that cannot pass.

The wording is constrained by autobump: its release-time `DeduplicateEntries` (gitforge) strips
versions and backticks and drops an entry whose words overlap another's by 0.9 of the shorter one.
Library lines survive because their names differ, and that is why the pipeline subjects avoid the
word "version" — ``changed the Python version …`` would vanish into ``changed the python pipeline
version …``. `TestDependencyEntriesSurviveReleaseDeduplication` runs gitforge's function over every
shape; a new subject needs a row there.

Plain entries — generic sentences, fallbacks, summaries — keep the exact-match check:
`newChangelogEntries` (`internal/support/changelog_dedupe.go`) drops an entry the repository already
records as pending, after normalizing the bullet marker, backticks, whitespace and case. Released
sections are never compared against; they are history, and the same dependency moving again after a
release is a new fact.

Every `CHANGELOG.md` edit goes through one `changelogDocument` (`internal/support/changelog_unreleased.go`),
which reads and writes `[Unreleased]` with one heading rule and records each bullet's line span,
continuation lines included. A rewritten bullet keeps its marker, indentation and line ending; new
bullets go **after the last continuation line** of the last `### Changed` bullet, and a missing
`### Changed` is created in Keep a Changelog order. Do not call gitforge's `InsertChangelogEntry`: it
inserts at the first line that is not a bullet, which lands between a wrapped bullet and the rest of
its sentence.

chlog (`internal/support/chlog.go` + `internal/domain/entities/chlog.go`) is detected from a
`.chlog.yaml`/`.chlog.yml` or a `.changes/unreleased/` directory. When detected, entries become one
fragment file per statement (`<unixnano>-<hex>.yaml` with `kind`/`body`/`time`, each a nanosecond
older than the last so the release lists them in order) and `CHANGELOG.md` is left untouched — editing
it would recreate exactly the merge conflicts chlog exists to remove. The configured
`changesDir`/`unreleasedDir`/`kinds` are honored, and paths are validated against escaping the
repository root because `.chlog.yaml` is untrusted input from a repo autoupdate does not own. A broken
or unreadable `.chlog.yaml` fails loudly rather than falling back to `CHANGELOG.md`. What remains
ecosystem-specific is the observer and the fallback and summary sentences.

A fragment is emitted byte for byte the way `chlog new` emits one, which is why
`ChlogFragment.MarshalYAML` builds the mapping by hand instead of letting the encoder marshal the
struct. Marshalling the struct leaves the style to the encoder: `kind` and `body` come out as plain
scalars whenever they happen not to need quoting, and `time` comes out as a bare YAML timestamp — a
`!!timestamp` where chlog wrote a `!!str`. A repository that files entries through both tools then
holds fragments in two shapes with two types under the same key, and anything reading them more
strictly than a Go struct decoder trips on autoupdate's alone. Every scalar is therefore
single-quoted and the timestamp is pre-formatted as RFC3339Nano in UTC. `chlog`'s optional
`breaking` key is deliberately never written: a dependency bump is not a breaking change, and chlog
omits the key when it is unset. The golden assertions in `internal/domain/entities/chlog_test.go`
are what keep the two writers in step, so a change to the shape needs the golden strings updated
against real `chlog new` output rather than against what the encoder happens to produce.

### Repository Walking (what an on-disk scan can see)

`WalkFilesByExtension` and `WalkFilesByPredicate` (`internal/support/filesystem.go`) are how every
updater finds files in a clone. Both delegate to one unexported `walkFiles`, so the rule about which
directories are entered lives in exactly one place — two hand-copied loops would drift, and a caller
cannot tell which of the two it is getting.

The rule is a **deny list**, `skippedWalkDirs` in `internal/support/walk_skip.go`, and the direction
matters. These walkers feed dependency *discovery*, where a default of "skip" fails silently: nothing
is found, no error is raised, and the run reports success with zero upgrades. "Hidden" does not mean
"not the repository's own source": `.github/workflows/ci.yaml` is both, and the pipeline updater must
see it. Do **not** replace the deny list with an allow list of hidden directories that matter, and do
not add an opt-in parameter or a second walker variant: a missing allow-list entry fails silently, and
an opt-in leaves the blind behaviour as the default every future caller inherits. A forgotten deny-list
entry costs a slower walk and at worst a match inside a derived tree — loud, and visible in the diff.

Every entry names a tree the repository does not author: version-control metadata, vendored code
(`vendor`, `node_modules`) and tool caches (`.terraform`, `.venv`, `.gradle`, …). `.git` is the
reason the list exists at all — callers feed results straight into `support.WriteFileChanges`, which
writes back under the root, so a match there would rewrite repository internals. Editor state
(`.idea`, `.vscode`) is deliberately absent: it is committed by the repository, so excluding it would
need exactly the case-by-case reasoning the deny list exists to avoid.

Go module discovery is the one caller that filters further on its own: `moduleDirsFromPaths`
(`internal/infrastructure/repositories/golang/modules.go`) drops hidden, vendored and `testdata`
segments, and must keep doing so — the generated upgrade script discovers modules with
`find ... -not -path '*/.*/*'`, and the two sets must not disagree about which modules get upgraded.

### Stale Branch Cleanup

Because the aggregate branch is dated (`chore/autoupdate-YYYY-MM-DD`), every run on a new day creates a new branch, so unattended runs stack up abandoned branches. `cleanupStaleAggregateBranches` (`internal/domain/commands/cleanup.go`) runs in `processLocalUpdaters` right after the clone and before `CreateBranchFromDefault`: it lists the remote branches, keeps those carrying the aggregate prefix (never the target branch), closes each one's PR via `ForgeProvider.ClosePullRequest`, then deletes the branch through `BatchGitContext.DeleteBranch` (remote **and** local — a leftover local branch would make the branch still look like it exists). It sits after the same-day `PullRequestExists` check, so a PR is never closed without a replacement being opened; with `separate_pull_requests` that check is made for every branch the run would open, and today's branches whose pull request is open join the target branch in the list of branches it keeps (`filterStaleAggregateBranches`'s `keep`), while one of today's without an open pull request is deleted and recreated, because the push is not forced. It is opt-out: `entities.CleanupEnabled` treats an unset `cleanup_stale_branches` as enabled, and the persistent `--skip-cleanup` flag (applied by `applySkipCleanupFlag` in `controllers/config_helpers.go`) overrides the config per run. `entities.ResolveAggregateBranchPrefix` (`aggregate_branch_prefix`, default `chore/autoupdate-`) feeds both `buildAggregateBranchName` and the cleanup filter so they cannot diverge. Cleanup is best-effort: failures are logged and skipped, never aborting the update run.

### Separate Pull Requests (Batch Mode)

`separate_pull_requests` (`entities.SeparatePullRequest`, `internal/domain/entities/separate_pull_request.go`)
sends the upgrades to some of a repository's files to a pull request of their own. An entry names the
branch (`buildSeparateBranchName`: `<prefix><name>-<YYYY-MM-DD>`), the files (`paths`, matched with
`matchPathGlob`, the `image_registries` matcher, so a pattern matches a whole path and a directory's
bare name covers nothing inside it) and, optionally, the repositories (`exclude_repos` patterns).

- **Validation.** `ValidateSeparatePullRequests`: at most `MaxSeparatePullRequests` (10) entries, a
  name of lowercase letters and digits joined by single `-`, `_` or `.` (Azure DevOps compares branch
  names case-insensitively) of at most 40 characters, unique names, at least one path, and patterns
  that parse. The operator's layer is checked in `ValidateSettings`, which fails the run, because a
  typo that silently matched nothing would fold the upgrades back into one pull request. Nothing
  validates a restricted layer after it is folded, so `RestrictedConfig.applyTo` checks the entries
  as it applies them and ignores the key with a warning. The key is in `projectLayerKeys`, and a
  list replaces the one below it wholesale (`[]` turns the split off).
- **Scope.** `entities.PathScope` is the part of the repository one pull request carries: a file
  belongs to the first entry, in configuration order, that covers it, or to the main pull request
  when none does, so every file belongs to exactly one. Its zero value is the whole repository,
  which is what local mode and a run without the setting use.
- **Who splits.** Only an updater implementing `repositories.PathScoper` can be told to leave files
  alone: `terraform`, `dockerfile` and `pipeline`, which filter the files they walk through
  `opts.PathScope.Filter` before reading them, so planning, rewriting and the changelog entries all
  see only the files in scope. The one reader outside it is the Terraform chart scan, which reads
  every `.tf` file for the module calls that decide what a release deploys and still plans only the
  places in scope (see "Helm Chart Pins in Terraform"). A package manager upgrades a project at a
  time, so every other updater runs once, for the main pull request, with the whole repository in
  reach.
- **Passes.** `planPullRequestPasses` (`internal/domain/commands/pull_request_passes.go`) returns the
  main pass first -- every updater, the scopers given the main scope -- and one pass per entry that
  applies to the repository, holding only the scopers. With no entry applying, or no applicable
  updater a `PathScoper`, it returns one pass with the zero scope: the run is exactly the one it
  was before the setting existed, PR-exists checks included.
- **Idempotency and cleanup.** `pendingPullRequestPasses` asks `PullRequestExists` for every branch.
  A pass whose pull request is open is skipped, and its branch joins cleanup's keep-set; the clone
  is skipped only when every pass's pull request is open.
- **One clone, one pass after another.** `runPullRequestPasses` runs the passes in the same clone.
  `CreateBranchFromDefault` branches from HEAD, and a pass that did not open its pull request leaves
  the clone on its own branch, with its commit or uncommitted upgrades, so before every pass after
  the first `returnToBase` hard-resets, switches to the default branch, and requires HEAD to be the
  commit captured right after the clone and the worktree to be clean; otherwise the remaining
  passes are not assembled. A pass that fails is counted and the next one still runs.
- **Verification.** `verifySeparatePullRequest` runs after `FlattenToWorktree`, before the commit:
  every path `BatchGitContext.ChangedPaths` reports (go-git's status: tracked changes and untracked
  files, never ignored ones) must be in the pass's scope or a changelog path
  (`support.ChangelogPaths`: `CHANGELOG.md`, or a file directly in chlog's unreleased directory).
  Anything else means an updater claimed `PathScoper` and wrote outside its scope, and the pull
  request is not opened.
- **Text.** `nameSeparatePullRequest` ends a separate pull request's commit subject and title with
  ` in <name>`, and `separatePullRequestNote` opens the description of every pull request of a split
  run. Auto-complete comes from the pass's own updaters (`anyAutoComplete(pass.updaters)`), so an
  updater that asked for it and contributed nothing cannot complete a separate pull request; the
  target branch comes from every applicable updater, so all of a repository's pull requests target
  the base they were branched from. `warnDirectoryPatterns` warns about a wildcard-free pattern that
  names a directory of the clone.
- **Changelog conflicts are expected.** With Keep a Changelog, two pull requests append to the same
  `[Unreleased]`, so the second to merge conflicts; the next run rebuilds any pull request still
  open from the new base. chlog fragments never conflict.

`run_command_separate_pull_requests_test.go` drives real runs against a bare remote and asserts the
trees each branch pushed; `TestApplyUpdatesHonoursPathScope` and its siblings in `dockerfile` and
`pipeline` pin each updater's filtering.

### Version Pins Only Move Forwards

A version pin is rewritten **only when the fetched release is strictly newer** than the one already
there. `support.IsNewerVersion` (`internal/support/version.go`) is the single answer to that question
and every updater goes through it — never `current != latest`, which is what made autoupdate downgrade
a repository that had moved past the release feed. The feeds answer a narrower question than they look:
nodejs.org/dist reports the newest *LTS* line, the Java feed the newest *LTS* JDK, the Python and Ruby
feeds the newest *stable* series, so a repository on Node 26 or JDK 27 is ahead of "latest".

The Java feed is endoflife.date's `eclipse-temurin` product. Its `java` product answers 404, and a
failed lookup only means "leave the pin alone", so pointing at it would silently freeze every
`.java-version`. Temurin names a release by more than the JDK version:
`25.0.4.1+1` is JDK 25.0.4 rebuilt once, build 1. `jdkVersion` (`java/version_fetcher.go`) therefore
trims the name to `MAJOR.MINOR.PATCH` before it reaches `.java-version`, the branch name and the
commit message, and refuses a name it cannot read rather than writing it. The fetcher also takes
the highest active LTS cycle rather than the first one listed, because the feed does not list the
cycles in order.

The rule exists on both sides of the Go/bash seam, because both sides act on it. Go decides
`NeedsVersionUpgrade`, which picks the branch name, the commit message, the changelog entry and the PR
title; the generated script re-reads the pin from the clone and decides whether the file is actually
rewritten. `support.VersionGuardScript()` emits the bash counterpart —
`autoupdate_version_is_newer <candidate> <current>`, plus `autoupdate_image_tag_is_older <file> <image>
<version> [tag-pattern]` for Dockerfile base images, where one file may pin an image several times and
the `sed` that rewrites them compares nothing. `internal/support/version_test.go` runs the same table
through both implementations, so they cannot drift. That table is the only thing keeping the two
halves honest, so a new comparison rule needs rows that would actually tell them apart — `rc.1`/`rc.2`
agree under string and semver ordering, `rc.2`/`rc.10` do not. Any script fragment that calls a guard must emit
`VersionGuardScript()` itself rather than inheriting the definition from whatever ran before it.

Comparison follows Semantic Versioning precedence on both sides: a final release outranks any
pre-release of the same version, and build metadata is excluded entirely. `parseVersion` captures what
follows a `+` only to keep the version recognisable and then drops it, so `1.0.0+build.1` and `1.0.0`
compare equal and neither is rewritten to the other — folding it into the pre-release slot instead got
that wrong in both directions.

The three single-line pin files — `.java-version`, `.python-version`, `.ruby-version` — share
`support.VersionPinUpdateScript` for the same reason. JavaScript and C# are not callers: one keeps
two pin files in step, the other reads its pin out of `global.json`.

The five ecosystems that rewrite `Dockerfile` base images share one emitter,
`support.DockerfileTagUpdateScript`, which takes the image names, the shell variable holding the
version, and any prelude deriving it (Java pins a bare major, .NET a major.minor). It emits the
guard itself, so a caller cannot end up with the walk but not the comparison — which is exactly how
the blanket `sed` survived in some of them. Add an ecosystem by adding a call, not a sixth copy of
the loop.

Anything not shaped like a dotted numeric version — `lts/*`, `system`, `jruby-9.4.0.0`, `3.13t` — fails
the comparison and the pin is left alone: those are deliberate choices by the repository being updated,
and a release number from an unrelated channel is not a comparable replacement. `terraform`,
`dockerfile` and the Go Dockerfile tag rewriter (`golang/dockerfile_tags.go`) reach the same conclusion
through `golang.org/x/mod/semver` directly, since they compare registry tags rather than pin files. The
Terraform updater's image pins go through `support.IsNewerVersion` instead, because their tags can have
four parts, which `semver` refuses (see "Image Pins in Terragrunt Files" below).

The Go updater settles the Go version **before** its script writes `go.mod`:
`capGoVersionToBuilders` lowers the go.dev version to the lowest Go shipped by any official `golang:`
builder the rewrite cannot move to it, and the version context (branch, commit, changelog, PR) is built
from that capped version. `resolveGolangTag` resolves only to exactly the target Go version, under the
pinned suffix or a newer `-alpine<major>.N` of the same Alpine major; there is no lower-patch fallback,
because a builder below the go directive fails every build run with `GOTOOLCHAIN=local`. Debian
suffixes are opaque, not a family. Digest-pinned clauses neither move nor cap.

### Majors Are Allowed by Default

`allow_major_updates` (`entities.MajorUpdatesAllowed`, unset means **true**) decides whether
an upgrade may cross a major version boundary. It is settable in any layer, including the
target repository's own `.autoupdate.yaml` -- unlike `cleanup_stale_branches` it is accepted
in *both* directions, because it starts nothing and destroys nothing: it decides which
version a rewrite writes into a manifest, and a repository declining majors is declining
upgrades for itself.

On by default because a dependency held back is a dependency whose CVEs are never
remediated, and the fix is often only in the next major -- Spring Framework 6.2.x carried
six unpatched advisories whose only remedy was 7.0.x, and no 6.2 release ever shipped one.
Refusing the major there does not avoid risk, it accumulates it silently. What catches a
breaking change instead is the pipeline: the pull request builds, tests and lints the
repository, so an incompatible major arrives as a red check on a branch rather than as a
broken main. That is a more accurate signal than a version-number heuristic, which cannot
tell a rename from a rewrite.

Every updater reads it, but what it *means* splits in two.

The ones that pick a version in Go -- `golang`, `terraform`, `pipeline`, `csharp`, `ruby`'s
`.ruby-version` pin and `dockerfile` -- go through `support.AcceptsUpgrade`, which is
`IsNewerVersion` plus the major question so the two are asked together at every call site
rather than each ecosystem re-deriving the second one.

The ones that shell out to a package manager select a flag instead, because the plain
command resolves *inside* the ranges the manifest already declares and so can never cross a
major on its own. Each ecosystem needed a different one:

| Updater | Majors allowed | Majors refused |
|---|---|---|
| `dart` | `pub upgrade --major-versions` | `pub upgrade` |
| `python` (PDM) | `pdm update --unconstrained` | `pdm update` |
| `javascript` (pnpm) | `pnpm update --latest` | `pnpm update` |
| `javascript` (yarn) | `up <names>` / `upgrade --latest` | `yarn upgrade` |
| `javascript` (npm) | `npm-check-updates -u --peer` then install | `npm update` |
| `ruby` (gems) | `~>` bounds raised around `bundle update` | `bundle update --minor` |
| `java` | `-DallowMajorUpdates=true` | `-DallowMajorUpdates=false` |

Three of those deserve a note. **yarn** is decided at run time, because Berry replaced
`upgrade` with `up` and only Classic understands `--latest`, and nothing on the Go side
knows which is installed. With majors allowed, `javascript/raise_ranges.js` runs yarn and pnpm: it names to
Berry's `up` only what is declared as a plain version, because `up '*'` looks an alias, a `workspace:`, a
path or a patch up in the registry by its local name, and then fails for the whole project or replaces
the entry; it makes one call for each kind of range, because `--exact` and `--tilde` count for a whole
call and without them `up` loosens a pin to `^`; and it runs any of the three again without a package the registry does not resolve. What it leaves
out is printed as `JS_DEPENDENCY_LEFT_OUT=` and reaches the log and the pull request
(`javascript/left_out.go`). **npm** has no built-in range-raiser at all, so `npm-check-updates`
is fetched with `npx --yes` and a failure degrades to the plain `npm update` -- an offline
runner gets a smaller upgrade rather than none. ncu ignores peer ranges unless asked, so it
runs with `--peer` unless a `.ncurc*` file of the repository sets the `peer` option (a CLI flag would
override the file); and `writeNpmMajorUpgradeCommands` snapshots `package.json` and
`package-lock.json` before ncu, so when the raised manifest cannot be installed (ERESOLVE) it
restores both, prints the install tail and `JS_LOCKFILE_REFRESH_FAILED=true`, and runs
`npm update` again within the declared ranges -- a raised manifest beside a stale lockfile would
break the repository's `npm ci`, and failing the updater instead would throw away the Node.js pin,
the Dockerfile tags and every in-range update on every run while the packages conflict, so it
degrades to the smaller upgrade the way **ruby** does below. **ruby** is the one that needs the manifest
edited: bundler has no flag meaning "raise the Gemfile bounds", so `gem "rails", "~> 6.0"`
would stay on 6.x for ever. `support.GemfileConstraintScript` works in two moves around
`bundle update`. Before it, every pessimistic (`~>`) constraint on a `gem` line is widened
to `>=` so the resolution may cross the major; after it, each one is re-tightened to `~>`
the version that resolved, at the precision the repository wrote -- `~> 6.0` becomes
`~> 7.1`, and a constraint whose gem stayed inside its bound is put back untouched -- and
`bundle lock` reconciles the lockfile, whose DEPENDENCIES block still records the widened
requirements the resolution ran against and which a frozen install would otherwise refuse.
The widening is a means, not the result: a `>=` left behind would be permanent, so turning the
key off again would restore nothing and every later resolution, by any tool, would be free
to take the next major. Raising the bound and keeping the operator is the contract
`pub upgrade --major-versions` and `npm-check-updates` honour too. When the widened
resolution fails, the manifest is restored and `bundle update` retried within the declared
bounds, so a conflict between two new majors degrades to the smaller upgrade rather than to
a dropped ceiling beside a stale lockfile. The rewrite is anchored on the `gem` call rather
than on the operator, which keeps the `ruby "~> 3.2"` directive, commented-out declarations
and bundler plugins out of reach by construction; within a `gem` line, exact pins and
explicit `<` ceilings are left alone -- those are the repository saying no in as many words
-- and only the `Gemfile` is touched, never a `.gemspec`, whose constraints describe what
*consumers* must tolerate rather than what this application may resolve to. The refusing
direction still uses bundler's own ceiling, `--minor`.

**The refusal has to cross the Go/bash seam.** `csharp` and `ruby` decide in Go and rewrite
the pin in bash, and the script's only gate is `autoupdate_version_is_newer`, which has no
major-version concept. So the refusal is expressed by *withholding the value* --
`dotnetVersionFor` and `rubyVersionFor` return "" unless `NeedsVersionUpgrade`, the shape
dart's `sdkVersionFor` already used. Gating only the Go half is worse than not gating at
all: the branch name, commit message, changelog entry and PR title all come from
`NeedsVersionUpgrade`, so the pin would still cross the major and nothing would name it.

**A conditional flag needs a conditional description.** `dart`'s PR body claimed constraints
were raised across majors and asked the reviewer to check `pubspec.yaml` for breaking bumps;
with majors refused only `pubspec.lock` moves, so both were false. `GeneratePRDescription`
branches on the resolved value, as `GenerateGoPRDescription` does.

**`pipeline` gates action refs as well as language pins.** `uses: actions/checkout@v4` ->
`@v5` is unambiguously the bump the key exists to hold, and for many repositories action
refs are the majority of what this updater changes -- gating only the language pin would
have left the key close to inert here.

**Action tags always come from GitHub.** An action is published on GitHub whatever hosts the
workflow that uses it, so `actionTagsFor` (`internal/infrastructure/repositories/pipeline/action_tags.go`)
asks the provider only when it *is* GitHub. Any other provider looked `owner/repo` up as one of
its own repositories -- Azure DevOps read `actions/checkout` as project `actions`, repository
`checkout`, and answered 401 -- so a workflow kept anywhere else never had an action updated.
Those tags are listed from GitHub's git endpoint (`listRemoteTags`, an `ls-remote` through go-git,
peeled entries ignored), which needs no token and is not subject to the REST API's rate limit
for anonymous callers. `githubGitURLFormat` is a variable only so tests can serve it locally.

`dockerfile` moved furthest. It refused every major *unconditionally*, which made it the
only updater whose answer no configuration could change: a Dockerfile on `node:20` stayed
on 20 for ever. With majors allowed its two version-distance rules fall away together --
crossing a major implies crossing a minor, so keeping the patch-pin minor rule would leave a
three-part pin unable to move and the setting quietly inert for it. Suffix and precision
still have to match, because those encode what the Dockerfile chose rather than how far
behind it is; a build date in the suffix is the exception (see "Digest-Pinned Base Images").

How the script-emitting Go and Java updaters act on it:
`java` passes it through as `-DallowMajorUpdates` on both versions-maven-plugin goals, and
`golang` emits `support.GoMajorGuardScript()` **only when it is false** -- an unused bash
function in a generated script is a thing a reader has to rule out. The allowed branch is
deliberately not an early return: the Go-directive re-apply, `support.GoCompileGuardScript()`
and `go mod vendor` follow it and run either way. That compile guard is emitted whatever this
setting says — it answers a question no version comparison can, so the allowed path is exactly
the one that would otherwise be left unguarded.

`UpdateOptions`'s zero value is therefore the *restrictive* case. Construct it through the
run command, which resolves the flag, rather than by hand.

**This does not relax the pre-release filter.** A pre-release is never a candidate whatever
this is set to: `log4j2` `3.0.0-beta3` is how three CVEs were reintroduced, so betas work
against the reason majors are allowed rather than for it.

### Only Finished Releases, and Majors Only When Allowed

"Newest" is two questions: is the candidate *finished*, and is it on the *same major line*.
`support.IsNewerVersion` answers neither -- it orders versions, and `3.0.0-beta3` really
does outrank `2.26.1`.

The two are answered differently. A pre-release is **never** a candidate, unconditionally
and in every mode. The major question is `allow_major_updates`, which defaults to *yes* --
see "Majors Are Allowed by Default" above, and read the **Majors.** paragraph below as
describing what happens only when a layer turns that key off.

**Pre-releases.** `prereleaseQualifiers` (`internal/support/prerelease.go`) holds the
vocabulary -- alpha, beta, milestone, cr, rc, preview, pre, dev, snapshot. Both
`prereleaseShape`, which `support.IsPrereleaseVersion` matches, and
`support.MavenVersionIgnore()`, which supplies `-Dmaven.version.ignore`, are *derived* from
that slice rather than restating it, so neither can drift by being edited alone.

`IsPrereleaseVersion` has **no production caller**, and nothing in the Go path filters
pre-releases by this vocabulary: `go get -u` already declines them, and the one Go query that lists
them — the major probe, `support.GoMajorAvailableScript` — reads semver's own marker instead,
because a Go module version is always semver. The Java path delegates the decision to Maven. It
exists so the vocabulary has one readable, directly testable definition, and so
`TestMavenVersionIgnore` can check the Maven regexes against something other than a
restatement of themselves. Do not read it as a filter that runs, and do not add a caller on
the assumption one is missing.

Maven is where this bites. It has no concept of a pre-release at all: `3.0.0-beta3`,
`7.1.0-M1`, `5.5-beta2` and `5.7-alpha1` are ordinary releases to it, `allowSnapshots=false`
excludes none of them, and `maven-metadata.xml` reports the newest of them as `<release>`. One
run moved four security pins onto pre-releases, and the log4j2 one silently dropped
`log4j-api` back to a transitive 2.24.1 -- reintroducing the three CVEs the pin existed to
remediate, in a pull request titled as a dependency update.

Both goals also pass `-DallowMajorUpdates`, taken from `MAVEN_ALLOW_MAJOR` and carrying the
resolved `allow_major_updates` rather than a literal, because the fix for a serious CVE is often
only in the next major. The pre-release filtering above is independent of it and applies in both
modes.

**Majors — only when `allow_major_updates` is off.** Everything in this paragraph is the
opt-out path; on the default path the guard is not emitted at all.
`support.GoMajorGuardScript()` emits the bash counterpart for Go. `go get -u` is
documented as taking the latest *minor or patch*, and for most modules it does -- semantic
import versioning puts v2 and above behind a `/v2` suffix, which is a different module path
`-u` will never reach for. The exception is the boundary below that suffix: v0 and v1 share
the unsuffixed path, so a module tagging v1.0.0 after years on v0.x is simply the highest
version of the same module, and `-u` takes it. `+incompatible` modules cross the same way.
Go's own convention says v0 promises no compatibility, which is exactly why that jump breaks
things: `gobwas/glob` v1.0.0 removed the `Glob` interface every published `gocolly/colly`
still declares, and an indirect dependency nobody had named stopped the module compiling.

The guard snapshots the requirements before the upgrade and compares after `go mod tidy` --
not before, because tidy can settle a requirement on a different version than `go get` first
wrote. Anything whose major moved is put back with `go get <path>@<old>`; everything else in
the run is kept, so the pull request still carries every safe upgrade.

`autoupdate_go_report_unheld` then re-reads `go.mod` and reconciles against the before
snapshot, because the hold is two commands away from the state that gets committed and both
outcomes it used to miss are worse than the jump. A `go get <old>` can *fail* -- precisely
when an upgraded dependency now requires the major being held -- and the jump would ship under
a description saying it was held. And a successful hold cascades: `go get <path>@<older>`
downgrades everything that required the higher version, which can drag an unrelated
requirement below where the run started. That second one is the failure this page already
names under "Version Pins Only Move Forwards", reached by a new route.

It reports rather than restores -- restoring is another `go get`, which cascades the same way
-- and returns non-zero when anything is unresolved, so the caller branches rather than
letting `set -e` abort before the safe part of the upgrade is committed. The PR description
says the run *checked and held*, never that every hold succeeded, because the Go side that
writes it has no access to the script's result. Both halves are exercised in
`internal/support/`, the bash one against a stub `go` binary that records what it was asked
for.

**Whether it still compiles — always.** `support.GoCompileGuardScript()` is the major guard's
sibling and covers its blind spot: an indirect dependency that breaks the build without moving
a major at all. It is emitted unconditionally, because majors are allowed by default and the
default path is therefore the one with nothing else watching it.

`go get -u` raises indirect requirements past what anything in the graph asks for, and when the
module they belong to is one half of a pair that has to move together, raising one half is
enough. `k8s.io/kube-openapi` is untagged, so every upgrade of it is a pseudo-version — same
major, same minor, nothing for a version comparison to catch — and the revision `-u` reached
for had moved `schemaconv` onto `structured-merge-diff/v7` while the `k8s.io/apimachinery`
release requiring it still builds `managedfields` on v6. Minimal version selection picks the
compatible revision by itself; the explicit raise is what breaks it.

There is nothing in a version string to predict that from, so the guard verifies instead. It
asks `go vet ./...` — **not** `go build ./...`: a module can hold no non-test Go files at all
(a test harness is exactly that shape), and for one of those `go build ./...` compiles nothing,
finds nothing wrong and exits zero while the test packages fail to build.

When the answer changed from yes to no it puts back the indirect requirements this run raised
— the derived half of the graph, which `go mod tidy` recomputes anyway, so the direct upgrades
the pull request exists for are kept — re-tidies and asks again. `go mod edit -require`, not
`-droprequire`: it sets a floor, so an indirect requirement the repository deliberately pinned
above its graph stays where its owner put it. A requirement the run *introduced* is left to
`go mod tidy`, which drops it once nothing needs it.

**It never reverts an upgrade**, and that is the whole shape of the thing. Holding an indirect
requirement back costs the run nothing, because nothing in the repository names one and
`go mod tidy` recomputes them anyway. A *direct* dependency that broke the build is news, and
the pull request failing CI is how it gets delivered — so when holding the raised requirements
is not enough, the upgrade is left exactly as `go get -u` wrote it and the guard returns
non-zero so the caller can say so. Reverting it would leave a branch with nothing in it, and in
a single-module repository the commit check would then find no changes and open no pull request
at all: a genuine breaking upgrade turned into silence, repeated on every scheduled run, with a
line in a log as its only trace. The guard removes the breakage nobody chose and leaves the
breakage somebody has to decide about.

It also compares against the state the run started from rather than against "clean", so a
module already failing the check — an unaddressed vet diagnostic, or one declaring no packages
— keeps its upgrade instead of having its indirect requirements frozen every run over a failure
the upgrade did not cause. The snapshots exist only for that probe: they are put back to ask
whether the module compiled *before*, and put back again straight after (`go.mod` and `go.sum`
together, a missing snapshot `go.sum` meaning the file is removed rather than the upgrade's left
behind). They are taken after the go directive is settled, so this judges the dependency change
alone.

**Majors `-u` cannot reach — reported, never applied.** `support.GoMajorAvailableScript()` closes
the gap the other two guards leave open. Semantic import versioning puts v2 and above behind a
`/vN` suffix, which makes them a *different module*; `go get -u` upgrades the build list and
never reaches for a path nothing requires, so a dependency can sit two majors behind for years
and every run reports the repository as up to date. `GoMajorGuardScript` is about the one
boundary `-u` does cross (v0 to v1, which share the unsuffixed path) and `GoCompileGuardScript`
only judges what an upgrade already did, so neither says anything here.

For each **direct** requirement it asks `go list -m -versions <path>/v<next>`, walking up while
it keeps finding one and stopping at the first miss. Indirect requirements are not probed: which
major of a transitive dependency the graph needs is the graph's business, and reporting those
would bury the few lines somebody can act on. Existence is decided on the **version list, not
the exit status** — `go list -m -versions` answers `0` for a major that was never published,
printing the path with an empty list, so reading the status would report every dependency as
having a new major waiting. `gopkg.in`-style paths (`gopkg.in/yaml.v3`) encode the major with a
dot rather than a path element and are skipped outright rather than probed, because the answer
is known in advance. The probe is read-only: `-versions` is a query and the module is
deliberately not added to the build list.

**Only finished releases count, and the walk reaches the newest one.** `-versions` lists
pre-releases too, so reading the last entry offered go-git's `/v6` — published as
`v6.0.0-beta.1` and nothing else — as a major to migrate to, against the rule that a pre-release
is never a candidate. The probe reads a version the way semver and `go get -u` do (a `-` after the
patch number means unfinished, whatever word follows; `+incompatible` is build metadata) and
reports the newest *finished* release: a major that has since published `v2.1.0-rc.1` is still
offered at `v2.0.0`, and a major with only pre-releases is a miss that ends the walk. The walk is
capped at 100 majors. The cap exists to stop a registry that never stops answering, not to decide
how far behind a dependency may be: modules such as go-github publish more than a major a month,
and a low cap offers them a stale major.

**A major is offered at the path its own `go.mod` declares.** A registry lists a repository's tags
under every path that leads to it, including one the module no longer answers to: charmbracelet
tags v2 in the same GitHub repositories as v1, so `github.com/charmbracelet/bubbletea/v2` lists
`v2.1.1`, but its `go.mod` declares `charm.land/bubbletea/v2` and `go get` refuses the GitHub path
(`module declares its path as … but was required as …`). Reporting the listed path offered aisync
four migrations that could only fail. So every hit is also asked `go list -m -f
'{{.GoMod}}|{{with .Origin}}{{.URL}}{{end}}' <path>@<version>` (`autoupdate_go_module_identity`),
which fetches the `go.mod` without judging its path and names the repository the version came from;
its `module` line is read the way the go command reads it, quotes and `\r` included.

- A version the go command *refuses* at its path is a miss. It refuses a `go.mod` on the wrong
  major — hashicorp/consul's `/v2` tags declare the unsuffixed path — and a `/vN` path with no
  `go.mod` at all, which is docker/docker's `/v28`: the registry lists v28.5.2 there, and before
  this check every repository on `github.com/docker/docker v27…+incompatible` was offered a
  migration to a path nothing can fetch. The refusal is the go command's `invalid version`.
- A different declared path on the same major (`/vN` and gopkg.in's `.vN` both count) moves the
  probe there, and it is asked for its own newest finished release; the walk carries on from it,
  because the next major is published where this one moved to. The move is taken only when the
  registry names the repository on both sides and it is the same one: charm.land and
  github.com/charmbracelet both come from charmbracelet's repositories, while a fork still
  carrying the tags of the repository it was forked from would otherwise be pointed back at that
  repository, off the fork it chose. A move with no repository to compare — old registry metadata
  carries none — is a miss rather than a guess.
- A `go.mod` that cannot be read at all keeps the probed path, so a registry hiccup never hides a
  notice the probe would have given before. A move counts as a probe, so the cap bounds it too.

**Both queries pass `-mod=readonly`.** In a module that vendors its dependencies the go command
defaults to `-mod=vendor`, where it refuses to list versions or fetch a `go.mod` at all ("can't
determine available versions using the vendor directory"). With stderr discarded, the probe read
that as "nothing newer", so a vendored module never got a notice. Read-only is already the default
everywhere else, so nothing changes for the other modules.

Each hit is echoed as a `GO_MAJOR_AVAILABLE=<dir>|<path>|<version>|<next path>|<next version>`
marker. `golang.ParseMajorsAvailable` reads the markers rather than the prose beside them, so
either wording can change without breaking the other; it de-duplicates across modules and sorts,
because a description that reshuffles between runs reads as a change when nothing changed.
`GenerateGoPRDescription` renders them as a table above the review checklist, and writes
**nothing at all** when there are none — a "no newer majors" line on every pull request is one
readers stop seeing, and it would then be there on the one that mattered. Both entry points report
the same findings: the batch flow parses the script's output, and the local path parses its own
the same way (`LocalResult.Migrations`), so `autoupdate .` does not get a second, quieter
description.

**The notice offers the migration rather than a chore to schedule.** `major_migration.go`
prepares one branch per finding with the mechanical half of the migration already committed, and
the table gains a fourth column linking the provider's own "open a pull request" page for it —
GitHub's `compare`, GitLab's `merge_requests/new`, Azure DevOps' `pullrequestcreate`
(`support.PullRequestCreationURL`); a provider with no such page renders a dash rather than a
guessed link, and the column is absent entirely when nothing was prepared, because a column of
dashes is the line readers stop seeing. Every one of those pages selects a branch by its short
name, so the link carries `main` and `chore/migrate-…`, never `refs/heads/…`: Azure DevOps reads
`sourceRef=refs/heads/main` as a branch called that, finds none, and opens the form with both
branches unselected.

The work happens in a `git worktree` of the pull request's **base** branch rather than in the
run's own checkout, so the upgrade branch being assembled is not touched. Imports of the module
and of its subpackages are replaced at the offsets of their own literals, in a file parsed for its
imports alone, so nothing else in the file can move and a file that does not parse keeps its
imports rather than being damaged. Every module that requires the dependency or had a file
rewritten then runs `go get <new>@<version>`, `go mod tidy` and — where the repository vendors —
`go mod vendor`, whose deletions stay on the branch rather than being pushed (below); `go vet ./...`
decides whether the result builds, and a module that does not is *kept*, reported as `it does not
build yet` with the first compiler error, which is the state a migration branch is expected to be
in. The go commands reach private modules through the same credentials the upgrade scripts use,
written as a `GIT_CONFIG_GLOBAL` file seeded from the operator's own gitconfig
(`support.FileGitAuthConfig`) because none of them is a shell.

**What re-vendoring deletes stays on the branch.** `go mod vendor` replaces the vendor tree
wholesale, so migrating `github.com/x/lib` to `/v3` deletes every file under
`vendor/github.com/x/lib/` beside the new `vendor/github.com/x/lib/v3/`. The provider commit APIs
the branch is created through express added and edited files only — GitHub ignores the change type
altogether — so the deletions are not pushed: the branch starts from the base, which has those
files, and they stay on it. Refusing them would deny every vendoring repository its branch, and
since nothing persists between runs, every nightly run would repeat the whole preparation to end
on the same refusal. `collectMigrationChanges` reports what it left in place, and the row's note —
copied into the commit message the provider prefills the pull request with — says the old module's
vendored files are still under `vendor/`, that the provider API cannot delete files, and that
`go mod vendor` removes them. It goes last, but takes its room from the note before it rather than
being cut (`withStandingNote`), because a compiler error
can fill the 300 characters on its own. A repository whose CI checks that the vendor tree is in
sync fails on the branch until that is run, which is the signal it should get.

Only inert files are left (`deletionRefusal`): a deletion in a module's own vendor directory —
`<module dir>/vendor/`, for a module `discoverLocalModuleDirs` finds — lying in no module the new
`vendor/modules.txt` still lists. That manifest lists every module providing a package the module
builds or tests, so a module it no longer lists is one nothing imports, and `./...` never matches
inside `vendor/`. A module declaring `go 1.23` or later is guarded twice: the go command will not
even read an unlisted vendored package when something does import it — it says it is `ignoring
package … which exists in the vendor directory but is missing from vendor/modules.txt` and fails
the import exactly as it would without the files. So the branch builds exactly when the worktree
does, and `Compiles`, which vet decides in a worktree that no longer has those files, holds for
the tree that is pushed. Checked with the real toolchain on `github.com/creack/pty` `v1.1.24` to
`/v2` `v2.0.1`: the pushed tree, 52 stale files included, builds and vets clean, and `go mod vendor`
on it removes exactly those 52. A file deleted from a module that is *still* vendored is the
opposite case, and is refused: a shared dependency the new major moves to a newer version can lose
a file between the two, and left in place it is compiled with the rest of its package — where the
newer version merged it into another file, every declaration in it is redeclared. A vendor
directory without a readable manifest leaves nothing in place either.

Which module a deleted file belongs to is the **longest** module path it lies under, across the
manifest before the migration (the base's, read at `HEAD`) and after it (`owningVendoredModule`).
Any listed path that is a prefix is not enough, because v1 of a module sits at the root of the tree
every later major's suffixed path lies inside: migrating `github.com/cenkalti/backoff/v4` to `/v5`
while another dependency still vendors `github.com/cenkalti/backoff` read every deleted `/v4` file
as v1's, refused a migration whose deletions were all inert, and blamed v1 for it. The refusal now
names the module it attributes the file to.

The note goes into the commit message the branch is pushed with, and the token sits in the git
configuration the go commands ran with, as a credential URL a toolchain error can echo. So
`prepareOneMigration` redacts the note with the real token on every path, before the commit
message is built from it and before `withStandingNote` can cut it; `migrationCommitMessage` itself
has no token to redact with. The runner already scrubs the token from every command's output, so
this is the guarantee at the boundary rather than the only one.

A package the new major moved or dropped is the one failure tidy and vendor may carry on past
(`runAllowingMissing`). go-git v6 moved `plumbing/protocol/packp/capability` to
`plumbing/protocol/capability`, and gitforge's migration stopped on it with no branch at all, which
is the one outcome worse than a branch that does not build yet. When every error the command
reported is a package under the new path that the module "does not contain" (tidy) or that "no
required module provides" (vendor), it runs again with `-e`, and the branch is kept as `it does
not build yet`, naming the packages; vet is not asked, since it could only say the same thing less
plainly. It is never a blanket `-e`, because `-e` exits zero whatever it carried on past and a
branch is not rebuilt while it is up to date with its base (below), so a transient failure would
stay baked into it until the base moved on — and for good, once somebody added a commit to it:

- Any other error — a registry that did not answer, a checksum mismatch, a package outside the new
  major — fails the preparation as before. "cannot find module providing package" is deliberately
  not accepted, since it is also what an unanswered lookup looks like.
- "does not contain package" is also what the go command says when the package moved into a module
  of its own below the new major and the registry did not serve that module: it tries the longest
  module path first and lets a module it found outrank one it was told does not exist. So
  `confirmDropped` asks for every path between the package and the new major directly
  (`go list -m -versions`); one that lists versions, or a query that fails, means the package is
  not known to be gone. A registry that consistently denies a module exists cannot be told apart
  from one that does not have it, which is the residual risk.
- The second run is held to the same standard, and what *it* reports is the answer: a package the
  first run could not find and the second one did was never dropped, so the branch is judged by
  vet like any other.
- When `-e` leaves nothing requiring the new major — every package the module imported from it is
  gone, so both requirements are dropped — the preparation fails: that is a rewrite, and a branch
  saying it moved the module would have moved nothing.

A note quotes the first *error* the go command printed (`migrationDetail`), not its first line.
The progress lines (`go: downloading`, `go: finding module for package`, `go: found`, …) and the
`# <package>` header a build prints above its diagnostics come first, and they were what the notes
said — `go mod tidy failed: go: finding module for package …` named the package being looked for
and nothing about why the look failed. An error the go command wrapped over indented lines is
joined back into one, and notes are cut at 300 characters, which fits the package paths a go error
is mostly made of; at 160 the cut fell in the middle of them.

It declines rather than guesses, in four places, each because the branch would otherwise point the
build somewhere nobody asked for. A `replace` directive naming the module — read from the
manifest's **syntax**, since `modfile.ParseLax` is by definition a dependency's parse and drops
the main module's own statements — means the repository deliberately does not use the published
module. A change set containing a deletion or a rename is refused, because the provider commit
APIs express only added and edited files and the branch would keep the file. The vendored files
of a module that is no longer vendored are the one exception, since nothing reads them (above);
a file deleted from a module that is still vendored is refused with the rest. A repository with
no module requiring or importing the dependency has nothing to migrate. And a provider refusing
the branch because it is already there marks the row prepared without claiming this run built
it. GitHub and GitLab say so in as many words; Azure DevOps does not, because gitforge creates
the branch there with a push expecting the ref not to exist yet, and it refuses that push with
`TF401028` — the ref "has already been updated by another client" — so `migrationBranchExists`
matches the code rather than a sentence.

The branch is created through the provider's commit API rather than pushed with go-git: those
commits are signed by the host, and the rulesets these repositories run under require a verified
signature that a go-git push does not carry. Its name is derived from the dependency
(`chore/migrate-<module>-v<N>`) so that a second run finds the first one's work instead of
proposing a duplicate — an open pull request short-circuits the preparation before any checkout,
and every failure is reported on its own row as a note rather than failing the upgrade that earned
it.

**A migration branch is kept ahead of its base**, the way the upgrade's own dated branch is
recreated on top of the base on every run. The provider commits the branch on top of the base's
tip, which makes it ahead of the base only on the day it is created; every merge after that leaves
it further behind, and a pull request opened from a branch prepared weeks earlier drags along
everything the base changed since. So, once the worktree exists and before anything is built,
`inspectMigrationBranch` (`major_migration_branch.go`) asks the remote what is already there —
`git ls-remote`, then a fetch into the worktree's own `FETCH_HEAD` and into no ref, so the
checkout's references (the operator's own, in standalone mode) are left exactly as they were — and
the branch is one of:

- **absent** — prepared and created as before;
- **current**, already containing the base's tip — left as it is and not built at all, with a note
  saying so; it is rebuilt once the base moves on, which is also when a newer release of the same
  major is picked up;
- **stale**, behind the base and carrying nothing but the commit this tool had the provider make
  (one commit, under `migrationCommitSubjectPrefix`), or carrying no commit beyond the base at all
  (merged and never deleted, or pointing at the base itself) — prepared again, then deleted and
  created anew on top of the base. The deletion comes only once the replacement is built, so a
  migration that no longer prepares never costs the branch it had; only once the provider has said
  that no pull request is open from the branch (`pullRequestOpenFrom` keeps the error that
  `support.PullRequestOpen` swallows, because deleting the source of an open pull request closes it
  on GitHub); and it is a `git push` leased on the commit the inspection read
  (`--force-with-lease`), so a branch somebody pushed to in the meantime is refused by the remote
  rather than deleted. The provider APIs create a branch and never move one, which is why it is a
  deletion and a creation rather than an update;
- **claimed**, behind the base with commits this tool did not make — left exactly as it is, with a
  note, because somebody is finishing the migration on it and it is theirs to rebase. The test is
  deliberately narrow (`holdsOnlyMigrationCommit`): a second commit, a merge, or one commit under
  another subject all count as somebody's work, and so does output it cannot read. The one case it
  cannot tell apart is the migration commit amended in place and pushed back under its own subject;
- **unknown**, when the remote could not be asked — prepared as though absent, so the provider's
  refusal (above) reports a branch that is there, which is all a run did before it looked.

An open pull request is never rebuilt, however far behind it falls: somebody opened it, so the
migration is theirs. The base itself is fetched first (`refreshMigrationBase`) into the checkout's
`origin/<base>`, which the worktrees are checked out from: the provider commits on top of the base
as the remote has it, but every file it commits is read from the worktree, and contents prepared
from an older copy of the base would quietly revert whatever was merged in between. A batch run's
clone is minutes old; a standalone run's checkout can be weeks old. A failed fetch keeps the
checkout's own copy, which is what every run used before. Every command that talks to the remote is
bounded by `migrationRemoteTimeout`, authenticates through the same `GIT_CONFIG_GLOBAL` file the go
commands use, and has the token scrubbed from anything it prints. A git command cut short is
interrupted, and killed only after `gitInterruptGrace`, because git removes its lock files when it
is interrupted and leaves them when it is killed — in standalone mode, in the operator's checkout.

`prepare_major_migrations` (`entities.PrepareMajorMigrationsEnabled`, unset means **true**)
turns the preparation off, in either direction from any layer, like `allow_major_updates` and for
the same reason: it starts nothing destructive.

The half that is deliberately not attempted is the API changes, and that is not a half measure.
Crossing a major means rewriting every import of the module and then fixing whatever the new API
renamed — the rewrite is mechanical, the rest is a migration someone decides to make. The branch
is worth having anyway: rewriting the imports and the module graph by hand is the part everybody
puts off, and what a bot can do is make sure nobody has to notice on their own.

### Digest-Pinned Base Images

A `Dockerfile` clause pinning both halves — `FROM python:3.13-slim@sha256:...` — is rewritten **only by
code that can re-resolve the digest**, because the digest is what Docker pulls. Moving the tag and
leaving the digest behind produces a diff that reads as an upgrade and builds the previous image, and
nothing downstream catches it: the version pin really did move, so the branch, the commit message, the
changelog entry and the PR title are all consistent with an upgrade that never reaches the build.

The `dockerfile` updater owns them. `fromPattern` captures the digest, the Docker Hub listing that
already answers "does this tag exist?" carries each tag's digest (`registryTag`), any other digest is
asked through `ImageManifestRepository.ManifestDigest` (`imagePlanner.digest`), and `applyUpgrades`
rewrites `image:tag@digest` as one unit through `upgradeTask.currentRef`/`newRef`. The substitution
goes through `replaceRef`, which requires the match to end the reference: a plain `python:3.13-slim`
also occurs inside `python:3.13-slim@sha256:...`, so a substring replace would rewrite the
digest-pinned clause it was told to leave alone (and `python:3.1` inside `python:3.13` is the same trap
one tag narrower). The match must also start the reference, on a line `fromPattern` reads
(`startsClauseImage`), so `ghcr.io/example/app:1.2.3` is never taken inside
`cache.ghcr.io/example/app:1.2.3`, nor from a comment that names it above its clause. When the digest of the tag being moved to cannot be resolved, the clause is left
exactly as it is — writing the tag alone pins the previous manifest beside a version it is not, and
dropping the digest silently un-pins an image the repository pinned on purpose.

A digest-pinned clause with no newer tag is refreshed (`imagePlanner.refresh`): when its unchanged tag
resolves to a different `sha256:` digest, the task keeps the tag and moves the digest
(`upgradeTask.refreshesDigest`), and the branch (`chore/refresh-<image>-<tag>-<12 hex>`, `<image>` the
last path segment, unique per digest so a later refresh never reuses a merged branch), commit, title and
table say *refreshed the digest* rather than "from X to X". The dependency change names the tag with each
short digest (`1.2.3@sha256:<12 hex>`), the remote changelog entry is rendered from it through
`entities.DependencySentence` so both paths word it alike, and `tagVariant` drops an `@digest`, so a
second refresh of a tag merges into the pending entry instead of adding one. A clause with a newer tag
whose digest cannot be resolved is left whole, never refreshed beside a tag that is behind.

`FROM` clauses on any registry are read (`image_planner.go`): `splitRegistry` takes the host from the
first segment (a dot, a colon or `localhost`, as Docker reads it), `imagePlanner.sourceOf` maps an
`image_mirrors` prefix first, as `upstreamOf` does for Terraform pins, then defaults to Docker Hub with
`library/` for one segment. Docker Hub stays on its tag API (`fetchTagsFunc`, which carries digests);
every other registry goes through the anonymous `ociregistry` client the updater is built with
(`NewUpdaterRepositoryWithDeps`), so operator credentials are never sent to a host a Dockerfile names.
Tags follow `imagetag.BestUpgradeFor`; `parseVersionTag` also reads a word prefix (`bookworm-1.2.3`),
which a candidate must repeat. A build date in the suffix (`18.7-202612210809-standard-trixie`,
`imagetag.SplitBuildDate`) is not compared as part of it: the rest of the suffix must match, both tags or
neither must hold a date, and candidates are ordered by version, then by date, so a later build of the
pinned version is an upgrade and an earlier one is not. Only twelve digits naming a real minute count. Do
not add shorter forms without checking what they mean in a real image: in
`1.17.3-erlang-27.1.2-debian-bookworm-20241016-slim` the eight digits name the base image the pin chose,
not a build. `tagVariant` leaves the date out too, so the changelog reads two builds as one image and a
second rebuild merges into the pending entry. A tag that is not a version is scanned only when a `sha256:` digest is
pinned beside it, and then only refreshed. `fromPattern` accepts a host with a port and requires the tag
to end the reference (a space, a `\r` or the end of the line), so `registry.example.com:5000/...` is never
read as tag `5000`.

Every other rewrite path has no registry, and therefore skips a digest-pinned clause instead of
half-rewriting it: `support.DockerfileTagUpdateScript`, where the `sed` address and
`autoupdate_image_tag_is_older` both key on the single `digestPinMarker` constant so the guard and the
substitution cannot disagree about which lines are in play, and `golang/dockerfile_tags.go`, which has
skipped them from the start. In batch mode the `dockerfile` updater runs against the same aggregate
branch, so those clauses are still upgraded — correctly. Do not "fix" a skipped clause by dropping its
digest to make the substitution apply.

### apt Package Pins in Dockerfiles

The `dockerfile` updater also moves `apt-get install package=version` pins (`apt_*.go`). Everything is
resolve-or-skip: `scanAptPins` reads instructions with continuations joined and every body byte mapped
back to its file offset (`apt_instructions.go`), splits `RUN` bodies with a small quoting-aware
tokenizer (`apt_shell.go`), and tracks per stage the sources a pin can come from (`apt_sources.go`):
the `deb` lines the file writes with `echo`/`printf`/`tee`, and the base distribution's archive only
when `baseDistroOf` reads one release from an official `debian`/`ubuntu` tag. Any source change it
cannot read marks the rest of the stage unattributable. `attributeAptPin` needs exactly one source
publishing the current version (or, with a certain base, exactly one publishing the package), and the
target is the dpkg-newest version (`dpkg_version.go`) present for every target architecture -- the
source's literal `arch=`, the stage's literal `--platform`, else `amd64` and `arm64`. A candidate whose upstream version is a pre-release (`support.IsDebianPrereleaseVersion`: the shared qualifier vocabulary after `~`) is skipped unless the pin is on one. Indexes are read
over HTTPS through `aptFetchFunc`, preferring `.xz` (`github.com/ulikunitz/xz`, since Debian serves no
uncompressed index), and checked against the `InRelease` SHA256 listing. Rewrites are by file offset
(`applyAptUpgrades`), applied before the base image rewrites; an `ARG` pin rewrites the `ARG` default and
only when every use of the `ARG` is a pin of one package. A plan that moves base images only keeps the
branch, title and description it had before (`dockerfilePlan`).

### Image Pins in Terragrunt Files

Besides module `?ref=` tags, the Terraform updater moves the images a Terragrunt `.hcl` file pins by
bare name (`scanHCLFile`: `api_image = "api:1.4.0"`). The name is read as a repository of the same
organization, and its released tags (`releasedTags`, the changelog filter modules use too) are what the
pin may move to. Nothing in a pull request builds or runs that image -- a plan passes the string along
-- so no check turns a bad pin into a red build, and the first thing to fail is a cluster pulling an
image that was never pushed. `imagePlanner` (`image_upgrades.go`) therefore settles where a pin moves,
and `planUpgrades` keeps every newer tag it declines (`heldUpgrade`) so the log and the pull request say
so under **Not applied** (`heldUpgradesSection`). Modules are untouched by all of it.

- **The repository that builds the image versions it** (`source_resolution.go`). Taking the first
  repository carrying the name versioned pins by a Helm chart named after the image, whose tags version
  the chart: a chart release was pinned as an image tag nobody built. `imageSourceRepository` drops
  every repository with a `Chart.yaml` at its root, takes the one left, and when several are left, the
  one with a `Dockerfile` or `Containerfile` at its root. Anything still ambiguous leaves the pin alone,
  because a guess would version it by listing order. `sourceResolver` lists the organization once per
  scan rather than once per dependency.
- **Only plain dotted versions, newest first by number** (`imageCandidates`). A pin that is not
  `^v?N(.N)*$` is not moved, and only such tags are candidates, so a pre-release, `-alpine` or
  `latest` never replaces a pin. The candidates are re-ordered here with `support.IsNewerVersion`:
  gitforge falls back to a string sort once a tag is not semver, which is how `0.14.0.3` came out ahead
  of `0.1.10`, and the terraform comparator's string fallback then accepted it.
- **A major is `allow_major_updates`' question** (`support.SameMajor`, asked only when the key is off),
  as it is for every other updater: the walk then passes over a tag on a newer major, holds it with
  `heldMajor`, and the pin still moves within its own major. A tag written with more or fewer parts
  than the pin is an ordinary candidate. Do not hold a pin to its "version line" (the same number of
  parts and the same major): an image that starts appending a build number to the upstream version
  it follows publishes every later release with one part more, and such a hold cuts the pin off from
  all of them. Whether a tag's image was ever pushed is the registry check's question below, not the
  tag's shape.
- **The tag is in every registry the file pulls from, when the operator names them**
  (`image_registries`, `entities.ImageRegistryRule`). A rule covers files by repository (the
  `exclude_repos` matcher) and path (a `**`-aware glob, `matchPathGlob`); every rule covering a file
  contributes its registry, and the tag must be in all of them, because one Terragrunt file can hold the
  pins of two environments that pull from two registries. A tag a registry lacks is passed over for the
  next one down. A registry that cannot be asked ends the walk with the pin where it is: an outage is
  never read as an answer, and no older tag could be verified either. `ImageRegistryRepository.ListTags`
  is asked once per registry and image per scan.
- **Tests and examples are not scanned** (`deploysImagePins`, inside `scanHCLFile`, so the local walk and
  the provider scan both get it; the provider scan does not even fetch such a file). A Terraform test file
  (`*.tftest.hcl`) pins what its assertions expect, its mock data (`*.tfmock.hcl`) what its mock providers
  return, and a file under a showcase directory (`inShowcase`, the chart scan's `showcaseDirs`) shows or
  checks a stack: bumping such a pin deploys nothing and turns `terraform test` red on the default branch.
- **Hold markers** (`holdOn`, the chart scan's). `scanHCLFile` reads the comment after each pin on its
  line into `depWithContent.Hold`, which `planUpgrades` hands to `imagePlanner.choose` beside the
  dependency, as chart pins carry `chartPin.hold`; `entities.Dependency` is not widened. `holdAll`
  chooses nothing and reports the newest candidate as `heldByComment` without asking a registry;
  `holdMajor` refuses majors for that pin alone, reported as `heldOnMajorByComment` even when the run
  refuses majors too. The reasons share their wording with the chart ones (`heldByCommentReason`,
  `heldOnMajorByCommentReason`). `applyImageVersionUpgrade` rewrites the reference on the pin's own
  line (`lineBounds`) before falling back to a search, so an unheld pin is never moved by rewriting a
  held one that pins the same tag earlier in the file.

`image_registries` is operator-only (`operatorOnlyKeys`, and no field in `RestrictedConfig`): the check
sends the operator's registry credentials, so a repository must be able neither to point it at a host
nor to switch it off for itself. The rules are validated with the rest of the settings
(`ValidateImageRegistries`), because a typo that silently matched nothing would leave the pins exactly as
unprotected as before.

`ociregistry` is the client. It speaks the OCI Distribution API over HTTPS only (`GET /v2/<name>/tags/list`,
paged by `Link`, a next page on another host refused), asks anonymously first and authenticates only when
the registry challenges: `Bearer` through the token service the challenge names (which must be HTTPS),
with basic credentials or, for an identity token, an OAuth2 refresh grant; `Basic` directly. A 404 is
"no such repository", which is an answer (no tags); anything else unexpected is an error. Credentials come
from where `docker login` keeps them (`DockerCredentialStore`), never from AutoUpdate's configuration:
`DOCKER_AUTH_CONFIG`, then `config.json` in `$DOCKER_CONFIG` or `~/.docker`, asking the helper named for
the host (`credHelpers`, else `credsStore`) before the `auths` entry. Only a bare-word helper name is run,
the lookup is lazy so a public registry never reaches the store, and a credential is only ever looked up
by, and sent for, its own host. Tests drive it against `httptest.NewTLSServer` and stub the helper runner;
`TestRunCredentialHelper` runs a real helper script from `PATH`.

### Image References in Terraform and Terragrunt Files

Besides the bare-name pins above, the Terraform updater moves every string literal of a `.tf` or `.hcl`
file that is a whole image reference with a version tag (`registry_image_pins.go`,
`registry_image_upgrades.go`), as `depKindRegistryImage` dependencies of the same plan, pull request and
changelog. They never reach `sourceResolver` or the provider: the registry that serves an image versions it.

- **Scan** (`scanRegistryImagePins`). Every `hclsyntax.TemplateExpr` that is one literal with no escape
  sequence (`stringLiteral`), in any attribute, object keys excepted (`ObjectConsKeyExpr`). `parseImageReference`
  follows the Docker rule -- the first segment is a host only when it holds a `.` or `:` or is `localhost`
  -- and rejects what only looks like a reference: a bare `sha256:<hex>`, a one-segment hostless name with
  a dot (a service address), a name with no letter (`11:00`). A digest-only reference and a tag
  `imagetag.ParsePinned` cannot read are logged and dropped before any request. `deploysImagePins` applies
  as for the bare-name scan. In an `.hcl` file a literal `imagePinPattern` matches belongs to the bare-name
  scan alone (`claimedImageLiterals`, keyed by the literal's start offset), so an internal `api:1.4.0`
  is never looked up on Docker Hub.
- **Registry** (`upstreamOf`). An `image_mirrors` rule (`entities.ImageMirrorRule`, operator-only like
  `image_registries`, validated in `ValidateSettings`) maps a prefix to the registry it mirrors; else the
  written host; else Docker Hub, with `library/` for one segment. `ociregistry.APIHost` sends `docker.io`
  to `registry-1.docker.io`. The client is `ociregistry.NewAnonymousRegistryRepository`: the repository
  names the host, so the operator's credentials never reach it (the reason `helmchart` is anonymous too).
  `image_registries` rules are not applied to this kind: `ImageRepository()` would prefix a namespace to a
  full reference.
- **Resolve-or-skip** (`registryImagePlanner.plan`). The current tag must be in the registry's listing, or
  the literal is not a pin; a registry that cannot be asked leaves it. The choice is the Dockerfile rule
  (`internal/support/imagetag`: same suffix but for a build date, same precision, same leading `v`,
  `allow_major_updates`, and with majors refused a three-part tag stays on its minor), so a four-part tag
  is not readable and is skipped. Hold markers as for the bare-name pins, except that `autoupdate:hold-major` is the
  Dockerfile rule with majors refused, so a three-part tag stays on its minor (`heldMinor` names
  the newer minor it did not take).
- **Digests**. A pin carrying `@sha256:` moves only with the new tag's digest
  (`ImageManifestRepository.ManifestDigest`: a HEAD on the manifest accepting the OCI index and Docker
  manifest list first, `Docker-Content-Digest`, a GET and its hash when the header is missing, anything but
  SHA-256 refused). No digest, no move: the pin is reported as `heldNoDigest`.
- **Marker** (`markedImageReference`). A literal holding only a tag, or a tag and its digest
  (`bareTagPattern`), is read as the image an `autoupdate:image <name>` comment after it on its line
  names (`imageMarkerPattern`), provided no other string sits between them; the pin is `marked` and
  rewrites only the tag and digest. A marker whose name carries a tag or a digest, or is no image
  name, is logged and ignored. An unmarked tag is never read.
- **No digest refresh.** A digest is resolved only for the tag a pin moves to: a pin whose tag stays
  is never touched, whatever its tag now resolves to, and a pin without a digest never gains one. Do
  not add a same-tag refresh to `.tf`/`.hcl` pins; digests there are the repository's own choice.
- **Module tests** (`imageEdits`, `paired_test_literals.go`). A moved pin of a `.tf` file is an
  `appliedEdit` whose old and new are the whole literal (`written()` and `rewritten(newVersion,
  digest)`), so `pairTestLiterals` moves the identical quoted literal in the module's tests with it,
  as for charts. `pinLiteral` and `taskLiteral` make the ambiguity check compare literals for this
  kind, and versions for every other. Only planned tasks become edits, so a test digest never moves
  without its tag.
- **Rewrite** (`applyRegistryImageUpgrade`). The quoted literal on the pin's line, at the column it was
  read, or as the only copy on that line when an earlier edit of the line (a chart version, rewritten
  first) moved it; anything else leaves the file. Only the tag and digest characters change.

### Helm Chart Pins in Terraform

The Terraform updater also moves the chart versions `helm_release` resources pin (`chart_pins.go`,
`chart_upgrades.go`), as `depKindChart` dependencies of the same plan, pull request and changelog
(`entities.SubjectHelmChart`) as modules and images. They never reach `sourceResolver` or the provider:
a chart's versions come from its chart repository, not from the organization's tags.

- **Scan** (`scanChartPins`, `readChartScan`). The `.tf` files are grouped by directory -- a module --
  and only a directory mentioning `helm_release` or `module` is parsed (`hclsyntax`); a repository with
  no `helm_release` at all is not parsed. A release is considered when its `repository` is a literal
  `https://` or `oci://` URL and its `chart` a literal name (`chartNamePattern`) or a `local.<name>` the
  module sets once to one. Its version is written in the release, or read from a `var.<name>` the module
  declares once; the places it is written form the release's **chain** (`releaseChain`).
- **Chains** (`variableChain`, `callerChain`). For `var.V` of module M, every `module` block of the
  repository whose `source` is a local path (`./`, `../`; `localModuleSource`) resolving to M is a call,
  except one in a directory under a segment named `examples`, `example`, `test`, `tests`, `testdata` or
  `fixtures` (`inShowcase`, case-sensitive, any depth): an example or a test deploys nothing, so it never
  stands in the chain and its own value is never moved -- in a module library M's default is what the
  deployers outside the repository get.
  A call passing a literal adds that literal; a call passing `var.W` recurses into `W` of the caller's
  own directory, its default and its own callers, up to the root modules (a module no call names), with
  a visited set (`chainWalk`) so a cycle ends. M's literal default is always a place, overridden or not:
  a dead default moves with its chain, so the module's own default never lags what it deploys. Any other
  argument (interpolation, local, conditional, `var.W` the scan cannot read) ends **only that branch**:
  nothing behind it moves, every other place still does, and the branch is reported under **Not
  applied** (`chartHeldByCaller`, the reason naming the call's `file:line`, once per chart and reason).
  A release whose own version is unreadable, or whose chain holds no place at all, is left alone with a
  debug line. When the places hold different versions each still moves on its own, and
  `logDivergentChain` says so. Every place is its own `chartPin`, keyed by file and byte offset
  (`chartPinSet`), so a variable several releases read is one pin; a place reached by releases of
  different charts is left alone, and a place whose literal is not exact SemVer (`chartVersionPattern`,
  a range such as `~> 1.2`) is skipped with a debug line. `FilePath`/`Line` name the file holding the
  string that moves, and `chartPinFile` labels a variable's default ``(`var.V`)``, a call's literal
  ``(`module.name`)`` and a Terragrunt input ``(`inputs.name`)``. The title, branch and commit name a
  chart once whatever number of places it moves (`distinctUpgrades`, charts only), and the changelog
  folds its places through `support.FoldDependencyChanges`.
- **Terragrunt inputs** (`terragrunt_inputs.go`). At a root module, `variableChain` asks
  `terragruntScan.inputChain` which Terragrunt configurations name it. A configuration is a unit with
  the files it includes (`find_in_parent_folders`, a path); its `terraform { source }` is its own or the
  first included one's, read by `localPath`: `get_repo_root()`, `get_path_to_repo_root()`,
  `get_terragrunt_dir()` (of the including unit) and `basename`/`dirname` of it, or relative to the unit;
  `//` is a plain separator, and a remote source names nothing. Inputs are an `inputs` object or a
  `merge(...)` of objects and locals; a value is a literal, `local.x`, `local.m.k`, `local.m["k"]`, or
  `local.m[computed]`, which makes every value of the map a place. A value
  `dependency.<x>.outputs.<o>[.<key>...]` is followed by `dependencyOutputHop`
  (`dependency_outputs.go`): the unit's first `dependency "<x>"` block, its `config_path` read by
  `localPathIn` (where `path_relative_to_include()` is the path from the file holding the block to the
  unit; a computed segment ends the branch), the configuration there, every root module its source
  names that declares `output "<o>"`, the object keys of the output's value, and the `var.<v>` at the end,
  directly or through module locals (`variableBehind`), whose `variableChain` joins the chain, in both
  the `chartFeeds` walk and the real one. Anything else (functions, conditionals, templates,
  `read_terragrunt_config`) ends that branch, reported like an unreadable call.
  A whole segment computed from a local (`stacks/${local.cloud}`) matches any one directory, and such a
  unit is used for a chain only when every other directory it matches that declares the variable feeds
  it into the same chart (`computedSourceGuard`, from `chartFeeds`, a first walk of every release that
  records which charts reach each `(dir, variable)`); otherwise it is reported as ambiguous and counts as
  not setting the variable. The module's default is dead (`setByAll`) only when at least one unit names
  the module and every unit that does sets the variable. Test, mock, lock and `.terragrunt-cache` files
  are never read (`isTerragruntConfig`).
- **Scope.** Every `.tf` and `.hcl` file is read, in scope or not, because a call or an input in a file
  another pull request carries decides what a release deploys; only the places in files `opts.PathScope`
  includes become dependencies, so each moves in the pull request carrying its file, and an unreadable
  branch is reported by the pull request carrying the release. Module `?ref=` pins and `.hcl` images
  still read only the files in scope, and image pins skip test files and showcase directories (see
  "Image Pins in Terragrunt Files").
- **Hold** (`holdOn`, `markerHold`). `autoupdate:hold` in a comment after a place, on its line -- or after
  a line that only reads a variable, such as `version = var.V` or a call's `V = var.W` -- holds every pin
  of the chain. `autoupdate:hold-major` keeps them on their major (`holdMajor`: majors refused for those
  pins alone, the newer major reported as `chartHeldOnMajorByComment`, once even when the run refuses
  majors too); `autoupdate:hold` wins over it, and any other suffix reads as `autoupdate:hold`. A held
  pin's newer version is still looked up, so the pull request can list it under **Not applied**.
- **Versions** (`repositories.ChartIndexRepository`, `helmchart.IndexRepository`). An `https://`
  repository's `index.yaml`: redirects only to HTTPS, at most 64 MiB (the largest public index measured
  28 MB), and a document without `apiVersion` is not an index. An `oci://` chart's tags through
  `ociregistry`, `_` read back as the `+` Helm writes it for, with a credential store that holds
  nothing: the repository being updated names the host, so the operator's registry credentials must
  never reach it -- the reason `image_registries` is operator-only. The reader is built with the
  updater, which is built once per run, so its cache -- keyed by index URL or OCI reference,
  single-flight, failures kept -- is what reads a repository once per run across concurrent
  repositories. A read whose caller's context ended is forgotten, not kept.
- **Choice** (`chooseChartVersion`). SemVer precedence only (`support.IsNewerVersion`,
  `support.AcceptsUpgrade`), never the index's order or `created` dates, which put a fix to an older
  line first. A pre-release is a candidate only when the pin is one, read by SemVer's hyphen -- this is
  not a caller of `support.IsPrereleaseVersion`. The version is written as the index spells it, `v` and
  all. With majors refused, the pin stays on its major and the newest version becomes a `heldChart`.
- **Rewrite** (`applyChartUpgrades`). By byte offset, before any other rewrite of the file and from its
  end backwards, so a module `?ref=` or an earlier pin growing longer cannot move a later one; each
  position is checked against the quoted old version first. Never by string search: two releases of a
  file can pin the same version.
- **Pull request.** Chart upgrades are always a table of their own (`chartUpgradesSection`), whatever
  `maxDetailedUpgrades` folds the modules and images into, with the `appVersion` both releases deploy.
  Held pins, repositories that could not be read and charts a repository no longer publishes go under
  **Not applied** (`heldUpgradesSection`), beside the image rows.

### Package Manager Selection (Python)

A repository is upgraded with the dependency manager it already uses; an update run must never migrate it to a different one. `newPythonProject` (`internal/infrastructure/repositories/python/toolchain.go`) is the single place that makes that decision, and `detectRemoteProject`/`detectLocalProject` are the only ways to reach it — do not re-derive the toolchain at a call site. PDM is selected **only** when a `pyproject.toml` is present: that file is PDM's project definition, so running `pdm update` without one makes PDM write a fresh `pyproject.toml`, converting a pip/`requirements.txt` repository into a PDM repository inside what was meant to be a dependency bump. A `pdm.lock` with no `pyproject.toml` beside it therefore stays on pip. A `pyproject.toml` naming PDM is not enough on its own either: `[tool.pdm]` is also how a pip project declares its package layout, so when a `requirements.txt` is present and no `pdm.lock` has ever been committed, the repository keeps pip. Upgrading it through PDM would resolve a lock file from scratch — the whole of the resulting pull request, since `pdm update` leaves the pyproject's own constraints alone — while never touching the `requirements.txt` the build installs from. A committed `pdm.lock` is what settles the question the other way, which is why `pdmMarkers` keeps the two signals apart instead of collapsing them into one boolean. The resolved `pythonProject` flows through `upgradeParams`/`localUpgradeParams` into the generated script, the changelog entry, the PR description and the dry-run report, so those cannot disagree about what ran. On the pip path the script additionally brackets the upgrade with `writeManifestSnapshot`/`writeManifestRestore`, which delete a `pyproject.toml` or `pdm.lock` that appeared during the run — never one the repository already owned. On the PDM path it brackets `pdm update` with `writePDMInterpreterSnapshot`/`writePDMInterpreterRestore` instead, which leave `.pdm-python` byte for byte as the repository had it: PDM records the interpreter it picked there, and when the runner's interpreter does not satisfy the project's `requires-python` it creates a `.venv` inside the clone and points the file at it -- a temporary path `git add -A` would otherwise commit, and rewrite on every run once committed. A file the run created is removed; one that existed is written back, never removed, so a developer's own selection survives `autoupdate .` too.

### Per-Repository Workspace (Batch Mode)

`processLocalUpdaters` gives every repository one directory, a
`support.RepositoryWorkspace` (`autoupdate-batch-*` under `os.TempDir()`). The clone goes in
`repo/`, and `tooling/` holds everything the updaters' package managers write outside the
clone. `defer removeRepositoryWorkspace` deletes it on every way out -- pull request opened,
nothing to upgrade, updater failure, clone failure -- so a run's disk footprint is bounded by
`concurrency` instead of growing with the organization. `BatchGitContext` clones into
`workspace.RepoDir()` and owns nothing; it has no `Close`. `TestRunCommandLeavesNothingBehind`
drives a real run against a local remote and asserts the temporary directory is empty after
each outcome.

The updaters reach the tooling directory through `entities.UpdateOptions.ToolingDir`, which
`runUpdatersOnBranch` sets, and every `ApplyUpdates` builds its script environment with
`support.ScriptEnv(opts.ToolingDir, opts.SharedToolingDir)` -- an updater that used `os.Environ()` directly would put
its caches back in the operator's home, where they grow with every repository. `toolingRedirects`
(`internal/support/tooling_env.go`) is the one table of what moves: `TMPDIR`, `XDG_CACHE_HOME`,
`GOMODCACHE`/`GOCACHE` (the module cache also holds every toolchain `GOTOOLCHAIN` downloads),
npm, pnpm (`PNPM_HOME`), Yarn Berry (`YARN_GLOBAL_FOLDER`), corepack, pip, PDM,
`GRADLE_USER_HOME`, the Maven local repository, `PUB_CACHE`, NuGet and Bundler. A new package
manager means a new row there. It moves caches and downloads, never configuration: HOME and
XDG_CONFIG_HOME stay, so `~/.npmrc`, `settings.xml`, `pip.conf`, `NuGet.Config` and `.netrc`
are still read. Two variables are deliberately absent: `YARN_CACHE_FOLDER` would pull a
zero-install project's committed `.yarn/cache` out of the repository, and
`npm_config_store_dir` makes npm warn about an unknown setting on every command.

Maven has no variable for its local repository, so the table sets `AUTOUPDATE_MAVEN_REPOSITORY`
and the Java script passes it as `${AUTOUPDATE_MAVEN_REPOSITORY:+"-Dmaven.repo.local=..."}`,
an argument rather than `MAVEN_OPTS`, which the `mvn` launcher word-splits.
`GRADLE_USER_HOME` mixes caches with configuration, so `prepareToolingDir` links the
operator's `gradle.properties`, init scripts and Develocity keys into each repository's Gradle
home -- linked, not copied, so no credential is duplicated into a temporary directory.

Removal goes through `support.RemoveTree`. Go writes its module cache with read-only
directories, so `os.RemoveAll` alone gives up at the first one and leaves the whole cache
behind; `RemoveTree` makes the directories writable through an `os.Root` opened on the
parent, so no symbolic link can carry a chmod outside the tree, and tries again.
`CleanupStaleTempDirs` uses it too, for the workspaces a killed run leaves behind.

The Go module and build caches are the exception, marked `shared` in `toolingRedirects`.
`Execute` creates one `support.SharedCache` per run (`autoupdate-cache-*` under
`os.TempDir()`, swept by `CleanupStaleTempDirs` like the workspaces), `runUpdatersOnBranch`
hands its directory to every updater as `UpdateOptions.SharedToolingDir`, and `ScriptEnv`
points `GOMODCACHE` and `GOCACHE` there. A workspace starts empty, so with those caches in it
every Go repository downloaded its whole module graph and toolchain again and compiled every
dependency from scratch for the compile guard (`go vet`, up to three times a module): a run
over an organization of Go services went from minutes per repository to the hosted agent's
timeout. Both caches are built for several go commands at once. The bound the workspace gave
the disk is kept by the cache itself: `processLocalUpdaters` defers `cache.Trim()` *before*
`removeRepositoryWorkspace` (deferred calls run last-in, first-out, so the space the repository
gave back counts), and `Trim` empties the cache when the filesystem has less free than
`min(10 GiB, a tenth of it)`. Every `ApplyUpdates` holds the cache through `Use` (a read lock)
while it runs, and `Trim` takes the write lock, so a cache is never emptied under a go command.
Reading the free space is per platform (`disk_space_unix.go` for Linux and macOS,
`disk_space_windows.go`); where it cannot be read, `NewSharedCache` fails and the run keeps the
Go caches in each workspace, as before -- an unbounded shared cache is what filled the disk
before workspaces existed. A nil `*SharedCache` is valid and shares nothing. The cache lives
for the whole run, far past the 30 minutes after which `CleanupStaleTempDirs` takes a directory
for a killed run's leftover, and the go commands writing deep inside it never touch its own
modification time; so a heartbeat (`keepAlive`, every `heartbeatInterval`) renews that time
until `Remove` stops it, and the sweep of another run on the same machine never deletes a live
cache.

**Heavy builds are limited across the whole run** (`repositories.BuildLimiter`,
`support.BuildSlots`). An updater whose `ApplyUpdates` is a build a machine holds only a few of
owns a pool of slots, and `applyLocalUpdater` takes one through `AcquireBuildSlot` before it
takes the shared cache, giving both back once `ApplyUpdates` returns. The registry holds one
updater instance per run, which is what makes a pool run-wide, and every other ecosystem keeps
running while a build waits. The order is load-bearing: `Trim` waits for every `Use` to end and
blocks every `Use` that starts after it, so a repository that took the cache and then queued for a
slot would keep a low disk from being emptied for as long as the queue ahead of it.
`TestApplyLocalUpdater` pins it.

- The Java updater runs **one Gradle or Maven build at a time** (`jvmBuildSlots`): each starts a
  client JVM and a build JVM, often a Kotlin compile daemon besides, sized for a developer's
  machine, and two of them side by side took a hosted CI agent to 95% of its memory.
  `ApplyUpdates` reads the Java version through the injected `versionFetcher`, like the remote
  path, rather than building its own HTTP fetcher.
- The Go updater sizes its pool to the machine (`goBuildMemory`, `support.BuildSlotsForMachine`):
  one build per 4 GiB of the memory the process may use, at most one per CPU, at least one.
  Applying it is a build -- the compile guard type-checks each upgraded module up to three times,
  each prepared major migration once more -- and the go command already compiles one package per
  CPU, so a second build beside the first gains little on a small machine and needs the memory of
  two. Modules that share a large dependency graph are all upgraded to the same versions: one
  after the other, the later ones find it compiled in the shared build cache; side by side, each
  compiles all of it. Several at once took a small CI agent past its memory.
- `support.MemoryLimit` is the memory the process may use: the physical memory, and on Linux every
  control group limit from the process's own group up to the root of its hierarchy, the smallest
  winning (`memory_limit.go`, read through an `fs.FS` so the tests lay out `/proc` and
  `/sys/fs/cgroup` themselves). CI agents and container runtimes size a job that way, and
  `/proc/meminfo` knows nothing of it. Where the memory cannot be read (Windows), a pool sized from
  it has one slot.

No process may outlive its repository either. The Java script runs Gradle with
`--no-daemon`: a Gradle daemon and the Kotlin compile daemon it starts for Kotlin build logic
were measured at about a gigabyte resident, kept for hours, and per-repository Gradle homes
would mean none of them is ever reused. `toolingSettings` sets `MSBUILDDISABLENODEREUSE=1` for
the same reason. Standalone mode (`autoupdate .`) runs `ApplyUpdates` with no tooling directory and
no shared cache, so it keeps the
operator's own caches; `ScriptEnv("")` returns the process environment unchanged.

### Batch Mode Concurrency

`autoupdate run` processes repositories within an org in parallel via `errgroup` (default 4), set by the `concurrency` config field or `--concurrency` flag; values `< 1` are clamped to 1 (sequential). `RunCommand` guards its shared accumulators with a `sync.Mutex` — keep new shared state goroutine-safe when editing the per-repo loop.

A repository that fails never stops the others. Every step of the per-repository pipeline returns its failures as `[]error` (not a count), `processOrganization` prefixes each with the repository's `entities.RepoKey`, and `Execute` lists them after `Run complete` and returns `ErrRunFailed`, so the job exits non-zero once every repository has been processed. An organization that cannot be listed or a provider that cannot be created is a failure too, named after the organization or provider. A new failure path must append to those failures, not only log: one that only logs is counted nowhere and exits 0. An updater that failed but changed something else sets `LocalUpdateResult.Failure`, so the changes get their pull request and the run still counts the failure; the `javascript` updater reads it from the script's `had some errors (continuing anyway)` warnings (`javascript/failed_upgrade.go`), so end a warning that way only when nothing after it makes up for the failure. Within that fan-out, the builds of an updater that implements `BuildLimiter` are limited by its own pool (see "Per-Repository Workspace" above), so `concurrency` bounds the repositories in flight, not how many Go or JVM builds run.

### Splitting a Run Across Jobs (`--shard`)

`autoupdate run --shard <index>/<total>` keeps one slice of each organization's repositories, so
a run over a large organization can be spread across parallel CI jobs, one machine each. The
index counts from 1, as Azure Pipelines' `System.JobPositionInPhase` and GitLab's `CI_NODE_INDEX`
do. It is a flag of `run` alone -- not a configuration key, and not a flag of the root command or
of `local` -- and leaving it out keeps today's run, processing order included. It exists because
the Go updater sizes its build slots to the machine's memory (see "Per-Repository Workspace"
above), so on a small agent Go builds run one at a time whatever `concurrency` says, and only more
machines add build capacity.

`entities.Shard` (`internal/domain/entities/shard.go`) is the value object. `ParseShard` accepts
two runs of ASCII digits with `1 <= index <= total` and refuses everything else (a sign, a space,
an empty side, a third part) with `ErrInvalidShard`. `Select` is called in `processOrganization`
right after `filterRepositories`, so every job deals out the same list: sorted by `RepoKey`, ties
broken by the provider's ID, and dealt round-robin, the repository at sorted position p going to
shard `p mod total + 1`. Dealing rather than cutting the list into contiguous runs is the point:
providers list repositories project by project and the cost concentrates in some projects, so
contiguous runs would hand a whole expensive project to one or two jobs. The shards are disjoint,
their union is the filtered set, their sizes differ by at most one, and each job computes its own
without talking to the others, whatever order its provider listed the repositories in. The zero
`Shard` is the whole run and returns its input untouched.

The controller parses the flag through a `pflag.Value` (`shardFlag` in `run_controller.go`), so
cobra rejects a malformed value while it parses the command line and `main` exits non-zero before
the configuration is read or any provider is touched. Do not move the check into `Execute`: the
command line is the place to refuse a value that names no shard, before the configuration is
fetched and read, and a shard that slipped through any check would run the whole organization in
every job. A shard left with nothing (more shards than
repositories) is valid and still logs `Run complete`, whose counts are the shard's own; the
`Found ... repositories` line names the shard and how many repositories it took.

## Testing Conventions

- No build tag on unit tests; `//go:build integration` is reserved for tests needing real infrastructure
- External test packages (e.g., `commands_test` for package `commands`)
- BDD structure with `// given`, `// when`, `// then` comments
- Parallel execution via `t.Parallel()` and `t.Run()` subtests
- Test doubles in `test/domain/commanddoubles/` (stubs), `test/domain/entitybuilders/` (builders), and `test/infrastructure/repositorydoubles/` (stubs, spies, builders, and `FakeUpgradeRunner`, which writes manifests the way a package manager would so `ApplyUpdates` can be driven end to end); the credential chain's doubles (`CredentialResolverStub`, `CLIRunnerStub`) come from gitforge's `test/doubles`
- `test/infrastructure/gitrepo` lays out throwaway git repositories for code that compares the working tree with `HEAD`; it disables signing and hooks so a developer's global git configuration cannot break a test
- `test/infrastructure/overlap` measures how many of the calls a test drives run at once (`Recorder`), for code that must keep work from running side by side, such as the build slots
- Uses `stretchr/testify` for assertions — prefer stubs over mocks

<!-- chlog:start -->
## Changelog (chlog) — MANDATORY

If the repository you are working in uses chlog (a `.chlog.yaml` or `.chlog.yml`
config file, or a `.changes/` directory, exists at the project root), the
following is binding and ALWAYS applies: whenever you make ANY change, you MUST
create a changelog fragment as part of the same change — automatically, without
being asked, before committing.

- Do NOT edit CHANGELOG.md directly; it is generated from fragments.
- Create the fragment with:
  `chlog new --kind <Kind> --body '<past-tense description>'`
- Write an apostrophe inside the single-quoted body as `'\''`.
- Valid kinds: Added, Changed, Deprecated, Removed, Fixed, Security
- Choose the kind that best matches the change (e.g., new feature → Added,
  bug fix → Fixed, behavior change → Changed, removal → Removed, security fix → Security).
- If the change is backward-INCOMPATIBLE with the public API (a breaking
  change), you MUST add the `--breaking` flag:
  `chlog new --kind <Kind> --breaking --body '<past-tense description>'`.
  This is the ONLY thing that triggers a major version bump — the kind alone
  never does (per SemVer, major = incompatible change). When unsure whether a
  change breaks compatibility, ask the user instead of guessing.
- Fragments are YAML files in `.changes/unreleased/`; stage them with your commit.
- `chlog check` fails the build when a fragment is missing — never skip it.
<!-- chlog:end -->
