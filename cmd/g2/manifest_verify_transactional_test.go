package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/arran4/g2"
)

func writeTestEbuild(t *testing.T, dir, name, content string) {
	err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644)
	if err != nil {
		t.Fatalf("writing ebuild %s: %v", name, err)
	}
}

func writeTestManifest(t *testing.T, dir, content string) {
	err := os.WriteFile(filepath.Join(dir, "Manifest"), []byte(content), 0644)
	if err != nil {
		t.Fatalf("writing manifest: %v", err)
	}
}

func TestCmdVerifyTransactional(t *testing.T) {
	var callCount int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		if r.URL.Path == "/fail.tar.gz" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if r.URL.Path == "/trunc.tar.gz" {
			w.Header().Set("Content-Length", "1000") // Claim 1000 bytes
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("truncated")) // Send only 9 bytes
			return
		}
		if r.URL.Path == "/good.tar.gz" {
			_, _ = w.Write([]byte("good data"))
			return
		}
		if r.URL.Path == "/missing.tar.gz" {
			_, _ = w.Write([]byte("missing data"))
			return
		}
		if r.URL.Path == "/firstgood.tar.gz" {
			_, _ = w.Write([]byte("good data 1"))
			return
		}
		if r.URL.Path == "/laterfail.tar.gz" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	hashes := []string{g2.HashSha512}

	t.Run("Missing + Obsolete DIST: Fix + Clean writes exact set once", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", fmt.Sprintf(`EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="%s/good.tar.gz -> good.tar.gz"
`, ts.URL))

		manifestContent := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, manifestContent)

		cfg := &CmdManifestArgConfig{
			MainArgConfig: &MainArgConfig{},
		}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err != nil {
			t.Fatalf("cmdVerify failed: %v", err)
		}

		b, err := os.ReadFile(filepath.Join(dir, "Manifest"))
		if err != nil {
			t.Fatalf("reading manifest: %v", err)
		}
		result := string(b)
		if !strings.Contains(result, "DIST good.tar.gz") {
			t.Errorf("Expected good.tar.gz in manifest, got: %s", result)
		}
		if strings.Contains(result, "obsolete.tar.gz") {
			t.Errorf("Expected obsolete.tar.gz to be removed, got: %s", result)
		}
	})

	t.Run("Uncertain ebuild aborts clean and fix", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", `EAPI=8
inherit someclass
DESCRIPTION="foo"
SLOT="0"
`)
		originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, originalManifest)

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err == nil {
			t.Fatalf("Expected error about uncertainty")
		}

		b, err := os.ReadFile(filepath.Join(dir, "Manifest"))
		if err != nil {
			t.Fatalf("reading manifest: %v", err)
		}
		if string(b) != originalManifest {
			t.Errorf("Manifest was modified despite uncertainty! Got: %s", string(b))
		}
	})

	t.Run("Response-body processing failure aborted safely", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", fmt.Sprintf(`EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="%s/trunc.tar.gz -> trunc.tar.gz"
`, ts.URL))
		originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, originalManifest)

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err == nil {
			t.Fatalf("Expected cmdVerify to fail")
		}
		if strings.Contains(err.Error(), "bad status") {
			t.Fatalf("Expected body processing failure, but got bad status error: %v", err)
		}

		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		if string(b) != originalManifest {
			t.Errorf("Manifest was modified on failure! Got: %s", string(b))
		}
	})

	t.Run("Successful first fetch, failing later fetch preserves exact Manifest bytes", func(t *testing.T) {
		for _, clean := range []bool{true, false} {
			dir := t.TempDir()
			writeTestEbuild(t, dir, "foo-1.0.ebuild", fmt.Sprintf(`EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="%s/firstgood.tar.gz -> firstgood.tar.gz
%s/laterfail.tar.gz -> laterfail.tar.gz"
`, ts.URL, ts.URL))

			originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
			writeTestManifest(t, dir, originalManifest)

			cfg := &CmdManifestArgConfig{
				MainArgConfig: &MainArgConfig{},
			}
			args := []string{"--fix"}
			if clean {
				args = append(args, "--clean")
			}
			args = append(args, dir)

			err := cfg.cmdVerify(args, hashes)
			if err == nil {
				t.Fatalf("cmdVerify expected to fail due to laterfail.tar.gz with clean=%v", clean)
			}

			b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
			if string(b) != originalManifest {
				t.Errorf("Manifest modified despite failed later download (clean=%v)! Got:\n%s", clean, string(b))
			}
		}
	})
	t.Run("Transitive unknown variables conservatively aborted", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", `EAPI=8
DESCRIPTION="foo"
SLOT="0"
MY_SOURCE="${UNKNOWN_SOURCE}"
SRC_URI="${MY_SOURCE}"
`)
		originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, originalManifest)

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err == nil {
			t.Fatalf("cmdVerify expected to abort due to transitive uncertainty")
		}

		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		if string(b) != originalManifest {
			t.Errorf("Manifest modified despite uncertainty! Got:\n%s", string(b))
		}
	})

	t.Run("Unsupported shell control-flow syntax silently treated as authoritative aborted", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", `EAPI=8
SRC_URI="" && SRC_URI="https://example.invalid/a.tar.gz"
`)
		originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, originalManifest)

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err == nil {
			t.Fatalf("cmdVerify expected to abort due to control flow `&&`")
		}
		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		if string(b) != originalManifest {
			t.Errorf("Manifest modified despite uncertainty! Got:\n%s", string(b))
		}
	})

	t.Run("Unsupported source control flow aborted", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", `EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="https://example.invalid/a.tar.gz"
if false; then
	SRC_URI=""
fi
`)
		originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, originalManifest)

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err == nil {
			t.Fatalf("cmdVerify expected to abort due to control flow")
		}

		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		if string(b) != originalManifest {
			t.Errorf("Manifest modified despite uncertainty! Got:\n%s", string(b))
		}
	})

	t.Run("Valid conditional source lists plus malformed groups/rename targets", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", `EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="foo? ( https://example.invalid/a.tar.gz -> )"
`)
		writeTestManifest(t, dir, "")

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", dir}, hashes)
		if err == nil {
			t.Fatalf("cmdVerify expected to fail due to malformed -> target")
		}
	})

	t.Run("Revisioned P vs PF filenames reconciliation coverage", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0-r1.ebuild", fmt.Sprintf(`EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="%s/good.tar.gz -> ${PF}.tar.gz
%s/missing.tar.gz -> ${P}.tar.gz"
`, ts.URL, ts.URL))
		writeTestManifest(t, dir, "")
		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", dir}, hashes)
		if err != nil {
			t.Fatalf("cmdVerify failed: %v", err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		result := string(b)
		if !strings.Contains(result, "foo-1.0-r1.tar.gz") {
			t.Errorf("Expected PF resolution (foo-1.0-r1.tar.gz): %s", result)
		}
		if !strings.Contains(result, "foo-1.0.tar.gz") {
			t.Errorf("Expected P resolution (foo-1.0.tar.gz): %s", result)
		}
	})

	t.Run("AtomicWriteManifest failure test deterministically reaching final commit", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", fmt.Sprintf(`EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="%s/good.tar.gz -> good.tar.gz"
`, ts.URL))
		originalManifest := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, originalManifest)

		// Hook the atomic write function inside main package
		atomicWriteManifest = func(path string, m *g2.Manifest) error {
			return os.ErrPermission
		}
		t.Cleanup(func() { atomicWriteManifest = g2.AtomicWriteManifest })

		cfg := &CmdManifestArgConfig{}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err == nil {
			t.Fatalf("cmdVerify expected to fail on writing manifest")
		}
		if !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("Expected permission denied error from write path, got: %v", err)
		}

		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		if string(b) != originalManifest {
			t.Errorf("Manifest was modified on failure! Got: %s", string(b))
		}
	})

	t.Run("Exact final DIST set", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", fmt.Sprintf(`EAPI=8
DESCRIPTION="foo"
SLOT="0"
SRC_URI="%s/good.tar.gz -> good.tar.gz"
`, ts.URL))

		manifestContent := "DIST obsolete.tar.gz 123 SHA512 abc\n"
		writeTestManifest(t, dir, manifestContent)

		cfg := &CmdManifestArgConfig{
			MainArgConfig: &MainArgConfig{},
		}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err != nil {
			t.Fatalf("cmdVerify failed: %v", err)
		}

		b, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		result := string(b)

		lines := strings.Split(strings.TrimSpace(result), "\n")
		if len(lines) != 1 || !strings.HasPrefix(lines[0], "DIST good.tar.gz ") {
			t.Errorf("Expected exact single DIST entry for good.tar.gz, got:\n%s", result)
		}
	})

	t.Run("Idempotency", func(t *testing.T) {
		dir := t.TempDir()
		writeTestEbuild(t, dir, "foo-1.0.ebuild", "EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\""+ts.URL+"/good.tar.gz -> good.tar.gz\"\n")
		writeTestManifest(t, dir, "")
		cfg := &CmdManifestArgConfig{
			MainArgConfig: &MainArgConfig{},
		}
		err := cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err != nil {
			t.Fatalf("cmdVerify failed: %v", err)
		}
		b1, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		err = cfg.cmdVerify([]string{"--fix", "--clean", dir}, hashes)
		if err != nil {
			t.Fatalf("cmdVerify failed 2nd time: %v", err)
		}
		b2, _ := os.ReadFile(filepath.Join(dir, "Manifest"))
		if string(b1) != string(b2) {
			t.Errorf("Idempotency failed: b1: %s b2: %s", string(b1), string(b2))
		}
	})
}

func TestCmdUpsertFromUrl(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("good data"))
	}))
	defer ts.Close()

	hashes := []string{g2.HashSha512}

	t.Run("Preserves revision text", func(t *testing.T) {
		dir := t.TempDir()
		writeTestManifest(t, dir, "")

		cfg := &CmdManifestArgConfig{
			MainArgConfig: &MainArgConfig{},
		}
		// Notice filename is "foo-1.0-r1.tar.gz"
		err := cfg.cmdUpsertFromUrl([]string{ts.URL + "/good.tar.gz", "foo-1.0-r1.tar.gz", dir}, hashes)
		if err != nil {
			t.Fatalf("cmdUpsertFromUrl failed: %v", err)
		}

		b, err := os.ReadFile(filepath.Join(dir, "Manifest"))
		if err != nil {
			t.Fatalf("reading manifest: %v", err)
		}
		result := string(b)
		if !strings.Contains(result, "DIST foo-1.0-r1.tar.gz") {
			t.Errorf("Expected exact filename to be preserved, got: %s", result)
		}
	})
}

func TestCmdVerifyCheckLevelsAndPackageScope(t *testing.T) {
	var hits atomic.Int64
	var hitUnrelated atomic.Bool
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/pkg1.tar.gz":
			_, _ = w.Write([]byte("pkg1 payload"))
		case "/changed.tar.gz":
			_, _ = w.Write([]byte("new payload"))
		case "/unrelated.tar.gz":
			hitUnrelated.Store(true)
			_, _ = w.Write([]byte("unrelated"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	hashes := []string{g2.HashSha512}
	root := t.TempDir()
	pkg1 := filepath.Join(root, "app-misc", "pkg1")
	pkg2 := filepath.Join(root, "app-misc", "pkg2")
	if err := os.MkdirAll(pkg1, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(pkg2, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestEbuild(t, pkg1, "pkg1-1.0.ebuild", fmt.Sprintf("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"%s/pkg1.tar.gz\"\n", ts.URL))
	writeTestEbuild(t, pkg2, "pkg2-1.0.ebuild", fmt.Sprintf("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"%s/unrelated.tar.gz\"\n", ts.URL))

	pkg1Sum := sha512.Sum512([]byte("pkg1 payload"))
	writeTestManifest(t, pkg1, fmt.Sprintf("DIST pkg1.tar.gz %d SHA512 %x\n", len("pkg1 payload"), pkg1Sum))
	writeTestManifest(t, pkg2, "")

	cfg := &CmdManifestArgConfig{MainArgConfig: &MainArgConfig{}}

	// Default (--check=entries) on pkg1 makes 0 HTTP requests and ignores pkg2.
	hits.Store(0)
	if err := cfg.cmdVerify([]string{"--check=entries", pkg1}, hashes); err != nil {
		t.Fatalf("entries verify failed: %v", err)
	}
	if hits.Load() != 0 || hitUnrelated.Load() {
		t.Fatalf("expected 0 HTTP hits and no unrelated walk, got hits=%d unrelated=%v", hits.Load(), hitUnrelated.Load())
	}

	// Content check on pkg1 downloads only pkg1.tar.gz, never pkg2.
	hits.Store(0)
	if err := cfg.cmdVerify([]string{"--check=content", pkg1}, hashes); err != nil {
		t.Fatalf("content verify failed: %v", err)
	}
	if hits.Load() != 1 || hitUnrelated.Load() {
		t.Fatalf("expected 1 HTTP hit and no unrelated walk, got hits=%d unrelated=%v", hits.Load(), hitUnrelated.Load())
	}

	// Mismatch without --fix fails and preserves bytes; with --fix updates bytes; JSON output works.
	writeTestEbuild(t, pkg1, "pkg1-1.0.ebuild", fmt.Sprintf("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"%s/changed.tar.gz\"\n", ts.URL))
	oldSum := sha512.Sum512([]byte("old payload"))
	origManifest := fmt.Sprintf("DIST changed.tar.gz %d SHA512 %x\n", len("old payload"), oldSum)
	writeTestManifest(t, pkg1, origManifest)

	if err := cfg.cmdVerify([]string{"--check=content", pkg1}, hashes); err == nil {
		t.Fatalf("expected content mismatch error without --fix")
	}
	b, _ := os.ReadFile(filepath.Join(pkg1, "Manifest"))
	if string(b) != origManifest {
		t.Fatalf("Manifest mutated without --fix: %s", string(b))
	}

	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := cfg.cmdVerify([]string{"--check=content", "--fix", "--format=json", pkg1}, hashes)
	_ = w.Close()
	os.Stdout = oldStdout
	if runErr != nil {
		t.Fatalf("content --fix failed: %v", runErr)
	}
	var outBuf bytes.Buffer
	_, _ = outBuf.ReadFrom(r)
	var decoded []manifestVerifyTargetReport
	if err := json.Unmarshal(outBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshaling JSON verify output: %v\nraw:\n%s", err, outBuf.String())
	}
	if len(decoded) != 1 || decoded[0].Status != "updated" || decoded[0].Check != g2.ManifestCheckContent {
		t.Errorf("unexpected JSON report: %+v", decoded)
	}
}
