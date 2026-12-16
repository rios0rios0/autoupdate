package dockerfile

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
)

const (
	aptIndexTimeout = 2 * time.Minute
	// maxAptDownload caps one downloaded file. The largest index this reads, an
	// Ubuntu universe Packages.xz, is a few tens of megabytes.
	maxAptDownload = 128 << 20
	// maxAptIndexSize caps one decompressed Packages index, which for a Debian
	// or Ubuntu main archive is around 60 MB.
	maxAptIndexSize = 1 << 30
	// aptScanBuffer is the initial line buffer of an index scan.
	aptScanBuffer = 64 << 10
	// maxAptLine caps one line of an index; descriptions are the long ones.
	maxAptLine = 4 << 20
)

// errAptNotFound reports a file the repository does not serve.
var errAptNotFound = errors.New("not found")

// aptFetchFunc opens a file of an apt repository. It is overridden in tests.
//
//nolint:gochecknoglobals // test override for DI
var aptFetchFunc = fetchAptFile

// aptHTTPClient builds the client indexes are read with. It is overridden in
// tests.
//
//nolint:gochecknoglobals // test override for DI
var aptHTTPClient = func() *http.Client { return &http.Client{Timeout: aptIndexTimeout} }

// fetchAptFile opens an HTTPS URL, capping what can be read from it.
func fetchAptFile(ctx context.Context, url string) (io.ReadCloser, error) {
	if !strings.HasPrefix(url, httpsScheme) {
		return nil, fmt.Errorf("refusing to read %s over anything but HTTPS", url)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	response, err := aptHTTPClient().Do(request)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch %s: %w", url, err)
	}
	switch {
	case response.StatusCode == http.StatusNotFound:
		_ = response.Body.Close()
		return nil, fmt.Errorf("%s: %w", url, errAptNotFound)
	case response.StatusCode != http.StatusOK:
		_ = response.Body.Close()
		return nil, fmt.Errorf("%s: unexpected status code %d", url, response.StatusCode)
	}
	return limitedReadCloser{Reader: io.LimitReader(response.Body, maxAptDownload), Closer: response.Body}, nil
}

type limitedReadCloser struct {
	io.Reader
	io.Closer
}

// releaseEntry is one file a Release file lists in its SHA256 section.
type releaseEntry struct {
	sha256 string
	size   int64
}

// aptPackageVersions maps a package name to the versions an index publishes.
type aptPackageVersions map[string][]string

// aptIndexReader reads the Packages indexes of apt repositories, each once per
// repository the updater processes, keeping only the packages some pin asks
// about.
type aptIndexReader struct {
	wanted   map[string]bool
	releases map[string]map[string]releaseEntry
	failures map[string]error
	indexes  map[string]aptPackageVersions
}

func newAptIndexReader(wanted map[string]bool) *aptIndexReader {
	return &aptIndexReader{
		wanted:   wanted,
		releases: map[string]map[string]releaseEntry{},
		failures: map[string]error{},
		indexes:  map[string]aptPackageVersions{},
	}
}

// groupVersions returns the versions a source group publishes for one
// architecture, across its suites and components.
func (r *aptIndexReader) groupVersions(
	ctx context.Context, group *aptSourceGroup, arch string,
) (aptPackageVersions, error) {
	merged := aptPackageVersions{}
	for _, location := range group.locationsFor(arch) {
		for _, component := range location.components {
			versions, err := r.indexVersions(ctx, location, component, arch)
			if err != nil {
				return nil, err
			}
			for pkg, list := range versions {
				merged[pkg] = append(merged[pkg], list...)
			}
		}
	}
	return merged, nil
}

// indexVersions reads one component's index for one architecture. A component
// or architecture the suite does not list publishes nothing; a suite that
// cannot be read is an error.
func (r *aptIndexReader) indexVersions(
	ctx context.Context, location aptIndexLocation, component, arch string,
) (aptPackageVersions, error) {
	key := location.uri + " " + location.suite + " " + component + " " + arch
	if versions, found := r.indexes[key]; found {
		return versions, nil
	}
	if err, failed := r.failures[key]; failed {
		return nil, err
	}

	versions, err := r.readIndex(ctx, location, component, arch)
	if err != nil {
		r.failures[key] = err
		return nil, err
	}
	r.indexes[key] = versions
	return versions, nil
}

func (r *aptIndexReader) readIndex(
	ctx context.Context, location aptIndexLocation, component, arch string,
) (aptPackageVersions, error) {
	release, err := r.release(ctx, location)
	if err != nil {
		return nil, err
	}

	base := component + "/binary-" + arch + "/Packages"
	listed := false
	for _, suffix := range []string{".xz", ".gz", ""} {
		entry, found := release[base+suffix]
		if !found {
			continue
		}
		listed = true
		url := location.uri + "/dists/" + location.suite + "/" + base + suffix
		versions, readErr := r.readPackages(ctx, url, suffix, entry)
		if errors.Is(readErr, errAptNotFound) {
			continue
		}
		return versions, readErr
	}
	if listed {
		return nil, fmt.Errorf("%s %s lists %s but serves none of its forms", location.uri, location.suite, base)
	}
	return aptPackageVersions{}, nil
}

// release reads the SHA256 listing of a suite's InRelease, or Release when the
// suite has no InRelease. Signatures are not checked: the listing is used to
// find the indexes and to check that each one arrived whole.
func (r *aptIndexReader) release(ctx context.Context, location aptIndexLocation) (map[string]releaseEntry, error) {
	key := location.uri + " " + location.suite
	if entries, found := r.releases[key]; found {
		return entries, nil
	}
	if err, failed := r.failures[key]; failed {
		return nil, err
	}

	var lastErr error
	for _, name := range []string{"InRelease", "Release"} {
		body, err := aptFetchFunc(ctx, location.uri+"/dists/"+location.suite+"/"+name)
		if err != nil {
			lastErr = err
			if errors.Is(err, errAptNotFound) {
				continue
			}
			break
		}
		entries, parseErr := parseReleaseFile(body)
		_ = body.Close()
		if parseErr != nil {
			lastErr = parseErr
			break
		}
		r.releases[key] = entries
		return entries, nil
	}

	err := fmt.Errorf("cannot read %s %s: %w", location.uri, location.suite, lastErr)
	r.failures[key] = err
	return nil, err
}

// parseReleaseFile reads the SHA256 section of a Release or InRelease file.
func parseReleaseFile(body io.Reader) (map[string]releaseEntry, error) {
	entries := map[string]releaseEntry{}
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, aptScanBuffer), maxAptLine)
	inSection := false
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, " ") {
			inSection = strings.TrimSpace(line) == "SHA256:"
			continue
		}
		if !inSection {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 { //nolint:mnd // hash, size, path
			continue
		}
		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		entries[fields[2]] = releaseEntry{sha256: strings.ToLower(fields[0]), size: size}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the release file: %w", err)
	}
	if len(entries) == 0 {
		return nil, errors.New("the release file lists no SHA256 checksums")
	}
	return entries, nil
}

// readPackages downloads one Packages index, decompresses it, keeps the
// versions of the wanted packages and checks the download against the
// checksum the Release file lists.
func (r *aptIndexReader) readPackages(
	ctx context.Context, url, suffix string, entry releaseEntry,
) (aptPackageVersions, error) {
	body, err := aptFetchFunc(ctx, url)
	if err != nil {
		return nil, err
	}
	defer body.Close()

	hash := sha256.New()
	counted := &countingReader{reader: io.TeeReader(body, hash)}
	decompressed, err := decompress(counted, suffix)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}

	versions, err := parsePackages(&cappedReader{reader: decompressed, remaining: maxAptIndexSize}, r.wanted)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if _, drainErr := io.Copy(io.Discard, counted); drainErr != nil {
		return nil, fmt.Errorf("%s: %w", url, drainErr)
	}
	if counted.count != entry.size || hex.EncodeToString(hash.Sum(nil)) != entry.sha256 {
		return nil, fmt.Errorf("%s does not match the checksum its Release file lists", url)
	}
	return versions, nil
}

// countingReader counts the bytes read through it.
type countingReader struct {
	reader io.Reader
	count  int64
}

func (c *countingReader) Read(buffer []byte) (int, error) {
	read, err := c.reader.Read(buffer)
	c.count += int64(read)
	return read, err
}

// cappedReader fails once more than remaining bytes are read through it, so
// that an oversized index is refused rather than read in part.
type cappedReader struct {
	reader    io.Reader
	remaining int64
}

func (c *cappedReader) Read(buffer []byte) (int, error) {
	if c.remaining <= 0 {
		return 0, errors.New("the index is larger than this reader accepts")
	}
	if int64(len(buffer)) > c.remaining {
		buffer = buffer[:c.remaining]
	}
	read, err := c.reader.Read(buffer)
	c.remaining -= int64(read)
	return read, err
}

// decompress wraps a reader in the decompressor a Packages suffix names.
func decompress(reader io.Reader, suffix string) (io.Reader, error) {
	switch suffix {
	case ".xz":
		decompressed, err := xz.NewReader(reader)
		if err != nil {
			return nil, fmt.Errorf("failed to open xz index: %w", err)
		}
		return decompressed, nil
	case ".gz":
		decompressed, err := gzip.NewReader(reader)
		if err != nil {
			return nil, fmt.Errorf("failed to open gzip index: %w", err)
		}
		return decompressed, nil
	default:
		return reader, nil
	}
}

// parsePackages reads the `Package` and `Version` of every stanza of an index,
// keeping the wanted packages.
func parsePackages(reader io.Reader, wanted map[string]bool) (aptPackageVersions, error) {
	versions := aptPackageVersions{}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, aptScanBuffer), maxAptLine)

	var pkg, version string
	flush := func() {
		if pkg != "" && version != "" && wanted[pkg] {
			versions[pkg] = append(versions[pkg], version)
		}
		pkg, version = "", ""
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "Package:"):
			pkg = strings.TrimSpace(strings.TrimPrefix(line, "Package:"))
		case strings.HasPrefix(line, "Version:"):
			version = strings.TrimSpace(strings.TrimPrefix(line, "Version:"))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the index: %w", err)
	}
	flush()
	return versions, nil
}
