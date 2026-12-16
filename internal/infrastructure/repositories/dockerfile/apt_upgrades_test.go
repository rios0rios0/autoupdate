package dockerfile_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/ulikunitz/xz"

	"github.com/rios0rios0/autoupdate/internal/domain/entities"
	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/dockerfile"
)

const (
	vendorURI     = "https://packages.example.com/debian"
	otherURI      = "https://mirror.example.org/debian"
	debianURI     = "https://deb.debian.org/debian"
	securityURI   = "https://deb.debian.org/debian-security"
	unknownBase   = "FROM registry.example.com/team/base:1.0\n"
	vendorEcho    = `echo "deb [arch=$(dpkg --print-architecture)] ` + vendorURI + ` bookworm stable" > /etc/apt/sources.list.d/vendor.list`
	otherEcho     = `echo "deb ` + otherURI + ` bookworm stable" > /etc/apt/sources.list.d/other.list`
	toolOld       = "5:1.9.0-1~debian.12~bookworm"
	toolCommon    = "5:1.10.2-1~debian.12~bookworm"
	toolAMD64Only = "5:1.11.0-1~debian.12~bookworm"
)

// aptRepositoryFake serves the files of apt repositories from memory: each
// suite's InRelease, listing the checksum of every index, and the indexes
// themselves, compressed as the test asks.
type aptRepositoryFake struct {
	files   map[string][]byte
	fetched []string
}

// aptIndex is one component and architecture of a suite: its packages and
// the compression it is served in.
type aptIndex struct {
	component, arch, suffix string
	packages                map[string][]string
}

func newAptRepositoryFake() *aptRepositoryFake {
	return &aptRepositoryFake{files: map[string][]byte{}}
}

func (f *aptRepositoryFake) addSuite(t *testing.T, uri, suite string, indexes ...aptIndex) {
	t.Helper()

	var release strings.Builder
	release.WriteString("Suite: " + suite + "\nSHA256:\n")
	for _, index := range indexes {
		path := index.component + "/binary-" + index.arch + "/Packages" + index.suffix
		data := compressIndex(t, renderPackages(index.packages), index.suffix)
		sum := sha256.Sum256(data)
		fmt.Fprintf(&release, " %s %d %s\n", hex.EncodeToString(sum[:]), len(data), path)
		f.files[uri+"/dists/"+suite+"/"+path] = data
	}
	f.files[uri+"/dists/"+suite+"/InRelease"] = []byte(release.String())
}

func (f *aptRepositoryFake) fetch(_ context.Context, url string) (io.ReadCloser, error) {
	f.fetched = append(f.fetched, url)
	data, found := f.files[url]
	if !found {
		return nil, fmt.Errorf("%s: %w", url, dockerfile.ErrAptNotFound)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func renderPackages(packages map[string][]string) []byte {
	names := make([]string, 0, len(packages))
	for name := range packages {
		names = append(names, name)
	}
	sort.Strings(names)

	var out strings.Builder
	for _, name := range names {
		for _, version := range packages[name] {
			fmt.Fprintf(&out, "Package: %s\nVersion: %s\nArchitecture: any\nDescription: a fixture\n\n", name, version)
		}
	}
	return []byte(out.String())
}

func compressIndex(t *testing.T, data []byte, suffix string) []byte {
	t.Helper()

	var buffer bytes.Buffer
	switch suffix {
	case ".gz":
		writer := gzip.NewWriter(&buffer)
		_, err := writer.Write(data)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
	case ".xz":
		writer, err := xz.NewWriter(&buffer)
		require.NoError(t, err)
		_, err = writer.Write(data)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
	default:
		return data
	}
	return buffer.Bytes()
}

// vendorIndexes publishes the tool for both architectures, with a newer
// release built for amd64 only.
func vendorIndexes(suffix string) []aptIndex {
	return []aptIndex{
		{component: "stable", arch: "amd64", suffix: suffix, packages: map[string][]string{
			"tool": {toolOld, toolCommon, toolAMD64Only},
		}},
		{component: "stable", arch: "arm64", suffix: suffix, packages: map[string][]string{
			"tool": {toolOld, toolCommon},
		}},
	}
}

// TestDetermineAptUpgrades is sequential because it overrides a package-level
// function variable.
//
//nolint:paralleltest // package-level fetch function is overridden
func TestDetermineAptUpgrades(t *testing.T) {
	ctx := context.Background()

	t.Run("should move a pin to the newest version published for every architecture", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " \\\n && apt-get install -y \\\n    tool=" + toolOld + " \\\n    curl\n"

		// when
		upgrades, changed := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, toolCommon, upgrades[0].To)
		assert.Equal(t, vendorURI+" bookworm", upgrades[0].Source)
		assert.Equal(t, strings.Replace(content, toolOld, toolCommon, 1), changed["Dockerfile"])
	})

	t.Run("should rewrite only the default of the ARG a pin reads", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".xz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "ARG TOOL_VERSION=" + toolOld + "\n" +
			"RUN " + vendorEcho + " && apt-get install -y tool=${TOOL_VERSION}\n"

		// when
		upgrades, changed := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, strings.Replace(content, "ARG TOOL_VERSION="+toolOld, "ARG TOOL_VERSION="+toolCommon, 1),
			changed["Dockerfile"])
	})

	t.Run("should skip a pin whose version two sources publish", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		repository.addSuite(t, otherURI, "bookworm", vendorIndexes(".gz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && " + otherEcho + " && apt-get install -y tool=" + toolOld + "\n"

		// when
		upgrades, changed := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		assert.Empty(t, upgrades)
		assert.Empty(t, changed)
	})

	t.Run("should skip a pin no source publishes when the base image is not certain", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y tool=5:1.0.0-1\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		assert.Empty(t, upgrades)
	})

	t.Run("should move a pin the base distribution's archive no longer lists", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		archive := func(pkg, version string) []aptIndex {
			return []aptIndex{
				{component: "main", arch: "amd64", suffix: ".xz", packages: map[string][]string{pkg: {version}}},
				{component: "main", arch: "arm64", suffix: ".xz", packages: map[string][]string{pkg: {version}}},
			}
		}
		repository.addSuite(t, debianURI, "bookworm", archive("curl", "7.88.1-10+deb12u12")...)
		repository.addSuite(t, debianURI, "bookworm-updates", archive("tzdata", "2025b-0+deb12u2")...)
		repository.addSuite(t, securityURI, "bookworm-security", archive("curl", "7.88.1-10+deb12u14")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := "FROM debian:bookworm-slim\nRUN apt-get update && apt-get install -y curl=7.88.1-10+deb12u5\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, "7.88.1-10+deb12u14", upgrades[0].To)
		assert.Equal(t, "the bookworm Debian archive", upgrades[0].Source)
	})

	t.Run("should keep the major when majors are refused or held", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		indexes := []aptIndex{
			{component: "stable", arch: "amd64", suffix: ".gz", packages: map[string][]string{
				"tool": {"1.0.0-1", "1.4.0-1", "2.0.0-1"}, "other": {"1.0.0-1", "1.4.0-1", "2.0.0-1"},
			}},
			{component: "stable", arch: "arm64", suffix: ".gz", packages: map[string][]string{
				"tool": {"1.0.0-1", "1.4.0-1", "2.0.0-1"}, "other": {"1.0.0-1", "1.4.0-1", "2.0.0-1"},
			}},
		}
		repository.addSuite(t, vendorURI, "bookworm", indexes...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y \\\n" +
			"    # autoupdate:hold-major\n    tool=1.0.0-1 \\\n    other=1.0.0-1\n"
		files := map[string]string{"Dockerfile": content}

		// when
		allowed, _ := dockerfile.DetermineAptUpgrades(ctx, files, true)
		refused, _ := dockerfile.DetermineAptUpgrades(ctx, files, false)

		// then
		require.Len(t, allowed, 2)
		assert.Equal(t, "1.4.0-1", allowed[0].To)
		assert.Equal(t, "2.0.0-1", allowed[1].To)
		require.Len(t, refused, 2)
		assert.Equal(t, "1.4.0-1", refused[1].To)
	})

	t.Run("should not move a finished release to a pre-release", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		published := map[string][]string{
			"tool":  {"1.9.0-1", "1.9.1-1", "1.10.0~rc1-1", "2.0.0~beta1-1"},
			"other": {"1.10.0~rc1-1", "1.10.0~rc2-1", "1.10.0-1"},
		}
		indexes := []aptIndex{
			{component: "stable", arch: "amd64", suffix: ".gz", packages: published},
			{component: "stable", arch: "arm64", suffix: ".gz", packages: published},
		}
		repository.addSuite(t, vendorURI, "bookworm", indexes...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y \\\n" +
			"    tool=1.9.0-1 \\\n    other=1.10.0~rc1-1\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 2)
		assert.Equal(t, "1.9.1-1", upgrades[0].To)
		assert.Equal(t, "1.10.0-1", upgrades[1].To)
	})

	t.Run("should leave a held pin and a pin ahead of its source alone", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y tool=" + toolOld + " # autoupdate:hold\n" +
			"RUN apt-get install -y tool=" + toolAMD64Only + "\n"

		// when
		upgrades, changed := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		assert.Empty(t, upgrades)
		assert.Empty(t, changed)
	})

	t.Run("should skip a pin whose index does not match its checksum", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes("")...)
		path := vendorURI + "/dists/bookworm/stable/binary-arm64/Packages"
		repository.files[path] = bytes.Replace(repository.files[path], []byte(toolCommon), []byte(toolAMD64Only), 1)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y tool=" + toolOld + "\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		assert.Empty(t, upgrades)
	})

	t.Run("should fall back to the next listed index when one is not served", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", append(vendorIndexes(".xz"), vendorIndexes(".gz")...)...)
		delete(repository.files, vendorURI+"/dists/bookworm/stable/binary-arm64/Packages.xz")
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y tool=" + toolOld + "\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, toolCommon, upgrades[0].To)
		assert.Contains(t, repository.fetched, vendorURI+"/dists/bookworm/stable/binary-arm64/Packages.gz")
	})

	t.Run("should read a suite's Release when it has no InRelease", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		inRelease := vendorURI + "/dists/bookworm/InRelease"
		repository.files[vendorURI+"/dists/bookworm/Release"] = repository.files[inRelease]
		delete(repository.files, inRelease)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		content := unknownBase + "RUN " + vendorEcho + " && apt-get install -y tool=" + toolOld + "\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, toolCommon, upgrades[0].To)
	})

	t.Run("should honour a literal architecture list on the source", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		echo := `echo "deb [arch=amd64] ` + vendorURI + ` bookworm stable" > /etc/apt/sources.list.d/vendor.list`
		content := unknownBase + "RUN " + echo + " && apt-get install -y tool=" + toolOld + "\n"

		// when
		upgrades, _ := dockerfile.DetermineAptUpgrades(ctx, map[string]string{"Dockerfile": content}, true)

		// then
		require.Len(t, upgrades, 1)
		assert.Equal(t, toolAMD64Only, upgrades[0].To)
	})
}

// TestApplyUpdatesMovesAptPins is sequential because it overrides a
// package-level function variable.
//
//nolint:paralleltest // package-level fetch function is overridden
func TestApplyUpdatesMovesAptPins(t *testing.T) {
	t.Run("should write the new version and describe it in the pull request", func(t *testing.T) {
		// given
		repository := newAptRepositoryFake()
		repository.addSuite(t, vendorURI, "bookworm", vendorIndexes(".gz")...)
		defer dockerfile.SetAptFetchFunc(repository.fetch)()
		repoDir := t.TempDir()
		content := "FROM ghcr.io/example/app:1.0\nRUN " + vendorEcho + " && apt-get install -y tool=" + toolOld + "\n"
		require.NoError(t, os.WriteFile(filepath.Join(repoDir, "Dockerfile"), []byte(content), 0o600))
		updater := &dockerfile.UpdaterRepository{}

		// when
		result, err := updater.ApplyUpdates(
			context.Background(), repoDir, nil, entities.Repository{}, entities.UpdateOptions{AllowMajorUpdates: true},
		)

		// then
		require.NoError(t, err)
		written, readErr := os.ReadFile(filepath.Join(repoDir, "Dockerfile"))
		require.NoError(t, readErr)
		assert.Equal(t, strings.Replace(content, toolOld, toolCommon, 1), string(written))
		assert.Equal(t, "chore/upgrade-tool-5-1.10.2-1-debian.12-bookworm", result.BranchName)
		assert.Equal(t, "chore(deps): updated apt package `tool` to `"+toolCommon+"`", result.PRTitle)
		assert.Contains(t, result.PRDescription, "| tool | "+toolOld+" | "+toolCommon+" | "+vendorURI+" bookworm |")
	})
}
