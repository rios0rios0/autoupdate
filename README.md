<h1 align="center">autoupdate</h1>
<p align="center">
    <a href="https://github.com/rios0rios0/autoupdate/releases/latest">
        <img src="https://img.shields.io/github/release/rios0rios0/autoupdate.svg?style=for-the-badge&logo=github" alt="Latest Release"/></a>
    <a href="https://github.com/rios0rios0/autoupdate/blob/main/LICENSE">
        <img src="https://img.shields.io/github/license/rios0rios0/autoupdate.svg?style=for-the-badge&logo=github" alt="License"/></a>
    <a href="https://github.com/rios0rios0/autoupdate/actions/workflows/default.yaml">
        <img src="https://img.shields.io/github/actions/workflow/status/rios0rios0/autoupdate/default.yaml?branch=main&style=for-the-badge&logo=github" alt="Build Status"/></a>
    <a href="https://sonarcloud.io/summary/overall?id=rios0rios0_autoupdate">
        <img src="https://img.shields.io/sonar/coverage/rios0rios0_autoupdate?server=https%3A%2F%2Fsonarcloud.io&style=for-the-badge&logo=sonarqubecloud" alt="Coverage"/></a>
    <a href="https://sonarcloud.io/summary/overall?id=rios0rios0_autoupdate">
        <img src="https://img.shields.io/sonar/quality_gate/rios0rios0_autoupdate?server=https%3A%2F%2Fsonarcloud.io&style=for-the-badge&logo=sonarqubecloud" alt="Quality Gate"/></a>
    <a href="https://www.bestpractices.dev/projects/12021">
        <img src="https://img.shields.io/cii/level/12021?style=for-the-badge&logo=opensourceinitiative" alt="OpenSSF Best Practices"/></a>
</p>

A self-hosted Dependabot alternative that automatically discovers repositories, detects outdated dependencies across multiple ecosystems, and creates Pull Requests to upgrade them.

## Features

- **Standalone Local Mode**: Run `autoupdate .` on any local repo -- auto-detects the Git provider from the remote URL, upgrades every ecosystem the checkout uses, and creates one PR
- **Multi-Provider**: Supports GitHub, GitLab, and Azure DevOps as Git hosting providers
- **API-Based Discovery**: Automatically discovers all repositories in an organization, group, or user account
- **Extensible Updaters**: Plugin-based architecture for dependency ecosystems -- see [Supported Ecosystems](#supported-ecosystems)
- **Changelog Integration**: Automatically updates `CHANGELOG.md` (Keep a Changelog format) when the target repository has one, or writes a [chlog](https://github.com/luizjhonata/chlog) fragment when the repository uses that format instead -- see [Changelog Formats](#changelog-formats)
- **Never Downgrades**: A runtime or SDK pin is only ever rewritten forwards -- a repository tracking a release newer than the one the release feed reports keeps its pin -- see [Version Pins Only Move Forwards](#version-pins-only-move-forwards)
- **Cronjob-Ready**: Designed to run unattended on a schedule for daily dependency updates
- **Dry Run Mode**: Preview all changes before creating any PRs
- **Separate Pull Requests**: Send the upgrades to some files, such as the ones that deploy, to a pull request of their own -- see [Separate Pull Requests](#separate-pull-requests)
- **Flexible Filtering**: Run against a specific provider, organization, or updater

## Supported Ecosystems

| Ecosystem      | Detected by                            | What it does                                                                                                                                                    |
|----------------|----------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Terraform      | `*.tf`                                 | Detects Git-based module sources with `?ref=` tags, upgrades to latest tag, moves the container images a Terragrunt `.hcl` file pins by bare name -- see [Image Pins in Terragrunt Files](#image-pins-in-terragrunt-files) -- and those any `.tf` or `.hcl` file pins by their full reference, digest included -- see [Image References in Terraform and Terragrunt Files](#image-references-in-terraform-and-terragrunt-files) -- and the chart versions `helm_release` resources pin -- see [Helm Chart Pins](#helm-chart-pins) |
| Go             | `go.mod`                               | Upgrades the Go version in every `go.mod` (root and nested modules), running `go get -u -t ./...` and `go mod tidy` in each                                       |
| Python         | `pyproject.toml`, `requirements.txt`   | Upgrades through the manager the repository already uses -- PDM or pip -- never migrating it from one to the other                                               |
| JavaScript     | `package.json`                         | Upgrades with the package manager the lockfile names (`pnpm`, `yarn`, or `npm`) and bumps `.nvmrc`/`.node-version`                                                |
| Dart/Flutter   | `pubspec.yaml`                         | Runs `dart pub upgrade --major-versions` (or `flutter pub` for a Flutter project), raising the constraints in `pubspec.yaml`, and bumps the `.fvmrc` SDK pin       |
| Ruby           | `Gemfile`, `*.gemspec`                 | Runs `bundle update`, raising the pessimistic (`~>`) constraints in `Gemfile` past a major when one resolves, and bumps `.ruby-version`                          |
| Java           | `build.gradle`, `pom.xml`              | Upgrades dependencies through Gradle or Maven, whichever the repository builds with                                                                              |
| C#             | `*.csproj`, `*.sln`                    | Upgrades NuGet package references                                                                                                                                |
| Dockerfile     | `Dockerfile`                           | Upgrades base image tags on any registry -- see [Base Images on Any Registry](#base-images-on-any-registry) -- verifying each against the registry, re-pins the `@sha256:` digest of a digest-pinned image to the one the new tag resolves to, refreshes the digest of an unchanged tag, and moves `apt-get install package=version` pins -- see [apt Package Pins in Dockerfiles](#apt-package-pins-in-dockerfiles) |
| Pipeline/CI    | pipeline YAML                          | Upgrades pinned action refs (`uses: owner/repo@v4`, whose tags are always read from GitHub, wherever the workflow is hosted) and language versions in `.github/workflows/`, `azure-devops/`, `azure-pipelines.yml` and `.azure-pipelines.yml` |

Scans cover everything the repository commits, including hidden directories such as `.github/` and
`.devcontainer/`. Trees a repository does not author are never scanned: version-control metadata
(`.git`, `.hg`, `.svn`), vendored code (`vendor/`, `node_modules/`) and tool caches (`.terraform/`,
`.terragrunt-cache/`, `.venv/`, `.gradle/`, `.dart_tool/`, `.next/` and similar). A dependency found
there could not reach the pull request anyway, since those paths are generated or ignored by Git.

## Version Pins Only Move Forwards

Every runtime and SDK pin autoupdate touches -- `.nvmrc`, `.node-version`, `.python-version`,
`.ruby-version`, `.java-version`, `global.json`, `.fvmrc`, the `go` directive, the base image tags in a
`Dockerfile`, and the language versions in a CI pipeline -- is rewritten **only when the fetched
version is strictly newer** than the one already there.

The distinction matters because "latest" is a narrower answer than it looks. The Node.js feed reports
the newest **LTS** line, the Java feed the newest **LTS** JDK, and the Python and Ruby feeds the newest
**stable** series. A repository that has deliberately moved past that line -- Node.js `26` while the LTS
line is `24`, a JDK `27` build while the LTS is `25`, a Python `3.14` pre-release series -- is *ahead* of
"latest", and a plain "is it different?" check would roll it back inside a pull request titled as an
upgrade.

The Java feed is Eclipse Temurin's, and `.java-version` receives the JDK version alone: a Temurin
release named `25.0.4.1+1` is written as `25.0.4`.

Comparison follows Semantic Versioning precedence, so a pre-release is never rolled out over the final
release of the same version, and two pins differing only in build metadata (`1.0.0+build.1` and
`1.0.0`) name the same release and neither replaces the other.

Pins that name no version at all are left alone for the same reason: `lts/*` in a `.nvmrc`, `system` in
a `.ruby-version`, and a JRuby or TruffleRuby pin are deliberate choices, not stale version numbers.

The `go` directive and the official `golang:` builder images in a `Dockerfile` move together. A builder
is moved only to a published tag carrying exactly the new Go version: under its own suffix, or, for an
Alpine suffix such as `-alpine3.23` that lacks it, the newest `-alpine3.N` that has it. Other suffixes
(`-bookworm`, `-trixie`) are kept as they are. When no such tag exists, the `Dockerfile` line is left
unchanged, a warning names the file and the missing tag, and the `go` directive is not raised past the
Go that builder ships, since a builder below `go.mod` fails every build run with `GOTOOLCHAIN=local`.

## Base Images on Any Registry

A `FROM` clause is read on the registry it names: Docker Hub when it names none (`golang`,
`bitnami/redis`, `docker.io/library/busybox`), otherwise its host (`ghcr.io/example/app`,
`quay.io/brancz/kube-rbac-proxy`, `registry.example.com:5000/team/app`). Docker Hub is read through
its tag API, every other registry through the OCI Distribution API, anonymously: the repository being
updated names the host, so your registry credentials are never sent to it, and an image on a registry
that requires a login is left alone. A `FROM` under an `image_mirrors` prefix is read on the registry
the prefix mirrors and keeps its prefix, as described in [Pull-Through Caches](#pull-through-caches).

A tag moves by the rule the Terraform image references share: to the newest tag written with the same
suffix, the same number of version parts and the same prefix, so `1.25.4-alpine` moves only to another
three-part `-alpine` tag, `v0.15.0` only to another `v` tag, and `bookworm-1.2.3` only to another
`bookworm-` tag. A tag that is not a version (`latest`, `stable`) is left alone, unless a digest is
pinned beside it, which is then refreshed (see below).

### Build Dates in Tags

Some images write the date of their build in the tag. CloudNativePG tags its PostgreSQL images
`18.7-202612210809-standard-trixie`: the version, the minute of the build in UTC, then the flavour and
the distribution. The date says when the image was built, not what the pin chose, so it does not have to
match:

- the highest version wins, and among the builds of that version the latest one: the pin above moves to
  the latest `18.8-<date>-standard-trixie`, or, while there is no 18.8, to a later build of 18.7;
- a pin never moves to an earlier build of its version, nor to a lower version, however recent its build;
- the flavour, the distribution and the number of version parts still have to match, and new majors still
  follow `allow_major_updates`;
- a pin with a date moves only to tags with a date, and a pin without one (`18.7-standard-trixie`) only to
  tags without one.

An image rebuilt every week therefore gets a pull request for each rebuild as well as for each new
version. In a Terraform or Terragrunt file, `autoupdate:hold` keeps such a pin where it is, and
`autoupdate:hold-major` lets it take rebuilds of its major (see [Holding a Pin](#holding-a-pin)).

Only twelve digits that name a real minute (`YYYYMMDDHHMM`), set apart by dashes, are read as a build
date. Any other number in a suffix is part of what the pin chose and must match exactly.

## Digest-Pinned Base Images

A `Dockerfile` may pin a base image by both tag and digest:

```dockerfile
FROM python:3.13-slim@sha256:1f2e...
```

The digest is what Docker actually resolves. Moving the tag alone would produce a diff that reads as an
upgrade while the build keeps pulling the previous image, so the two halves are always rewritten
together: the Dockerfile updater takes the digest of the new tag from Docker Hub's tag listing, or asks
the registry for the tag's manifest -- the image index of a multi-architecture image, never one
platform's manifest -- and writes both.

When the digest of the tag being moved to cannot be resolved, the clause is left exactly as it is.
Dropping the digest would silently un-pin an image the repository pinned on purpose, and writing the
tag without it would pin the old manifest beside a version it is not.

A digest-pinned clause with no newer tag is refreshed instead: when the registry now answers a different
digest for the unchanged tag, as it does when a tag is rebuilt for a security fix, the pin moves to that
digest and the tag stays. A pin on one platform's manifest moves to the tag's image index, which pulls
the same platform's image. The pull request says so (*refreshed the digest of `python:3.13-slim`*), and
the changelog names both digests. Only a `sha256:` digest is refreshed, and one that cannot be resolved
is left as it is.

The language updaters (Go, Python, JavaScript, Java, C#, Ruby) also refresh the base image of their own
runtime in a `Dockerfile`. They do that inside the generated upgrade script, which does not talk to a
registry, so they skip digest-pinned clauses and leave them to the Dockerfile updater -- which runs
against the same branch in batch mode.

## apt Package Pins in Dockerfiles

The Dockerfile updater also moves the Debian and Ubuntu packages a `RUN` instruction installs at a
fixed version:

```dockerfile
FROM debian:bookworm-slim

ARG TOOL_VERSION=5:1.9.0-1~debian.12~bookworm

RUN echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/vendor.gpg] https://packages.example.com/debian bookworm stable" \
      > /etc/apt/sources.list.d/vendor.list \
 && apt-get update \
 && apt-get install -y --no-install-recommends \
      tool-cli=${TOOL_VERSION} \
      curl=7.88.1-10+deb12u5
```

A pin is a `package=version` argument of `apt-get install` or `apt install`, on one line or across
`\` continuations and `&&` chains. When the version is an `ARG`, the `ARG` default is rewritten, and only
when every use of that `ARG` is a pin of the same package.

The new version is read from the package indexes of the sources the pin can come from:

- the `deb` lines the Dockerfile itself writes into `/etc/apt/sources.list` or
  `/etc/apt/sources.list.d/` with `echo`, `printf` or `tee`, and simple deb822 `.sources` text written
  the same way;
- the base distribution's own archive (release, `-updates` and `-security` suites), only when the
  base image is an official `debian` or `ubuntu` image whose tag names one release, such as
  `debian:bookworm-slim`, `debian:12` or `ubuntu:24.04`.

`$(dpkg --print-architecture)`, `$(lsb_release -cs)` and `$(. /etc/os-release && echo "$VERSION_CODENAME")`
are the only command substitutions read, and the release codename only when the base image fixes it.

A pin is attributed to the one source that publishes the version it is on. When no source does (a
distribution archive keeps only its current version) and the base image fixes every source of the
stage, it is attributed to the one source that publishes the package. It then moves to the newest
version, by dpkg's ordering, that the source publishes for **every target architecture**: the
`arch=` list of the source when it is literal, otherwise the stage's `FROM --platform=linux/<arch>`
when it is literal, otherwise both `amd64` and `arm64`, since a Dockerfile may be built for either.
A pre-release (an upstream version with `~rc`, `~beta`, `~alpha` and the like) is never a target unless
the pin is on one already; the `~` of a stable update such as `~deb12u1` is not read as one.
The version is written exactly as the index spells it, epoch included. Indexes are read over HTTPS
(an `http://` source is read from the same host over HTTPS) and checked against the checksums of the
suite's `InRelease` or `Release` file; signatures are not verified, and neither `apt` nor Docker is run.

A pin only moves forwards, a new major (the leading number of the upstream version, or a new
epoch) follows `allow_major_updates`, and the hold markers work as for chart and image pins: a comment
holding `autoupdate:hold` or `autoupdate:hold-major` on the pin's line or on the comment lines directly
above it. For an `ARG` pin, the comment lines above the `ARG` count too. A marker at the end of a pin's
line works only on the last line of the `RUN`: on a continued line the shell comment would swallow the
rest of the command, so use a comment line above the pin there.

```dockerfile
RUN apt-get install -y \
      # autoupdate:hold -- the next release drops a plugin the build uses
      tool-cli=5:1.9.0-1~debian.12~bookworm \
      curl=7.88.1-10+deb12u5
```

### apt Pins Left Alone

These pins are logged and never rewritten:

- a pin whose source cannot be told: no readable source publishes its version, or several do, or a
  source of its stage is added in a way this updater cannot read (a variable in the `deb` line,
  `add-apt-repository`, a `COPY` or `ADD` under `/etc/apt/`, a download into the sources directory, a
  here-document);
- a pin whose newest version is not published for every target architecture;
- a quoted argument, an architecture-qualified package (`tool:arm64=1.0`), a version with a wildcard
  or a shell expansion other than a whole `ARG`, and an install with `-t`/`--target-release` or
  `-a`/`--host-architecture`;
- an `ARG` that is used for anything other than one package's pins;
- `apt` commands in a here-document or an exec-form `RUN`, and every pin of a Dockerfile that changes the
  escape character.

## Image Pins in Terragrunt Files

The Terraform updater also moves the container images a Terragrunt file pins by bare name, such as
`api_image = "api:1.4.0"`. The name is read as the repository of the same organization that builds the
image, and its released tags are the versions the pin may move to. Nothing in the pull request builds or
runs the image -- a plan only passes the string along -- so these rules decide where a pin moves:

- **The image's own repository versions it.** A Helm chart is usually named after the image it deploys,
  and its tags version the chart. A repository with a `Chart.yaml` at its root is never an image's
  source; when several repositories remain, the one with a `Dockerfile` or `Containerfile` at its root is
  taken, and when that does not settle it either, the pin is left alone.
- **A new major follows `allow_major_updates`.** It is taken unless a layer turns that key off; then the
  pin moves within its own major, and the pull request lists the newer tag under **Not applied**. A tag
  written with more or fewer parts than the pin -- `0.1.4` to `0.14.0.3`, an image that started appending
  a build number to the upstream version it follows -- is an ordinary candidate. Only a plain dotted
  version is a pin or a candidate: a pre-release, `-alpine` or `latest` is left as it is.
- **The tag must be in the registry the file pulls from, when you name it.** A repository's tags say
  what was released, not what was pushed, so without a rule a pin moves to the newest released tag
  whether or not its image reached a registry. With an `image_registries` rule covering the file, a pin only
  moves to a tag that registry holds: a newer tag it lacks is listed under **Not applied** and the next
  one down is tried. When the file pulls from several registries -- one file holding the pins of two
  environments -- the tag must be in all of them, and when a registry cannot be asked, the pin stays
  where it is.
- **Tests and examples deploy nothing.** A Terraform test file (`*.tftest.hcl`), the mock data its mock
  providers load (`*.tfmock.hcl`) and any file under a directory named `examples`, `example`, `test`,
  `tests`, `testdata` or `fixtures`, at any depth and in that exact case, is not scanned: its pins are what
  assertions expect or what an example shows, and moving them would break `terraform test` without deploying
  anything.
- **A comment can hold a pin.** `autoupdate:hold` and `autoupdate:hold-major` work on an image pin's line
  exactly as on a chart's (see [Holding a Pin](#holding-a-pin)):
  `api_image = "api:1.4.0" # autoupdate:hold -- 1.5 needs a migration first`.

```yaml
# Your configuration (layer 3) -- a target repository's own file cannot set this
image_registries:
  - registry: 'registry.example.com'         # host[:port], asked over HTTPS (OCI Distribution API)
    namespace: 'team'                        # optional: `api:1.4.0` is looked up as `team/api`
    repositories: ['my-org/infrastructure']  # optional: right-anchored patterns, as in exclude_repos
    paths:                                   # optional: `*` stays in one directory, `**` spans any number
      - 'environments/prod/**'
      - 'environments/root.hcl'
  - registry: 'dev-registry.example.com'
    repositories: ['my-org/infrastructure']
    paths:
      - 'environments/dev/**'
      - 'environments/root.hcl'
```

Registry credentials come from where `docker login` keeps them, never from AutoUpdate's configuration:
the `DOCKER_AUTH_CONFIG` environment variable (a whole Docker configuration document, as GitLab CI hands
one to a job), then `config.json` in `$DOCKER_CONFIG` or `~/.docker`, asking the credential helper it
names for the host (`credHelpers`, else `credsStore`) before reading its `auths` entry. A registry is
asked anonymously first, a credential is looked up only when the registry asks for one, and only the one
stored for that registry's host is sent -- to the registry, or to the token service it names, which must
be HTTPS.

## Image References in Terraform and Terragrunt Files

Any string in a `.tf` or `.hcl` file that is a whole container image reference with a version tag is a pin
the Terraform updater moves, wherever it is written: a variable's default, a `locals` value, a Terragrunt
`inputs` or `locals` value, a `set { value = ... }`, an `env { value = ... }`, an object's attribute.

```hcl
variable "proxy_image" {
  default = "quay.io/brancz/kube-rbac-proxy:v0.15.0"
}

locals {
  probe_image = "busybox:1.34"
  app_image   = "ghcr.io/example/app:1.2.0@sha256:0123...cdef"
  cache_image = "mirror/dockerhub/library/redis:7.2-alpine"
}
```

- **The registry that serves the image versions it.** A reference naming a host (`quay.io/...`,
  `registry.example.com:5000/...`) is read on that host; one without a host is a Docker Hub image, and a
  one-segment name an official one (`busybox` is `library/busybox`). Registries are asked anonymously,
  through the OCI Distribution API: the repository being updated names the host, so your registry
  credentials are never sent to it.
- **Only what the registry confirms.** A string becomes a pin only when the registry holds the tag it is on,
  so a value that merely looks like an image -- `"redis:6379"` -- is left alone. When a registry cannot be
  asked, the pin stays where it is.
- **The same rule as a Dockerfile.** A pin moves to the newest tag written with the same suffix, the same
  number of version parts and the same leading `v`: `1.25.4-alpine` only to another three-part `-alpine`
  tag, `1.34` only to another two-part tag, `v0.15.0` only to another `v` tag. A build date in the suffix
  does not have to match (see [Build Dates in Tags](#build-dates-in-tags)). A new major follows
  `allow_major_updates`, and with majors refused a three-part tag also stays on its minor. A tag the rule
  cannot read as a version -- `latest`, `pg16`, a four-part `24.3.2.1` -- is logged and left alone.
- **A digest moves with its tag.** A pin carrying `@sha256:` is re-pinned to the digest the new tag
  resolves to: the image index of a multi-architecture image, never one platform's manifest. When that
  digest cannot be resolved, the pin is not moved at all, and the pull request lists the newer tag under
  **Not applied**. A reference pinned by digest alone has no tag to compare and is logged and left alone.
- **A digest never moves on its own.** A pin whose tag stays is left exactly as written, even when the
  registry now serves another image under that tag, and a digest is never added to a pin written without one.
- **Only the tag and the digest change.** The name, any mirror prefix, the quotes and the rest of the line
  stay byte for byte as they were.
- **Tests, examples and hold markers** work as for the images a Terragrunt file pins by bare name: test
  and mock files and anything under an `examples` or `tests` directory are not scanned, and
  `autoupdate:hold` or `autoupdate:hold-major` after the reference, on its line, holds it.
  `autoupdate:hold-major` refuses majors for that reference alone, so under the Dockerfile rule a
  three-part tag also stays on its minor, where a bare-name pin would move within its major.

### Tags Written Apart from Their Image

A chart's values, a `set` block or a variable often hold the tag alone, with the image named somewhere
else or not at all. A tag says nothing about the image it belongs to, so it is left alone unless a comment
after it, on its line, names the image:

```hcl
variable "app_version" {
  default = "2.29.0" # autoupdate:image ghcr.io/example/app
}

resource "helm_release" "proxy" {
  values = [yamlencode({ image = { tag = "v0.15.0" /* autoupdate:image quay.io/brancz/kube-rbac-proxy */ } })]

  set {
    name  = "image.tag"
    value = "1.2.3@sha256:0123...cdef" # autoupdate:image mirror/dockerhub/team/app
  }
}
```

The marker names the image as a reference would, without a tag, a mirror prefix included, and the
literal before it -- a tag, or a tag and its digest -- then follows every rule above: the tag moves on that
registry, a digest moves with it, and the hold markers apply. The marker belongs to the
string just before it: on a line holding several strings, only the last one before the comment is read.
A marker that names a tag or a digest, or no image at all, is logged and ignored.

A string such as `api_image = "api:1.4.0"` in a Terragrunt file is still read as your organization's own
image (see [Image Pins in Terragrunt Files](#image-pins-in-terragrunt-files)), and never also looked up on
Docker Hub. A reference built by interpolation (`"${var.registry}/app:1.2.0"`) is not read.

### Pull-Through Caches

A cluster that pulls through a cache often writes the reference without a host, under a path prefix the
cache serves: `mirror/dockerhub/library/redis:7.2-alpine`. Tell AutoUpdate which registry each prefix
mirrors, and the pin is read there while keeping its prefix:

```yaml
# Your configuration (layer 3) -- a target repository's own file cannot set this
image_mirrors:
  - prefix: 'mirror/dockerhub'              # the start of the reference, whole path segments
    registry: 'docker.io'                   # the registry it mirrors
  - prefix: 'registry.example.com/cache/ghcr'  # a prefix may start with the cache's host
    registry: 'ghcr.io'
    repositories: ['my-org/infrastructure'] # optional: right-anchored patterns, as in exclude_repos
    paths: ['environments/**']              # optional: `*` stays in one directory, `**` spans any number
```

The first rule covering the file whose prefix starts the reference is used. Without a rule, a reference
with no host is read on Docker Hub, where a cache's prefix names nothing, and the pin is left alone.
The same rules map the `FROM` clauses of a `Dockerfile`.

## Helm Chart Pins

The Terraform updater also moves the chart versions `helm_release` resources pin, in the same pull
request as the modules and images. A pin is written in the release, or as the default of the variable it
reads:

```hcl
resource "helm_release" "argo_cd" {
  repository = "https://argoproj.github.io/argo-helm"
  chart      = "argo-cd"
  version    = "7.6.0"           # rewritten here
}

resource "helm_release" "app" {
  repository = "https://charts.example.com"
  chart      = local.chart_name  # a local the same module sets to a literal name
  version    = var.chart_version # rewritten where the same module declares its default
}

variable "chart_version" {
  type    = string
  default = "1.4.0"
}
```

The repository must be a literal `https://` or `oci://` URL, and the chart a literal name or a local the
same module sets to one. The version is written in the release, is the literal default of a variable the
same module declares, or is set along the [module calls](#module-calls) and
[Terragrunt inputs](#terragrunt-inputs) that feed that variable. Only that string is rewritten; the rest of the file is left exactly as it is,
including a comment or description that restates the version.

- **Versions come from the chart's repository.** An `https://` repository is read through its
  `index.yaml`, following redirects to other HTTPS addresses; an `oci://` one through the tags of the
  chart's repository in the registry. Each repository is read once per run, however many pins and
  repositories ask for it, and always anonymously: a repository being updated names the host, so no
  credential is ever sent to it.
- **Newest by SemVer precedence, never by date.** The `created` dates of an index, and the order it
  lists versions in, are ignored: a project maintaining two release lines publishes fixes to the older
  one after the newer one exists. Only an exact SemVer version, with an optional leading `v`, is a pin or
  a candidate, so a range such as `~> 1.2` is left alone. A pre-release is a candidate only when the pin
  is one, and a pin never moves backwards.
- **Majors follow `allow_major_updates`.** When majors are not allowed, a pin moves within its major and
  the pull request lists the newer major under **Not applied**; `autoupdate:hold-major` does the same for
  one pin (see [Holding a Pin](#holding-a-pin)).
- **The pull request says what the chart deploys.** Each chart is listed with its file and the chart
  version it moves from and to, next to the application version (`appVersion`) each of those releases
  deploys, as the index lists them. An OCI registry lists no application version.
- **What stays is said.** A pin held back by `allow_major_updates` or by a hold comment, a repository
  that could not be read, a repository that no longer publishes the chart, and a module call the updater
  cannot follow are listed under **Not applied**.

### Module Calls

When a release reads a variable, the version it deploys is decided by the module blocks of the
repository that call its module through a local path (a `source` starting with `./` or `../`), other than
examples and tests (below). Each call is followed up to the root modules, the ones no call of the
repository calls:

```hcl
# modules/app: the release reads var.chart_version, which has no default
# modules/common
module "app" {
  source        = "../app"
  chart_version = var.app_chart_version # followed into this module's own callers
}

# stacks/web
module "common" {
  source            = "../../modules/common"
  app_chart_version = var.app_chart_version # followed again; a root module, so its default deploys
}
```

- A call that passes a literal makes that literal a pin. A call that passes a variable of its own module
  is followed the same way: that variable's literal default, what the calling module's own callers pass
  for it, and so on, up to the root modules and the [Terragrunt inputs](#terragrunt-inputs) that set
  their variables.
- Every place along the chain moves together, a default every call overrides included. Such a default
  deploys nothing, but leaving it behind would leave the next reader two versions to reconcile. The
  changelog, the pull request title and the commit name the chart once; the table lists every place.
- A default is what deploys only when something leaves the variable to it: no call, or a call that
  leaves the variable unset. A default that is not a literal, or none, while something leaves the
  variable to it, is listed under **Not applied**.
- A call that sets the variable any other way (an interpolation, a local, a conditional, a lookup)
  ends that branch of the chain: the call's value is left as it is and listed under **Not applied**,
  naming the call's file and line, and the rest of the chain still moves.
- When the places of one chain hold different versions, each moves on its own from the version it holds,
  and the updater logs the chain.
- A call in a file under a directory named `examples`, `example`, `test`, `tests`, `testdata` or
  `fixtures`, at any depth and in that exact case, deploys nothing: it neither decides whether the
  module's default deploys nor is part of the chain, and the value it passes is left as it is. In a
  module library the deployers are outside the repository, and the module's default is exactly what
  they get.
- With [`separate_pull_requests`](#separate-pull-requests), each place moves in the pull request that
  carries its file, and every `.tf` and `.hcl` file is read to find the chain.

### Terragrunt Inputs

A root module's variable is also set by the Terragrunt configurations whose `terraform { source }` names
the module's directory: a `terragrunt.hcl`, and the configurations it includes (`include` with
`find_in_parent_folders(...)` or a path), such as a shared `root.hcl`. Every literal that reaches the
variable through their `inputs` is a pin of the chain:

```hcl
# environments/web/root.hcl, included by every environments/web/*/terragrunt.hcl
terraform {
  source = "${get_path_to_repo_root()}//stacks/web/${local.cloud}" # every stacks/web/<dir>
}

locals {
  pins = {
    dev  = { chart_version = "1.4.0" } # rewritten
    prod = { chart_version = "1.4.0" } # rewritten
  }
}

inputs = merge(
  { app_chart_version = "1.4.0" }, # rewritten
  local.pins[local.environment],   # every object of the map, as the key is computed
)
```

```hcl
# environments/api/terragrunt.hcl: the version is the base stack's, followed to where it is set
dependency "base" {
  config_path = "${get_path_to_repo_root()}//environments/base"
}

inputs = {
  chart_version = dependency.base.outputs.charts.app_version # left as it is
}

# stacks/base/outputs.tf, the source of environments/base
output "charts" {
  value = { app_version = var.app_chart_version } # var.app_chart_version's chain moves
}
```

- **Sources.** A path from the repository's root (`get_repo_root()`, `get_path_to_repo_root()`), from
  the configuration Terragrunt runs (`get_terragrunt_dir()`, and `basename` or `dirname` of it), or
  relative to that configuration (`../../stacks//web`). Terragrunt's `//` is read as a plain separator,
  and `path_relative_to_include()` in an included file is the path from that file to the configuration.
  A segment computed from a local stands for any one directory. Such a configuration is used only when
  every directory it matches that declares the variable feeds it into the same chart, as the cloud
  variants of one stack do; otherwise it is listed under **Not applied** as ambiguous and its inputs are
  left as they are. Any other call, and a remote source, names no module of the repository.
- **Inputs.** An `inputs` object, or a `merge(...)` of objects, locals holding an object, and
  `local.<map>[<key>]` -- every object of the map when the key is computed. Within them a value is a
  literal, `local.<name>`, `local.<map>.<key>`, `local.<map>["<key>"]`, or `local.<map>[<computed>]`,
  which makes every literal of the map a pin; the locals are those of the same file.
- **The default.** A root module's literal default moves with the inputs. When every configuration
  naming the module sets the variable, the default deploys nothing; when none does, the default is what
  deploys.
- **Dependency outputs.** An input read from `dependency.<name>.outputs.<output>`, then any keys of the
  objects it gives, is followed through the dependency's `config_path` to that configuration's root
  module, to the `output` block, and to the variable its value names (directly or through a local of the
  module); that variable's own chain moves -- its default and the Terragrunt inputs that set it -- and the
  input reading the output stays as it is. The output's value must be the variable or an object holding
  it at those keys; a template, a function, or a `config_path` with a computed segment ends that branch.
  A source with a computed segment follows every root module it matches that declares the output, under
  the rule above.
- Anything else -- a function, a conditional, a dependency output that cannot be followed -- is left as it
  is and listed under **Not applied**, naming the input's file and line, and the rest of the chain still
  moves. Inputs the updater cannot read at all, such as `read_terragrunt_config(...)` or an opaque
  `merge` argument, are logged at debug level.

### Module Tests

When a chart version moves in a module's `.tf` file, the module's tests move with it, and so do the
tests of the module whose `helm_release` reads that version: in every `*.tftest.hcl` and `*.tfmock.hcl`
file under the `tests` directory beside either file, at any depth, each quoted literal identical to the
old version becomes the new one. Nothing else in a test changes: `"v1.4.0"`,
`"1.4.0-rc.1"` and a version written inside a longer string, such as an error message, stay as they
are. A quoted `"1.4.0"` is moved wherever it is, a comment included. Each file is rewritten in one pass,
so a version one chart moves to is never moved again by another chart moving from it.

```hcl
# modules/app/tests/smoke.tftest.hcl
assert {
  condition     = helm_release.app.version == "1.4.0" # rewritten with the module's pin
  error_message = "expected 1.4.0"                    # left as it is
}
```

An image reference a module's `.tf` file pins in full (see
[Image References in Terraform and Terragrunt Files](#image-references-in-terraform-and-terragrunt-files))
moves its tests the same way, with the whole reference as the literal: a test's `"busybox:1.34"` becomes
`"busybox:1.35"` with the module's default, a mirror prefix stays as written, and a digest moves only
together with its tag, to the digest the new tag resolves to. A pin whose tag stays leaves its tests
alone, digest included, and `"busybox:1.33"`, `"busybox"` or `"1.34"` on their own are not the pin's
literal. A bare tag an `autoupdate:image` marker names is paired the same way, as the tag it is written
as, wherever it sits: a variable default (`redis_image_tag = "7.2.4-alpine"` moves a test's
`"7.2.4-alpine"`), a `set` block's `value`, or a `tag` inside `values`.

When another pin of the same module holds the old version and does not move to the same new one, the
literal could be either pin's, so the tests are left as they are and the updater logs it. A pin in a
Terragrunt file has no module tests and moves alone.

### Holding a Pin

End a pin's line -- a chart version or an [image pin](#image-pins-in-terragrunt-files) -- with a
comment holding `autoupdate:hold` to keep it where it is, or
`autoupdate:hold-major` to keep it on its current major while it still takes newer minors and patches,
as `allow_major_updates: false` would for that pin alone; the newer major is listed under
**Not applied**:

```hcl
  version = "7.6.0" # autoupdate:hold -- 8.x needs a data migration first
  version = "7.6.0" # autoupdate:hold-major -- 8.x ships a new application major
  api_image = "api:1.4.0" # autoupdate:hold -- 1.5 needs a migration first
```

The marker goes on a line that writes the version: the release's `version`, a variable's `default`,
the argument a module call passes, or a Terragrunt input or the local it reads. A line that only reads a variable, such as the release's
`version = var.…`, works too. A marker on any of those lines applies to every pin of the release, and
`autoupdate:hold` wins over `autoupdate:hold-major`. A module call under an examples or tests directory
is not part of any chain (see [Module Calls](#module-calls)), so a marker on its line holds nothing.
An image pin is held by a marker on its own line only.

### What Is Left Alone

These are left alone, and never looked up:

- a repository or chart that is computed: `"${var.registry}/charts"`, `var.chart_name`, a plain
  `http://` repository;
- a chart kept beside the code (`chart = "${path.module}/chart"`, `chart = "./charts/app"`), or one
  named without a `repository`;
- a version set from outside the repository's `.tf` and Terragrunt files: a variable without a default
  that no call or Terragrunt input sets, one declared in another module, a value from a `.tfvars` file,
  or a Terragrunt input the updater cannot read (see [Terragrunt Inputs](#terragrunt-inputs));
- a version that reaches a release through another stack's outputs in a way the updater cannot follow
  (see [Terragrunt Inputs](#terragrunt-inputs)), or through `terraform_remote_state`;
- the value a module call under an `examples`, `example`, `test`, `tests`, `testdata` or `fixtures`
  directory passes, which shows or checks the module rather than deploying it;
- a bare image tag a release sets beside the chart, in `values` or `set` (`tag = "1.2.3"`), unless an
  `autoupdate:image` marker names its image; a whole image reference there is a pin of its own (see
  [Image References in Terraform and Terragrunt Files](#image-references-in-terraform-and-terragrunt-files));
- a test literal another pin of the module also holds, and one that is not exactly the literal a moved
  pin held: another tag of the same image, the name without its tag (see [Module Tests](#module-tests)).

## npm Upgrades and Peer Dependencies

With majors allowed, an npm repository's ranges are raised by
[npm-check-updates](https://github.com/raineorshine/npm-check-updates) and the lockfile is then
refreshed with `npm install`. Two rules keep that pair from leaving a `package.json` that the
committed lockfile does not match, which is what makes the repository's next `npm ci` fail:

- **Peer ranges are respected.** npm-check-updates runs with `--peer`, so a package is raised only as
  far as the peer ranges of the packages that depend on it accept. A `.ncurc` file (`.ncurc`,
  `.ncurc.json`, `.ncurc.yaml`, `.ncurc.yml`, `.ncurc.js`, `.ncurc.cjs` or `.ncurc.mjs`) that sets the
  `peer` option decides instead: write `peer: false` there to raise every package to its latest release. A
  flag on the command line would override the file, so it is only passed when the file says nothing.
- **A raise npm cannot install falls back to the declared ranges.** When `npm install` cannot
  resolve the raised `package.json` (`ERESOLVE`), `package.json` and `package-lock.json` are put back
  as they were, the last 40 lines of the install output are logged, and `npm update` runs again inside
  the ranges the repository declares, as it does with majors refused. The pull request then carries
  that smaller upgrade, beside the Node.js version and the `Dockerfile` tags, instead of no upgrade at
  all, and the next run tries the raise again. An install that fails on a `package.json` nothing raised
  is warned about and the run carries on, as before.

## Installation

### Quick Install

Install `autoupdate` with a single command:

```bash
curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh
```

Or using wget:

```bash
wget -qO- https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh
```

The script finds the latest release on github.com instead of the GitHub API, so it needs no token,
and it installs the archive only when its SHA-256 matches the `checksums.txt` published with the
release. When the GitHub CLI is installed, it also verifies the archive's build provenance (see
[Build Provenance](#build-provenance)). To read the script before it runs, download it first:

```bash
curl -fsSLO https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh
less install.sh
sh install.sh
```

#### Installation Options

```bash
# Install specific version
curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --version 1.2.0

# Install to custom directory
curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --install-dir /usr/local/bin

# Show what would be installed without doing it
curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --dry-run

# Force reinstallation
curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --force

# Install only when the build provenance is verified too
curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --attestation require
```

#### Build Provenance

From `1.9.0` on, every release archive carries a GitHub artifact attestation, signed by the
shared Go binary workflow of [rios0rios0/pipelines](https://github.com/rios0rios0/pipelines)
that built it. When the [GitHub CLI](https://cli.github.com/) (`2.51.0` or later) is installed,
the script runs `gh attestation verify` on the archive after the checksum, and installs nothing
unless it proves that this workflow built the archive from `rios0rios0/autoupdate` on a
GitHub-hosted runner.

`gh` reads the attestation from the `attestation.jsonl` published with the release, so it needs
no token and sends no request to the GitHub API. Every release from `1.10.0` on publishes that
file, and when it cannot be downloaded the script installs nothing, in every mode but `skip`,
unless `gh` holds a token to fetch the attestation from the API instead. Releases published
before the workflow attached the file, `1.9.0` among them, carry none, and for them `gh`
fetches the attestation from the API. The script lets it do that only with a token for
github.com, from `gh auth login` or `GH_TOKEN`: without one, `gh` would draw on the API's
anonymous limit of 60 requests an hour per address, which the jobs of a CI runner pool share. In
GitHub Actions, give the step `GH_TOKEN: ${{ github.token }}` for those releases, as the
[CI examples](#cicd-integration-cronjob) do.

`--attestation` (or `AUTOUPDATE_ATTESTATION`) sets what happens when the script cannot verify the
archive:

- `auto` (the default) warns and relies on the checksum alone when `gh` is missing or older than
  `2.51.0`, when a release older than `1.10.0` carries no `attestation.jsonl` and `gh` holds no
  token, and for a release older than `1.9.0` named with `--version`. The latest release is
  never exempted for its age; without a token, though, one older than `1.10.0` is installed on
  its checksum alone, which `require` refuses.
- `require` fails in each of those cases instead, before downloading the archive.
- `skip` never verifies the attestation.

#### Self-Update

From `1.10.0` on, `autoupdate self-update` verifies the release it installs as the script does. It
checks the archive's SHA-256 against the release's `checksums.txt` and the digest GitHub reports,
and then has `gh attestation verify` prove its build provenance: from the release's
`attestation.jsonl` with no token, or through the API when `gh` holds one. `AUTOUPDATE_ATTESTATION`
sets what happens when `gh` cannot verify the archive, with the values `--attestation` takes
above: `auto` warns and relies on the digests alone when `gh` is missing or older than `2.51.0`,
`require` refuses, and `skip` never verifies. A release from `1.10.0` on whose
`attestation.jsonl` cannot be downloaded is refused when `gh` holds no token, in `auto` too. An
archive `gh` does not verify is never installed, and every refusal leaves the running binary
untouched.

### Download with the GitHub CLI

Without the script, for example in CI, the [GitHub CLI](https://cli.github.com/) downloads the
latest release, `sha256sum` checks the archive against the release's `checksums.txt`, and
`gh attestation verify` checks its build provenance (pick the archive for your platform):

```bash
gh release download --repo rios0rios0/autoupdate --pattern 'autoupdate-*-linux-amd64.tar.gz' --pattern checksums.txt
sha256sum --check --ignore-missing checksums.txt
gh attestation verify autoupdate-*-linux-amd64.tar.gz --repo rios0rios0/autoupdate \
  --signer-workflow rios0rios0/pipelines/.github/workflows/go-binary.yaml --deny-self-hosted-runners
tar -xzf autoupdate-*-linux-amd64.tar.gz autoupdate
```

`gh` authenticates its requests, so they do not share the GitHub API's anonymous limit of 60
requests an hour per address; in GitHub Actions, give the step `GH_TOKEN: ${{ github.token }}`.

For a release that publishes `attestation.jsonl`, add `--pattern attestation.jsonl` to the
download and `--bundle attestation.jsonl` to `gh attestation verify`, which then reads the
attestation from that file rather than from the API.

### Download Pre-built Binaries

Download pre-built binaries from the [releases page](https://github.com/rios0rios0/autoupdate/releases),
and before running one, check its archive against the `checksums.txt` of its release and, from
`1.9.0` on, its build provenance with `gh attestation verify`, as above: with the release's
`attestation.jsonl` and `--bundle`, that needs no token.

## Configuration

### Configuration Layers

AutoUpdate folds four configuration sources, each overriding only the keys it declares:

| # | Layer | Where it comes from | May set |
|---|-------|---------------------|---------|
| 1 | **built-in defaults** | `configs/autoupdate.yaml`, compiled into the binary | updaters and behaviour |
| 2 | **published defaults** | the same file fetched from `main`, best effort | updaters and behaviour |
| 3 | **operator configuration** | `--config <path>`, else `~/.autoupdate.yaml` or `~/.config/autoupdate.yaml` | **everything** |
| 4 | **project configuration** | `.autoupdate.yaml` in the target repository | updaters, exclusions, cleanup |

Layer 1 always exists, so AutoUpdate knows every updater it supports with no configuration
and no network. Layer 2 lets a change reach an installed binary without a release; when it
cannot be fetched, the run says so and carries on. Layer 3 is the only one that may name a
credential, a `providers` list, or the aggregate branch prefix -- the other three decode
through a schema that has no field for them, so a target repository cannot hand AutoUpdate
credentials or aim its branch deletion.

The working directory is never searched for the operator's configuration. `autoupdate .`
runs with the target repository as the working directory, and that repository may carry its
own `.autoupdate.yaml`; reading it as the operator's configuration would substitute a
project's settings for the operator's rather than layering them.

Copy [`configs/autoupdate.example.yaml`](configs/autoupdate.example.yaml) to
`~/.config/autoupdate.yaml`, or pass your own with `--config`.

```yaml
providers:
  - type: github
    token: "${GITHUB_TOKEN}"
    organizations:
      - "my-org"

  - type: azuredevops
    token: "${AZURE_DEVOPS_PAT}"
    organizations:
      - "https://dev.azure.com/MyOrg"

  - type: gitlab
    token: "${GITLAB_TOKEN}"
    organizations:
      - "my-group"

# Number of repositories to process in parallel within an organization.
# Processing is I/O-bound (clone + remote API calls), so a small fan-out
# shortens large-organization runs significantly. Omit it (or set 0) to use
# the built-in default of 4; set 1 to process repositories sequentially. The
# --concurrency CLI flag overrides this value when provided.
concurrency: 4

# Skip specific repos globally without touching each project. Patterns
# are right-anchored against the canonical key:
#   - GitHub/GitLab: <org>/<repo>
#   - Azure DevOps:  <org>/<project>/<repo>
# Glob wildcards (*, ?, [...]) follow path.Match semantics and do not
# cross "/". A bare name matches the repo's trailing segment.
exclude_repos:
  - 'ContosoSecurity/frontend/opensearch-dashboards'  # exact ADO path
  - '*/oui'                                         # any org or org/project ending in /oui
  - 'rios0rios0/private-fork'                       # exact GitHub path

# Check the image pins of these Terragrunt files against the registry they are pulled
# from, so a pin only moves to a tag the registry holds -- see "Image Pins in Terragrunt
# Files". Credentials come from the Docker configuration, never from this file.
image_registries:
  - registry: 'registry.example.com'
    repositories: ['my-org/infrastructure']
    paths: ['environments/prod/**']

# Read the image references written under a pull-through cache's prefix on the registry
# the cache mirrors -- see "Pull-Through Caches".
image_mirrors:
  - prefix: 'mirror/dockerhub'
    registry: 'docker.io'

# Send the upgrades to some files to a pull request of their own, apart from the
# rest of the repository's -- see "Separate Pull Requests".
separate_pull_requests:
  - name: 'environments'
    paths: ['environments/**']
    repositories: ['my-org/infrastructure']

# The updaters section is optional. All 10 updaters (terraform, golang, python,
# javascript, dart, ruby, java, csharp, pipeline, dockerfile) are enabled by default.
# The binary ships those defaults; the copy published on `main` is fetched on top of them
# when it is reachable, and an unreachable network changes nothing.
# Only specify what you want to change:
updaters:
  terraform:
    auto_complete: true
  python:
    enabled: false

# Go major migrations are prepared by default. The notice contains a link to
# open a pull request for the mechanical migration branch. A branch that falls
# behind its base is rebuilt on top of it, unless its pull request is open or
# somebody has added commits to it.
#prepare_major_migrations: false
```

### Per-Repository Configuration (`.autoupdate.yaml`)

Drop a `.autoupdate.yaml` in the **target repository's root** to change how that project is
updated, without touching your own configuration. It is the last
[configuration layer](#configuration-layers), and it is honoured in both `autoupdate run`
(read via the provider API on the default branch) and `autoupdate .` (read from disk).

The simplest use is still opting out entirely:

```yaml
# .autoupdate.yaml in the target repo
skip: true
reason: 'fork of upstream; rebase manually before any update'
```

The `reason` is optional but is logged when the skip fires, so reviewers can tell at a
glance why a repository is being passed over. Use it for forks you maintain by hand, frozen
branches, or any project where automated PRs would create more work than they save.

The same file can also adjust the settings the project is updated under:

```yaml
# .autoupdate.yaml in the target repo
updaters:
  golang:
    enabled: false      # this project pins its Go modules by hand
exclude_forks: true     # ...and excludes itself if it is ever forked
cleanup_stale_branches: false
allow_major_updates: false   # this one reviews majors by hand
prepare_major_migrations: false # this one wants notices without migration branches
separate_pull_requests:      # ...and reviews its deployments apart from its modules
  - name: 'environments'
    paths: ['environments/**']
```

| Key | Purpose |
|-----|---------|
| `skip`, `reason` | Opt out entirely, with an explanation for the log |
| `updaters` | Per-updater `enabled`, `auto_complete`, `target_branch` |
| `exclude_repos`, `exclude_forks`, `exclude_archived` | Let the repository exclude *itself* |
| `cleanup_stale_branches` | Only `false`, to keep this project's dated branches. An enable here would arrive after `--skip-cleanup` had been applied and would override it |
| `allow_major_updates` | Either direction. On by default; set `false` to hold this repository on its current major line. Honoured by every updater |
| `prepare_major_migrations` | Either direction. On by default; set `false` to report Go major migrations without creating their mechanical migration branches |
| `separate_pull_requests` | Replaces your list for this repository, and `[]` turns the split off. An entry it cannot use is ignored with a warning |

And the keys it may **not** set, which are reported and ignored when a repository tries:

| Key | Why it is yours alone |
|-----|------------------------|
| `providers` | Which repositories are scanned, and which servers are talked to, is not a repository's to decide |
| `github_access_token`, `gitlab_access_token`, `azure_devops_access_token`, `gpg_key_path`, `gpg_key_passphrase` | A repository handing AutoUpdate a credential — or a *path* to read one from — is a credential it chose |
| `aggregate_branch_prefix` | The prefix decides which branches stale-branch cleanup **deletes**, and whose pull requests it closes |
| `concurrency` | The fan-out is decided per organization, before any repository's own file has been read |
| `image_registries` | The registry check sends your registry credentials, so which hosts it talks to -- and whether it runs -- is not a repository's to decide |
| `image_mirrors` | It decides which registry a mirrored image reference is read from, and so which hosts the run asks about a repository's pins |

This is not a trust check that runs at the right moment: the three non-operator layers
decode through a struct that has no field for those keys, so there is nowhere for them to
land.

### Changelog Formats

AutoUpdate records what it changed in the target repository's changelog, and
picks the format from what that repository itself commits. Nothing has to be
configured on the AutoUpdate side.

**Keep a Changelog (default).** The entries are inserted into the
`## [Unreleased]` / `### Changed` section of `CHANGELOG.md`. A repository
without a `CHANGELOG.md` simply gets no changelog change.

**chlog.** [chlog](https://github.com/luizjhonata/chlog) replaces the shared
`CHANGELOG.md` with one small YAML file per change under `.changes/unreleased/`,
which is what removes changelog merge conflicts between concurrent pull
requests. Editing `[Unreleased]` in such a repository would put automated pull
requests straight back into conflict, so AutoUpdate writes a fragment instead
and leaves `CHANGELOG.md` alone:

```yaml
# .changes/unreleased/1748359200-a1b2.yaml
kind: 'Changed'
body: 'changed the Go module `github.com/spf13/cobra` from `v1.8.0` to `v1.9.1`'
time: '2026-07-29T14:30:00Z'
```

A repository is treated as a chlog user when it commits a `.chlog.yaml` (or
`.chlog.yml`), or when it merely carries a `.changes/unreleased/` directory --
chlog works without a configuration file. When the file is present, its
`changesDir`, `unreleasedDir` and `kinds` are honored, so a project that
renamed its directories or its `Changed` label still gets valid fragments. The
`chlog merge` step later compiles them into the changelog as usual.

**Every dependency is named, once, at the version the release ships.** Each run
names what it moved, with the version on both sides, at most five dependencies
to a line:

```markdown
- changed the Go version from `1.26.0` to `1.27.1`
- changed the Go modules `github.com/spf13/cobra` from `v1.8.0` to `v1.10.2` and `golang.org/x/mod` from `v0.20.0` to `v0.21.0`
```

AutoUpdate runs unattended and on a schedule, so a dependency it named yesterday
is usually still pending when it moves again. It is then updated where it
already is -- `from` stays the version the last release shipped, `to` becomes the
new one -- instead of being named a second time, in a bullet under
`[Unreleased]` and in a fragment under `.changes/unreleased/` alike; a rewritten
fragment keeps its file and its timestamp. Only the dependencies the run moved
are touched. A sentence written by hand is never rewritten, and neither is a
fragment carrying a key AutoUpdate does not write, such as `breaking`.

Lines name the dependencies the repository declares -- every `go.mod`
requirement, `// indirect` ones included -- not transitive packages that only a
lockfile lists. A run that moved only those writes no line, unless nothing is
pending at all: then it writes one summary sentence, so the pull request still
carries a changelog change. A manifest that cannot be read falls back to a
generic sentence rather than dropping the entry, and any other entry the
repository already records as pending is never written a second time.

What a line names, per ecosystem, alongside the language's own version pin:

| Ecosystem | Named dependencies |
|---|---|
| Go | every `go.mod` requirement, `// indirect` included |
| Python | the `requirements.txt` pins (pip), or the versions `pdm.lock` resolves for the packages `pyproject.toml` declares (PDM) |
| Dart / Flutter | the direct dependencies `pubspec.lock` resolves, or the `pubspec.yaml` constraints when no lock is committed |
| Ruby | the gems the Gemfile names, at the versions `Gemfile.lock` resolves |
| Java | the artifacts `pom.xml` declares (Maven); the wrapper version (Gradle) |
| JavaScript | the packages `package.json` declares, at the versions `package-lock.json`, `pnpm-lock.yaml` or `yarn.lock` (Classic or Berry) resolves |
| C# | the `PackageReference` / `PackageVersion` versions of every project and `Directory.Packages.props` |
| Terraform, Dockerfile, pipelines | every module, chart, image, runtime and action the run moved |

Both formats work in every ecosystem and in both local and batch mode.

### Token Resolution

Tokens support three formats:

- **Inline**: `token: "ghp_abc123"`
- **Environment variable**: `token: "${GITHUB_TOKEN}"` (expanded at runtime)
- **File path**: `token: "/run/secrets/github_token"` (read from file if path exists)

`autoupdate run` authenticates with the tokens its configuration names -- every provider needs
`providers[].token` -- and never asks the `gh` or `az` CLI for one. That fallback belongs to
`autoupdate .`, which needs no configuration; see [Authentication](#authentication).

## Usage

### Standalone Local Mode

Update a single local repository directly -- no config file needed. The provider is auto-detected from the `origin` remote URL:

```bash
# Update the current directory
autoupdate .

# Update a specific path
autoupdate /path/to/repo

# Dry run -- preview what would happen
autoupdate --dry-run .

# Use an explicit token (overrides the environment variables and the gh/az CLI)
autoupdate --token ghp_abc123 .
```

`autoupdate .` upgrades every ecosystem the checkout uses, the way `autoupdate run` upgrades the
same repository. The checkout's primary language -- the first one langforge reads in it -- keeps
its dedicated local upgrade when it has one (Go, JavaScript, Python and Dart do). Every other
ecosystem the checkout holds, found on disk and below the root too (Terraform kept in stack
directories, a Go module of tests, a Dockerfile, a CI pipeline), is upgraded by the updater
`autoupdate run` uses for it. `updaters.<name>.enabled: false` turns an ecosystem off here as it
does there.

| The checkout holds | Branch | Pull request |
|--------------------|--------|--------------|
| Only its primary language's ecosystem, which has a dedicated upgrade | That upgrade's own branch | That upgrade's own |
| Anything else: more than one ecosystem, or only ecosystems without a dedicated upgrade | `chore/autoupdate-YYYY-MM-DD`, as in batch mode | One, naming every updater that changed something |

When a dedicated upgrade and other ecosystems both apply, the dedicated upgrade commits first and
the others follow as a second commit on the same branch. An updater that fails costs only its own
changes; the others are kept, and files git ignores (caches, build output, an `.env`) are never
touched. When the package manager of a JavaScript project fails, the run still opens the pull
request for everything else that changed, and then exits non-zero. A pull request already open from
today's branch makes the run stop, as in batch mode.

> The `local` subcommand was removed in `1.0.0`. `autoupdate local` still works, hidden and
> deprecated, so that the word is not silently read as a path -- but it warns and will go.
> `autoupdate` with no arguments prints help.

#### Authentication

`autoupdate .` authenticates with the first token it finds, in this order:

1. `--token`.
2. The forge's environment variables, in the order the table lists them.
3. The forge's own CLI, when you are signed in to it: `gh auth token --hostname github.com` for
   GitHub, and `az account get-access-token` for Azure DevOps, issued in the Microsoft Entra
   tenant of the organization `origin` names. GitLab has none, because `glab` cannot print a
   token.

| Provider     | Environment variables                             | CLI fallback          |
|--------------|---------------------------------------------------|-----------------------|
| GitHub       | `GH_TOKEN`, then `GITHUB_TOKEN`                   | `gh` (`gh auth login`) |
| Azure DevOps | `AZURE_DEVOPS_EXT_PAT`, then `SYSTEM_ACCESSTOKEN` | `az` (`az login`)     |
| GitLab       | `GITLAB_TOKEN`, then `GL_TOKEN`                   | none                  |

A `GH_TOKEN` or `GITHUB_TOKEN` is not used while `GITHUB_SERVER_URL`, `GITHUB_API_URL` or a `*.ghe.com` `GH_HOST` names another GitHub server.
A `GITLAB_TOKEN` or `GL_TOKEN` is not used while a variable names a GitLab server other than
gitlab.com: glab's `GITLAB_HOST`, `GITLAB_URI`, `GL_HOST`, `GITLAB_API_HOST` and `GITLAB_REPO`,
semantic-release's `GL_URL` and `GITLAB_URL`, Lerna's `GL_API_URL`, Terraform's `GITLAB_BASE_URL`,
or a GitLab CI job's `CI_SERVER_URL`, `CI_SERVER_HOST`, `CI_SERVER_FQDN` and `CI_API_V4_URL`. The
token belongs to that server, so pass `--token` for a gitlab.com repository. In batch mode, a GitLab
CI job's `CI_JOB_TOKEN` is only sent to the server the job's own `CI_SERVER_*` variables name, and
not at all when they are missing or disagree. An
`origin` on a self-managed GitLab server is refused, even with `--token`: autoupdate's GitLab
provider only talks to gitlab.com, so it could open no merge request there and would send your
token to gitlab.com. An SSH alias counts as gitlab.com when your SSH client configuration gives
it `HostName gitlab.com`, or `HostName altssh.gitlab.com`, where GitLab serves SSH on port 443 for
networks that block port 22.

The run logs which source it used, never the token. When no source has one, it stops before it
touches the repository and lists every source it tried; a dry run only warns. A project type
`autoupdate .` has no upgrade for stops before any source is asked. The token for the API is
asked for again right before the pull request is opened, so a CLI token that expired during a
long upgrade is replaced rather than used.

A token the CLI issued is only sent to the forge's API, to open the pull request. git itself --
the HTTPS push to `origin`, and the credentials the upgrade scripts fetch private dependencies
with -- only ever receives `--token` or the environment variable: `origin` is matched to a forge
by its URL, so a remote whose URL merely contains `github.com` would otherwise receive your
token. With nothing but a CLI sign-in, every URL a push to `origin` may use therefore has to be
SSH (below): its `url`, any second `url`, and its `pushurl`, which is where the push goes when
there is one. An `origin` with any HTTPS URL needs `--token` or the environment variable, and the
run says so before it changes anything. To hand it the CLI's token yourself:

```bash
GH_TOKEN="$(gh auth token)" autoupdate .
```

When `origin` is an SSH remote (`git@...`), the push authenticates with the SSH agent (`SSH_AUTH_SOCK`) and honours your SSH client configuration, although autoupdate never runs the `ssh` binary:

- **Host aliases.** The `HostName`, `Port`, `IdentityFile` and `IdentitiesOnly` of a host alias in `~/.ssh/config` or `/etc/ssh/ssh_config` apply, so a remote such as `git@github.com-work:org/repo.git` pushes with that alias's key.
- **Host keys.** Hosts are verified against `SSH_KNOWN_HOSTS`, or `~/.ssh/known_hosts` and `/etc/ssh/ssh_known_hosts`, and the server is asked only for the host key types those files record.
- **WSL.** The Windows profiles' `known_hosts` are read too and, when git runs Windows' `ssh.exe` (for example through `core.sshCommand = ssh.exe`), so is the Windows profile's `.ssh/config`. Keys held by a Windows agent still have to be bridged to a Unix socket, as [AutoBump's guide](https://github.com/rios0rios0/autobump#ssh-authentication-on-wsl) shows.

### Batch Mode (Config-Driven)

Discover and update all repositories across providers using a config file:

```bash
# Run all configured providers and updaters
autoupdate run

# Dry run -- preview what would happen
autoupdate run --dry-run

# Only process GitHub repos
autoupdate run --provider github

# Only process a specific organization
autoupdate run --provider github --org my-org

# Only run the Terraform updater
autoupdate run --updater terraform

# Only process the second of four shards of each organization (one per parallel CI job)
autoupdate run --shard 2/4

# Verbose logging
autoupdate run -v
```

#### Separate Pull Requests

A run opens one pull request per repository, with every upgrade in it. Some files are better
reviewed on their own -- the files that deploy, say, apart from the modules they deploy -- and
`separate_pull_requests` sends the upgrades to them to a pull request of their own:

```yaml
separate_pull_requests:
  - name: 'environments'                     # names the branch and the pull request
    paths: ['environments/**']               # `*` stays in one directory, `**` spans any number
    repositories: ['my-org/infrastructure']  # optional: right-anchored patterns, as in exclude_repos
```

The repository then gets two pull requests: one from `chore/autoupdate-YYYY-MM-DD` with the upgrades
to every other file, and one from `chore/autoupdate-environments-YYYY-MM-DD` with the upgrades under
`environments/`, its title ending in `in environments`. Every entry that applies to a repository adds
one more, up to 10.

- **Which upgrades move.** Only the updaters that find the files they rewrite by walking the
  repository can leave some of them alone: Terraform (module refs and image pins), Dockerfile and
  the CI/CD pipelines. A package manager upgrades a whole project at a time -- a manifest and the
  lockfile resolved from it -- so the Go, Python, JavaScript, Dart, Ruby, Java and C# upgrades stay
  in the main pull request, wherever the project lives. A repository none of the three updaters
  applies to gets its one pull request, exactly as without the setting.
- **Patterns match whole paths.** `environments/**` is every file under `environments`;
  `environments` alone is only a file of that name, and a run that finds it names a directory warns.
  When two entries match the same file, the first one in the list takes it, so every upgrade goes to
  exactly one pull request. Before a separate pull request is pushed, the files it would change are
  checked against its entry (the changelog aside), and it is not opened if one falls outside.
- **Names** are lowercase letters and digits joined by single `-`, `_` or `.`, at most 40
  characters, and unique. They become part of a branch name, and Azure DevOps compares branch names
  without regard to case.
- **Each pull request stands on its own.** One already open today is left alone while the others
  are opened, one that fails does not stop the next, and stale-branch cleanup removes yesterday's
  branches of all of them, as it does the main one's. Auto-complete is decided by the updaters whose
  upgrades the pull request carries.
- **The changelog.** Each pull request records its own upgrades. With a Keep a Changelog
  `CHANGELOG.md`, both add lines to `[Unreleased]`, so the one merged second may need a rebase; a
  pull request still open is rebuilt from the base by the next run anyway. chlog fragments never
  conflict.
- **Where to set it.** Your configuration, or a repository's own `.autoupdate.yaml`, which replaces
  your list for that repository. An unusable entry in your configuration stops the run, so a typo
  never quietly folds the upgrades back into one pull request; in a repository's file it is ignored
  with a warning. Your configuration is read strictly, so a release of AutoUpdate older than this
  setting refuses it there, while it ignores it in a repository's file and opens one pull request.
- **Standalone mode** (`autoupdate .`) always opens one pull request.

#### Disk and Memory Footprint

Each repository gets one working directory under the system temporary directory (`$TMPDIR`,
`/tmp` by default), named `autoupdate-batch-*`. The clone lives there, and so does everything
the updaters' package managers write outside it:

- the npm, pnpm, Yarn and corepack caches
- the pip and PDM caches
- the Gradle home and the Maven local repository
- the pub cache, NuGet packages and installed gems
- every temporary file the upgrade scripts create

That directory is deleted as soon as AutoUpdate is done with the repository, whether a pull
request was opened, nothing needed upgrading, or something failed. A run therefore holds at
most a few repositories' worth on disk (one per `concurrency` slot), however many
repositories it covers, and a run that is killed before it can clean up is cleaned up by the
next run on the same machine.

The Go module and build caches, including any toolchain `GOTOOLCHAIN` downloads, are the
exception: a run shares them between all its repositories, in one directory named
`autoupdate-cache-*` beside the working directories. They are what Go repositories have most
in common, and downloading every module and compiling every dependency again for each
repository made a run over many Go services several times slower. The shared cache bounds
itself instead: once a repository is done, the cache is emptied if the filesystem it lives on
has less than 10 GiB free (or a tenth of a disk smaller than 100 GiB), after any Go command
still using it has finished, and it is deleted when the run ends. A run renews the cache every
minute while it lasts, so another run on the same machine never takes it for a leftover, while
the cache of a killed run is cleaned up by the next one like a working directory. On a platform where the free
space cannot be read, the Go caches stay in each repository's directory.

No process outlives its repository either. Gradle runs with `--no-daemon`, because a Gradle
daemon and the Kotlin compile daemon it starts otherwise stay resident for hours, about a
gigabyte per repository with Kotlin build logic. MSBuild's node reuse is turned off. And only one
Gradle or Maven build runs at a time across the run, since each takes a few gigabytes of memory;
repositories of other ecosystems keep being processed meanwhile.

Go builds are limited the same way, to what the machine has room for: one per 4 GiB of the
memory AutoUpdate may use, at most one per CPU and never fewer than one. Applying the Go updater
type-checks every module it upgrades, and the Go command already compiles one package per CPU,
so a second build beside the first gains little on a small machine and needs twice the memory,
while one build after another finds the dependencies the earlier one compiled in the shared cache.
On Linux the memory is read from the control group AutoUpdate runs in when that is lower than the
machine's, which is how CI agents and containers size a job; where it cannot be read, one Go
build runs at a time.

Your configuration is still read from where you keep it: `~/.npmrc`, `~/.m2/settings.xml`,
`pip.conf`, `NuGet.Config`, `~/.bundle/config`, `.netrc` and `go env -w` are untouched, and
`~/.gradle/gradle.properties` and its init scripts are linked into each repository's Gradle
home.

The trade-off is that repositories other than Go ones no longer share a download cache, so
each one downloads its own dependencies. If the temporary directory is memory-backed (`df -h /tmp` reports
`tmpfs`), point `TMPDIR` at a directory on disk before running AutoUpdate, or every clone
and cache counts against RAM. Standalone mode (`autoupdate .`) is unaffected: it upgrades
your own checkout once, with your own caches.

### CI/CD Integration (Cronjob)

`autoupdate run` exits non-zero when anything failed, so the scheduled job turns red instead of
hiding a broken repository. A failing repository does not stop the others: the run processes every
repository, then lists each failure at the end of its log.

```yaml
# GitHub Actions example
name: Dependency Updates
on:
  schedule:
    - cron: '0 6 * * 1-5'  # Weekdays at 6 AM

jobs:
  update:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - name: 'Download Autoupdate'
        run: curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --install-dir .
        env:
          GH_TOKEN: ${{ github.token }}  # lets install.sh verify a release without attestation.jsonl
      - run: ./autoupdate run
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

```yaml
# Azure Pipelines example
schedules:
  - cron: "0 6 * * 1"
    displayName: Weekly dependency check
    branches:
      include:
        - main

steps:
  - script: curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --install-dir .
    displayName: 'Download Autoupdate'
  - script: ./autoupdate run
    env:
      AZURE_DEVOPS_PAT: $(System.AccessToken)
```

### Splitting a Run Across Parallel CI Jobs

A run over a large organization can outgrow a CI job's time limit, and more `concurrency` on the
same machine shortens it little: Go builds are sized to the machine's memory (see
[Disk and Memory Footprint](#disk-and-memory-footprint)), so a small agent runs them one at a
time however many repositories are in flight. What scales is more machines. With
`--shard <index>/<total>`, every job runs the same command and configuration with its own index,
counted from 1, and processes only its slice of each organization.

Each job lists the organization's repositories, drops the excluded ones, sorts the rest by
`<org>/<repo>` (`<org>/<project>/<repo>` on Azure DevOps) and deals them out round-robin: the
first to shard 1, the second to shard 2, and so on. So the jobs agree on the split without
talking to each other, every repository is processed by exactly one of them, and every shard
gets an even slice of each project rather than whole projects. A shard left with nothing (more
shards than repositories) succeeds without processing anything, and each job's `Run complete`
line counts its own shard. A value that names no shard, such as `0/4` or `2`, stops the command
with an error before anything runs; leave the flag out to process everything.

A shard only helps on a job and a machine of its own: shards sharing one machine compete for
its memory and CPUs, and each one sizes its builds as though it had the machine to itself.

```yaml
# Azure Pipelines: four parallel jobs, one shard each
jobs:
  - job: update
    strategy:
      parallel: 4
    steps:
      - script: curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --install-dir .
        displayName: 'Download Autoupdate'
      - script: ./autoupdate run --shard "$(System.JobPositionInPhase)/$(System.TotalJobsInPhase)"
        env:
          AZURE_DEVOPS_PAT: $(System.AccessToken)
```

```yaml
# GitHub Actions: a matrix of four shards
jobs:
  update:
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false  # one shard failing must not cancel the others
      matrix:
        shard: [1, 2, 3, 4]
    steps:
      - uses: actions/checkout@v4
      - name: 'Download Autoupdate'
        run: curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --install-dir .
        env:
          GH_TOKEN: ${{ github.token }}  # lets install.sh verify a release without attestation.jsonl
      - run: ./autoupdate run --shard "${{ matrix.shard }}/4"
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
```

```yaml
# GitLab CI: four parallel jobs, one shard each
update:
  parallel: 4
  script:
    - curl -fsSL https://raw.githubusercontent.com/rios0rios0/autoupdate/main/install.sh | sh -s -- --install-dir .
    - ./autoupdate run --shard "${CI_NODE_INDEX}/${CI_NODE_TOTAL}"
```

## Command Reference

### Global Flags

| Flag        | Short | Description                                              |
|-------------|-------|----------------------------------------------------------|
| `--config`  | `-c`  | Path to config file (auto-detected)                      |
| `--token`   |       | Auth token for the Git provider (overrides the environment variables and the `gh`/`az` CLI) |
| `--dry-run` |       | Preview changes without applying                         |
| `--verbose` | `-v`  | Enable verbose output                                    |
| `--skip-cleanup` |  | Keep the dated branches from previous runs instead of deleting them and closing their PRs |

### `autoupdate [path]`

Standalone local mode -- update a single repository in place. Exits non-zero when the update fails.

### `autoupdate run`

Batch mode -- discover and update repositories using a config file. A repository that fails does not
stop the others: once every repository has been processed, the run lists each failure -- the
repository (or the organization or provider it could not reach) and its error -- and exits non-zero.

| Flag            | Description                                                       |
|-----------------|------------------------------------------------------------------|
| `--provider`    | Only process this provider (github/gitlab/azuredevops)           |
| `--org`         | Only process this organization/group                             |
| `--updater`     | Only run this updater (terraform, golang, python, javascript, dart, ruby, java, csharp, pipeline, dockerfile) |
| `--concurrency` | Repositories processed in parallel (default 4; 1 = sequential)   |
| `--shard`       | Only process shard `<index>/<total>` of each organization's repositories, counted from 1 (e.g. `2/4`), to split a run across parallel CI jobs -- see [Splitting a Run Across Parallel CI Jobs](#splitting-a-run-across-parallel-ci-jobs) |

## Contributing

Contributions are welcome. See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

## License

MIT License - see [LICENSE](LICENSE) for details.
