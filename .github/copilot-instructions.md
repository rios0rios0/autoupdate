# AutoUpdate

AutoUpdate is a Go CLI tool that automatically discovers repositories across multiple Git providers (GitHub, GitLab, Azure DevOps), scans them for outdated dependencies, and creates Pull Requests with version upgrades. It supports Terraform, Go, Python, JavaScript, Dart/Flutter, Ruby, Java, C#, Dockerfile, and CI/CD Pipeline ecosystems, with an extensible updater plugin interface.

## Working Effectively

### Bootstrap, Build, and Test
- Install dependencies: `go mod download` -- takes <1 second (after first download)
- Build the binary: `make build` -- ~35 seconds the first time (module download and compile), <1 second after
- Run tests: `go test ./...` -- <1 second cached, ~10 seconds clean
- Format code: `go fmt ./...`
- Static analysis: `go vet ./...`
- Tidy dependencies: `go mod tidy`

### Linting and Testing with Pipeline Scripts
`make lint`, `make test` and `make sast` come from the shared
[rios0rios0/pipelines](https://github.com/rios0rios0/pipelines) makefiles, which the `Makefile`
`-include`s from `SCRIPTS_DIR` (default `~/Development/github.com/rios0rios0/pipelines`). Without
that checkout the targets do not exist; pass `SCRIPTS_DIR=<path>` to point at another one. Run the
tools through these targets, not directly, so each loads its configuration.

Note: The CI/CD pipeline automatically uses these scripts via the reusable workflow `rios0rios0/pipelines/.github/workflows/go-binary.yaml@main`.

### Running the Application
- Run via Makefile: `make run`
- Run directly: `go run ./cmd/autoupdate`
- Run built binary: `./bin/autoupdate`
- Test help command: `./bin/autoupdate --help`
- Test run command help: `./bin/autoupdate run --help`

### Usage Modes
- **Single repository**: `./bin/autoupdate .` or `./bin/autoupdate [path]` — updates dependencies in a local repository, detects project type, and creates a PR. `local` is a hidden, deprecated alias kept so the bare word is not read as a path; do not use it
- **Batch (run) mode**: `./bin/autoupdate run` — reads config file, discovers repositories from all configured providers and orgs, and creates update PRs
- **Self-update**: `./bin/autoupdate self-update` — downloads and installs the latest release from GitHub, once its checksums match and `gh attestation verify` proves its build provenance (`AUTOUPDATE_ATTESTATION`)
- **Version**: `./bin/autoupdate version` — prints the current build version

### Installation
- Build first: `make build`
- Install to user bin: `make install` (copies to `~/.local/bin/autoupdate`)

## Validation

- Before committing, `make build`, `go fmt ./...`, `go vet ./...` and `go test ./...` must pass; CI also runs the pipelines lint (see above) and fails on style or quality issues.
- `./bin/autoupdate --help` and `./bin/autoupdate run --help` are quick smoke tests of the binary.
- `./bin/autoupdate run --dry-run` needs an operator config that lists `providers` (start from `configs/autoupdate.example.yaml`; the built-in defaults carry none, and `ValidateSettings` refuses a batch run without one). It queries those providers' real organizations with the configured tokens, so run it only when that is what you intend.

## Architecture

Clean Architecture with `domain`/`infrastructure` split, wired via `go.uber.org/dig` dependency injection.

### Layer Flow

```
Cobra CLI (controllers) -> Commands (domain logic) -> Repositories (ports/adapters)
```

- **Entry point**: `cmd/autoupdate/main.go` builds Cobra commands, `cmd/autoupdate/dig.go` wires the DI container
- **Exit status**: controllers return their command's failure (`entities.Controller.Execute` returns `error`), every command runs through `RunE` and `runtimeFailure`, and `main` logs it and exits non-zero; `runtimeFailure` keeps cobra from adding the usage to a failure that is not a command-line mistake. A failure a controller only logs exits 0
- **DI registration**: `internal/container.go` registers all layers bottom-up (repos -> entities -> commands -> controllers)
- **Domain commands**: `internal/domain/commands/` — `LocalCommand`, `RunCommand`, `SelfUpdateCommand`, `VersionCommand`
- **Domain ports**: `internal/domain/repositories/` — `UpdaterRepository`, `LocalUpdater` and `PathScoper` (what an updater implements), `BuildLimiter`, `ProviderRepository` and `CredentialResolver` (aliases of gitforge's), `GitCredentialResolver`, `OriginRepository`, `APITokenProvider`, `ImageRegistryRepository`, `ImageManifestRepository`, `ChartIndexRepository`, `SelfUpdateRepository`
- **Infrastructure adapters**: `internal/infrastructure/repositories/` — updater implementations per ecosystem (terraform, golang, python, javascript, dart, ruby, java, csharp, dockerfile, pipeline), plus `cmdrunner` (shared command execution), `gitlocal` (go-git operations), `ociregistry` (container registry tag lists through the OCI Distribution API, with the Docker configuration's credentials), `helmchart` (the versions a Helm chart repository publishes: an `https://` repository's `index.yaml` or an `oci://` chart's tags, read anonymously and once per run), and `selfupdate`
- **Support utilities**: `internal/support/` — filesystem helpers, remote file checker bridging `langforge` with `gitforge`, and the shared changelog writer (`changelog.go`, `chlog.go`) every updater goes through
- **Registries**: `provider_registry.go` (abstract factory for Git providers) and `updater_registry.go` (holds all updater implementations)

### Key External Libraries

- **gitforge** (`rios0rios0/gitforge`): Abstraction over GitHub/GitLab/Azure DevOps APIs. Domain entities (`Repository`, `PullRequest`, `FileChange`) are re-exported as type aliases from gitforge; `Dependency` and `DependencyChange` are autoupdate's own.
- **langforge** (`rios0rios0/langforge`): Language/ecosystem detection and shared version fetchers.
- **cliforge** (`rios0rios0/cliforge`): Shared CLI utilities including the self-update mechanism.
- **testkit** (`rios0rios0/testkit`): Base builder pattern for test data construction.

### Adding a New Updater

Follow `CONTRIBUTING.md` → "Adding a New Updater". In short:

1. Create a new package under `internal/infrastructure/repositories/<ecosystem>/`
2. Implement `UpdaterRepository` (`Name()`, `Detect()`, `CreateUpdatePRs()`) and `LocalUpdater` (`ApplyUpdates()`), so `autoupdate run` uses the clone-once batch pipeline rather than the legacy `CreateUpdatePRs` clone
3. Register in `internal/infrastructure/repositories/container.go`
4. Add its default entry to `configs/autoupdate.yaml`
5. Local mode (`autoupdate .`) runs every enabled `LocalUpdater` that detects its ecosystem, so nothing more is needed. Add it to `updaterNameForLanguage` in `internal/domain/commands/local_command.go` when langforge has a `Language` for it, and to `localUpgradeHandlers`/`prContentGenerators` only when it gets a dedicated local upgrade (Go, JavaScript, Python, Dart)
6. Implement `repositories.PathScoper` only when `ApplyUpdates` walks the tree for the files it rewrites, filtering them through `opts.PathScope.Filter` first; never for an updater driving a package manager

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

### Configuration System
- **Configuration is layered.** Four sources, each overriding only the keys its document declares: built-in defaults (`configs/autoupdate.yaml`, embedded via `configs/embed.go`) → published defaults (the same file fetched from `entities.DefaultConfigURL`, best effort) → the operator's file (`--config`, else `~/` then `~/.config/`, names `.autoupdate.{yml,yaml}` and `autoupdate.{yml,yaml}`) → the target repository's own `.autoupdate.yaml`
- `internal/domain/entities/config_layers.go` is the engine (`ConfigLayer`, `ApplyLayer`, `ApplyRepoOverlay`, `ResolveSettings`, `FinalizeSettings`); `configLoader` in `internal/infrastructure/controllers/config_helpers.go` assembles the first three (its `fetch` field is the seam that keeps the tests offline)
- The mechanism is `yaml.v3` decoding into a *non-zero* struct: absent keys are never assigned, so absent-versus-`false` needs no pointer fields. Maps are the exception — each value decodes into a fresh zero element — so `Updaters` is blanked before the decode and re-merged with `MergeUpdatersConfig` afterwards
- The working directory is never searched for the operator's configuration, and finding none is not an error: the built-in defaults are the base of every run (`resolveOperatorConfigPath` returns `""`)
- Only the operator's layer is `ScopeOperator`. The other three decode through `RestrictedConfig`, which has **no field** for `providers`, any credential, `aggregate_branch_prefix`, `concurrency`, `image_registries` or `image_mirrors` — enforcement by schema, not by a check that has to run at the right moment
- `image_registries` (operator-only, `entities.ImageRegistryRule`) names the registry the image pins of some Terragrunt files are pulled from; the Terraform updater then moves such a pin only to a tag that registry holds. Independently of it, an image pin crosses a major only when `allow_major_updates` allows it (a tag with more or fewer parts than the pin is an ordinary candidate) and is versioned by the repository that builds the image, never a same-named Helm chart. Image pins in `*.tftest.hcl` or `*.tfmock.hcl` files or under an `examples`, `example`, `test`, `tests`, `testdata` or `fixtures` directory are not scanned (`deploysImagePins`), and the `autoupdate:hold`/`autoupdate:hold-major` markers on a pin's line apply as they do to charts. See "Image Pins in Terragrunt Files" in `AGENTS.md`
- Third-party image references: every whole image reference with a version tag in a `.tf` or `.hcl` string literal is a `depKindRegistryImage` pin (`registry_image_pins.go`, `registry_image_upgrades.go`), read anonymously on the registry it names (Docker Hub when it names none), moved by the Dockerfile tag rule in `internal/support/imagetag` (same suffix, except that a 12-digit build date in it, as in `18.7-202612210809-standard-trixie`, orders the builds of one version instead of having to match), its `@sha256:` digest re-pinned through `ImageManifestRepository.ManifestDigest` or the pin left alone. `image_mirrors` (operator-only, `entities.ImageMirrorRule`) maps a pull-through cache's path prefix to the registry it mirrors. A literal holding only a tag (and digest) is read when an `autoupdate:image <name>` comment after it on its line names its image. A digest moves only with its tag: a pin whose tag stays is never re-pinned, and no digest is ever added. A moved reference of a module's `.tf` file moves the identical quoted literal in that module's `tests/*.tftest.hcl` and `*.tfmock.hcl` too (`imageEdits` into `pairTestLiterals`, as `chartEdits` does for charts). See "Image References in Terraform and Terragrunt Files" in `AGENTS.md`
- The Terraform updater also moves the chart versions `helm_release` resources pin (a literal `version`, or the literal `default` of the `var.<name>` it reads in the same module, followed one step into the repository's module calls with a local `source`: a call's literal, or its own variable's literal default, is a pin too, the module's default moves only while something deploys it, a call setting the variable any other way blocks the whole chain, and a call under an `examples`, `example`, `test`, `tests`, `testdata` or `fixtures` directory counts for none of this) to the newest version the chart's `https://` index or `oci://` registry publishes, by SemVer precedence and `allow_major_updates`, rewriting the string by position; `autoupdate:hold` in a comment on any line of the chain keeps it, and `autoupdate:hold-major` keeps it on its major. See "Helm Chart Pins in Terraform" in `AGENTS.md`
- `ValidateSettings(settings, batch)`: the whole provider block is validated only when `batch` — `autoupdate .` takes its provider from the repository's own `origin` remote and never reads the list, and refusing a local run over an entry it will not touch costs it the updaters and exclusions too, since `LocalController` answers a failed load with nil settings. `exclude_repos` and the branch prefix are validated in both modes
- `allow_major_updates` (`entities.MajorUpdatesAllowed`, unset = **true**) decides whether an upgrade may cross a major. Accepted from any layer in **both** directions, including the target repo's `.autoupdate.yaml` — it starts nothing and destroys nothing. Reaches the updaters via `UpdateOptions.AllowMajorUpdates`, whose zero value is the restrictive case, so build it through the run command. `java` passes `-DallowMajorUpdates`; `golang` emits `support.GoMajorGuardScript()` only when false (`support.GoCompileGuardScript()` is emitted either way). On by default because a held-back dependency never gets its CVEs remediated and the pipeline is what catches a breaking major. Does **not** relax the pre-release filter
- `prepare_major_migrations` (`entities.PrepareMajorMigrationsEnabled`, unset = **true**) controls the Go-only preparation behind the newer-major notice. When enabled, `internal/infrastructure/repositories/golang/major_migration.go` creates a deterministic `chore/migrate-*` branch from the PR target, rewrites imports, runs `go get`/`go mod tidy` (and `go mod vendor` when needed), and renders a provider-specific "Create pull request" link that names both branches by their short names (`support.PullRequestCreationURL`; Azure DevOps' `pullrequestcreate` selects neither branch when handed `refs/heads/...`). When the only errors tidy or vendor report are packages the new major no longer has (go-git v6 moved `plumbing/protocol/packp/capability`), and the registry confirms no module of its own provides them (`confirmDropped`), they run again with `-e`; what the second run reports decides, and the branch is kept as "it does not build yet", naming the packages, unless `-e` left nothing requiring the new major. Any other error, in either run, still fails the preparation, because a branch is not rebuilt while it is up to date with its base. A branch is kept ahead of its base (`major_migration_branch.go`): the base is fetched first so the migration is built from the base the provider commits it on, and an existing branch is looked at before anything is built — one already containing the base's tip is left alone and not built; one behind the base holding only this tool's commit (one commit under `migrationCommitSubjectPrefix`), or no commit beyond the base at all, is rebuilt and then deleted — only once the provider has said no pull request is open from it, by a push leased on the inspected commit — and created again on top of the base; one behind the base with anybody else's commits is left alone with a note; and the branch of an open pull request is never touched. Notes quote the first error the go command printed, never its `go: downloading`/`go: finding module` progress lines or a `# <package>` header. The provider commit APIs only add and edit files, so what re-vendoring deletes is not pushed: the vendored files of a module the new `vendor/modules.txt` no longer lists stay on the branch, which starts from the base that has them (`collectMigrationChanges`, `deletionRefusal`). It is safe because the manifest lists every module providing a package the module builds or tests, so an unlisted one is imported by nothing (from `go 1.23` the go command also refuses to read one), and `./...` never matches inside `vendor/`, so vet's `Compiles` holds for the pushed tree. The note, also copied into the commit message and kept whole when the note before it is cut (`withStandingNote`), says the old module's vendored files are still under `vendor/` and that `go mod vendor` removes them. Any other deletion or rename still refuses the migration, including a file deleted from a module that is still vendored, which would be compiled with its package. It never opens or merges that migration PR automatically, and the new major's API changes remain for a human. Set it to `false` to keep the notice without creating migration branches
- `cleanup_stale_branches` is accepted from a restricted layer **only when it turns cleanup off** (`acceptSwitchOff`): `applySkipCleanupFlag` runs in the controller before the layer is folded, so an enable would override `--skip-cleanup`. `ApplyRepoOverlay` also guards nil settings
- `aggregate_branch_prefix` is operator-only *and* validated (`entities.ValidateAggregateBranchPrefix`): it aims a destructive operation, so it must name a branch git accepts, contain a `/`, and not stop at one — `chore/` would match AutoBump's `chore/bump-*` branches
- Supports multiple providers with organizations and tokens
- Token resolution: inline values, `${ENV_VAR}` expansion, file paths
- Updaters can be enabled/disabled with per-updater `auto_complete` and `target_branch`
- Concurrency: `autoupdate run` processes repos within an org in parallel via `errgroup` (default 4), tuned by the `concurrency` config field or `--concurrency` flag (`< 1` clamps to sequential). `RunCommand` guards shared accumulators with a `sync.Mutex` — keep any new shared state goroutine-safe
- Failures: one repository failing never stops the others. The per-repository pipeline returns its failures as `[]error`, `processOrganization` prefixes each with `entities.RepoKey`, and `Execute` lists them after `Run complete` (as do an organization that cannot be listed and a provider that cannot be created) and returns `ErrRunFailed`, so the job exits non-zero. A new failure path must append to those failures, not only log
- Sharding: `autoupdate run --shard <index>/<total>` (a `run` flag only, never a config key; the index counts from 1) keeps one slice of each organization's repositories so a run can be split across parallel CI jobs, one machine each — Go builds are sized to the machine's memory, so only more machines add build capacity. `entities.Shard` (`internal/domain/entities/shard.go`) parses it (`ParseShard`: two runs of ASCII digits with `1 <= index <= total`, anything else `ErrInvalidShard`) and selects (`Select`): `processOrganization` sorts what `filterRepositories` left by `RepoKey` (ties broken by ID) and deals it round-robin, sorted position p going to shard `p mod total + 1`, so every shard gets an even slice of every project and independent jobs agree on the split. The controller's `shardFlag` is a `pflag.Value`, so cobra rejects a bad value at parse time and the process exits non-zero before any provider is touched — never move the check into `Execute`: the command line is where a value that names no shard is refused, before the configuration is fetched and read. Unset keeps today's run, order included; a shard with nothing to take still logs `Run complete`, with its own counts
- Stale branch cleanup: `cleanup_stale_branches` (opt-out, default enabled) and the persistent `--skip-cleanup` flag control it. `cleanupStaleAggregateBranches` in `internal/domain/commands/cleanup.go` runs in `processLocalUpdaters` after the clone and before `CreateBranchFromDefault`, closing the PR of (via `ForgeProvider.ClosePullRequest`) and deleting each remote branch carrying the aggregate prefix, except the branches in `keep`: the target branch and today's branches whose pull request is open (`filterStaleAggregateBranches`). Cleanup is best-effort: failures are logged, never abort the run. `entities.CleanupEnabled` resolves the toggle; `applySkipCleanupFlag` in `internal/infrastructure/controllers/config_helpers.go` lets the flag override the config
- `aggregate_branch_prefix` (default `chore/autoupdate-`, via `entities.ResolveAggregateBranchPrefix`) feeds both `buildAggregateBranchName` and the cleanup filter, so the branch a run creates and the branches cleanup removes can never diverge
- Separate pull requests: `separate_pull_requests` (`entities.SeparatePullRequest`, settable from any layer; validated by `ValidateSettings` for the operator's layer and on apply, with a warning, for the restricted ones) sends the upgrades to some files to a pull request of their own, from `<prefix><name>-<YYYY-MM-DD>` (`buildSeparateBranchName`). `planPullRequestPasses` in `internal/domain/commands/pull_request_passes.go` plans the main pass plus one per applicable entry, only when an applicable updater implements `repositories.PathScoper` (`terraform`, `dockerfile`, `pipeline`); otherwise one zero-scope pass, exactly the old run. `entities.PathScope` gives every file to the first entry covering it. Each pass gets its own `PullRequestExists` check (open branches are cleanup's keep-set), runs in the same clone after `returnToBase` restores the base commit, and is checked by `verifySeparatePullRequest` (changed paths must be in scope or a changelog path) before it is pushed. See "Separate Pull Requests (Batch Mode)" in `AGENTS.md`
- Repository exclusions:
  - **Global**: `exclude_repos` in the operator's config — right-anchored glob list matched against `<org>/<repo>` (or `<org>/<project>/<repo>` for ADO).
  - **Per-repo**: `.autoupdate.yaml` in the target repository's root. `skip: true` (with an optional `reason`) opts out entirely; the same file is *also* the project settings layer, pruned by `narrowToProjectSchema` before it is applied. Read via `support.LoadLocalRepoConfig` (local mode) and `support.LoadRemoteRepoConfig` (batch mode). Remote fetch and parse failures fail open so a flaky API does not silently disable all updates.
  - `entities.ExcludesSelf` is the shared predicate. `filterRepositories` calls it organization-wide, and `loadRepoSettings`/`resolveLocalSettings` call it again once the repository's own file has been folded in — the only pass in which a repository's own `exclude_*` keys can act, since the first ran before that file existed to be read.

### Commit Signing
When `commit.gpgsign=true` is set in git config, commits are automatically signed using GPG or SSH (based on `gpg.format`). The signing key is read from `user.signingkey`. GPG passphrase is read from `GPG_PASSPHRASE` env var.

### Push Transport (Local Mode)
Push transport is auto-detected from the origin remote URL:
- **SSH** (`git@...`): Uses system SSH keys via gitforge's `PushChangesSSH`
- **HTTPS** (`https://...`): Uses gitforge's adapter pattern with auth method retry
- The `PushAuthResolver` interface in `gitlocal/` abstracts the `ProviderRegistry` to avoid import cycles

### Credentials (Local Mode)
- `LocalCommand` takes three ports, bound in `internal/infrastructure/repositories/container.go`: `repositories.CredentialResolver` -> gitforge's `NewDefaultCredentialResolver()` for the provider API's token (the forge's environment variables, then its CLI: `gh`, `az`; none for GitLab); `repositories.GitCredentialResolver` -> gitforge's `NewEnvCredentialResolver()` for git's token (the same variables read the same way, never a CLI); `repositories.OriginRepository` -> `gitlocal.OriginRepository` (origin's push URLs as go-git reads them, and the server a URL reaches, SSH aliases resolved). `autoupdate run` uses none of them — `providers[].token` stays required
- `Execute` order before anything touches the checkout: what to upgrade (`detectPrimaryUpgrade` for the primary language's dedicated upgrade, `localUpdatersFor` for every other ecosystem; a checkout nothing applies to stops here) -> origin's push URLs (unreadable is an error, never a guess from `git remote get-url`) -> `resolveLocalTokens` (`internal/domain/commands/local_credentials.go`)
- `resolveLocalTokens`: a GitLab origin not on gitlab.com (`altssh.gitlab.com`, its SSH on port 443, counts as gitlab.com) fails with `ErrSelfManagedGitLab`, `--token` or not; `--token` fills both tokens; otherwise `localTokens.Git` is the git resolver's token and the API's credential is asked for once to fail fast (an empty token counts as none). An empty `Git` with **any** http(s) push URL fails with `ErrNoPushToken`: go-git lists every `url` then every `pushurl` and pushes to the last one
- `localTokens.API(ctx)` asks for the API's token again on every use — right before the pull request, and in `localMigrationProvider`, which the Go upgrade calls via `LocalUpgradeOptions.MigrationProvider` only after the push — because an Azure CLI token can expire during a long upgrade
- `API` only reaches gitforge's provider calls; `Git` reaches the HTTPS push, the scripts' `AUTH_TOKEN` and `FileGitAuthConfig`. Never cross them: the push picks its adapter by a URL **substring** of origin's first URL and pushes to its last, so the git token reaches whatever host a pushurl names. Migration notes are redacted with both tokens (`migrationParams.secrets`)
- Azure DevOps requests carry `Organization` (the org's Entra tenant for `az`). One INFO line names `Credential.Source`, never the token; a dry run only warns on a credential failure
- Tests stub both resolvers with gitforge's `test/doubles.CredentialResolverStub` (or the real `EnvCredentialResolver` over a `Lookup` map), never the bound chain, which would run the real `gh`/`az`

### Changelog Writing
- Every updater records entries through `internal/support` — never write `CHANGELOG.md` or a fragment from an updater. The helpers detect the target repo's format and pick the destination so the formats cannot drift. Every production path writes on disk: `autoupdate run` reaches each updater through `ApplyUpdates` on a go-git clone.
- Statements about dependencies **name them** (`internal/domain/entities/dependency_change.go`): ``changed the Go modules `a` from `v1` to `v2` and `b` from `v3` to `v4` ``, at most five per line, or ``changed the Go version from `1.26.0` to `1.27.1` `` for a pin. Subjects are a closed registry (`dependency_subjects.go`), so prose is never parsed as a statement to rewrite. Script-driven updaters call `support.RecordObservedDependencyChanges` with a `DependencyObserver` (`golang/module_changes.go`, `python/package_changes.go`, `dart/package_changes.go`, `ruby/gem_changes.go`, `java/artifact_changes.go`, `csharp/package_changes.go`, `javascript/package_changes.go` with the npm/pnpm/yarn resolvers in `javascript/lockfile_versions.go`) that compares `HEAD` with the working tree (`support.ReadModifiedFiles`) and names the *declared* dependencies (Go: every requirement, `// indirect` included; elsewhere what a manifest names, at the lockfile's resolved version; Gradle: the wrapper only); `terraform`, `dockerfile`, `pipeline` call `support.LocalDependencyChangelogUpdate(repoDir, dependencyChanges(upgrades))`. An observer that cannot read a format returns an error, which records the generic fallback sentence; a run that moved nothing declared writes nothing unless nothing is pending at all, when it writes the updater's summary sentence (the shared `basic-checks` fail an autoupdate PR with no changelog change and nothing pending).
- `mergeDependencyChanges` (`internal/support/changelog_merge.go`) **updates a pending dependency in place** instead of naming it twice: lowest `from` across mentions, this run's `to`; other mentions lose the item, an emptied statement is removed, new names go into new lines only, and re-running the same changes is a no-op. Never edited: prose, generic sentences, nested bullets, multi-line bodies, `.yml` fragments, fragments with keys other than `kind`/`body`/`time`, symlinks. A rewritten fragment keeps its path, kind and time.
- Plain entries keep the exact-match dedupe (`newChangelogEntries`, `internal/support/changelog_dedupe.go`) against what `[Unreleased]` or the pending fragments already state; only `[Unreleased]` is compared — released sections are history. Every `CHANGELOG.md` edit goes through one `changelogDocument` (`internal/support/changelog_unreleased.go`), which inserts after a wrapped bullet's continuation lines. Do not call gitforge's `InsertChangelogEntry`; it inserts inside a wrapped bullet.
- autobump's release-time `DeduplicateEntries` (gitforge) is fuzzy, so wording matters: `TestDependencyEntriesSurviveReleaseDeduplication` runs it over every statement shape, and the pipeline subjects avoid the word "version" for that reason.
- Only the legacy `CreateUpdatePRs` paths (unreachable from `run`) still stage generic sentences, through `StageRemoteChangelog`/`RemoteChangelogChanges` and `support.ChangelogUpdateScript()`; every standalone flow writes the changelog in Go after its script.
- chlog (`internal/support/chlog.go`, `internal/domain/entities/chlog.go`) is auto-detected from `.chlog.yaml`/`.chlog.yml` or a `.changes/unreleased/` directory. When present, each entry becomes one fragment file (`<unixnano>-<hex>.yaml` with `kind`/`body`/`time`) and `CHANGELOG.md` is left untouched. The `.chlog.yaml` is untrusted repo input: honor its `changesDir`/`unreleasedDir`/`kinds`, validate paths against escaping the repo root, and fail loudly on a broken file rather than falling back to `CHANGELOG.md`.

### Python Package Manager Selection
- A repo is upgraded with the dependency manager it already uses; a run must never migrate it. `newPythonProject` (`internal/infrastructure/repositories/python/toolchain.go`) is the single decision point, reachable only via `detectRemoteProject`/`detectLocalProject` — never re-derive the toolchain at a call site.
- PDM is selected **only** when a `pyproject.toml` is present (running `pdm update` without one would write a fresh `pyproject.toml`, converting a pip repo to PDM). A `pdm.lock` with no `pyproject.toml` beside it stays on pip, and a `pyproject.toml` that only *declares* PDM (`[tool.pdm]` is also how a pip project states its package layout) stays on pip too when a `requirements.txt` is present and no `pdm.lock` was ever committed — a PDM run there would resolve a lock file from scratch and leave the `requirements.txt` the build installs from untouched. `pdmMarkers` keeps the lock and the declaration apart so the two cannot be confused. The resolved `pythonProject` flows through `upgradeParams`/`localUpgradeParams` into the script, changelog entry, PR description, and dry-run report so they cannot disagree. On the pip path the script brackets the upgrade with `writeManifestSnapshot`/`writeManifestRestore`, deleting any `pyproject.toml`/`pdm.lock` that *appeared* during the run — never one the repo already owned.
- On the PDM path, `writePDMInterpreterSnapshot`/`writePDMInterpreterRestore` bracket `pdm update` so `.pdm-python` ends byte for byte as the repo had it: PDM points that file at a `.venv` it creates inside the clone when the runner's interpreter misses the project's `requires-python`, and `git add -A` would commit the temporary path. A file the run created is removed; an existing one is written back, never removed.

### Version Pins Only Move Forwards
- A version pin is rewritten **only when the fetched release is strictly newer** than the one already there. Route every comparison through `support.IsNewerVersion` (`internal/support/version.go`) — never `current != latest`, which downgraded repos that had moved past the release feed (`nodejs.org/dist` reports newest LTS, the Java feed newest LTS JDK, Python/Ruby newest stable, so a repo on Node 26 or JDK 27 is *ahead* of "latest"). The Java feed is endoflife.date's `eclipse-temurin` (its `java` product answers 404), and `jdkVersion` trims a Temurin release name such as `25.0.4.1+1` to the `25.0.4` that `.java-version` holds.
- The rule lives on both sides of the Go/bash seam: Go decides `NeedsVersionUpgrade` (branch, commit, changelog, PR title); the generated script re-reads the pin and decides whether the file is actually rewritten. `support.VersionGuardScript()` emits the bash counterpart (`autoupdate_version_is_newer`, plus `autoupdate_image_tag_is_older` for Dockerfile base images). `internal/support/version_test.go` runs one table through both implementations so they cannot drift — a new comparison rule needs rows that actually distinguish string from semver ordering.
- Comparison follows SemVer precedence: a final release outranks any pre-release of the same version; build metadata (`+build`) is dropped so `1.0.0+build.1` and `1.0.0` compare equal. Anything not dotted-numeric (`lts/*`, `system`, `jruby-9.4.0.0`, `3.13t`) fails the comparison and is left alone.
- Shared emitters, not per-ecosystem copies: `support.VersionPinUpdateScript` for the three single-line pins (`.java-version`/`.python-version`/`.ruby-version`), `support.DockerfileTagUpdateScript` for the five ecosystems that rewrite Dockerfile base images (it emits the guard itself so a caller can't get the walk without the comparison). `terraform`, `dockerfile`, and `golang/dockerfile_tags.go` compare registry tags via `golang.org/x/mod/semver` directly.
- `support.GoMajorAvailableScript()` reports the majors `go get -u` structurally cannot reach: v2+ live behind a `/vN` path suffix, which is a *different module*, so `-u` never takes one and the repository looks up to date forever. It probes `go list -m -versions <path>/v<next>` for each **direct** requirement (indirect ones are the graph's business), walking up until a miss (at most 100 majors — the cap stops a registry that never stops answering, it does not limit how far behind a dependency may be), deciding existence on the **version list and not the exit status** — that command answers `0` with an empty list for a major that was never published. Only a **finished** release counts: `-versions` lists pre-releases too, so the probe reports the newest version with no `-` pre-release part, and a major published only as pre-releases (go-git `/v6` at `v6.0.0-beta.1`) is a miss. A hit counts only at the path its own `go.mod` declares (`go list -m -f '{{.GoMod}}|{{with .Origin}}{{.URL}}{{end}}' <path>@<version>`): a version the go command refuses at its path (`invalid version` — consul's `/v2`, docker/docker's `/v28`) is a miss; charmbracelet's v2 tags are listed under `github.com/charmbracelet/bubbletea/v2` but declare `charm.land/bubbletea/v2`, so the probe moves to the declared path on the same major (`/vN` or `.vN`) and walks on from there, but only when the registry names the same repository on both sides (a fork carrying upstream's tags is not pointed at upstream); an unreadable `go.mod` keeps the probed path. Both queries pass `-mod=readonly`, without which a vendored module (default `-mod=vendor`) refuses them and never gets a notice. `gopkg.in/...vN` paths are skipped, not probed. Hits become `GO_MAJOR_AVAILABLE=` markers that `golang.ParseMajorsAvailable` turns into a table in the PR description, above the review checklist; with no hits the section is absent entirely. It reports and never applies: crossing a major means rewriting imports, which is a migration somebody decides on.
- Not every break is visible in a version string. `support.GoCompileGuardScript()` is emitted by `golang` **unconditionally** (unlike the major guard) and verifies the upgraded module still type-checks, because `go get -u` raises indirect requirements past what the graph asks for and an untagged module's pseudo-version moves no major, no minor and nothing a comparison can catch. It asks `go vet ./...`, never `go build ./...`: a module with no non-test Go files builds clean while its test packages fail. On a regression it holds back the indirect requirements the run raised (`go mod edit -require`, which sets a floor and so preserves a deliberate pin, never `-droprequire`), re-tidies and re-checks. **It never reverts an upgrade**: if holding is not enough the cause is almost always a *direct* dependency, which is news, so the upgrade is left as written and the guard returns non-zero — a red pull request is the report. Reverting would leave an empty branch and, in a single-module repository, no pull request at all, swallowing a breaking upgrade on every run. A module that already failed the check before the upgrade also keeps its upgrade — the comparison is against the state the run started from, not against "clean", so a pre-existing vet diagnostic cannot freeze indirect deps forever.

### Digest-Pinned Base Images
- A `FROM image:tag@sha256:...` clause is only rewritten by code that can re-resolve the digest, because the digest — not the tag — is what Docker pulls. Moving the tag alone yields a diff that reads as an upgrade and builds the previous image, and nothing downstream catches it because the version pin really did move.
- The `dockerfile` updater owns them: `fromPattern` captures the digest, the Docker Hub listing that answers "does this tag exist?" also carries each tag's digest (`registryTag`), and `applyUpgrades` rewrites `image:tag@digest` as one unit via `upgradeTask.currentRef`/`newRef` and `replaceRef` (which requires a whole-reference match on a `FROM` line, so `python:3.13-slim` is not matched inside `python:3.13-slim@sha256:...`, `ghcr.io/x/app:1` not inside `cache.ghcr.io/x/app:1`, and a comment naming the reference is never rewritten). A tag whose digest cannot be resolved (Docker Hub's listing, else `ImageManifestRepository.ManifestDigest`) means the clause is left untouched — never write the tag alone, and never drop the digest to make the rewrite apply. A digest-pinned clause with no newer tag has its digest refreshed when the unchanged tag now resolves to another image (`imagePlanner.refresh`, `upgradeTask.refreshesDigest`). `FROM` clauses on any registry are read (`image_planner.go`): Docker Hub through its tag API, every other registry through the anonymous `ociregistry` client, `image_mirrors` prefixes mapped first.
- Everything that rewrites base images without registry access skips digest-pinned clauses: `support.DockerfileTagUpdateScript` (the `sed` address and `autoupdate_image_tag_is_older` both key on `digestPinMarker`, one constant so they cannot disagree) and `golang/dockerfile_tags.go`. In batch mode the `dockerfile` updater runs on the same aggregate branch and picks them up.

### Per-Repository Workspace (Batch Mode)
- `processLocalUpdaters` gives each repository a `support.RepositoryWorkspace` (`autoupdate-batch-*` under `os.TempDir()`): the clone in `repo/`, the package managers' caches and temporary files in `tooling/`. `defer removeRepositoryWorkspace` deletes it on every outcome (pull request, no changes, updater failure, clone failure), so a batch run's disk use is bounded by `concurrency`. `BatchGitContext` clones into `workspace.RepoDir()` and owns nothing.
- Every `ApplyUpdates` builds its environment with `support.ScriptEnv(opts.ToolingDir, opts.SharedToolingDir)`, never `os.Environ()` directly. `toolingRedirects` in `internal/support/tooling_env.go` is the single table of what moves (TMPDIR, XDG_CACHE_HOME, Go, npm/pnpm/Yarn Berry/corepack, pip/PDM, Gradle, Maven via `AUTOUPDATE_MAVEN_REPOSITORY`, pub, NuGet, Bundler) — caches only, never configuration. `YARN_CACHE_FOLDER` and `npm_config_store_dir` are deliberately absent. The operator's Gradle configuration is linked into each repository's Gradle home.
- The Go module and build caches are `shared` in `toolingRedirects`: `Execute` creates one `support.SharedCache` per run (`autoupdate-cache-*`), every `ApplyUpdates` gets its directory as `UpdateOptions.SharedToolingDir` and holds it through `Use` while it runs, and `processLocalUpdaters` defers `cache.Trim()` before the workspace removal, which empties the cache when the filesystem has less than `min(10 GiB, a tenth of it)` free. The run removes it at the end, and a heartbeat renews its modification time meanwhile so a concurrent run's `CleanupStaleTempDirs` never deletes it; a platform where free space cannot be read gets no shared cache.
- `support.RemoveTree` deletes trees `os.RemoveAll` cannot (Go's read-only module cache), chmodding through an `os.Root` so no symlink escapes the tree; `CleanupStaleTempDirs` uses it for workspaces a killed run left behind.
- No process outlives its repository: Gradle runs with `--no-daemon` (a Gradle plus Kotlin daemon pair measured about 1 GB resident for hours) and `MSBUILDDISABLENODEREUSE=1` is set.
- Heavy builds are limited run-wide: an updater implementing `repositories.BuildLimiter` owns a `support.BuildSlots` pool, and `applyLocalUpdater` takes a slot via `AcquireBuildSlot` *before* `cache.Use()` (a repository queued for a slot must never hold the shared cache, or `Trim` waits for the whole queue). Java allows one Gradle or Maven build at a time (`jvmBuildSlots`); Go sizes its pool to the machine with `support.BuildSlotsForMachine(goBuildMemory)` -- one build per 4 GiB of `support.MemoryLimit` (cgroup-aware on Linux), at most one per CPU, at least one.

### Repository Walking
- `WalkFilesByExtension`/`WalkFilesByPredicate` (`internal/support/filesystem.go`) both delegate to one `walkFiles`, so the directory-skip rule lives in exactly one place. That rule is a **deny list** (`skippedWalkDirs` in `internal/support/walk_skip.go`), not an allow list — these walkers feed dependency *discovery*, where a default of "skip" fails silently (nothing found, no error, success with zero upgrades). A dot-prefix rule would hide `.github/workflows/`, which the pipeline updater must read. Do not swap in an allow list or add an opt-in walker variant.
- Entries name trees the repo does not author (VCS metadata, `vendor`/`node_modules`, tool caches like `.terraform`/`.venv`/`.gradle`). `.git` is why the list exists: results feed `support.WriteFileChanges`, which writes back under the root. Editor state (`.idea`, `.vscode`) is deliberately absent — it is committed. Go module discovery filters further (`moduleDirsFromPaths` in `golang/modules.go` drops hidden/vendored/`testdata`) to stay in sync with the script's `find ... -not -path '*/.*/*'`.

### Testing Infrastructure
- Unit tests carry no build tag, so `go test ./...` runs them; `//go:build integration` is reserved for tests needing real infrastructure
- Uses testify for assertions (`assert`/`require`) — prefer stubs over mocks
- Test doubles in `test/domain/commanddoubles/` (stubs), `test/domain/entitybuilders/` (builders), and `test/infrastructure/repositorydoubles/` (stubs, spies, builders)
- Uses `github.com/rios0rios0/testkit` for additional test helpers
- BDD-style tests with Given/When/Then comments
- Parallel test execution via `t.Run` subtests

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
