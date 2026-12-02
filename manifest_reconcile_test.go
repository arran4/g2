package g2

import (
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func computeTestHashes(data []byte) (int64, string, string) {
	b2b := blake2b.Sum512(data)
	s512 := sha512.Sum512(data)
	return int64(len(data)), fmt.Sprintf("%x", b2b), fmt.Sprintf("%x", s512)
}

func TestReconcileManifest_EntryVsContentAndHTTPCounts(t *testing.T) {
	goodBytes := []byte("good archive payload")
	missingBytes := []byte("missing archive payload")
	corruptBytes := []byte("corrupt archive payload")
	var requestCount atomic.Int64
	var requestedPaths []string

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		requestedPaths = append(requestedPaths, r.URL.Path)
		switch r.URL.Path {
		case "/good.tar.gz":
			_, _ = w.Write(goodBytes)
		case "/missing.tar.gz":
			_, _ = w.Write(missingBytes)
		case "/mismatch.tar.gz":
			_, _ = w.Write(corruptBytes)
		case "/unrelated.tar.gz":
			t.Errorf("unexpected HTTP request for unrelated package: %s", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	hashes := []string{HashBlake2b, HashSha512}
	goodSize, goodB2B, goodS512 := computeTestHashes(goodBytes)

	t.Run("Existing valid Manifest entry + default entry mode => zero HTTP requests", func(t *testing.T) {
		requestCount.Store(0)
		requestedPaths = nil
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"%s/good.tar.gz\"\n", ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
			Fix:              true,
		})
		if err != nil {
			t.Fatalf("ReconcileManifest failed: %v", err)
		}
		if res.Modified {
			t.Errorf("expected Modified=false for valid existing entry")
		}
		if got := requestCount.Load(); got != 0 {
			t.Errorf("expected 0 HTTP requests, got %d (%v)", got, requestedPaths)
		}
	})

	t.Run("One missing and one existing entry + --fix => exactly one remote fetch", func(t *testing.T) {
		requestCount.Store(0)
		requestedPaths = nil
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"%s/good.tar.gz %s/missing.tar.gz\"\n", ts.URL, ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
			Fix:              true,
		})
		if err != nil {
			t.Fatalf("ReconcileManifest failed: %v", err)
		}
		if !res.Modified {
			t.Errorf("expected Modified=true")
		}
		if got := requestCount.Load(); got != 1 {
			t.Errorf("expected exactly 1 HTTP request, got %d (%v)", got, requestedPaths)
		}
		if len(res.Fetched) != 1 || res.Fetched[0] != "missing.tar.gz" {
			t.Errorf("expected Fetched=[missing.tar.gz], got %v", res.Fetched)
		}
		if res.Manifest.GetEntry("missing.tar.gz") == nil {
			t.Errorf("expected missing.tar.gz to be added to staged manifest")
		}
	})

	t.Run("Content verification mode downloads existing entry and checks hashes", func(t *testing.T) {
		requestCount.Store(0)
		requestedPaths = nil
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"%s/good.tar.gz\"\n", ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentAll,
			Fix:              false,
		})
		if err != nil {
			t.Fatalf("ReconcileManifest content verify failed: %v", err)
		}
		if res.Modified {
			t.Errorf("expected Modified=false")
		}
		if got := requestCount.Load(); got != 1 {
			t.Errorf("expected 1 HTTP request in content mode, got %d", got)
		}
	})

	t.Run("Content mismatch without --fix reports mismatch and does not mutate", func(t *testing.T) {
		requestCount.Store(0)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"%s/mismatch.tar.gz\"\n", ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "mismatch.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		origStr := m.String()
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentAll,
			Fix:              false,
		})
		if err == nil {
			t.Fatalf("expected content mismatch error")
		}
		if len(res.ContentMismatches) != 1 || res.ContentMismatches[0].Filename != "mismatch.tar.gz" {
			t.Errorf("expected 1 content mismatch for mismatch.tar.gz, got %+v", res.ContentMismatches)
		}
		if res.Modified || res.Manifest.String() != origStr {
			t.Errorf("expected staged manifest to remain unmutated on mismatch without --fix")
		}
	})

	t.Run("Content mismatch with --fix repairs staged manifest", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"foo\"\nSLOT=\"0\"\nSRC_URI=\"%s/mismatch.tar.gz\"\n", ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "mismatch.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentAll,
			Fix:              true,
		})
		if err != nil {
			t.Fatalf("expected --fix to repair mismatch, got %v", err)
		}
		if !res.Modified {
			t.Errorf("expected Modified=true")
		}
		expSize, expB2B, expS512 := computeTestHashes(corruptBytes)
		got := res.Manifest.GetEntry("mismatch.tar.gz")
		if got == nil || got.Size != expSize || got.GetHash(HashBlake2b) != expB2B || got.GetHash(HashSha512) != expS512 {
			t.Errorf("repaired manifest entry mismatch: %+v", got)
		}
	})

	t.Run("Conditional multi-arch SRC_URI checks union with zero fetches when present", func(t *testing.T) {
		requestCount.Store(0)
		dir := t.TempDir()
		b1 := []byte("amd64 blob")
		b2 := []byte("arm64 blob")
		s1, b2b1, s512_1 := computeTestHashes(b1)
		s2, b2b2, s512_2 := computeTestHashes(b2)
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte(fmt.Sprintf(`EAPI=8
DESCRIPTION="multi"
SLOT="0"
SRC_URI="
	amd64? ( %s/a.tar.gz )
	arm64? ( %s/b.tar.gz )
"
`, ts.URL, ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		m := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "a.tar.gz", s1, Hash{Type: HashBlake2b, Value: b2b1}, Hash{Type: HashSha512, Value: s512_1}),
			NewManifestEntry("DIST", "b.tar.gz", s2, Hash{Type: HashBlake2b, Value: b2b2}, Hash{Type: HashSha512, Value: s512_2}),
		}}
		if _, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
		}); err != nil {
			t.Fatalf("expected conditional union verify to pass: %v", err)
		}
		if requestCount.Load() != 0 {
			t.Errorf("expected 0 HTTP requests, got %d", requestCount.Load())
		}

		// Remove one arch entry and verify it is reported missing without network.
		m.Remove("b.tar.gz")
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: m,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
		})
		if err == nil || len(res.Missing) != 1 || res.Missing[0].Filename != "b.tar.gz" {
			t.Errorf("expected missing b.tar.gz, got err=%v missing=%+v", err, res.Missing)
		}
		if requestCount.Load() != 0 {
			t.Errorf("expected 0 HTTP requests when checking missing without --fix, got %d", requestCount.Load())
		}
	})
}

func TestReconcileManifest_StructuralValidationAndConflicts(t *testing.T) {
	goodBytes := []byte("valid payload")
	goodSize, goodB2B, goodS512 := computeTestHashes(goodBytes)
	hashes := []string{HashBlake2b, HashSha512}

	t.Run("Structural validation rejects bad hex/length/missing hash even with VerifyContentNone", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"https://example.com/good.tar.gz\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		badManifest := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: "not-hex"},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: badManifest,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
		})
		if err == nil || len(res.ValidationIssues) == 0 {
			t.Fatalf("expected structural validation error, got err=%v issues=%+v", err, res.ValidationIssues)
		}

		missingReqHash := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res2, err2 := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: missingReqHash,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
		})
		if err2 == nil || len(res2.ValidationIssues) == 0 {
			t.Fatalf("expected missing required hash validation error, got err=%v issues=%+v", err2, res2.ValidationIssues)
		}
	})

	t.Run("Supplied Manifest facts are trusted without network and fail on conflict with retained DIST", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"https://example.invalid/good.tar.gz\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		supplied := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:            os.DirFS(dir),
			Dir:           ".",
			SuppliedFacts: supplied,
			Hashes:        hashes,
			VerifyContent: VerifyContentNone,
			Fix:           true,
		})
		if err != nil {
			t.Fatalf("expected supplied manifest facts to succeed without network, got %v", err)
		}
		if !res.Modified || res.Manifest.GetEntry("good.tar.gz") == nil {
			t.Fatalf("expected staged manifest to contain supplied entry")
		}

		// Now existing retained manifest has different SHA512 -> must fail with conflict!
		otherS512 := strings.Repeat("f", 128)
		existing := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize,
				Hash{Type: HashBlake2b, Value: goodB2B},
				Hash{Type: HashSha512, Value: otherS512}),
		}}
		resConflict, errConflict := ReconcileManifest(ReconcileManifestOptions{
			FS:                os.DirFS(dir),
			Dir:               ".",
			ExistingManifest:  existing,
			SuppliedFacts:     supplied,
			RetainedDistFiles: map[string]bool{"good.tar.gz": true},
			Hashes:            hashes,
			VerifyContent:     VerifyContentNone,
			Fix:               true,
		})
		if errConflict == nil || len(resConflict.Conflicts) == 0 {
			t.Fatalf("expected conflicting DIST records to fail, got err=%v conflicts=%+v", errConflict, resConflict.Conflicts)
		}
	})

	t.Run("Duplicate entries in Manifest fail", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "foo-1.0.ebuild"), []byte("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"https://example.invalid/good.tar.gz\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		dup := &Manifest{Entries: []*ManifestEntry{
			NewManifestEntry("DIST", "good.tar.gz", goodSize, Hash{Type: HashBlake2b, Value: goodB2B}, Hash{Type: HashSha512, Value: goodS512}),
			NewManifestEntry("DIST", "good.tar.gz", goodSize+1, Hash{Type: HashBlake2b, Value: goodB2B}, Hash{Type: HashSha512, Value: goodS512}),
		}}
		res, err := ReconcileManifest(ReconcileManifestOptions{
			FS:               os.DirFS(dir),
			Dir:              ".",
			ExistingManifest: dup,
			Hashes:           hashes,
			VerifyContent:    VerifyContentNone,
		})
		if err == nil || len(res.Conflicts) == 0 {
			t.Fatalf("expected duplicate entries to fail, got err=%v", err)
		}
	})
}
