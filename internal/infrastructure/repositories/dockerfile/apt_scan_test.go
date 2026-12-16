package dockerfile_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/rios0rios0/autoupdate/internal/infrastructure/repositories/dockerfile"
)

const (
	vendorSourceLine = `echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/vendor.gpg] ` +
		`https://packages.example.com/debian bookworm stable" > /etc/apt/sources.list.d/vendor.list`
	vendorLabel = "https://packages.example.com/debian bookworm"
)

func TestScanAptPins(t *testing.T) {
	t.Parallel()

	t.Run("should find pins across continuation lines and && chains", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:bookworm-slim\n" +
			"RUN " + vendorSourceLine + " \\\n" +
			" && apt-get update \\\n" +
			" && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \\\n" +
			"    tool-cli=5:1.2.0-1~debian.12~bookworm \\\n" +
			"    curl \\\n" +
			"    helper=0.3.1-1 \\\n" +
			" && rm -rf /var/lib/apt/lists/*\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, skips)
		require.Len(t, pins, 2)
		assert.Equal(t, "tool-cli", pins[0].Pkg)
		assert.Equal(t, "5:1.2.0-1~debian.12~bookworm", pins[0].Current)
		assert.Equal(t, 5, pins[0].Line)
		assert.Equal(t, "helper", pins[1].Pkg)
		assert.Equal(t, 7, pins[1].Line)
		assert.Equal(t, []string{"the bookworm Debian archive", vendorLabel}, pins[0].Sources)
		assert.Equal(t, []string{"amd64", "arm64"}, pins[0].Archs)
	})

	t.Run("should read a version from an ARG default in scope", func(t *testing.T) {
		t.Parallel()

		// given
		content := "ARG TOOL_VERSION=1.0.0-1\n" +
			"FROM ubuntu:24.04\n" +
			"ARG TOOL_VERSION\n" +
			"RUN apt-get install -y tool=${TOOL_VERSION}\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, skips)
		require.Len(t, pins, 1)
		assert.Equal(t, "TOOL_VERSION", pins[0].ArgName)
		assert.Equal(t, "1.0.0-1", pins[0].Current)
	})

	t.Run("should skip an ARG used for anything but the one pin", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"ARG TOOL_VERSION=1.0.0-1\n" +
			"RUN apt-get install -y tool=$TOOL_VERSION\n" +
			"LABEL tool.version=${TOOL_VERSION}\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, pins)
		require.Len(t, skips, 1)
		assert.Contains(t, skips[0].Reason, "used for more than this pin")
	})

	t.Run("should skip an ARG shared by two packages", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"ARG VERSION=1.0.0-1\n" +
			"RUN apt-get install -y tool=${VERSION} tool-extra=${VERSION}\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, pins)
		assert.Len(t, skips, 2)
	})

	t.Run("should keep an ARG pin read twice after a dropped one", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"ARG OTHER=1.0-1\n" +
			"ARG TOOL_VERSION=1.0.0-1\n" +
			"RUN apt-get install -y other=${OTHER} && echo ${OTHER}\n" +
			"RUN apt-get install -y tool=${TOOL_VERSION}\n" +
			"RUN apt-get install -y tool=${TOOL_VERSION}\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		require.Len(t, skips, 1)
		assert.Equal(t, "other", skips[0].Pkg)
		require.Len(t, pins, 2)
		assert.Equal(t, "tool", pins[0].Pkg)
		assert.Equal(t, "tool", pins[1].Pkg)
	})

	t.Run("should log and skip pins it cannot read exactly", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"RUN apt-get install -y \"quoted=1.0-1\" tool:arm64=1.0-1 glob=1.0* " +
			"expr=${VERSION:-1.0} -o APT::Install-Recommends=false plain\n" +
			"RUN apt-get install -t bookworm-backports -y backported=2.0-1\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, pins)
		require.Len(t, skips, 5)
		assert.Contains(t, skips[0].Reason, "quoted")
		assert.Contains(t, skips[1].Reason, "architecture")
		assert.Contains(t, skips[2].Reason, "not a literal Debian version")
		assert.Equal(t, "expr", skips[3].Pkg)
		assert.Contains(t, skips[4].Reason, "target release")
	})

	t.Run("should not read pins out of commands that are not apt installs", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"RUN echo apt-get install tool=1.0-1 && apt-get remove tool=1.0-1 && pip install requests==2.0\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, pins)
		assert.Empty(t, skips)
	})

	t.Run("should read hold markers on the pin's line and the comments above it", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"RUN apt-get install -y \\\n" +
			"    # autoupdate:hold -- the next release drops a plugin we use\n" +
			"    held=1.0-1 \\\n" +
			"    # autoupdate:hold-major\n" +
			"    on-major=1.0-1 \\\n" +
			"    # autoupdate:hold-majority is not a marker\n" +
			"    free=1.0-1 \\\n" +
			"    last=1.0-1 # autoupdate:hold\n"

		// when
		pins, _ := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		require.Len(t, pins, 4)
		assert.True(t, pins[0].HoldAll)
		assert.True(t, pins[1].HoldMajor)
		assert.False(t, pins[1].HoldAll)
		assert.False(t, pins[2].HoldAll || pins[2].HoldMajor)
		assert.True(t, pins[3].HoldAll)
	})

	t.Run("should make a stage unattributable after an unreadable source change", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"RUN apt-get install -y before=1.0-1\n" +
			"RUN curl -fsSL https://packages.example.com/vendor.list > /etc/apt/sources.list.d/vendor.list\n" +
			"RUN apt-get install -y after=1.0-1\n"

		// when
		pins, _ := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		require.Len(t, pins, 2)
		assert.Empty(t, pins[0].Unread)
		assert.NotEmpty(t, pins[1].Unread)
	})

	t.Run("should resolve the codename substitutions only for a certain base image", func(t *testing.T) {
		t.Parallel()

		// given
		line := `echo "deb https://packages.example.com/debian $(. /etc/os-release && echo "$VERSION_CODENAME") ` +
			`main" | tee /etc/apt/sources.list.d/vendor.list`
		certain := "FROM debian:trixie-slim\nRUN " + line + " && apt-get install -y tool=1.0-1\n"
		uncertain := "FROM registry.example.com/team/base:1.0\nRUN " + line + " && apt-get install -y tool=1.0-1\n"

		// when
		certainPins, _ := dockerfile.ScanAptPins(certain, "Dockerfile")
		uncertainPins, _ := dockerfile.ScanAptPins(uncertain, "Dockerfile")

		// then
		require.Len(t, certainPins, 1)
		assert.Contains(t, certainPins[0].Sources, "https://packages.example.com/debian trixie")
		require.Len(t, uncertainPins, 1)
		assert.NotEmpty(t, uncertainPins[0].Unread)
	})

	t.Run("should take the architecture of a literal platform and inherit an earlier stage", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM --platform=linux/arm64 debian:12 AS base\n" +
			"RUN " + vendorSourceLine + "\n" +
			"FROM base AS final\n" +
			"RUN apt-get install -y tool=1.0-1\n"

		// when
		pins, _ := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		require.Len(t, pins, 1)
		assert.Equal(t, []string{"arm64"}, pins[0].Archs)
		assert.Contains(t, pins[0].Sources, vendorLabel)
	})

	t.Run("should not read apt installs inside a here-document", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\n" +
			"RUN <<EOF\n" +
			"apt-get install -y tool=1.0-1\n" +
			"EOF\n" +
			"RUN apt-get install -y after=1.0-1\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		require.Len(t, pins, 1)
		assert.Equal(t, "after", pins[0].Pkg)
		require.Len(t, skips, 1)
		assert.Contains(t, skips[0].Reason, "here-document")
	})

	t.Run("should skip a file that changes the escape character", func(t *testing.T) {
		t.Parallel()

		// given
		content := "# escape=`\nFROM debian:12\nRUN apt-get install -y tool=1.0-1\n"

		// when
		pins, skips := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		assert.Empty(t, pins)
		require.Len(t, skips, 1)
		assert.Contains(t, skips[0].Reason, "escape")
	})
}

func TestScanAptSources(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		run      string
		readable bool
	}{
		{
			name: "a deb822 file written by printf through tee",
			run: `printf 'Types: deb\nURIs: %s\nSuites: bookworm\nComponents: main\n' ` +
				`https://packages.example.com/debian | tee /etc/apt/sources.list.d/vendor.sources > /dev/null`,
			readable: true,
		},
		{
			name:     "a single-quoted line",
			run:      `echo 'deb https://packages.example.com/debian bookworm main' >> /etc/apt/sources.list`,
			readable: true,
		},
		{
			name:     "a line with backslash escapes echo may or may not interpret",
			run:      `echo "deb https://packages.example.com/debian bookworm main\n" > /etc/apt/sources.list.d/a.list`,
			readable: false,
		},
		{
			name:     "a line built from a variable",
			run:      `echo "deb ${MIRROR} bookworm main" > /etc/apt/sources.list.d/a.list`,
			readable: false,
		},
		{
			name:     "a line built by a backquoted command",
			run:      "echo \"deb https://packages.example.com/debian `lsb_release -cs` main\" > /etc/apt/sources.list.d/a.list",
			readable: false,
		},
		{
			name:     "a printf format other than %s",
			run:      `printf 'deb %d bookworm main' 1 > /etc/apt/sources.list.d/a.list`,
			readable: false,
		},
		{
			name:     "a repository added by a helper",
			run:      `add-apt-repository ppa:example/tools`,
			readable: false,
		},
	}

	for _, test := range tests {
		t.Run("should read the sources of "+test.name, func(t *testing.T) {
			t.Parallel()

			// given
			content := "FROM registry.example.com/team/base:1.0\nRUN " + test.run + "\n" +
				"RUN apt-get install -y tool=1.0-1\n"

			// when
			pins, _ := dockerfile.ScanAptPins(content, "Dockerfile")

			// then
			require.Len(t, pins, 1)
			assert.Equal(t, test.readable, len(pins[0].Unread) == 0, pins[0].Unread)
			if test.readable {
				assert.Equal(t, []string{"https://packages.example.com/debian bookworm"}, pins[0].Sources)
			}
		})
	}

	t.Run("should make a stage unattributable after a COPY into the apt configuration", func(t *testing.T) {
		t.Parallel()

		// given
		content := "FROM debian:12\nCOPY vendor.list /etc/apt/sources.list.d/\nRUN apt-get install -y tool=1.0-1\n"

		// when
		pins, _ := dockerfile.ScanAptPins(content, "Dockerfile")

		// then
		require.Len(t, pins, 1)
		assert.NotEmpty(t, pins[0].Unread)
	})
}

func TestParseSourceContent(t *testing.T) {
	t.Parallel()

	t.Run("should read a one-line entry with a literal architecture list", func(t *testing.T) {
		t.Parallel()

		// given
		text := "deb [arch=amd64,arm64 signed-by=/usr/share/keyrings/vendor.gpg] http://packages.example.com/apt/ jammy main"

		// when
		groups, reason := dockerfile.ParseSourceContent(text)

		// then
		assert.Empty(t, reason)
		require.Len(t, groups, 1)
		assert.Equal(t, "https://packages.example.com/apt jammy", groups[0].Label)
		assert.Equal(t, []string{"amd64", "arm64"}, groups[0].Archs)
	})

	t.Run("should read deb822 paragraphs", func(t *testing.T) {
		t.Parallel()

		// given
		text := "Types: deb\nURIs: https://packages.example.com/debian\nSuites: bookworm\nComponents: main\n" +
			"Signed-By: /etc/apt/keyrings/vendor.gpg\n\nTypes: deb-src\nURIs: https://packages.example.com/debian\n" +
			"Suites: bookworm\nComponents: main\n"

		// when
		groups, reason := dockerfile.ParseSourceContent(text)

		// then
		assert.Empty(t, reason)
		require.Len(t, groups, 1)
		assert.Equal(t, "https://packages.example.com/debian bookworm", groups[0].Label)
	})

	t.Run("should refuse sources it cannot read with certainty", func(t *testing.T) {
		t.Parallel()

		for _, text := range []string{
			"deb https://packages.example.com/apt ./",
			"deb https://packages.example.com/apt bookworm",
			"deb [arch+=arm64] https://packages.example.com/apt bookworm main",
			"deb file:/srv/repo bookworm main",
			"Types: deb\nURIs: https://packages.example.com/debian\nSuites: bookworm\nComponents: main\n" +
				"Architectures: amd64\n arm64\n",
		} {
			// when
			_, reason := dockerfile.ParseSourceContent(text)

			// then
			assert.NotEmpty(t, reason, text)
		}
	})
}

func TestBaseDistroOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		image    string
		distro   string
		codename string
	}{
		{image: "debian:bookworm-slim", distro: "debian", codename: "bookworm"},
		{image: "debian:12", distro: "debian", codename: "bookworm"},
		{image: "debian:12.8-slim", distro: "debian", codename: "bookworm"},
		{image: "docker.io/library/debian:trixie-20251208", distro: "debian", codename: "trixie"},
		{image: "ubuntu:24.04", distro: "ubuntu", codename: "noble"},
		{image: "ubuntu:jammy-20240911@sha256:abc", distro: "ubuntu", codename: "jammy"},
		{image: "debian:stable-slim"},
		{image: "debian:bookworm-backports"},
		{image: "debian:10"},
		{image: "ubuntu:latest"},
		{image: "ghcr.io/example/app:bookworm-1.0"},
		{image: "debian"},
	}

	for _, test := range tests {
		t.Run("should read "+test.image, func(t *testing.T) {
			t.Parallel()

			// given
			image := test.image

			// when
			distro, codename, certain := dockerfile.BaseDistroOf(image)

			// then
			assert.Equal(t, test.distro != "", certain)
			assert.Equal(t, test.distro, distro)
			assert.Equal(t, test.codename, codename)
		})
	}
}
