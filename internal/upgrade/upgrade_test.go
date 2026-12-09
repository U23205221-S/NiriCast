package upgrade

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o755,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tw.Write(content); err != nil {
			t.Fatalf("write tar body %s: %v", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestCompareSemver(t *testing.T) {
	tests := []struct {
		name   string
		a, b   string
		want   int
		wantOK bool
	}{
		{name: "older minor", a: "v0.2.0", b: "v0.3.0", want: -1, wantOK: true},
		{name: "equal without v", a: "0.2.0", b: "v0.2.0", want: 0, wantOK: true},
		{name: "newer patch", a: "v0.2.2", b: "v0.2.1", want: 1, wantOK: true},
		{name: "prerelease sorts below stable", a: "v1.0.0-rc1", b: "v1.0.0", want: -1, wantOK: true},
		{name: "stable sorts above prerelease", a: "v1.0.0", b: "v1.0.0-rc1", want: 1, wantOK: true},
		{name: "numeric prerelease precedence", a: "v1.0.0-rc.2", b: "v1.0.0-rc.10", want: -1, wantOK: true},
		{name: "build metadata ignored", a: "v1.0.0+build1", b: "v1.0.0+build2", want: 0, wantOK: true},
		{name: "invalid dev", a: "dev", b: "v0.2.0", want: 0, wantOK: false},
		{name: "malformed", a: "v1.2", b: "v1.2.0", want: 0, wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := compareSemver(tt.a, tt.b)
			if ok != tt.wantOK || got != tt.want {
				t.Fatalf("compareSemver(%q, %q) = (%d, %v), want (%d, %v)", tt.a, tt.b, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestFindChecksum(t *testing.T) {
	validHash := strings.Repeat("a", 64)
	content := []byte(fmt.Sprintf("%s  niricast_0.3.0_linux_amd64.tar.gz\n%s *niricast_0.3.0_linux_arm64.tar.gz\n", validHash, validHash))

	tests := []struct {
		name     string
		filename string
		wantErr  bool
	}{
		{name: "standard spacing", filename: "niricast_0.3.0_linux_amd64.tar.gz", wantErr: false},
		{name: "binary asterisk prefix", filename: "niricast_0.3.0_linux_arm64.tar.gz", wantErr: false},
		{name: "missing file", filename: "niricast_0.3.0_linux_386.tar.gz", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := findChecksum(content, tt.filename)
			if (err != nil) != tt.wantErr {
				t.Fatalf("findChecksum(%q) err = %v, wantErr %v", tt.filename, err, tt.wantErr)
			}
			if !tt.wantErr && got != validHash {
				t.Fatalf("findChecksum(%q) = %q, want %q", tt.filename, got, validHash)
			}
		})
	}
}

func TestRunUpgradeFlows(t *testing.T) {
	newBin := []byte("#!/bin/sh\necho niricast-v0.3.0\n")
	archive := buildTestTarGz(t, map[string][]byte{
		"README.md": []byte("readme"),
		"niricast":  newBin,
	})
	goodHash := sha256Hex(archive)
	badHash := strings.Repeat("0", 64)

	t.Run("already up to date skips download", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/owner/repo/releases/latest" {
				_, _ = w.Write([]byte(`{"tag_name":"v0.2.0"}`))
				return
			}
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		execPath := filepath.Join(t.TempDir(), "niricast")
		if err := os.WriteFile(execPath, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}

		res, err := Run(context.Background(), Options{
			CurrentVersion:  "0.2.0",
			Repo:            "owner/repo",
			GOOS:            "linux",
			GOARCH:          "amd64",
			ExecPath:        execPath,
			APIBaseURL:      srv.URL,
			DownloadBaseURL: srv.URL,
			HTTPClient:      srv.Client(),
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if !res.UpToDate || res.Updated {
			t.Fatalf("unexpected result: %+v", res)
		}
	})

	t.Run("check only reports update without modifying binary", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/owner/repo/releases/latest" {
				_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
				return
			}
			t.Errorf("unexpected request to %s", r.URL.Path)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		execPath := filepath.Join(t.TempDir(), "niricast")
		if err := os.WriteFile(execPath, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}

		res, err := Run(context.Background(), Options{
			CurrentVersion:  "0.2.0",
			Repo:            "owner/repo",
			GOOS:            "linux",
			GOARCH:          "amd64",
			ExecPath:        execPath,
			CheckOnly:       true,
			APIBaseURL:      srv.URL,
			DownloadBaseURL: srv.URL,
			HTTPClient:      srv.Client(),
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if res.Updated || res.UpToDate || res.LatestVersion != "v0.3.0" {
			t.Fatalf("unexpected result: %+v", res)
		}
		got, _ := os.ReadFile(execPath)
		if string(got) != "old" {
			t.Fatalf("binary modified during --check: %q", string(got))
		}
	})

	t.Run("downloads verifies sha256 and replaces binary atomically", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/owner/repo/releases/latest":
				_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
			case "/owner/repo/releases/download/v0.3.0/checksums.txt":
				_, _ = fmt.Fprintf(w, "%s  niricast_0.3.0_linux_amd64.tar.gz\n", goodHash)
			case "/owner/repo/releases/download/v0.3.0/niricast_0.3.0_linux_amd64.tar.gz":
				_, _ = w.Write(archive)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		execPath := filepath.Join(t.TempDir(), "niricast")
		if err := os.WriteFile(execPath, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}

		res, err := Run(context.Background(), Options{
			CurrentVersion:  "0.2.0",
			Repo:            "owner/repo",
			GOOS:            "linux",
			GOARCH:          "amd64",
			ExecPath:        execPath,
			APIBaseURL:      srv.URL,
			DownloadBaseURL: srv.URL,
			HTTPClient:      srv.Client(),
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if !res.Updated {
			t.Fatalf("expected Updated=true, got %+v", res)
		}
		got, err := os.ReadFile(execPath)
		if err != nil {
			t.Fatalf("read replaced binary: %v", err)
		}
		if !bytes.Equal(got, newBin) {
			t.Fatalf("replaced binary mismatch: got %q, want %q", got, newBin)
		}
		info, err := os.Stat(execPath)
		if err != nil {
			t.Fatalf("stat replaced binary: %v", err)
		}
		if info.Mode().Perm()&0o111 == 0 {
			t.Fatalf("expected executable permissions, got %v", info.Mode().Perm())
		}
	})

	t.Run("checksum mismatch fails closed and preserves existing binary", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/repos/owner/repo/releases/latest":
				_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
			case "/owner/repo/releases/download/v0.3.0/checksums.txt":
				_, _ = fmt.Fprintf(w, "%s  niricast_0.3.0_linux_amd64.tar.gz\n", badHash)
			case "/owner/repo/releases/download/v0.3.0/niricast_0.3.0_linux_amd64.tar.gz":
				_, _ = w.Write(archive)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		execPath := filepath.Join(t.TempDir(), "niricast")
		if err := os.WriteFile(execPath, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}

		_, err := Run(context.Background(), Options{
			CurrentVersion:  "0.2.0",
			Repo:            "owner/repo",
			GOOS:            "linux",
			GOARCH:          "amd64",
			ExecPath:        execPath,
			APIBaseURL:      srv.URL,
			DownloadBaseURL: srv.URL,
			HTTPClient:      srv.Client(),
		})
		if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
			t.Fatalf("expected checksum mismatch error, got %v", err)
		}
		got, _ := os.ReadFile(execPath)
		if string(got) != "old" {
			t.Fatalf("original binary was altered on checksum mismatch: %q", string(got))
		}
	})

	t.Run("nix store binary reports managed install without downloading", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/owner/repo/releases/latest" {
				_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
				return
			}
			t.Errorf("unexpected download for nix-managed binary: %s", r.URL.Path)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		res, err := Run(context.Background(), Options{
			CurrentVersion:  "0.2.0",
			Repo:            "owner/repo",
			GOOS:            "linux",
			GOARCH:          "amd64",
			ExecPath:        "/nix/store/abc123-niricast-0.2.0/bin/niricast",
			APIBaseURL:      srv.URL,
			DownloadBaseURL: srv.URL,
			HTTPClient:      srv.Client(),
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if res.ManagedBy != "nix" || res.Updated {
			t.Fatalf("expected ManagedBy=nix and Updated=false, got %+v", res)
		}
	})

	t.Run("usr bin binary reports package-manager install regardless of permissions", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/repos/owner/repo/releases/latest" {
				_, _ = w.Write([]byte(`{"tag_name":"v0.3.0"}`))
				return
			}
			t.Errorf("unexpected download for /usr/bin binary: %s", r.URL.Path)
			http.NotFound(w, r)
		}))
		defer srv.Close()

		res, err := Run(context.Background(), Options{
			CurrentVersion:  "0.2.0",
			Repo:            "owner/repo",
			GOOS:            "linux",
			GOARCH:          "amd64",
			ExecPath:        "/usr/bin/niricast",
			APIBaseURL:      srv.URL,
			DownloadBaseURL: srv.URL,
			HTTPClient:      srv.Client(),
		})
		if err != nil {
			t.Fatalf("Run failed: %v", err)
		}
		if res.ManagedBy != "package-manager" || res.Updated {
			t.Fatalf("expected ManagedBy=package-manager and Updated=false, got %+v", res)
		}
	})
}
