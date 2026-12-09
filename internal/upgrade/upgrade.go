package upgrade

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRepo            = "U23205221-S/NiriCast"
	defaultAPIBaseURL      = "https://api.github.com"
	defaultDownloadBaseURL = "https://github.com"
	maxChecksumBytes       = 1 << 20  // 1 MiB
	maxArchiveBytes        = 64 << 20 // 64 MiB
	maxBinaryBytes         = 64 << 20 // 64 MiB
)

// Options configures a niricast self-upgrade check or execution.
type Options struct {
	CurrentVersion  string
	Repo            string
	GOOS            string
	GOARCH          string
	ExecPath        string
	CheckOnly       bool
	Force           bool
	APIBaseURL      string
	DownloadBaseURL string
	HTTPClient      *http.Client
}

// Result describes the outcome of Run.
type Result struct {
	CurrentVersion string
	LatestVersion  string
	Updated        bool
	UpToDate       bool
	ManagedBy      string
	Message        string
}

type githubRelease struct {
	TagName string `json:"tag_name"`
}

// Run checks for a newer GitHub release and, unless CheckOnly is set or the
// installation is externally managed, downloads, verifies SHA-256, and
// atomically replaces the running niricast binary.
func Run(ctx context.Context, opts Options) (Result, error) {
	repo := opts.Repo
	if repo == "" {
		repo = DefaultRepo
	}
	goos := opts.GOOS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.GOARCH
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if goos != "linux" || (goarch != "amd64" && goarch != "arm64") {
		return Result{}, fmt.Errorf("unsupported platform %s/%s (official releases support linux/amd64 and linux/arm64)", goos, goarch)
	}

	apiBase := strings.TrimRight(opts.APIBaseURL, "/")
	if apiBase == "" {
		apiBase = defaultAPIBaseURL
	}
	downloadBase := strings.TrimRight(opts.DownloadBaseURL, "/")
	if downloadBase == "" {
		downloadBase = defaultDownloadBaseURL
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	execPath := opts.ExecPath
	if execPath == "" {
		var err error
		execPath, err = resolveExecutablePath()
		if err != nil {
			return Result{}, fmt.Errorf("resolve executable path: %w", err)
		}
	}

	current := normalizeVersion(opts.CurrentVersion)
	if current == "" {
		current = "dev"
	}

	latestTag, err := fetchLatestTag(ctx, client, apiBase, repo)
	if err != nil {
		return Result{}, err
	}
	latest := normalizeVersion(latestTag)
	if latest == "" {
		return Result{}, fmt.Errorf("invalid release tag %q", latestTag)
	}

	res := Result{
		CurrentVersion: current,
		LatestVersion:  latest,
	}

	if !opts.Force && current != "dev" {
		cmp, ok := compareSemver(current, latest)
		if ok && cmp >= 0 {
			res.UpToDate = true
			res.Message = fmt.Sprintf("niricast %s is already up to date (latest: %s).", current, latest)
			return res, nil
		}
	}

	if opts.CheckOnly {
		res.Message = fmt.Sprintf("Update available: %s -> %s (run 'niricast upgrade' to install).", current, latest)
		return res, nil
	}

	if managedBy, hint := detectManagedInstall(execPath); managedBy != "" {
		res.ManagedBy = managedBy
		res.Message = fmt.Sprintf("Update available: %s -> %s. %s", current, latest, hint)
		return res, nil
	}

	archiveName := fmt.Sprintf("niricast_%s_%s_%s.tar.gz", strings.TrimPrefix(latest, "v"), goos, goarch)
	checksumURL := fmt.Sprintf("%s/%s/releases/download/%s/checksums.txt", downloadBase, repo, latestTag)
	archiveURL := fmt.Sprintf("%s/%s/releases/download/%s/%s", downloadBase, repo, latestTag, archiveName)

	checksumData, err := downloadBytes(ctx, client, checksumURL, maxChecksumBytes)
	if err != nil {
		return res, fmt.Errorf("download checksums.txt: %w", err)
	}
	expectedHash, err := findChecksum(checksumData, archiveName)
	if err != nil {
		return res, err
	}

	tmpDir, err := os.MkdirTemp("", "niricast-upgrade-*")
	if err != nil {
		return res, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	archivePath := filepath.Join(tmpDir, archiveName)
	actualHash, err := downloadToFileAndHash(ctx, client, archiveURL, archivePath, maxArchiveBytes)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", archiveName, err)
	}
	if !strings.EqualFold(actualHash, expectedHash) {
		return res, fmt.Errorf("checksum mismatch for %s: expected %s, got %s", archiveName, expectedHash, actualHash)
	}

	if err := extractAndReplaceBinary(archivePath, execPath); err != nil {
		return res, err
	}

	res.Updated = true
	res.Message = fmt.Sprintf("Upgraded niricast: %s -> %s (%s).", current, latest, execPath)
	return res, nil
}

func resolveExecutablePath() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved, nil
	}
	return p, nil
}

func detectManagedInstall(execPath string) (string, string) {
	cleaned := filepath.Clean(execPath)
	if strings.HasPrefix(cleaned, "/nix/store/") {
		return "nix", "This binary is managed by Nix (/nix/store). Update via 'nix flake update' or 'nix run github:U23205221-S/NiriCast'."
	}
	if strings.HasPrefix(cleaned, "/usr/bin/") {
		return "package-manager", fmt.Sprintf("Binary at %s is in a system package directory (apt/dnf/pacman). Upgrade with your system package manager instead of self-upgrading.", cleaned)
	}
	if strings.HasPrefix(cleaned, "/usr/local/bin/") && !isDirWritable(filepath.Dir(cleaned)) {
		return "package-manager", fmt.Sprintf("Binary at %s is not writable by the current user. Upgrade with your package manager or re-run install.sh.", cleaned)
	}
	return "", ""
}

func isDirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".niricast-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

func fetchLatestTag(ctx context.Context, client *http.Client, apiBase, repo string) (string, error) {
	url := fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", fmt.Errorf("build release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "niricast-upgrade")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch latest release: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch latest release: unexpected HTTP %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", fmt.Errorf("decode release metadata: %w", err)
	}
	if strings.TrimSpace(rel.TagName) == "" {
		return "", errors.New("latest release response missing tag_name")
	}
	return strings.TrimSpace(rel.TagName), nil
}

func downloadBytes(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "niricast-upgrade")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func downloadToFileAndHash(ctx context.Context, client *http.Client, url, dstPath string, maxBytes int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "niricast-upgrade")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("unexpected HTTP %d", resp.StatusCode)
	}

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer out.Close()

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return "", err
	}
	if n > maxBytes {
		return "", fmt.Errorf("archive exceeds %d bytes", maxBytes)
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func findChecksum(checksumData []byte, filename string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(string(checksumData)))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		hash := fields[0]
		name := strings.TrimPrefix(fields[1], "*")
		if name == filename {
			if len(hash) != 64 {
				return "", fmt.Errorf("invalid sha256 checksum for %s", filename)
			}
			return hash, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("parse checksums.txt: %w", err)
	}
	return "", fmt.Errorf("checksum for %s not found in checksums.txt", filename)
}

func extractAndReplaceBinary(archivePath, execPath string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("open gzip stream: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errors.New("niricast binary not found in release archive")
		}
		if err != nil {
			return fmt.Errorf("read tar entry: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if filepath.Base(hdr.Name) != "niricast" {
			continue
		}

		dir := filepath.Dir(execPath)
		tmpFile, err := os.CreateTemp(dir, ".niricast-upgrade-*")
		if err != nil {
			return fmt.Errorf("create staging binary in %s: %w", dir, err)
		}
		tmpPath := tmpFile.Name()
		cleanup := true
		defer func() {
			if cleanup {
				_ = os.Remove(tmpPath)
			}
		}()

		n, err := io.Copy(tmpFile, io.LimitReader(tr, maxBinaryBytes+1))
		if err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("extract binary: %w", err)
		}
		if n > maxBinaryBytes {
			_ = tmpFile.Close()
			return fmt.Errorf("extracted binary exceeds %d bytes", maxBinaryBytes)
		}
		if err := tmpFile.Chmod(0o755); err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("chmod staged binary: %w", err)
		}
		if err := tmpFile.Sync(); err != nil {
			_ = tmpFile.Close()
			return fmt.Errorf("sync staged binary: %w", err)
		}
		if err := tmpFile.Close(); err != nil {
			return fmt.Errorf("close staged binary: %w", err)
		}
		if err := os.Rename(tmpPath, execPath); err != nil {
			return fmt.Errorf("replace binary %s: %w", execPath, err)
		}
		cleanup = false
		return nil
	}
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "dev" {
		return v
	}
	if !strings.HasPrefix(v, "v") {
		return "v" + v
	}
	return v
}

type semver struct {
	core       [3]int
	prerelease string
}

// compareSemver compares two vX.Y.Z[-prerelease][+build] strings according to
// SemVer 2.0.0 precedence, returning -1, 0, or 1.
func compareSemver(a, b string) (int, bool) {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	for i := 0; i < 3; i++ {
		if pa.core[i] < pb.core[i] {
			return -1, true
		}
		if pa.core[i] > pb.core[i] {
			return 1, true
		}
	}
	return comparePrerelease(pa.prerelease, pb.prerelease), true
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, errA := strconv.Atoi(pa[i])
		nb, errB := strconv.Atoi(pb[i])
		switch {
		case errA == nil && errB == nil:
			if na < nb {
				return -1
			}
			return 1
		case errA == nil:
			return -1
		case errB == nil:
			return 1
		default:
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	if len(pa) < len(pb) {
		return -1
	}
	return 1
}

func parseSemver(v string) (semver, bool) {
	var out semver
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		out.prerelease = v[idx+1:]
		v = v[:idx]
		if out.prerelease == "" {
			return out, false
		}
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i := 0; i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil || n < 0 {
			return out, false
		}
		out.core[i] = n
	}
	return out, true
}
