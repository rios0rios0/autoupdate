# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

This file is not edited by hand. Every change writes its own fragment under
`.changes/unreleased/` with [chlog](https://github.com/luizjhonata/chlog), and a release compiles
the pending fragments into a version section here — so two branches each adding an entry no
longer touch the same lines, and a rebase that used to conflict on this file now conflicts on
nothing.

When a new release is proposed:

1. Create a new branch `chore/bump-x.x.x` (this isn't a long-lived branch!!!) — the name prefix matters: the release pipeline only tags merges whose branch is named `chore/bump-`;
2. The fragments pending under `.changes/unreleased/` are compiled into a version section by `chlog batch auto && chlog merge` (AutoBump does this for you — it reads the fragments directly);
3. Open a Pull Request with the bump version changes targeting the `main` branch;
4. When the Pull Request is merged, the release pipeline detects the `chore/bump-x.x.x` branch in the merge commit and automatically creates the Git tag and GitHub release.

Releases to productive environments should run from a tagged version.
Exceptions are acceptable depending on the circumstances (critical bug fixes that can be cherry-picked, etc.).

## [Unreleased]

## [1.11.1] - 2026-12-30

### Changed

- changed the Go module `dario.cat/mergo` from `v1.0.2` to `v1.1.0`
- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.6.0` to `v0.7.0`, `github.com/rios0rios0/gitforge/v4` from `v4.10.0` to `v4.11.0`, `github.com/rios0rios0/langforge` from `v1.1.16` to `v1.2.0`, `github.com/rios0rios0/testkit` from `v0.3.11` to `v0.4.0` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.70.1` to `v3.75.0`

## [1.11.0] - 2026-12-23

### Added

- added `.github/CODEOWNERS` naming `@rios0rios0` the code owner of every path, so the code-owner review the default branch requires needs the owner's approval

### Changed

- changed the Go module `github.com/rios0rios0/gitforge/v4` from `v4.9.4` to `v4.10.0`
- changed the Go module `gitlab.com/gitlab-org/api/client-go/v3` from `v3.69.0` to `v3.70.1`

### Removed

- removed the unused `scriptFileMode` constants of the C#, Java, JavaScript, Python and Ruby updaters: nothing has read them since those updaters began writing their upgrade scripts through `cmdrunner`, which writes them with its own `0600` mode

## [1.10.0] - 2026-12-17

### Added

- added a build provenance check to `install.sh`: when the GitHub CLI (`2.51.0` or later) holds a token for GitHub, `gh attestation verify` must prove that the shared Go binary workflow of `rios0rios0/pipelines` built the archive from this repository on a GitHub-hosted runner, or nothing is installed; `--attestation` (or `AUTOUPDATE_ATTESTATION`) is `auto` by default, which warns and relies on the checksum alone when `gh` is missing, too old or holds no token, and for a release before `1.9.0` named with `--version`, while `require` fails in those cases and `skip` turns the check off
- added the build provenance check to `self-update`: from `1.10.0` on, `autoupdate self-update` installs a release only once `gh attestation verify` proves that the Go binary workflow of `rios0rios0/pipelines` built it, from the `attestation.jsonl` of the release with no token, or through the GitHub API when `gh` holds one; `AUTOUPDATE_ATTESTATION` sets what happens when `gh` cannot verify it, as it does for `install.sh`
- added the module tests to the image references the Terraform updater moves: each quoted literal in a module's `tests` directory identical to an image reference the module's `.tf` file pins now moves with it, mirror prefix kept and digest moved only together with its tag, bare tags an `autoupdate:image` marker names included (a variable default, a `set` value or a `tag` in `values`), so a bumped image default no longer fails the module's own `terraform test`
- added the release's `attestation.jsonl` to the build provenance check of `install.sh`: `gh attestation verify --bundle` reads the attestation from the file the release publishes beside its archives, so the check needs no token and sends no request to the GitHub API. A release published without that file is still verified through the API when `gh` holds a token, and otherwise warned about (`auto`) or refused (`require`)

### Changed

- changed the Go module `github.com/rios0rios0/cliforge` from `v0.5.6` to `v0.6.0`
- changed the Go modules `github.com/go-git/go-git/v5` from `v5.19.4` to `v5.19.5`, `github.com/hashicorp/hcl/v2` from `v2.25.0` to `v2.26.0` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.68.0` to `v3.69.0`
- wrote the upgrade scripts `bash` runs with mode `0600` instead of `0700`: `bash` reads them by path, so they need no execute bit

### Fixed

- fixed the Dockerfile updater rewriting the wrong text when the reference it moves also ends a longer reference or appears in a comment before its clause: a reference is now rewritten only where it starts and ends the image of a `FROM` line, so `cache.ghcr.io/example/app:1.2.3` or `# built on ghcr.io/example/app:1.2.3` is no longer moved in place of `FROM ghcr.io/example/app:1.2.3`

### Security

- refused an image repository name or tag outside the OCI Distribution grammar before sending its registry any request, so a name read from an updated repository's files can no longer move a tag or digest lookup to another path on the registry's host, or its token to another scope
- stopped `install.sh` from installing a release of `1.10.0` or later on its checksum alone when its `attestation.jsonl` could not be downloaded and `gh` held no token: every such release publishes the file, so attestation mode `auto` now refuses it as `require` does, and the error names `gh auth login` and `GH_TOKEN`, which let `gh` verify the archive through the GitHub API instead

## [1.9.0] - 2026-12-16

### Added

- added apt package pins to the Dockerfile updater: `apt-get install package=version` arguments and the `ARG` defaults they read move to the newest version their declared apt source, or the base distribution archive of an official `debian` or `ubuntu` image, publishes for every target architecture (`amd64` and `arm64` unless the Dockerfile names others), read from the source's package index over HTTPS; a pin whose source cannot be told is logged and left alone, and `autoupdate:hold` and `autoupdate:hold-major` apply
- added base image upgrades for `FROM` clauses on any OCI registry (ghcr.io, quay.io, a private host), read anonymously and mapped through `image_mirrors` prefixes, a word prefix such as `bookworm-1.2.3` kept when the tag moves, and the refresh of the `@sha256:` digest of an unchanged tag when the registry now serves another image under it
- added following a Helm chart version through Terragrunt `dependency` outputs: an input read from `dependency.<name>.outputs.<output>` is followed through the dependency's `config_path` to the `output` block of its root module and the variable it gives, whose default and Terragrunt inputs move with the chart, and an output the updater cannot follow is listed under **Not applied**
- added following Helm chart version chains through every module call up to the root modules and into the Terragrunt `inputs` that set a root module's variable, moving every place of a chain together, a default every caller overrides included, leaving only the branch a call or input sets from an expression, and naming the chart once in the changelog and the pull request title
- added moving the module tests with a chart version: when a pin moves in a module's `.tf` file, every quoted literal identical to the old version in the `*.tftest.hcl` and `*.tfmock.hcl` files under the `tests` directory of that module and of the module whose `helm_release` reads it moves to the new one, so the tests keep passing; a literal another pin of the module also holds, and does not move to the same version, is left and logged
- added the `autoupdate:image <name>` comment marker, which lets the Terraform updater move an image tag written apart from its image (a chart value, a `set` block, a variable default) on the registry the marker names, with a digest written beside the tag moving only together with it
- added the `id-token: write` and `attestations: write` grants to the CI/CD workflow, so the shared Go binary pipeline can attest the build provenance of each release's archives with GitHub artifact attestations (verifiable with `gh attestation verify <archive> --repo rios0rios0/autoupdate --signer-workflow rios0rios0/pipelines/.github/workflows/go-binary.yaml`) once the pipeline supports it; until then the grants are unused
- added third-party container image references to the Terraform updater: any whole image reference with a version tag in a `.tf` or `.hcl` file (a variable default, a local, a Terragrunt input, a `set` or `env` value) now moves to the newest tag of the same suffix and precision that its registry confirms, read anonymously over the OCI Distribution API, with an `@sha256:` digest re-pinned to the new tag's multi-architecture index digest (or the pin left alone when it cannot be resolved), and with the new operator-only `image_mirrors` setting mapping a pull-through cache's path prefix to the registry it mirrors

### Changed

- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.5.5` to `v0.5.6`, `github.com/rios0rios0/langforge` from `v1.1.15` to `v1.1.16` and `github.com/rios0rios0/testkit` from `v0.3.10` to `v0.3.11`
- changed the SHA-256 helper of `install.sh` to print nothing for an unknown hash tool, so the checksum check fails instead of depending on how the tool was chosen, and to name the file it hashes

### Fixed

- fixed `autoupdate` exiting 0 when it failed: `autoupdate run` still processes every repository after one fails, then lists each failed repository (or the organization or provider it could not reach) with its error and exits non-zero, and `autoupdate [path]`, a configuration that cannot be loaded and `autoupdate self-update` exit non-zero when they fail
- fixed `install.sh` failing with HTTP 403 when many installs shared one address, such as the jobs of a CI runner pool: it now finds the latest release on github.com instead of the GitHub REST API, whose anonymous limit is 60 requests an hour per address
- fixed the failure list at the end of `autoupdate run` leaving out that restoring the clone failed after an updater failed, which is why the repository's remaining updaters were skipped and its pull request was not opened

### Security

- changed `install.sh` to install the downloaded archive only when its SHA-256 matches the `checksums.txt` published with the release, failing when it does not match, the release publishes no checksums, or no SHA-256 tool is available

## [1.8.2] - 2026-12-15

### Changed

- changed the Go module `gitlab.com/gitlab-org/api/client-go/v3` from `v3.63.0` to `v3.68.0`
- changed the Go modules `github.com/rios0rios0/gitforge/v4` from `v4.9.3` to `v4.9.4`, `github.com/zclconf/go-cty` from `v1.20.0` to `v1.20.1` and `golang.org/x/crypto` from `v0.61.0` to `v0.62.0`: gitforge `v4.9.4` lists a user's private repositories to the token of another account they are shared with, such as `rios0rios0-bot`, and leaves out the repositories the user only collaborates on, so AutoUpdate on the bot's token no longer skips the private ones

### Fixed

- fixed the Go updater raising the `go` directive past the Go its `Dockerfile` builder image ships when the exact `golang:` tag was not published for the pinned suffix (a builder left on `golang:1.27.4-alpine3.23` while `go.mod` moved to `go 1.27.5`, failing every image build run with `GOTOOLCHAIN=local`): the builder now moves only to a tag carrying exactly the new Go version, taking the newest `-alpine3.N` that has it when the pinned Alpine release does not, and when no tag of that family has it the `Dockerfile` line is left as it is, a warning names the file and the missing tag, and the `go` directive is not raised past the Go that builder ships

## [1.8.1] - 2026-12-11

### Changed

- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.5.4` to `v0.5.5`, `github.com/rios0rios0/gitforge/v4` from `v4.9.2` to `v4.9.3`, `github.com/rios0rios0/langforge` from `v1.1.14` to `v1.1.15`, `github.com/rios0rios0/testkit` from `v0.3.9` to `v0.3.10` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.62.0` to `v3.63.0`
- changed the Go modules `golang.org/x/crypto` from `v0.60.0` to `v0.61.0`, `golang.org/x/mod` from `v0.43.0` to `v0.44.0`, `golang.org/x/net` from `v0.63.0` to `v0.65.0`, `golang.org/x/sys` from `v0.50.0` to `v0.51.0` and `golang.org/x/term` from `v0.48.0` to `v0.49.0`
- changed the Go modules `golang.org/x/text` from `v0.44.0` to `v0.45.0` and `golang.org/x/tools` from `v0.53.0` to `v0.54.0`
- changed the Go version from `1.27.4` to `1.27.5`
- changed the JavaScript updater to run `npm-check-updates` with `--peer`, so an npm package is raised only as far as the peer ranges of its dependents accept, unless a `.ncurc` file of the repository sets the `peer` option itself

### Fixed

- fixed pull requests not being opened on Azure DevOps when the generated description went over its 4,000-character limit: the description is now cut on whole lines to fit, ending with a note saying how many lines and entries were left out, and the error logged for a failed creation names the pushed branch left without a pull request
- fixed the JavaScript updater committing a `package.json` raised by `npm-check-updates` beside the old lockfile when `npm install` could not refresh it (for example `ERESOLVE` on a peer-dependency conflict), which broke the repository's next `npm ci`; it now restores `package.json` and `package-lock.json`, logs the tail of the install output and upgrades within the declared ranges instead, so the pull request still carries the in-range updates, the Node.js version and the `Dockerfile` tags

## [1.8.0] - 2026-12-07

### Added

- added Helm chart upgrades to the Terraform updater: the chart version a `helm_release` pins moves to the newest version its `https://` index or `oci://` registry publishes, by SemVer precedence and `allow_major_updates`, wherever it is written -- in the release, as the default of the variable it reads, or in a module call of the repository setting that variable, a module's default moving only while something deploys it and the calls of examples and tests deciding nothing -- and the pull request lists the application version each chart release deploys and the module calls it could not follow; an `autoupdate:hold` comment keeps a chart where it is, and `autoupdate:hold-major` keeps it on its current major while it still takes newer minors and patches
- added the `autoupdate:hold` and `autoupdate:hold-major` comment markers to the image pins of Terragrunt files: `autoupdate:hold` keeps a pin where it is and `autoupdate:hold-major` keeps it on its current major while it still takes newer minors and patches, each listed under Not applied as chart pins are

### Changed

- changed the Go modules `gitlab.com/gitlab-org/api/client-go/v3` from `v3.61.0` to `v3.62.0` and `golang.org/x/crypto` from `v0.59.0` to `v0.60.0`
- corrected `.github/copilot-instructions.md`, `.github/skills/code-review/SKILL.md` and `CONTRIBUTING.md` to say local mode runs every enabled `LocalUpdater`, route linting and testing through `make lint`/`make test`, describe the current local `Execute` order, and run `go test ./...`
- updated the shared ignore rules of `rios0rios0/pipelines` in `.gitignore`

### Fixed

- fixed the Terraform updater bumping the container image pins of Terraform test files (`*.tftest.hcl`), of their mock data files (`*.tfmock.hcl`) and of files under an `examples`, `example`, `test`, `tests`, `testdata` or `fixtures` directory, which deploy nothing and whose bumped values broke `terraform test`; such files are no longer scanned for image pins

## [1.7.0] - 2026-12-04

### Added

- added `separate_pull_requests`, which sends the upgrades to some files, such as `environments/**`, to a pull request of their own from its own branch and leaves them out of the repository's main pull request; the Terraform, Dockerfile and pipeline updaters split their upgrades, and every other ecosystem's stay in the main pull request

### Changed

- changed the Go modules `github.com/go-git/go-git/v5` from `v5.19.3` to `v5.19.4` and `github.com/pjbgf/sha1cd` from `v0.7.0` to `v0.8.0`
- changed the Go modules `github.com/rios0rios0/gitforge/v4` from `v4.9.1` to `v4.9.2`, `github.com/rios0rios0/langforge` from `v1.1.13` to `v1.1.14` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.59.0` to `v3.61.0`
- changed the stale-branch cleanup to receive the branches it keeps, the target branch and today's branches whose pull request is open, as one list; which branches it deletes is unchanged
- changed the Terraform updater to let `allow_major_updates` decide whether an image pin of a Terragrunt file may cross a major, as it does for every other updater, and to accept a newer tag written with more or fewer parts than the pin (`0.1.4` to `0.14.0.3`): holding a pin on its version line whatever that key said cut an image that started appending a build number to the upstream version it follows off from every later release, so pull requests that had carried those pins stopped. An `image_registries` rule is what keeps a pin from moving to a tag whose image was never pushed

### Fixed

- fixed the Python updater committing `.pdm-python` on a PDM project: when the runner's interpreter did not satisfy the project's `requires-python`, PDM created a virtual environment inside the clone and recorded its temporary path in that file, which then landed in the pull request -- and once merged, was rewritten on every run, opening a pull request that changed nothing else. The upgrade now leaves `.pdm-python` byte for byte as the repository had it, removing it when the run created it, so a repository that already commits the file keeps its contents until it is deleted and ignored

## [1.6.1] - 2026-12-02

### Changed

- changed the Go modules `github.com/rios0rios0/gitforge/v4` from `v4.9.0` to `v4.9.1` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.56.1` to `v3.59.0`

## [1.6.0] - 2026-11-25

### Added

- added an optional registry check for the container images Terragrunt files pin by bare name (`api_image = "api:1.4.0"`): an `image_registries` rule in the operator configuration names the registry the files under some paths pull from, and a pin there then only moves to a tag that registry holds, trying the next tag down when the newest is missing and leaving the pin alone when the registry cannot be asked. It speaks the OCI Distribution API over HTTPS and reads credentials where `docker login` keeps them (`DOCKER_AUTH_CONFIG`, `$DOCKER_CONFIG` or `~/.docker/config.json`, and the credential helpers they name), never from the AutoUpdate configuration. Only the operator configuration may set `image_registries`, so a repository being updated cannot point the check, and the credentials it sends, at another host

### Changed

- changed the Go module `github.com/rios0rios0/gitforge/v4` from `v4.8.0` to `v4.9.0`
- changed the Go modules `github.com/rios0rios0/gitforge/v4` from `v4.7.0` to `v4.7.1` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.53.0` to `v3.56.1`
- changed the Terraform updater to keep an image pin of a Terragrunt file on its version line: a tag on another major, or written with a different number of parts, is no longer pinned whatever `allow_major_updates` says, because nothing in a pull request runs the image; the pin moves along its own line and the pull request lists the newer tag under "Not applied". Only a plain dotted version is moved, and only to another one, so a pre-release, a suffixed tag or `latest` never replaces a pin
- read `GH_TOKEN` before `GITHUB_TOKEN`, gh's own order, so when both hold different tokens `GH_TOKEN` now wins (gitforge v4.9.0)

### Fixed

- fixed `autoupdate .` upgrading only the one language langforge reads first in the checkout, and only when it was Go, JavaScript, Python or Dart: a Terraform repository stopped with `unsupported project type: terraform`, a Dockerfile, pipeline, Java, C# or Ruby repository the same way, and a Go repository that also carried Terraform modules, Dockerfiles or CI pipelines had them silently left behind while `autoupdate run` upgraded all of them; local mode now upgrades every ecosystem it finds in the checkout on disk, below the root too, with the updaters `autoupdate run` uses, on one branch and in one pull request -- the primary language keeps its dedicated upgrade, a checkout holding only that ecosystem gets the same branch and pull request as before, and any other checkout, a Go repository with Terraform beside it included, now gets `chore/autoupdate-YYYY-MM-DD` as in batch mode
- fixed the Terraform updater versioning an image pin by the first repository carrying the image name, which pinned the tags of a Helm chart named after the image; a repository with a `Chart.yaml` at its root is no longer an image source, a `Dockerfile` or `Containerfile` settles a choice between several, and an image no single repository builds is left alone. Tags are also ordered as numbers, so a four-part tag no longer wins by string comparison

### Security

- stopped batch mode from adding a GitLab CI job's `CI_JOB_TOKEN` to git's credentials for a repository on another GitLab server than the one the job runs on: gitforge recognises GitLab by a substring of the URL, so a self-managed runner's job token was offered to gitlab.com when the provider token failed. The job token now goes only to the server the job's own `CI_SERVER_*` variables name (gitforge's `GitLabCIServerHost`), and nowhere when they are missing or disagree
- stopped sending a GitHub token from the environment to github.com when `GITHUB_SERVER_URL`, `GITHUB_API_URL` or a `*.ghe.com` `GH_HOST` names another GitHub server, ran `gh` without the token variables so it reports only its own login, and recognised an HTTPS remote's forge only by its exact host, so a lookalike such as `github.com.evil.example` or `github.company.com` no longer passes as github.com (gitforge v4.9.0)

## [1.5.1] - 2026-11-19

### Fixed

- fixed `autoupdate .` asking `gh` or `az` for a token for a project type it has no upgrade for, and carrying on when go-git cannot read `origin` (a subdirectory or a linked worktree, where the push fails too): both now stop the run before anything is asked or changed
- fixed `autoupdate .` letting an `origin` with an HTTPS `pushurl`, or a second HTTPS `url`, behind an SSH one through its credential check: go-git pushes to that last URL, so with only a `gh` or `az` sign-in the upgrade was committed and the push then failed with `authentication required`, leaving the checkout on the upgrade branch; an `origin` with any HTTPS URL now needs `--token` or the environment variable before anything changes
- fixed `autoupdate .` opening its pull request, and preparing a Go migration branch, with the API token it resolved before the upgrade, which an `az` sign-in can let expire during a long upgrade: the token is now asked for again right before each use
- fixed `autoupdate .` taking a token variable that holds only whitespace for git's token, which passed the HTTPS check and then failed at the push: git's token is now read the way gitforge's credential chain reads the variables, trimmed and skipping an empty one

### Security

- redacted the provider API's token, not only git's, from the Go major-migration notes `autoupdate .` writes into the pull request description and the migration commit, since a token the `gh` or `az` CLI issued differs from git's and a provider error can carry it
- stopped `autoupdate .` from sending a token to gitlab.com for an `origin` on a self-managed GitLab server: gitforge reads any SSH host containing `gitlab` as GitLab and its provider only talks to gitlab.com, so the `GITLAB_TOKEN` meant for that server became the API token there; such an `origin` is now refused, even with `--token`, unless its SSH alias resolves to gitlab.com, or to altssh.gitlab.com, where GitLab serves SSH on port 443

## [1.5.0] - 2026-11-19

### Added

- added the `gh` and `az` CLI as a credential fallback for `autoupdate .`: with no `--token` and no token in the forge's environment variables, it asks `gh auth token` or `az account get-access-token` (in the Azure DevOps organization's Entra tenant), logs which source it used, and lists every source it tried when none has a token; a CLI-issued token only reaches the provider API, so an HTTPS `origin` still needs `--token` or the environment variable and is refused before the upgrade runs

### Changed

- changed `autoupdate .` to stop for a missing credential instead of sending a `GITLAB_TOKEN` or `GL_TOKEN` to gitlab.com while `GITLAB_HOST` or `GL_HOST` names another GitLab server
- changed the Go module `github.com/rios0rios0/gitforge/v4` from `v4.6.0` to `v4.7.0`

### Fixed

- fixed `autoupdate .` letting an HTTPS `origin` through its credential check when a global `insteadOf` rule shows it to git as SSH: the push reads `origin` without the global rules and dials HTTPS, so a run whose token came from the `gh` or `az` CLI failed at the push after the upgrade instead of stopping before it

## [1.4.0] - 2026-11-19

### Added

- added the `--shard <index>/<total>` flag to `autoupdate run`, which deals the repositories of each organization round-robin across parallel CI jobs so that a large run can be spread over several machines

### Changed

- changed the Go module `golang.org/x/tools` from `v0.52.0` to `v0.53.0`
- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.5.3` to `v0.5.4`, `github.com/rios0rios0/gitforge/v4` from `v4.5.0` to `v4.6.0`, `github.com/rios0rios0/langforge` from `v1.1.12` to `v1.1.13`, `gitlab.com/gitlab-org/api/client-go/v3` from `v3.52.0` to `v3.53.0` and `golang.org/x/net` from `v0.62.0` to `v0.63.0`

## [1.3.3] - 2026-11-18

### Changed

- changed the Go module `github.com/rios0rios0/gitforge/v4` from `v4.4.0` to `v4.5.0`
- changed the Go module `gitlab.com/gitlab-org/api/client-go/v3` from `v3.51.0` to `v3.52.0`
- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.5.2` to `v0.5.3`, `github.com/rios0rios0/gitforge/v4` from `v4.3.2` to `v4.4.0`, `github.com/rios0rios0/langforge` from `v1.1.11` to `v1.1.12`, `github.com/rios0rios0/testkit` from `v0.3.8` to `v0.3.9` and `github.com/sergi/go-diff` from `v1.4.0` to `v1.4.5`

### Fixed

- fixed SSH pushes ignoring the operator's SSH client configuration: autoupdate now installs `gitforge`'s SSH transport, so a host alias's `HostName`, `Port`, `IdentityFile` and `IdentitiesOnly` apply, hosts are verified against `known_hosts` (the Windows profiles' too under WSL) with only the host key types it records, and a host recorded with its Ed25519 key no longer fails with `knownhosts: key mismatch`

## [1.3.2] - 2026-11-16

### Changed

- changed the Go module `github.com/spf13/pflag` from `v1.0.10` to `v1.1.0`
- changed the Go module `golang.org/x/crypto` from `v0.58.0` to `v0.59.0`
- changed the Go module `golang.org/x/text` from `v0.43.0` to `v0.44.0`
- changed the Go modules `github.com/rios0rios0/gitforge/v4` from `v4.3.1` to `v4.3.2`, `github.com/rios0rios0/langforge` from `v1.1.10` to `v1.1.11` and `github.com/rios0rios0/testkit` from `v0.3.7` to `v0.3.8`
- changed the Go modules `github.com/zclconf/go-cty` from `v1.19.0` to `v1.20.0` and `gitlab.com/gitlab-org/api/client-go/v3` from `v3.43.0` to `v3.51.0`
- changed the Go modules `golang.org/x/mod` from `v0.42.0` to `v0.43.0`, `golang.org/x/oauth2` from `v0.37.0` to `v0.38.0`, `golang.org/x/sync` from `v0.24.0` to `v0.25.0`, `golang.org/x/sys` from `v0.49.0` to `v0.50.0` and `golang.org/x/term` from `v0.47.0` to `v0.48.0`
- changed the Go version from `1.27.3` to `1.27.4`

### Fixed

- fixed `autoupdate run` taking a small machine past its memory when it processed several Go repositories at once: applying the Go updater is a build, since the compile guard and every prepared major migration type-check the module, and the go command already compiles one package per CPU, so builds side by side gained little and needed the memory of all of them, while modules sharing a large dependency graph each compiled all of it instead of finding it in the shared build cache; a run now starts only as many Go builds at once as the machine has room for, one per 4 GiB of the memory the process may use (on Linux the limit of its control group, which is how CI agents and containers size a job), at most one per CPU and never fewer than one
- fixed a repository waiting for its turn at a Gradle or Maven build holding the shared Go cache of the run, which kept a disk running low from being emptied for as long as the queue ahead of it: a run now takes the build slot before the cache, for the Go builds it limits as well
- fixed prepared Go major migration branches staying behind their base for good, so a pull request opened from one weeks later dragged along everything merged since: a branch that fell behind and holds only the migration commit is now deleted and prepared again on top of the base, one already up to date is left alone without being rebuilt, and one somebody added commits to, or opened a pull request from, is never touched; the migration is also built from a freshly fetched base, so its files no longer revert what was merged after the checkout was taken
- fixed the Azure DevOps link that opens the pull request for a prepared Go major migration selecting neither branch: it named both as full `refs/heads/` refs, which the `pullrequestcreate` page reads as branches of that name, so the source and the target had to be picked by hand; every provider's link now names them by their short names

## [1.3.1] - 2026-11-02

### Changed

- changed the Go module `go.yaml.in/yaml/v3` from `v3.0.5` to `v3.0.6`
- changed the Go module `golang.org/x/net` from `v0.61.0` to `v0.62.0`
- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.5.1` to `v0.5.2`, `github.com/rios0rios0/langforge` from `v1.1.9` to `v1.1.10` and `github.com/rios0rios0/testkit` from `v0.3.6` to `v0.3.7`
- moved the agent instructions from `CLAUDE.md` to `AGENTS.md`, keeping a `CLAUDE.md` that imports it, and corrected the updater recipe, the gitforge type aliases, the provider registration and the dry-run validation step in `AGENTS.md`, `CONTRIBUTING.md`, `.github/copilot-instructions.md` and the code-review skill

### Fixed

- fixed a Go major migration in a repository that vendors being refused when another dependency still vendored an older major of the same module: migrating `github.com/cenkalti/backoff/v4` to `v5` while something else still vendors `github.com/cenkalti/backoff` read every deleted `v4` file as belonging to `v1`; each deleted vendored file is now attributed to the longest module path that owns it, before or after re-vendoring, and a refusal names that module
- fixed the Go major migration giving up without a branch when the new major moved or dropped a package the code imports (go-git `v6` moved `plumbing/protocol/packp/capability`): `go mod tidy` and `go mod vendor` now run again with `-e` when those packages are the only errors they report, and the branch is kept as not building yet, naming them
- fixed the Go major migration never preparing a branch for a repository that vendors its dependencies: re-vendoring deletes the old module's vendored files, which the provider API cannot push, so every run ended on the same refusal; the vendored files of modules the new `vendor/modules.txt` no longer lists now stay on the branch, where nothing in the build reads them, and the note says `go mod vendor` removes them, while a file deleted from a module that is still vendored is still refused
- fixed the Go major migration notes quoting a go command progress line (`go: downloading …`, `go: finding module for package …`) or a `# <package>` build header instead of the error that stopped the migration, and raised their limit from 160 to 300 characters so the package paths in that error fit
- fixed the Go major probe never reporting a newer major for a module that vendors its dependencies: under the default `-mod=vendor` the go command refused to list versions, and the refusal was read as nothing newer being published
- fixed the Go major probe offering migrations to a path the new major no longer answers to: charmbracelet tags its v2 releases under `github.com/charmbracelet/bubbletea/v2` while their `go.mod` declares `charm.land/bubbletea/v2`, so each of those migrations failed in `go get`; the probe now reads the module path every release declares and moves to it when the same repository publishes it, and no longer offers a version the go command refuses at its path, such as `github.com/docker/docker/v28`, which has no `go.mod` and was offered to every repository on `github.com/docker/docker` `v27`
- fixed the Go major probe proposing majors published only as pre-releases (go-git `v6.0.0-beta.1` was offered as a migration) and stopping eight majors short of the newest release (go-github `v74` was offered while `v93` was current): it now reports the newest finished release and walks up to 100 majors
- fixed the Go major-migration notice on Azure DevOps reporting every branch an earlier run had already prepared as a failed push (`TF401028`, HTTP 409) instead of linking it: Azure DevOps refuses the push that would recreate an existing branch rather than saying the branch exists, so the refusal went unrecognised and the "Create pull request" column was dropped from the table

### Removed

- removed the unused `BatchGitContext.StashChanges`, `PopStash` and `DropStash` and their tests: nothing has called them since batch mode began creating its aggregate branch on a fresh clone before any updater runs, and the reason they existed, carrying uncommitted changes across gitforge's forced branch switch, went away when gitforge `4.3` stopped forcing it

### Security

- redacted the provider token from the Go major-migration notes on every path before they are written into the migration branch's commit message, where it had only been done for repositories that vendor, so a toolchain error echoing the credential URL can never reach a pushed commit

## [1.3.0] - 2026-10-21

### Added

- added one-click Go major migration branches with provider pull request links

### Changed

- changed the Go modules `github.com/Microsoft/go-winio` from `v0.6.3` to `v0.6.4`, `github.com/rios0rios0/cliforge` from `v0.5.0` to `v0.5.1`, `github.com/rios0rios0/gitforge/v4` from `v4.2.10` to `v4.3.1`, `github.com/rios0rios0/langforge` from `v1.1.8` to `v1.1.9` and `github.com/rios0rios0/testkit` from `v0.3.5` to `v0.3.6`
- changed the Go version from `1.27.2` to `1.27.3`
- documented the one-click Go major migration preparation in `CLAUDE.md`

### Fixed

- fixed `autoupdate run` filling the memory of the machine it runs on when two repositories built with Gradle or Maven were processed at the same time: only one such build now runs at a time across the run, while repositories of every other ecosystem keep being processed
- fixed `autoupdate run` taking several times longer since every repository got its own working directory: each Go repository downloaded its whole module graph and toolchain again and compiled every dependency from scratch for the compile guard, which pushed a run over an organization of Go services past a two-hour CI timeout; the Go module and build caches are now shared by all the repositories of a run, emptied once a repository is done whenever the disk has less than 10 GiB free (or a tenth of a smaller disk) and never while a Go command uses them, and removed when the run ends
- fixed the CI test stage failing since the gitforge `4.3.1` update by expecting the batch branch creation to keep uncommitted changes, now that gitforge switches to the new branch without the forced checkout that used to discard them
- fixed the Java updater never moving the `.java-version` pin: endoflife.date removed the `java` feed it read, which now answers 404, so the newest LTS JDK is now read from its `eclipse-temurin` feed, from the highest active LTS line rather than the first one listed, and trimmed to the JDK version (`25.0.4.1+1` becomes `25.0.4`) because that value is written into `.java-version`
- fixed the pipeline updater never updating a GitHub Action used by a workflow kept outside GitHub: it asked the repository's own host for the action's tags, which Azure DevOps answered with a 401 for `actions/checkout`, so the tags are now read from GitHub's git endpoint, which needs no token and is not subject to the REST API's rate limit for anonymous callers

## [1.2.2] - 2026-10-14

### Changed

- changed the Go modules `github.com/Microsoft/go-winio` from `v0.6.2` to `v0.6.3` and `golang.org/x/net` from `v0.59.0` to `v0.61.0`
- changed the Go modules `github.com/rios0rios0/cliforge` from `v0.4.7` to `v0.5.0`, `github.com/rios0rios0/langforge` from `v1.1.7` to `v1.1.8` and `github.com/rios0rios0/testkit` from `v0.3.4` to `v0.3.5`
- changed the Go modules `golang.org/x/crypto` from `v0.57.0` to `v0.58.0`, `golang.org/x/mod` from `v0.41.0` to `v0.42.0`, `golang.org/x/sync` from `v0.23.0` to `v0.24.0`, `golang.org/x/sys` from `v0.48.0` to `v0.49.0` and `golang.org/x/term` from `v0.46.0` to `v0.47.0`
- changed the Go modules `golang.org/x/text` from `v0.42.0` to `v0.43.0` and `golang.org/x/tools` from `v0.51.0` to `v0.52.0`
- changed the Go version from `1.27.1` to `1.27.2`
- standardized dependency PR titles on updated while preserving ecosystem details

### Fixed

- fixed `autoupdate run` filling the disk of the machine it runs on as it moved through an organization: each repository now gets one working directory holding its clone and everything its package managers write outside it (the Go module and build caches with any downloaded Go toolchain, the npm, pnpm, Yarn, corepack, pip, PDM, Gradle, Maven, pub, NuGet and Bundler caches, and every temporary file), and the directory is deleted as soon as the repository is done, whether a pull request was opened, nothing needed upgrading or an updater failed; the deletion also removes Go's read-only module cache, which `os.RemoveAll` left behind without reporting it, and the sweep of directories left by a killed run now covers every updater
- fixed `autoupdate run` running the machine out of memory across many Gradle and .NET repositories: Gradle now runs with `--no-daemon`, so neither its daemon nor the Kotlin compile daemon it starts (about a gigabyte between them) stays resident for hours after the repository is done, and MSBuild no longer keeps its worker nodes alive

## [1.2.1] - 2026-10-07

### Changed

- changed `install.sh` to stop using `local`, which POSIX `sh` does not define, so the script runs under any POSIX shell and passes ShellCheck
- changed every changelog statement about upgraded dependencies to name them: a run now lists each dependency it moved with the version on both sides (for example `golang.org/x/mod` from `v0.40.0` to `v0.41.0`), at most five to a line, instead of `changed the Go module dependencies to their latest versions`, which named nothing and which the exact-match de-duplication then dropped on every later run of a release cycle. A dependency the pending `[Unreleased]` section or a pending chlog fragment already names is updated where it is, keeping the version the last release shipped and taking the new one, rather than being named a second time. The Go, Terraform, Dockerfile and pipeline updaters name what they moved; a manifest that cannot be read falls back to the generic sentence, and a run that moved nothing declared writes a summary only when nothing else is pending
- changed the gitforge dependency from `github.com/rios0rios0/gitforge` `v1.0.1-0.20260827000225-8c05a4730240` to `github.com/rios0rios0/gitforge/v4` `v4.2.10`: the unsuffixed module path never resolved past `v1.0.0`, so gitforge could only be pinned to a pseudo-version and dependency updates never reached it
- changed the JavaScript updater to name the packages it moves in the changelog, at the version on both sides: the packages `package.json` declares, at the versions `package-lock.json` (v1 to v3, workspaces included), `pnpm-lock.yaml` (v5 to v9) or `yarn.lock` (Classic or Berry) resolves, alongside the `.nvmrc` and `.node-version` pin; the standalone run now writes the changelog after the upgrade, and the changelog staging that only that run still used was removed
- changed the Python, Dart, Ruby, Java and C# updaters to name the dependencies they move in the changelog, at the version on both sides, instead of one generic sentence per release cycle: the `requirements.txt` pins or the versions `pdm.lock` resolves for the packages `pyproject.toml` declares, the direct dependencies `pubspec.lock` resolves, the gems the Gemfile names, the artifacts `pom.xml` declares and the Gradle wrapper version, and the `PackageReference`/`PackageVersion` versions of every C# project, alongside each language's version pin; the Python and Dart standalone runs now write the changelog after the upgrade instead of staging it before

### Fixed

- fixed `install.sh` ending in a 404 on 32-bit x86 and ARM machines, for a release asset that is never built: it now stops with a message that releases are published for amd64 and arm64 only
- fixed `install.sh` failing with a 404 for every pinned version: it prefixed the version given with `--version` or `AUTOUPDATE_VERSION` with a `v` that the release tags do not carry, so it now accepts `1.0.0` and `v1.0.0` alike, and pointed the README example at a release that has assets
- fixed `install.sh` installing the Windows binary without its `.exe` extension, which left it unrunnable from PowerShell and cmd: it now installs `autoupdate.exe` and checks for `unzip` before downloading
- fixed changelog entries being inserted between a wrapped bullet and its continuation line, which glued the tail of the bullet above onto the new entry (`changed the Go module dependencies to their latest versions never closed without a replacement being opened for it`): every `CHANGELOG.md` edit now goes through one reader and writer of the `[Unreleased]` section that treats continuation lines as part of their bullet, instead of gitforge's `InsertChangelogEntry`, which stopped at the first line that was not a bullet

## [1.2.0] - 2026-09-30

### Added

- added a report of newer major versions the Go updater structurally cannot apply. Go publishes v2 and above under a different module path (`/v2`, `/v3`, ...), so `go get -u` never reaches one and a dependency could sit majors behind while every run called the repository up to date. Each direct requirement is now probed for the next major and any hit is listed in the pull request description, with the version in use beside it - existence decided on the version list rather than the exit status, because `go list -m -versions` answers successfully with an empty list for a major that was never published. It reports and never applies: crossing a major means rewriting imports and fixing whatever the new API renamed, which is a migration somebody decides to make rather than a diff a bot produces unattended

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed an intermittent `text file busy` failure in the shell-guard test suites. A test that writes an executable stub and immediately runs it races with any other goroutine that forks in between: the child inherits the still-open write descriptor across the fork, and the kernel refuses to exec a file held open for writing. `O_CLOEXEC` does not prevent it, since it closes the descriptor at exec rather than at fork. Each stub now proves it runs through a bounded retry that tolerates only that error, so a stub which genuinely cannot execute still fails the test
- fixed the new compile guard reading a stale vendor tree instead of the module graph. `go vet` is a build command, so in a module with a vendor directory and a `go` directive of 1.14 or above the toolchain defaults to `-mod=vendor` and runs the vendor-consistency check first - and `go get -u` has already rewritten `go.mod` while `go mod vendor` does not run until after the guard, so the tree is stale by construction. Every vendored module would have been judged broken on every run, its indirect upgrades held back and re-tidied away, under a log line blaming a direct dependency. The check now passes `-mod=readonly`, which asks about the module graph the vendor tree is about to be regenerated from, and keeps the predicate from rewriting the manifests the before-state probe has swapped out
- stopped the Go updater opening pull requests whose modules no longer compile for a reason nobody chose: `go get -u` raises indirect requirements past what anything in the graph asks for, and when the module they belong to must move in step with another, an untagged dependency's pseudo-version breaks the build while moving no major, no minor and nothing a version comparison can catch. Every Go module is now verified with `go vet ./...` after the upgrade - not `go build ./...`, which compiles nothing and exits zero for a module whose only Go files are tests - and a module the upgrade stopped compiling has the indirect requirements this run raised held back, keeping every direct upgrade. It never reverts an upgrade: when holding those back is not enough the cause is a direct dependency, which is a real breaking change, so it ships and the pull request fails CI rather than being silently dropped - reverting would leave an empty branch and, in a single-module repository, no pull request at all

## [1.1.5] - 2026-09-16

### Changed

- changed the Go module dependencies to their latest versions

## [1.1.4] - 2026-09-10

### Changed

- changed the Go module dependencies to their latest versions

## [1.1.3] - 2026-09-09

### Changed

- changed the Go module dependencies to their latest versions

## [1.1.2] - 2026-09-08

### Changed

- changed both `chlog new` examples in the AI-assistant instruction block of `CLAUDE.md` and `.github/copilot-instructions.md` to `--body '<past-tense description>'`: changelog bodies here are written in simple past tense, and the body is single-quoted because it carries backticks that a double-quoted shell argument would command-substitute, and added the line telling the reader to write an apostrophe inside the single-quoted body as `'\''`, since bodies here carry possessives, and switched the 4 other hand-written `chlog new` examples in `CONTRIBUTING.md`, `.github/pull_request_template.md`, `.github/pull_request_template/default.md`, and `.github/skills/code-review/SKILL.md` to the same single-quoted body argument
- changed the Go module dependencies to their latest versions

## [1.1.1] - 2026-09-07

### Changed

- extracted the clone, commit, pull request and release-feed steps every language updater repeated into shared helpers under `internal/support` and `cmdrunner`
- routed every git invocation through a single audited lookup so the program resolves git on PATH in one place

### Fixed

- declared test files as test sources for SonarCloud Automatic Analysis so duplicated test setup no longer fails the quality gate
- escaped the backticks around the version in the commit subject of the C#, Java, JavaScript, Python and Ruby upgrade scripts, which bash read as command substitution and silently dropped

## [1.1.0] - 2026-09-04

### Added

- taught the Ruby updater to raise Gemfile constraints past a major so `allow_major_updates` can actually resolve one. Bundler has no flag meaning `raise the bounds in the Gemfile` -- `bundle update` resolves inside whatever is declared and `--major` only lifts bundler's own ceiling -- so `gem "rails", "~> 6.0"` stayed on 6.x for ever however the key was set, while every other ecosystem had a native answer: `pub upgrade --major-versions`, `pdm --unconstrained`, `pnpm update --latest`, `npm-check-updates`. The rewrite works in two moves around `bundle update`: every pessimistic (`~>`) constraint on a `gem` line is widened to `>=` before the resolution so bundler may cross the major, and re-tightened afterwards to `~>` the version that resolved, at the precision the repository wrote -- `~> 6.0` becomes `~> 7.1`, and a constraint whose gem stayed inside its bound is put back untouched; `bundle lock` then reconciles the lockfile, whose `DEPENDENCIES` block records the widened requirements the resolution ran against and which a frozen install would otherwise refuse. The manifest therefore keeps stating a bound, which is the same contract `pub upgrade --major-versions` and `npm-check-updates` honour, and turning the key off again holds the repository where it is. When the widened resolution fails the manifest is restored and `bundle update` retried within the declared bounds, so a conflict degrades to the smaller upgrade rather than to a dropped ceiling beside a stale lockfile. Exact pins and explicit `<` bounds are left alone, being the repository saying no in as many words; the `ruby` directive, commented-out declarations and bundler plugins are never touched, because the rewrite is anchored on the `gem` call rather than on the operator; and only the `Gemfile` is rewritten, never a `.gemspec`, whose constraints describe what consumers of the library must tolerate rather than what this application may resolve to. The generated pull request description names the raised constraints and asks the reviewer to check them.

### Changed

- changed the Go module dependencies to their latest versions
- completed `allow_major_updates` across every updater. `dockerfile` refused every major unconditionally, which made it the only one whose answer no configuration could change -- a Dockerfile on `node:20` stayed on 20 for ever, including past its end of life. With majors allowed its two version-distance rules now fall away together, because crossing a major implies crossing a minor and keeping the patch-pin rule would leave a three-part pin unable to move at all; suffix and precision still have to match, since those encode what the Dockerfile chose rather than how far behind it is. `javascript`, `python` and the gem half of `ruby` could not cross a major at all: `npm update`, `pnpm update`, `yarn upgrade`, `pdm update` and `bundle update` all resolve inside the ranges the manifest already declares, so the policy of taking the newest release was never delivered for them. Each needed a different mechanism -- `pnpm update --latest`, `pdm update --unconstrained`, `npm-check-updates` fetched through `npx` with a fallback to the plain update when it cannot be reached, and for yarn a run-time choice between Berry's `up` and Classic's `upgrade --latest` because nothing on the Go side knows which is installed. Ruby is the asymmetric one: bundler has no flag meaning `raise the Gemfile bounds`, and rewriting a `~>` is a different act from resolving within it, so only the refusing direction is expressed -- `bundle update --minor` caps the bump that plain `bundle update` would otherwise take on an unconstrained gem, which is the direction that was actually missing.
- made the major-version guard configurable and turned it off by default. `allow_major_updates` is settable in any layer, including the target repository's own `.autoupdate.yaml`, and an unset value now means majors are taken. The guard shipped unconditional, which had it backwards: a dependency held back is a dependency whose CVEs are never remediated, and the fix for a serious one is often only in the next major -- Spring Framework 6.2.x carried six unpatched advisories, four of them 9.8, whose only remedy was 7.0.x, and no 6.2 release ever shipped one. Refusing the major there does not avoid risk, it accumulates it silently. What catches a breaking change instead is the pipeline the pull request already runs: an incompatible major arrives as a red check on a branch rather than as a broken main, which is a more accurate signal than a version-number heuristic that cannot tell a rename from a rewrite. `java` passes the value through as `-DallowMajorUpdates` on both versions-maven-plugin goals; `golang` emits the guard only when it is false, so the generated script carries no bash function it will not call. Unlike `cleanup_stale_branches` the key is accepted in both directions from a repository's own file: it starts nothing and destroys nothing, and a repository declining majors is declining upgrades for itself. The pre-release filter is unchanged and unaffected -- a beta is never a candidate, whatever this is set to, because taking one is how CVEs get reintroduced rather than remediated.

### Fixed

- fixed `TestWriteGoUpgradeCommands` failing on platforms without `/bin/bash`, such as Termux. The generated script execs the stub `go` binary by path, so the kernel resolved the stub's hard-coded `#!/bin/bash` shebang and failed with `bad interpreter`; the stub now names the bash the test already looked up with `exec.LookPath`, the same way the `internal/support` guard tests build theirs
- stopped selecting pre-releases and cross-major upgrades. Two ecosystems were taking a version the feed called newest without checking it was a finished release, or one the repository could survive. Maven has no notion of a pre-release -- `3.0.0-beta3`, `7.1.0-M1`, `5.5-beta2` and `5.7-alpha1` are ordinary releases to it, `allowSnapshots=false` excludes none of them, and `maven-metadata.xml` reports the newest of them as `<release>` -- so a single run moved four security pins onto pre-releases at once, and the log4j2 one dropped `log4j-api` back to a transitive 2.24.1 and reintroduced the three CVEs the pin existed to remediate. Both Maven goals now pass `-Dmaven.version.ignore` and `-DallowMajorUpdates=false`. Go crossed a major instead: `go get -u` will not reach for a `/v2` path, but v0 and v1 share the unsuffixed one, so an indirect `gobwas/glob` went v0.2.3 to v1.0.0, the major removed the `Glob` interface every published `gocolly/colly` still declares, and the module stopped compiling -- inside a pull request whose title claimed a routine update. The generated script now snapshots the requirements before the upgrade and holds anything whose major moved, keeping every other upgrade in the run rather than abandoning it. The pre-release vocabulary is defined once, in `internal/support/prerelease.go`, so the Go side and the Maven regexes cannot disagree.
- wired `allow_major_updates` into the ecosystems that were accepting it and ignoring it. It reached `java` and `golang` when it was introduced; `dart`, `terraform`, `pipeline`, `csharp` and `ruby` took the key through the configuration layers and then dropped it. Dart was the worst of those because it did not merely ignore the setting, it did the opposite: `pub upgrade --major-versions` is precisely a request to raise constraints across majors, and it was passed unconditionally, so a repository committing `allow_major_updates: false` had its constraints raised anyway with nothing in the log saying so. The four version-comparing updaters now go through `support.AcceptsUpgrade`, which is `IsNewerVersion` plus the major question asked together, so an ecosystem cannot answer one and forget the other -- `terraform`, `pipeline`, `csharp` and `ruby` previously took every major unconditionally. `javascript`, `python` and the gem half of `ruby` are untouched: they delegate to a package manager that already resolves inside the declared ranges, so there is nothing for the key to gate, and making them cross majors would be a new capability rather than a wiring job. `dockerfile` is also untouched, for the opposite reason -- it refuses every major unconditionally, so honouring the key there means relaxing a rule that predates it, which is a behaviour decision rather than a gap. The README, the shipped config and CLAUDE.md now name exactly which updaters honour it and why the rest do not.

## [1.0.2] - 2026-09-02

### Changed

- changed the Go version to `1.27.1` and updated all module dependencies

## [1.0.1] - 2026-09-01

### Changed

- changed the Go module dependencies to their latest versions

## [1.0.0] - 2026-08-29

### Added

- layered the configuration. AutoUpdate now folds four sources, each overriding only the keys its own document declares: the built-in defaults it ships with (embedded in the binary, so it knows every updater it supports with no configuration and no network), the same file fetched from `main` on a best effort, the operator's own file, and the `.autoupdate.yaml` inside the repository being updated. Only the operator's file may name a credential, a `providers` list or the aggregate branch prefix; the other three decode through a schema that has no field for them, so those keys have nowhere to land rather than being caught by a check that has to run at the right moment.
- made a target repository's `.autoupdate.yaml` a settings file as well as an opt-out marker. `skip` and `reason` mean exactly what they meant; alongside them it may now set `updaters`, `exclude_repos`, `exclude_forks`, `exclude_archived` and `cleanup_stale_branches`, so a project can say how it wants to be updated rather than only refusing. The exclusion keys finally do something from inside a repository: `entities.ExcludesSelf` gives them a second pass after the file has been read, which is the only point at which a project can exclude itself — the organization-wide filter runs before that file exists to be fetched.
- validated `aggregate_branch_prefix` before anything uses it. The prefix decides which branches stale-branch cleanup deletes, and an operator's typo is as capable of a mass deletion as a hostile repository would be, so it must name a branch git accepts, must contain a `/`, and must not stop at one — `chore/` matches AutoBump's `chore/bump-*` branches, which is how one tool ends up deleting another's branches and closing its pull requests. A bad prefix fails at startup, before a single branch has been listed.

### Changed

- **BREAKING CHANGE:** split `configs/autoupdate.yaml` into the defaults AutoUpdate ships and `configs/autoupdate.example.yaml`. The shipped file is merged into every run now, so it can no longer carry the placeholder `providers` block it used to: an operator with no configuration of their own and a `GITHUB_TOKEN` in their environment would have passed validation and had `autoupdate run` walk an organization called `my-org`. Copy the example file instead.
- **BREAKING CHANGE:** started reporting unknown keys in the operator's configuration instead of ignoring them. The file used to be decoded leniently, so a typo was silent. Worth knowing if you copied a configuration across from AutoBump: it tags `gitlab_ci_job_token` as a real key while AutoUpdate reads that value from the environment and does not accept it in the file at all.
- **BREAKING CHANGE:** stopped requiring a configured provider for `autoupdate .`, which takes its provider from the repository's own `origin` remote and never needed one. Validation now depends on the mode: `autoupdate run` still needs at least one provider to have anything to discover. In practice local mode gains rather than loses — it used to fall back to nil settings whenever validation failed, so `updaters` and `exclude_repos` were silently inert there.
- **BREAKING CHANGE:** stopped resolving the operator's configuration from the working directory. AutoUpdate runs against a local repository as `autoupdate .`, with that repository as the working directory, and a target repository may carry its own `.autoupdate.yaml` — the same file name, a narrower schema. Reading it as the operator's configuration substituted a project's settings for an operator's, and the run then carried on with downloaded defaults rather than reporting that it had read the wrong file. Finding no configuration is no longer an error either: the built-in defaults are the base of every run.
- changed the Go module dependencies to their latest versions
- dropped the `unit` build tag from every test. It hid the whole suite from plain `go test ./...`, from IDE runs and from the linter while buying nothing, since an untagged file compiles under a `-tags` build too.

### Fixed

- fixed the report files this project's pipeline writes being left untracked-but-unignored, where a `git add -A` could sweep them into a commit. `make test` alone drops `cobertura.xml`, `coverage.txt`, `coverage.xml` and `junit.xml` into the repository root, and `make sast` adds `.codeql-db/`; ten of the twelve paths the shared block names were ignored by nothing (`reports/` and `build/reports/` were already covered by this project's own unanchored entries). They are now covered by the shared block `make gitignore` generates from [rios0rios0/pipelines](https://github.com/rios0rios0/pipelines), so the list is maintained where those filenames are decided rather than copied here by hand. The project's own entries are untouched and sit below the block, where gitignore's last-match-wins rule lets them override anything it says
- honoured `updaters.<name>.enabled` in `autoupdate .`. Local mode dispatched on the detected language alone and never consulted the configuration, so an updater disabled for `autoupdate run` still ran there.
- stopped a target repository re-enabling stale-branch cleanup. `--skip-cleanup` is applied to the resolved settings before the repository's own layer is folded, so a `.autoupdate.yaml` carrying `cleanup_stale_branches: true` was overriding the flag and deleting the branches the operator had reached for it to keep. That key is now honoured from a repository only when it is `false`: off can only ever remove an action. Also guarded `ApplyRepoOverlay` against the nil settings `autoupdate .` deliberately keeps working with, which any non-empty repository file would otherwise have dereferenced, and stopped validating the provider list outside batch mode — local mode takes its provider from the repository's own `origin` remote and never reads it, so refusing a run over an entry it will not touch cost that run its updaters and exclusions too.

### Removed

- **BREAKING CHANGE:** removed the `local` subcommand. `autoupdate .` and `autoupdate /path` are the single-repository form, and `autoupdate` with no arguments still prints help. `autoupdate local` is kept hidden and deprecated rather than deleted outright: without it the bare word would fall through to the root command's positional argument and be read as a path, so the error would say `./local` does not exist rather than that the command is gone.

## [0.23.1] - 2026-08-28

### Changed

- changed the Claude workflows to call the reusable workflows in `rios0rios0/pipelines` instead of `rios0rios0/.github`, which is where every other reusable workflow and composite action already lives, and renamed them to `claude-review.yaml` and `claude-mention.yaml`, matching the `reusable-claude-review.yaml` / `reusable-claude-mention.yaml` definitions they call
- changed the Go module dependencies to their latest versions

### Fixed

- fixed the global settings being loaded from the repository being updated. The config search checked the working directory before the home one, and `autoupdate .` runs with the target repository as the working directory. A target repository may carry its own `.autoupdate.yaml` -- the same file name, but a different schema: a `skip`/`reason` opt-out (`RepoConfig`) rather than the global settings. That file was therefore loaded as the whole configuration, yielding no `projects`, no `updaters` and no tokens; the run then took the missing-`updaters` path, downloaded the defaults and carried on as though it had been configured, instead of reporting that it had read the wrong file. The operator's home directory is now searched first and on its own, through gitforge's `FindGlobalConfigFile`; the previous wider search is kept as a fallback, so an operator who keeps no config in their home directory -- and therefore has no operator-level settings to lose -- sees no change. The lookup moved into its own `resolveConfigPath`, so the decision can be tested without reading a file or reaching the network
- restored the `.changes/unreleased/` directory with a `.gitkeep`, so the release tooling keeps recognising this project as [chlog](https://github.com/luizjhonata/chlog)-based after a release consumes the last fragment. Git tracks files rather than directories, so the bump commit that removed the final fragment removed the directory too, and the next run read the empty `[Unreleased]` section as "nothing to release"
- restored the `id-token: write` permission on both Claude workflow callers. Without it the caller grants less than the reusable workflow declares, which GitHub rejects before the job starts -- runs ended in `startup_failure`. The action needs the scope because `setupGitHubToken()` exchanges a GitHub OIDC token for the GitHub App token it posts with, unless a `github_token` is passed explicitly.

### Removed

- removed the unused `id-token: write` permission from the Claude workflow callers, and changed `claude-review.yaml`'s display name to `Claude Review` so it matches its file name and its `Claude Mention` sibling. `anthropics/claude-code-action` needs `id-token: write` only for workload identity federation or the Bedrock / Vertex / Foundry OIDC paths; these authenticate with `claude_code_oauth_token`, so the scope allowed minting OIDC tokens for any audience without ever being used.

## [0.23.0] - 2026-08-26

### Added

- added a tailored `code-review` skill under `.github/skills/` so GitHub Copilot reviews changes against the [rios0rios0/guide](https://github.com/rios0rios0/guide/wiki) standards and this repository's own load-bearing invariants

### Changed

- changed the changelog to [chlog](https://github.com/luizjhonata/chlog) fragments: a change now writes its own YAML file under `.changes/unreleased/` through `chlog new --kind <Kind> --body "..."`, and `CHANGELOG.md` is GENERATED from them at release time by `chlog batch auto && chlog merge`. That is the one thing a single shared file cannot do — two branches each adding an entry no longer touch the same lines, so a rebase that used to conflict on `CHANGELOG.md` now conflicts on nothing. The `[Unreleased]` section was empty, so nothing had to be carried across. AutoBump already reads the fragments directly, so the release flow is unchanged.
- changed the Go module dependencies to their latest versions

### Fixed

- fixed the `main` pipeline, which every repository's `sast:gitleaks` job had been failing since the code-review skill landed: the skill's own security bullet listed credential prefixes verbatim to warn against writing them, and the scanner's second pass matches those prefixes on their own, so the warning tripped the rule it was describing. The bullet now names the vendors instead, and the commit that carried the original wording is allowlisted by fingerprint in `.gitleaksignore`, because the scan walks the whole history reachable from `HEAD` and no edit at the tip can clear a past commit. No credential was ever committed.
- fixed the chlog fragments autoupdate writes, which were not shaped like the ones `chlog new` writes: the encoder chose a style per field, so `kind` and `body` came out as plain scalars whenever they happened not to need quoting, and `time` came out as a bare YAML timestamp — a `!!timestamp` where chlog had written a `!!str`. A repository filing entries through both tools therefore collected fragments in two shapes, with two different YAML types under the same key, and anything reading them more strictly than a Go struct decoder failed on autoupdate's alone. Every scalar is now single-quoted and the timestamp is pre-formatted as RFC3339 with nanoseconds in UTC, so the file is byte for byte what `chlog new` produces
- fixed the default chlog kind table, which inferred a major release from the `Changed` and `Removed` kinds. Those were chlog `0.3.1`'s defaults; chlog `0.4.0` maps every non-patch kind to `minor` and no longer defines a constant for `major` at all, because under Semantic Versioning a major release means a backward-incompatible change — a property of the change, signalled per fragment by `chlog new --breaking`, and not of the category it is filed under. The values are inert (autoupdate files under one kind and never reads `auto`), but the table documented itself as mirroring chlog's own defaults, so it was a stale claim a reader would have trusted
- fixed the pull request checklist, which told contributors to run `go test`: every test file in this repository carries the `unit` build tag, so a plain `go test ./...` runs zero tests — the checklist now points at `make lint`, `make test` and `make sast`, matching `CONTRIBUTING.md`

## [0.22.0] - 2026-08-25

### Added

- added the `@sha256:` digest of a digest-pinned `Dockerfile` base image to what the Dockerfile updater rewrites. The digest is taken from the same registry listing that already answers whether the new tag exists, so re-pinning it costs no extra request. A tag the registry reports no digest for leaves the clause untouched rather than half-rewritten

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed changelog entries being restated on every run. AutoUpdate runs unattended and on a schedule, so the entry it wrote yesterday is already merged by the time it looks again -- and it was appended again, verbatim, until the next release moved the `[Unreleased]` section away. An entry the target repository already records as pending is no longer written a second time, whether it records it as a bullet under `[Unreleased]` or as a chlog fragment. An entry naming a different version is a second, real upgrade and is still recorded
- fixed the base image rewrites moving the tag of a digest-pinned `FROM` clause and leaving the digest behind. The digest is what Docker resolves, so the pull request read as an upgrade while the build kept pulling the previous image -- and nothing downstream caught it, because the version pin really had moved. The Dockerfile updater now rewrites both halves together, and the rewrites that have no registry to ask (the shared bash emitter used by the Go, Python, JavaScript, Java, C# and Ruby updaters) skip a digest-pinned clause and report that they did

## [0.21.3] - 2026-08-24

### Changed

- changed the five per-ecosystem `Dockerfile` base-image rewrites to share one emitter, `support.DockerfileTagUpdateScript`, so the walk and the version guard it depends on have a single spelling -- five hand-copied versions of that loop is how the guard came to be missing from some of them in the first place
- changed the Go module dependencies to their latest versions
- changed the Go version to `1.27.0` and updated all module dependencies
- changed the per-ecosystem version pin rewrites to share one emitter, `support.VersionPinUpdateScript`, covering `.java-version`, `.python-version` and `.ruby-version`
- refreshed `.github/copilot-instructions.md` to document the version-pin-only-moves-forward and repository-walking invariants, matching the guidance already in `CLAUDE.md`

### Fixed

- fixed `isDockerHubImage` splitting an image name with `strings.SplitN` where `strings.Cut` says the same thing, which `golangci-lint` 2.13 reports as a `modernize` finding
- fixed build metadata being read as a pre-release when two pins are compared. Semantic Versioning excludes everything after a `+` from precedence, so `1.0.0+build.1` and `1.0.0` name the same release; reading it as a pre-release instead rewrote one to the other as though a pre-release were being promoted, and refused the genuine upgrade from `1.0.0-rc.1` to `1.0.0+build.1`
- fixed GitHub Actions workflows never being upgraded on the clone-based path. `support.WalkFilesByExtension` and `support.WalkFilesByPredicate` refused to descend into any directory whose name began with a dot, which put `.github/workflows/` out of reach of the pipeline updater's local scan. Because the pipeline updater implements `LocalUpdater`, `autoupdate run` always takes that clone-based path, so a repository was matched by the detector, cloned, scanned to no effect and reported as up to date — only a root `azure-pipelines.yml` / `.azure-pipelines.yml` and `azure-devops/` were ever reachable on disk. Both action pins (`uses: owner/repo@v4`) and language versions (`go-version:`, `python-version:`) inside workflows were affected
- fixed pins that name no version at all -- `lts/*` in a `.nvmrc`, `system` in a `.ruby-version`, a JRuby or TruffleRuby release -- being replaced with a version number from an unrelated release channel
- fixed the base image tags in a `Dockerfile` being rewritten whenever the language pin moved, even when the image was already newer than the version being rolled out
- fixed the bash half of the version guard ordering pre-release identifiers as plain strings while the Go half followed Semantic Versioning precedence. `rc.10` sorts below `rc.9` as text but above it as a version, so for a pin like a .NET SDK preview the two halves disagreed: Go named the branch, the commit and the pull request after an upgrade the script then declined to write. Both halves now compare identifiers left to right, numerically where they are numeric, ranking a numeric identifier below an alphanumeric one and a longer set above its own prefix
- fixed the Go directive being written back to the target version after `go mod tidy` raised it, which turned a dependency's Go requirement into a downgrade on the next run
- fixed the version pin rewrites downgrading a repository that tracks a release ahead of the one the release feed reports. Every pin was compared with a plain "is it different?" check, so a `.nvmrc` reading `26.7.0` was rewritten to the `24.19.0` LTS the Node.js feed returns -- inside a pull request titled as an upgrade. A rewrite now requires the fetched release to be strictly newer, and the rule lives in one place (`support.IsNewerVersion` and the bash guard it emits for the generated upgrade scripts) rather than being restated per ecosystem. It covers `.nvmrc`, `.node-version`, `.python-version`, `.ruby-version`, `.java-version`, `global.json`, `.fvmrc`, the `go` directive, the base image tags in a `Dockerfile` and the language versions in a CI pipeline
- fixed the walkers conflating "hidden" with "not the repository's own source". The blanket dot-directory rule is replaced by an explicit deny list of trees a repository does not author — version-control metadata (`.git`, `.hg`, `.svn`), vendored code (`vendor`, `node_modules`) and tool caches (`.terraform`, `.terragrunt-cache`, `.venv`, `.gradle`, `.dart_tool`, `.next` and friends) — shared by both walkers through a single traversal so the rule cannot drift between them. A deny list was chosen over an allow list of hidden directories that matter because the bug being fixed *is* a missing entry in an implicit allow list: `.gitea/workflows/`, `.forgejo/workflows/` and `.woodpecker/` would each have been invisible in turn. As a consequence the Dockerfile updater now also sees committed hidden sources such as `.devcontainer/Dockerfile`, and no longer rewrites base images in `node_modules/` or `vendor/` copies that could never reach the pull request while still being counted in the changelog and PR body. Go module discovery is unchanged: `moduleDirsFromPaths` keeps dropping hidden and vendored segments so it stays in step with the `find` in the generated upgrade script

## [0.21.2] - 2026-08-17

### Changed

- changed the Go module dependencies to their latest versions

## [0.21.1] - 2026-08-16

### Changed

- changed the Go module dependencies to their latest versions

## [0.21.0] - 2026-08-15

### Added

- added `.fvmrc` SDK bumping, the Flutter counterpart of `.ruby-version` and `.nvmrc`. Wherever Go can see the worktree — local mode and the batch path — the file is rewritten by parsing and re-emitting the JSON, so keys the tool does not know about survive. The remote path clones inside the generated script and never exposes the worktree to Go, so there it is a `sed` that substitutes only the value of the `"flutter"` key rather than reconstructing the document; a `flavors` block is left intact either way. Only a project the manifest identifies as Flutter has its pin touched: `.fvmrc` names a Flutter SDK, so a plain Dart package carrying one would otherwise be pinned to a version from the Dart release channel. `environment: sdk:` in `pubspec.yaml` is deliberately left alone: raising a package's SDK floor is a compatibility decision for its consumers, and `pub upgrade --major-versions` already raises it when a dependency actually requires it
- added a `dart` updater covering Flutter as well, detected by `pubspec.yaml`. It runs `pub upgrade --major-versions` rather than a plain `pub upgrade`: the plain form only re-resolves `pubspec.lock` inside the constraints already declared, so it would never actually raise a dependency, while `--major-versions` rewrites the constraints in `pubspec.yaml` to what pub reports as resolvable. Pub applies that rewrite through `yaml_edit`, so the rationale comments a `pubspec.yaml` carries between its dependency entries survive it
- added SDK version fetchers reading Google's own release channels. **Neither Dart nor Flutter has an endoflife.date product** — `api/dart.json` and `api/flutter.json` are both 404 — so the versions come from the Dart archive's stable `VERSION` document and the Flutter releases index. The Flutter index lists every release ever published and is *not* ordered by recency, so the current stable is resolved through the hash `current_release` points at rather than by taking the first match
- added toolchain selection through langforge's `dart.IsFlutter`, the single place that distinguishes the two: a Flutter project is driven with `flutter pub` and a plain package with `dart pub`, because `dart pub get` cannot resolve the SDK-sourced packages (`flutter`, `flutter_test`, `flutter_localizations`) that every Flutter project depends on. When a repository pins its SDK with FVM, pub is routed through `fvm` — otherwise the upgrade would run against whatever toolchain happened to be on `PATH` rather than the one the project is built with

### Changed

- changed every updater's generated script to build its git credential setup from one shared helper, `support.GitAuthScript`. The same `insteadOf` rewrites had been copied into ten places and had already drifted: only some of them rewrote Azure DevOps SSH remotes, so a dependency declared over SSH failed to authenticate depending on which ecosystem the repository happened to be. They now all do
- changed the `langforge` dependency from a commit pseudo-version to the released `v1.0.0`. The `dart` updater above needed `pkg/infrastructure/languages/dart`, which no published version carried, so the pin had to name a commit until langforge cut a release; it now names a tag like every other dependency. `v1.0.0` removes the per-ecosystem `Provider` structs and the two Java runtime managers, neither of which this repository ever named — it uses the per-language `Detector` types, `DetectWith`, `dart.IsFlutter` and `dart.IsFlutterManifest`, all unchanged
- changed the Go version to `1.26.6` and updated all module dependencies
- changed the local-mode updaters to open the repository, stash, and branch through one `gitlocal.PrepareBranch` call, and to run their generated script through `cmdrunner.RunScript`. The script is now written outside the repository in every mode, so it can no longer appear as an untracked file in the worktree the caller inspects next

### Fixed

- fixed `CONTRIBUTING.md`, which told contributors to register updaters in a `cmd/run.go` that no longer exists
- fixed the `README.md` ecosystem table, which documented two updaters while nine shipped, and the accompanying "All 6 updaters" comment in the sample configuration

## [0.20.7] - 2026-08-13

### Changed

- changed the Go module dependencies to their latest versions

## [0.20.6] - 2026-08-12

### Changed

- changed the Go module dependencies to their latest versions

## [0.20.5] - 2026-08-11

### Changed

- changed the Go module dependencies to their latest versions

## [0.20.4] - 2026-08-07

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed the Python package-manager selection so a repository that installs from a `requirements.txt` and has never committed a `pdm.lock` keeps pip, even when its `pyproject.toml` declares `[tool.pdm]` — that table is also how a pip project states its package layout. Those repositories were upgraded through PDM, which resolved a lock file from scratch (the whole of the resulting pull request, since `pdm update` leaves the pyproject's own constraints alone) and never touched the `requirements.txt` the build installs from. A committed `pdm.lock` still selects PDM

## [0.20.3] - 2026-08-04

### Changed

- refreshed `.github/copilot-instructions.md` to document the shared chlog/changelog writer and the Python package-manager selection invariant, bringing it in line with `CLAUDE.md`

## [0.20.2] - 2026-07-31

### Changed

- changed the Python PDM detection to stop re-fetching a `pyproject.toml` the repository does not have. A provider's `HasFile` is itself a file fetch, so every `requirements.txt`-only repository — the common pip layout — spent a second request per run to rediscover the same absence, for nothing but the provider's rate limit

### Fixed

- fixed local mode reporting PDM in the pull request description and dry-run log for a repository it had upgraded with pip. The dependency manager was resolved once for the commands to run and a second time, under a weaker rule, for the report; both now read the same value, resolved once from the manifests the repository carried before the upgrade started
- fixed the Python updater being able to migrate a repository to a different package manager while bumping its dependencies. A repository whose only manifest is a `requirements.txt` is managed by pip, and PDM is now selected only when a `pyproject.toml` is actually present — that file is PDM's project definition, so running `pdm update` without one makes PDM write a fresh `pyproject.toml`, turning a pip project into a PDM project inside what was meant to be a dependency bump. A `pdm.lock` with no `pyproject.toml` beside it no longer counts as a PDM project. The pip upgrade additionally discards a `pyproject.toml` or `pdm.lock` that appeared while it ran, so no manifest the repository did not already own can reach the pull request

## [0.20.1] - 2026-07-30

### Changed

- changed the Go module dependencies to their latest versions

## [0.20.0] - 2026-07-29

### Added

- added support for [chlog](https://github.com/luizjhonata/chlog), the fragment-based changelog tool. A repository that commits a `.chlog.yaml` (or simply carries a `.changes/unreleased/` directory) now gets one fragment file per update instead of an edit to the `[Unreleased]` section of its `CHANGELOG.md`. chlog exists precisely to keep that file out of the merge path, so the previous behaviour put automated pull requests back into conflict with every hand-written entry. Detection is automatic, honours the `changesDir`, `unreleasedDir` and `kinds` declared by `.chlog.yaml`, and covers every ecosystem in both local and batch mode. A repository that does not use chlog is unaffected

### Changed

- changed the changelog handling of all nine ecosystems to run through one shared implementation instead of a near-identical copy per ecosystem, so the two formats cannot drift apart. The bash fragment the language updaters generate now takes its destination from the environment, which is what lets the same script write either a `CHANGELOG.md` or a chlog fragment

## [0.19.0] - 2026-07-28

### Added

- added automatic PDM detection to the Python updater: a repository carrying a `pdm.lock`, a `[tool.pdm]` table or the `pdm.backend` build backend is now upgraded with `pdm update --update-all --no-sync` instead of raw pip. PDM resolves against its own lock file, which pip cannot see, so a PDM project previously had its lock left untouched no matter how often the updater ran. `--no-sync` keeps the run to a resolution, because the refreshed `pdm.lock` is the only artefact worth committing

### Changed

- changed the Python pull request description and changelog entry to name the dependency manager the run actually used. The description previously advertised `pip install --upgrade -r requirements.txt` and asked reviewers to review `requirements.txt` even for projects that have no such file

### Fixed

- fixed the pipeline updater leaving a stale version behind in `displayName` labels. Upgrading a task from `3.11` to `3.14` rewrote `versionSpec` but left `displayName: 'Use Python 3.11'` untouched, so the file described a version it no longer used. The label is now upgraded alongside the version field rather than having its version stripped out, and it is upgraded whether it is written above or below that field — a label written below sat outside the scan match and was never reached at all. The rewrite stops at the end of the enclosing step, so a later step mentioning the same version keeps its own label — including a non-task step such as `- script:`, which owns a label of its own — and a label reading `3.110` is left alone when the upgrade is from `3.11`
- fixed the Python updater committing the `*.egg-info/` directory as though it were a dependency change. Installing a `pyproject.toml` project locally makes setuptools generate that directory; because it was untracked but not ignored, `git add -A` swept it into the commit, so a repository with no dependency movement at all still produced a pull request. The pattern is now added to `.gitignore`, and only when such a directory actually exists, so repositories that never build the project keep their `.gitignore` untouched

## [0.18.0] - 2026-07-27

### Added

- added an automatic cleanup of the dated branches left behind by earlier runs: before creating the branch for the current run, every remote branch carrying the aggregate prefix is deleted and the pull request attached to each one is closed (on Azure DevOps, abandoned). Because the aggregate branch is dated, an unattended daily run previously stacked up one abandoned branch per day for as long as nobody merged. A branch with no pull request at all is still deleted, because having nothing to close is a no-op rather than a failure; only a branch whose pull request could not be closed is left in place, so the pair stays retryable instead of stranding an open pull request whose source branch is gone. Each close call is bounded by a timeout, so an unresponsive provider degrades cleanup to best-effort rather than stalling the update run behind housekeeping
- added the `aggregate_branch_prefix` configuration key to customise the `chore/autoupdate-` branch prefix. The same value names the branch a run creates and selects the branches cleanup removes, so the two can never point at different branches
- added the `cleanup_stale_branches` configuration key and the `--skip-cleanup` flag to turn that cleanup off. Cleanup is opt-out, so it runs unless explicitly disabled; the flag overrides the configuration for a single run

### Changed

- changed cleanup to run only after the same-day pull request check has passed, so a pull request is
- changed the Go module dependencies to their latest versions never closed without a replacement being opened for it

### Fixed

- fixed the Gitleaks stage failing every build on `main`. The allowlisted fingerprints in `.gitleaksignore` embed the hash of the commit a finding came from, so when a rebase moved the two commits holding the historical git-remote URL false positives, all 14 entries stopped matching and the long-suppressed findings came back. Re-pointed every entry at the commits' current hashes

## [0.17.0] - 2026-07-22

### Added

- added nested Go module support to the Go updater: it now discovers every `go.mod` in a repository instead of only the one at the root, and applies the `go` directive bump, `go get -u -t ./...` and `go mod tidy` inside each module directory — `go get ./...` never crosses a module boundary, so a repository that keeps a Go module in a subdirectory (for example an integration-test harness living inside an infrastructure repository) had that module left permanently outdated; vendored, `testdata`, `node_modules` and hidden directories are skipped so their pinned manifests are not rewritten; whether a run counts as a Go version upgrade is now decided across every module rather than from the root alone, so a stale nested module no longer produces a PR whose title and changelog entry contradict each other

### Fixed

- fixed Go ecosystem detection skipping any repository whose only `go.mod` lives in a subdirectory: detection previously asked the provider for a root `go.mod` alone, so such repositories were never processed by the Go updater at all; the version context that drives the branch name and changelog wording now falls back to the first nested module when the root declares no module
- fixed the Go updater failing on a module directory whose name starts with `-`, which bash parsed as a `pushd` stack-index option
- fixed the Go updater treating the repository root as a nested module on Azure DevOps, whose API returns absolute item paths (`/go.mod`) rather than repo-relative ones
- fixed the Go updater writing non-existent Docker base image tags into `Dockerfile` `FROM` clauses: it now verifies each target `golang:<version>` tag is published on Docker Hub before rewriting, falls back to the closest published patch within the same minor and suffix, and leaves the clause untouched when no suitable image exists — instead of blindly applying the latest `go.dev` version via `sed`, which could point `FROM` at an unpublished patch (registry lag) or a dropped Alpine variant such as `golang:1.25.7-alpine3.20`
- fixed the Go upgrade script aborting midway when a `go.mod` declares no `go` directive: `grep` exits non-zero on no match, which under `set -o pipefail` killed the run and left the modules already processed half-upgraded — the reads now tolerate a missing directive, which also makes the existing "no directive" branch reachable
- fixed the Go version being dropped from the generated commit subject: the backticks around `$GO_VERSION` were unescaped, so bash expanded them as command substitution and committed `upgraded Go version to  and updated all dependencies`

## [0.16.9] - 2026-07-16

### Changed

- changed the Go module dependencies to their latest versions

### Security

- hardened directory permissions from `0o750`/`0o755` to owner-only `0o700` in `WriteFileChanges` and its test fixtures, resolving the Semgrep `incorrect-default-permission` CI failures (a directory needs the owner execute bit, so the rule's `0o600` file threshold is documented as inapplicable and suppressed per line)

## [0.16.8] - 2026-07-14

### Changed

- changed the Go module dependencies to their latest versions

## [0.16.7] - 2026-07-13

### Changed

- changed the Go module dependencies to their latest versions

## [0.16.6] - 2026-07-10

### Changed

- changed the Go module dependencies to their latest versions
- changed the Go version to `1.26.5` and updated all module dependencies

## [0.16.5] - 2026-07-03

### Changed

- changed the Go module dependencies to their latest versions

## [0.16.4] - 2026-07-02

### Changed

- changed the Go module dependencies to their latest versions

### Security

- replaced `secrets: inherit` with an explicit `CLAUDE_CODE_OAUTH_TOKEN` pass-through in the Claude Code workflows to satisfy the `secrets-inherit` least-privilege check

## [0.16.3] - 2026-06-24

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed the CI/CD pipeline updater misreporting an Azure DevOps `GoTool` version as a Node.js upgrade: the `NodeTool` rule matched the wrong input field (`version` instead of `versionSpec`), so its multi-line pattern bled past the Node.js task and captured a later Go task's `version` (e.g. proposing a Node.js bump for a Go version such as `1.21`). Node.js versions are now read from the `NodeTool` `versionSpec` input, and each Azure DevOps task is scanned in isolation so a language rule can no longer capture a neighbouring task's version field

## [0.16.2] - 2026-06-18

### Changed

- changed the Go module dependencies to their latest versions
- refreshed `CLAUDE.md` and `.github/copilot-instructions.md` to document batch-mode concurrency (the `concurrency` config field / `--concurrency` flag and the mutex-guarded shared state in `RunCommand`)

## [0.16.1] - 2026-06-09

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed the `gitleaks` security stage failing on `main` (which blocked releases) by suppressing 14 historical false-positive `Password in URL` findings via `.gitleaksignore` — these are git-remote auth URLs built from variables (`${AUTH_TOKEN}`, string concatenation) and fake test fixtures in pre-refactor commits, not real secrets

## [0.16.0] - 2026-06-08

### Added

- added parallel repository processing to `autoupdate run`, configurable via the `concurrency` config field and the `--concurrency` flag, so large organizations finish well within CI time limits

### Changed

- changed `autoupdate run` to process repositories within an organization in parallel (default 4 at a time) instead of one at a time; set `concurrency: 1` to restore the previous sequential behavior

## [0.15.8] - 2026-06-03

### Changed

- changed the Go version to `1.26.4` and updated all module dependencies

## [0.15.7] - 2026-05-25

### Changed

- changed the Go module dependencies to their latest versions

## [0.15.6] - 2026-05-22

### Changed

- changed the Go module dependencies to their latest versions

## [0.15.5] - 2026-05-20

### Changed

- changed the Go module dependencies to their latest versions

## [0.15.4] - 2026-05-19

### Changed

- changed the Go module dependencies to their latest versions
- refreshed `CLAUDE.md` to document the `gitlocal` infrastructure package, repo config loader in support utilities, and `exclude_repos`/per-repo opt-out config features

## [0.15.3] - 2026-05-08

### Changed

- changed the Go version to `1.26.3` and updated all module dependencies

## [0.15.2] - 2026-05-03

### Changed

- changed the Go module dependencies to their latest versions

## [0.15.1] - 2026-05-01

### Changed

- changed the Go module dependencies to their latest versions

## [0.15.0] - 2026-04-30

### Added

- added `exclude_repos` to the global `autoupdate.yaml`: a right-anchored glob list (`path.Match` semantics) matched against `<org>/<repo>` for GitHub/GitLab and `<org>/<project>/<repo>` for Azure DevOps. Honored in batch mode and in `autoupdate .` when a config file is loadable.
- added per-repository `.autoupdate.yaml` opt-out file (`skip: true` short-circuits both `autoupdate run` and `autoupdate .` before any updater work). The optional `reason` field is logged when the skip fires.

### Changed

- changed `LocalCommand` to detect the Git remote before language detection so excluded repos no longer require a supported project layout.
- changed the Go module dependencies to their latest versions

## [0.14.7] - 2026-04-29

### Changed

- changed the Go module dependencies to their latest versions

## [0.14.6] - 2026-04-28

### Changed

- refreshed `CLAUDE.md` and `.github/copilot-instructions.md` to document new ecosystems (Ruby, Java, C#, Dockerfile, Pipeline), `self-update`/`version` commands, `cliforge` dependency, and additional domain ports

## [0.14.5] - 2026-04-24

### Changed

- changed the Go module dependencies to their latest versions

## [0.14.4] - 2026-04-19

### Changed

- changed the Go module dependencies to their latest versions

## [0.14.3] - 2026-04-17

### Changed

- changed the Go module dependencies to their latest versions

## [0.14.2] - 2026-04-16

### Changed

- changed the Go module dependencies to their latest versions

## [0.14.1] - 2026-04-15

### Changed

- changed `BatchGitContext` to expose `HeadHash`, `RestoreSnapshot`, `AdvanceSnapshot`, and `FlattenToWorktree` so the aggregate pipeline can roll back individual updater failures without discarding earlier successes
- changed batch mode (`run` command) to produce one consolidated pull request per repository that bundles changes from every applicable updater into a single `chore/autoupdate-YYYY-MM-DD` branch, commit, and PR, instead of one PR per updater
- changed the Go version to `1.26.2` and updated all module dependencies

## [0.14.0] - 2026-04-14

### Added

- added Ruby, Java, and C# dependency updaters supporting version upgrades and dependency refresh
- added unit tests for Ruby, Java, and C# updater version fetchers and repository logic

### Changed

- changed the Go module dependencies to their latest versions

## [0.13.0] - 2026-04-03

### Added

- added `self-update` command to download and install the latest release from GitHub
- added `version` command to display the current build version

### Changed

- changed cliforge import paths to follow the new `pkg/` package restructuring
- changed the Go module dependencies to their latest versions

## [0.12.1] - 2026-03-31

### Changed

- changed the Go module dependencies to their latest versions

## [0.12.0] - 2026-03-30

### Added

- added GitHub Actions version detection and upgrading to the pipeline updater, supporting major version pins (`@v4` -> `@v5`) and full semver pins (`@v4.1.2` -> `@v4.2.0`)
- added unit test coverage from 17% to 55% across updater repositories, command runner, and support packages

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed `replaceLastOccurrence` replacing version in trailing inline comments instead of the action reference when GitHub Actions lines contain comments repeating the version (e.g., `# pinned to v4`)
- fixed JavaScript updater creating misleading PRs when `npm update` only synced the project version in `package-lock.json` with zero actual dependency changes

## [0.11.1] - 2026-03-24

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed the pipeline updater leaving stale version numbers in `displayName` fields when updating `versionSpec` in CI/CD pipeline files
- fixed the Python updater creating PRs without real dependency changes due to `pip freeze` capturing `file://` local path references from temp clone directories

## [0.11.0] - 2026-03-22

### Added

- added `DecodeSettings()` function for parsing YAML settings with optional strict mode
- added `MergeUpdatersConfig()` function for field-level deep merge of updater configurations
- added default config download and merge for the `updaters` section, following the autobump pattern of fetching defaults from GitHub and merging user overrides on top

### Changed

- changed `UpdaterConfig.AutoComplete` field from `bool` to `*bool` for proper field-level merge support
- changed `UpdaterConfig.Enabled` field to default to `true` when omitted from config, preventing updaters from being silently disabled when only `target_branch` or `auto_complete` is set
- changed the default `configs/autoupdate.yaml` to include all 6 registered updaters with sensible defaults
- changed the Go module dependencies to their latest versions

### Fixed

- fixed stale temporary directories and changelog files not being cleaned up after process termination
- fixed Terraform, Dockerfile, and Pipeline updaters generating changelog entries without backticks around code identifiers and version numbers, violating the CHANGELOG formatting standard
- fixed the pipeline updater replacing `displayName` instead of `versionSpec` in Azure DevOps pipeline files when both contained the same version string
- fixed the Python updater creating empty PRs when the upgrade script did not modify any files
- fixed the Terraform updater using non-production tags by validating that upgrade targets appear in the dependency repo's CHANGELOG.md

## [0.10.2] - 2026-03-19

### Changed

- changed the Go module dependencies to their latest versions

### Fixed

- fixed batch mode silently losing upgrade changes because `CreateBranchFromDefault` force-checkout wiped uncommitted `go.mod`/`go.sum` modifications
- fixed batch mode stash/pop safety by tracking whether a stash was created and verifying the stash ref before popping
- fixed potential auth token leak in upgrade script debug logs by redacting tokens from output

## [0.10.1] - 2026-03-18

### Changed

- changed local mode to auto-stash uncommitted changes instead of refusing to run on dirty worktrees, restoring to the original branch after the upgrade completes

### Fixed

- fixed Go dependency updater using deprecated `go get -u all` pattern that fails to detect updates in modern Go versions, replaced with `go get -u -t ./...`
- fixed local mode stash restore that could pop an unrelated stash entry or restore onto the wrong branch

## [0.10.0] - 2026-03-17

### Added

- added `exclude_forks` and `exclude_archived` settings to filter out fork and archived repositories during discovery

### Changed

- changed `gitforge` dependency from `v0.6.2` to `v0.7.0`, which includes sanitized clone URL logging, `IsFork`/`IsArchived` fields on `Repository`, and improved org-to-user discovery fallback

### Fixed

- fixed Go and JavaScript updaters running `CHANGELOG.md` updates and creating branches even when no dependency changes were detected
- fixed pipeline updater proceeding with file writes and `CHANGELOG.md` updates when version replacements produced no actual file changes

## [0.9.3] - 2026-03-17

### Fixed

- fixed pipeline updater failing to fetch latest Java version (HTTP 404) by upgrading `langforge` to `v0.4.0` which now uses the Amazon Corretto endpoint on `endoflife.date`

## [0.9.2] - 2026-03-17

### Changed

- changed `gitforge` dependency to `v0.6.2`, adding support for SSH config aliases in GitHub URL parsing
- changed `langforge` dependency to `v0.3.1`

## [0.9.1] - 2026-03-16

### Changed

- changed `gitforge` dependency to `v0.6.0`, picking up fixes for branch checkout with unstaged changes and GPG passphrase prompt in CI

## [0.9.0] - 2026-03-13

### Added

- added `gpg_key_path`, `gpg_key_passphrase`, `github_access_token`, `gitlab_access_token`, and `azure_devops_access_token` configuration fields
- added `LocalUpdater` interface for updaters that work on locally cloned repositories
- added GPG/SSH commit signing support in batch mode (`run` command) via `BatchGitContext`
- added multi-token authentication retry for batch mode git push operations
- added transport auto-detection (SSH vs HTTPS) for batch mode push

### Changed

- changed all six updaters (Terraform, Pipeline, Dockerfile, Go, Python, JavaScript) to implement the `LocalUpdater` interface for local filesystem operations in the batch pipeline
- changed batch mode (`run` command) to use a clone-based pipeline with centralized git operations (clone, branch, commit, push) instead of per-updater git management
- changed Go, Python, and JavaScript updater batch scripts to contain only language-specific operations (removed git clone, commit, and push from batch bash scripts)
- changed remote file checker to use `langforge`'s shared `fileutil.NewFileChecker()`, `IsGlobPattern()`, and `ExtractExtension()` utilities
- changed the Go module dependencies to their latest versions
- changed token resolution to use `gitforge`'s shared `ResolveTokenFromEnv()` and `TokenEnvHint()`, eliminating duplicated env var mapping logic
- changed version fetchers to use `langforge`'s shared `pkg/infrastructure/versions` package, eliminating duplicated HTTP fetch logic

### Removed

- removed `internal/infrastructure/repositories/versions/` package (moved to `langforge`)

## [0.8.0] - 2026-03-12

### Added

- added GPG and SSH commit signing support in local mode (reads from git config `commit.gpgsign` and `gpg.format`)
- added SSH push support in local mode (auto-detected from remote URL)

### Changed

- changed `serviceTypeToProviderName()` to use `gitforge`'s shared `ServiceTypeToProviderName()`, eliminating cross-CLI duplication
- changed commit signing resolution to use `gitforge`'s shared `ResolveSignerFromGitConfig()`, eliminating cross-CLI duplication
- changed local mode push to use `gitforge`'s adapter pattern instead of hardcoded provider-username map, supporting SSH and HTTPS with auth method retry
- changed push transport detection and auth retry to use `gitforge`'s shared `PushWithTransportDetection()`, eliminating cross-CLI duplication
- changed the Go version to `1.26.1` and updated all module dependencies

## [0.7.0] - 2026-03-09

### Added

- added `Dockerfile` updater for detecting and upgrading base image versions in `FROM` clauses via Docker Hub API
- added pipeline updater for detecting and upgrading hardcoded language versions in CI/CD configuration files (GitHub Actions and Azure DevOps YAML templates)
- added shared version fetcher package for Go, Python, Node.js, Java, and Terraform latest version resolution

### Changed

- upgraded `gitforge` dependency from `v0.1.1` to `v0.2.0`, bringing Azure DevOps PR creation fixes and GPG signing improvements
- upgraded `langforge` dependency to `v0.2.0` and removed local `replace` directive

### Fixed

- fixed the Go updater deps-only branch name to use `chore/upgrade-go-deps` instead of embedding the Go version number

## [0.6.0] - 2026-03-06

### Added

- added `github.com/rios0rios0/langforge` dependency for centralized language detection
- added `LocalGitContext` wrapper in `internal/infrastructure/repositories/gitlocal/` using go-git for branch creation, clean check, staging, committing, and pushing (replacing bash-generated git commands in local mode)
- added `RemoteFileChecker` and `DetectRemote` utilities in `internal/support/` bridging `langforge`'s `FileChecker` abstraction with `gitforge`'s's remote provider API
- added unit tests for `LocalGitContext` covering all public methods with BDD pattern

### Changed

- changed all `gitforge`'s import paths to the new DDD `pkg/` structure (e.g. `domain/entities` → `pkg/global/domain/entities`, `infrastructure/providers/github` → `pkg/providers/infrastructure/github`)
- changed Go, Python, and JavaScript local-mode updaters to use `LocalGitContext` (go-git) for git operations instead of generating bash scripts for branch creation, clean check, commit, and push
- changed local-mode bash scripts to contain only language-specific operations (auth setup, dependency upgrades, Dockerfile updates, changelog updates)
- changed the Go module dependencies to their latest versions
- replaced `projectType` enum and `switch`/`case` dispatch in `runLocalUpgrade` and `generatePRContent` with mapper pattern using `langforge`'s `Language` constants
- replaced custom `ProviderRegistry` with a thin wrapper around `gitforge`'s's `ProviderRegistry`, delegating factory registration and provider creation while adding `FileAccessProvider` type assertion
- replaced duplicated per-updater `Detect()` logic with `langforge`'s `DetectWith` + `RemoteFileChecker` abstraction across all 4 updaters (Go, Python, JavaScript, Terraform)
- replaced hardcoded `detectProjectType()` in local mode with `langforge`'s `LanguageRegistry.Detect()` for centralized language detection
- replaced inline `parseRemoteURL`, `parseAzureDevOpsURL`, and `parseStandardGitURL` with `gitforge`'s's `ParseRemoteURL` to consolidate duplicated code
- replaced local `ProviderConfig` struct, `ResolveToken()`, and `FindConfigFile()` with `gitforge`'s's shared implementations
- replaced raw struct literals in tests with `testkit`'s builders for consistent test data construction

### Fixed

- fixed `exhaustive` findings by adding missing `Language` and `ServiceType` keys to mapper functions in local command
- fixed `gochecknoglobals` finding by converting `InsertChangelogEntry` from function variable to regular function
- fixed `gochecknoglobals` findings by converting global map variables to function returns
- fixed `revive` `context-as-argument` finding by reordering `DetectRemote` parameters so `context.Context` is first

## [0.5.0] - 2026-02-14

### Added

- added `github.com/rios0rios0/testkit`'s dependency for test builders
- added build tags (`//go:build unit`) to all test double files
- added entity builders (`RepositoryBuilder`, `DependencyBuilder`) following `testkit`'s `BaseBuilder` pattern in `test/domain/entitybuilders/`
- added organized test doubles in `test/domain/commanddoubles/` and `test/infrastructure/repositorydoubles/`

### Changed

- changed the Terraform updater PR description to show a compact summary instead of a full table when there are more than 5 dependency upgrades
- created `RunController` and `LocalController` as cobra CLI adapters in `internal/infrastructure/controllers/`
- extracted `RunCommand` from `application/service.go` and `LocalCommand` from `cmd/local.go` into `internal/domain/commands/`
- introduced `AppInternal` to aggregate all controllers via DIG injection
- introduced `Controller` interface with `GetBind()` and `Execute()` following separation of concerns principles
- moved all code under `internal/` package for proper Go encapsulation
- moved entry point from `main.go` to `cmd/autoupdate/main.go` with separate `dig.go` for DI bootstrap
- refactored config loading from `config/` package into `internal/domain/entities/settings.go`
- refactored entire project to follow DDD/Clean Architecture patterns
- replaced manual registry-based dependency injection with `go.uber.org/dig` container
- restructured domain layer into `entities/`, `commands/`, and `repositories/` packages
- restructured infrastructure layer into `controllers/` and `repositories/` packages
- split `domain/models.go` into per-entity files under `internal/domain/entities/`

### Fixed

- fixed a potential nil pointer dereference in the Terraform HCL parser when `ParseHCL` returned a nil file without diagnostics errors

## [0.4.0] - 2026-02-12

### Added

- added container image reference scanning in `.hcl` (Terragrunt) files, detecting patterns like `relayer_http_image = "relayer-http:0.7.0"` and upgrading them to the latest Git tag from the same organization
- added JavaScript updater supporting npm, yarn, and pnpm projects (auto-detected via `lockfiles`), with automatic `.nvmrc`/`.node-version` and Dockerfile `node:` image tag updates
- added Python and JavaScript support to the standalone local mode (`autoupdate .`), with automatic project type detection
- added Python updater supporting `requirements.txt` and `pyproject.toml` projects, with automatic `.python-version` and Dockerfile `python:` image tag updates

### Changed

- changed the local mode to auto-detect Go, Python, and JavaScript projects instead of requiring `go.mod`
- changed the Terraform updater to scan both `.tf` and `.hcl` files, supporting mixed Terraform module and container image dependency upgrades in a single PR

## [0.3.0] - 2026-02-12

### Added

- added automatic `Dockerfile` image tag update when the Go version is upgraded, searching all `Dockerfiles` in the project tree (`Dockerfile`, `Dockerfile.*`, `*.Dockerfile`)

## [0.2.2] - 2026-02-10

### Fixed

- fixed a bug that created empty PRs where only `CHANGELOG.md` changed

## [0.2.1] - 2026-02-09

### Changed

- corrected Markdown formatting of Go-updater generated changelog entries

## [0.2.0] - 2026-02-09

### Added

- added `--token` flag for explicit auth token override in local mode
- added automatic CHANGELOG.md entry insertion when target repositories contain a changelog following the Keep a Changelog format (both Go and Terraform updaters)
- added dual branch naming patterns for the Go updater (`chore/upgrade-go-X.Y.Z` for version bumps, `chore/upgrade-deps-X.Y.Z` for dependency-only updates)
- added shared `InsertChangelogEntry` domain helper for Keep a Changelog manipulation
- added standalone local mode (`autoupdate .`) to update a local repository directly, auto-detecting the Git provider from the remote URL

### Changed

- changed the Go updater to re-apply the Go version after `go mod tidy` in case it normalizes three-part versions
- changed the Go updater to use portable `sed` with redirect-and-move instead of `sed -i` for cross-platform compatibility (GNU/BSD)
- changed the Go updater to verify `sed` modifications and handle missing `go` directives before setting version-update status flags
- changed the Terraform updater branch naming to use `chore/upgrade-` prefix format

## [0.1.3] - 2026-02-09

### Fixed

- fixed the bug with the GoLang PRs removing the minor version while updating

## [0.1.2] - 2026-02-07

### Changed

- changed the code to ensure Git user identity is configured for committing

## [0.1.1] - 2026-02-07

### Fixed

- fixed the bug with the Azure DevOps formatting wrong URLs

## [0.1.0] - 2026-02-07

### Added

- added Clean Architecture project structure (`domain/`, `application/`, `infrastructure/`, `cmd/`)
- added comprehensive test suite with hand-crafted test doubles (spies, stubs, dummies)
- added extensible updater plugin interface with Terraform and Go implementations
- added multi-provider support (GitHub, GitLab, Azure DevOps) for repository discovery and PR creation
- added project boilerplate (`CHANGELOG.md`, `Makefile`, `LICENSE`, `.editorconfig`, `.gitignore`, `.github/`)
- added YAML-based configuration with environment variable expansion for tokens

### Changed

- changed CLI to use a single `run` command with `--config`, `--dry-run`, and `--verbose` flags
- changed dependency management to use interface-based design for providers and updaters
- redesigned from single Azure DevOps provider to multi-provider architecture

### Removed

- removed separate `scan`, `list`, and `upgrade` CLI commands
- removed tightly coupled Azure DevOps-only implementation
