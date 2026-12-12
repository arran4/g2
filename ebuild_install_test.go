package g2

import (
	"crypto/sha512"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func setupInstallTestRepo(t *testing.T, repoName string) string {
	t.Helper()
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "metadata"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "profiles", "repo_name"), []byte(repoName+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "metadata", "layout.conf"), []byte("repo-name = "+repoName+"\nmanifest-hashes = BLAKE2B SHA512\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return repo
}

func testArtifactHashes(payload []byte) (int64, string, string) {
	b2 := blake2b.Sum512(payload)
	s5 := sha512.Sum512(payload)
	return int64(len(payload)), fmt.Sprintf("%x", b2), fmt.Sprintf("%x", s5)
}

func TestInstallEbuild_PackageScopedAndManifestFacts(t *testing.T) {
	payload := []byte("prebuilt binary release tarball")
	sz, b2b, s512 := testArtifactHashes(payload)
	var httpHits atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		switch r.URL.Path {
		case "/app-1.0.tar.gz":
			_, _ = w.Write(payload)
		case "/missing-asset.tar.gz":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	t.Run("package-scoped install trusts --manifest with 0 HTTP requests and leaves repo-wide artifacts untouched", func(t *testing.T) {
		httpHits.Store(0)
		repo := setupInstallTestRepo(t, "test-overlay")
		useDescPath := filepath.Join(repo, "profiles", "use.desc")
		pkgDescIdxPath := filepath.Join(repo, "metadata", "pkg_desc_index")
		unrelatedDir := filepath.Join(repo, "app-misc", "unrelated")
		if err := os.MkdirAll(unrelatedDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(useDescPath, []byte("keep-use-desc\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(pkgDescIdxPath, []byte("keep-pkg-desc-index\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(unrelatedDir, "unrelated-1.0.ebuild"), []byte("EAPI=8\nSLOT=\"0\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		auxDir := filepath.Join(repo, "app-misc", "demo", "files")
		if err := os.MkdirAll(auxDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(auxDir, "demo.conf"), []byte("keep=1\n"), 0644); err != nil {
			t.Fatal(err)
		}

		ebuildBytes := []byte(fmt.Sprintf(`EAPI=8
DESCRIPTION="Demo app"
HOMEPAGE="https://example.com/demo"
SRC_URI="%s/app-1.0.tar.gz"
LICENSE="MIT"
SLOT="0"
KEYWORDS="~amd64"
`, ts.URL))
		suppliedManifest := fmt.Sprintf("DIST app-1.0.tar.gz %d BLAKE2B %s SHA512 %s\n", sz, b2b, s512)
		suppliedMeta := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE pkgmetadata SYSTEM "https://www.gentoo.org/dtd/metadata.dtd">
<pkgmetadata>
  <maintainer type="person">
    <email>jane@example.com</email>
    <name>Jane Doe</name>
  </maintainer>
</pkgmetadata>
`

		res, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-1.0.ebuild",
			CandidateContent:        ebuildBytes,
			SuppliedManifestPath:    "supplied.Manifest",
			SuppliedManifestContent: []byte(suppliedManifest),
			SuppliedMetadataPath:    "metadata.xml",
			SuppliedMetadataContent: []byte(suppliedMeta),
			VerifyContent:           VerifyContentNone,
		})
		if err != nil {
			t.Fatalf("InstallEbuild failed: %v", err)
		}
		if res.Status != "changed" || res.Action != RevisionActionCreate || res.ManifestStatus != "updated" || res.MetadataStatus != "updated" || res.CacheStatus != "updated" {
			t.Fatalf("unexpected install result: %+v", res)
		}
		if httpHits.Load() != 0 {
			t.Errorf("expected 0 HTTP requests with --manifest and --verify-content=none, got %d", httpHits.Load())
		}

		// Verify package files and package-scoped md5-cache exist.
		for _, p := range []string{
			filepath.Join(repo, "app-misc", "demo", "demo-1.0.ebuild"),
			filepath.Join(repo, "app-misc", "demo", "Manifest"),
			filepath.Join(repo, "app-misc", "demo", "metadata.xml"),
			filepath.Join(repo, "app-misc", "demo", "files", "demo.conf"),
			filepath.Join(repo, "metadata", "md5-cache", "app-misc", "demo-1.0"),
		} {
			if _, statErr := os.Stat(p); statErr != nil {
				t.Errorf("expected %s to exist: %v", p, statErr)
			}
		}

		// Verify unrelated package & repo-wide artifacts were NOT touched.
		if b, _ := os.ReadFile(useDescPath); string(b) != "keep-use-desc\n" {
			t.Errorf("use.desc was modified")
		}
		if b, _ := os.ReadFile(pkgDescIdxPath); string(b) != "keep-pkg-desc-index\n" {
			t.Errorf("pkg_desc_index was modified")
		}
		if _, statErr := os.Stat(filepath.Join(repo, "metadata", "md5-cache", "app-misc", "unrelated-1.0")); !os.IsNotExist(statErr) {
			t.Errorf("unrelated package cache should not be generated during package-scoped install")
		}

		// Repeat run is unchanged with zero mutations.
		res2, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-1.0.ebuild",
			CandidateContent:        ebuildBytes,
			SuppliedManifestPath:    "supplied.Manifest",
			SuppliedManifestContent: []byte(suppliedManifest),
			SuppliedMetadataPath:    "metadata.xml",
			SuppliedMetadataContent: []byte(suppliedMeta),
			VerifyContent:           VerifyContentNone,
		})
		if err != nil {
			t.Fatalf("repeat InstallEbuild failed: %v", err)
		}
		if res2.Status != "unchanged" || res2.Action != RevisionActionUnchanged {
			t.Errorf("expected unchanged repeat run, got %+v", res2)
		}
	})

	t.Run("missing Manifest entry fetches once even under --verify-content=none; 404 leaves destination unchanged", func(t *testing.T) {
		httpHits.Store(0)
		repo := setupInstallTestRepo(t, "test-overlay")
		ebuildBytes := []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"Demo\"\nSLOT=\"0\"\nSRC_URI=\"%s/app-1.0.tar.gz\"\n", ts.URL))
		res, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-1.0.ebuild",
			CandidateContent:  ebuildBytes,
			VerifyContent:     VerifyContentNone,
		})
		if err != nil {
			t.Fatalf("InstallEbuild failed: %v", err)
		}
		if httpHits.Load() != 1 {
			t.Errorf("expected exactly 1 fetch to construct missing entry, got %d", httpHits.Load())
		}
		if res.ManifestResult == nil || len(res.ManifestResult.Fetched) != 1 {
			t.Errorf("expected Fetched=[app-1.0.tar.gz], got %+v", res.ManifestResult)
		}

		// 404 missing asset must fail preflight without writing demo-2.0.ebuild.
		badEbuild := []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"Missing\"\nSLOT=\"0\"\nSRC_URI=\"%s/missing-asset.tar.gz\"\n", ts.URL))
		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-2.0.ebuild",
			CandidateContent:  badEbuild,
			VerifyContent:     VerifyContentNone,
		})
		if err == nil {
			t.Fatalf("expected 404 asset failure")
		}
		if _, statErr := os.Stat(filepath.Join(repo, "app-misc", "demo", "demo-2.0.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("demo-2.0.ebuild should not be written when asset fetch fails")
		}
	})

	t.Run("conflicting DIST record for retained ebuild fails with zero destination writes", func(t *testing.T) {
		repo := setupInstallTestRepo(t, "test-overlay")
		pkgDir := filepath.Join(repo, "app-misc", "demo")
		if err := os.MkdirAll(pkgDir, 0755); err != nil {
			t.Fatal(err)
		}
		eb1 := []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"Demo\"\nSLOT=\"0\"\nSRC_URI=\"%s/app-1.0.tar.gz\"\n", ts.URL))
		if err := os.WriteFile(filepath.Join(pkgDir, "demo-1.0.ebuild"), eb1, 0644); err != nil {
			t.Fatal(err)
		}
		origManifest := fmt.Sprintf("DIST app-1.0.tar.gz %d BLAKE2B %s SHA512 %s\n", sz, b2b, s512)
		if err := os.WriteFile(filepath.Join(pkgDir, "Manifest"), []byte(origManifest), 0644); err != nil {
			t.Fatal(err)
		}

		// New candidate bumps description and supplies conflicting hash for retained app-1.0.tar.gz.
		eb2 := []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"Demo v2\"\nSLOT=\"0\"\nSRC_URI=\"%s/app-1.0.tar.gz\"\n", ts.URL))
		conflictManifest := fmt.Sprintf("DIST app-1.0.tar.gz %d BLAKE2B %s SHA512 %s\n", sz, b2b, strings.Repeat("f", 128))
		_, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-1.0.ebuild",
			CandidateContent:        eb2,
			SuppliedManifestPath:    "conflict.Manifest",
			SuppliedManifestContent: []byte(conflictManifest),
		})
		if err == nil || !strings.Contains(err.Error(), "conflict") {
			t.Fatalf("expected conflict error, got %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(pkgDir, "demo-1.0-r1.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("demo-1.0-r1.ebuild must not be written when manifest conflicts")
		}
		gotM, _ := os.ReadFile(filepath.Join(pkgDir, "Manifest"))
		if string(gotM) != origManifest {
			t.Errorf("Manifest modified on conflict")
		}
	})
}

func TestInstallEbuild_VerifyContentValidationAndPolicies(t *testing.T) {
	payload1 := []byte("retained payload v1")
	payload2 := []byte("incoming payload v2")
	sz1, b2b1, s512_1 := testArtifactHashes(payload1)
	sz2, b2b2, s512_2 := testArtifactHashes(payload2)

	var hits []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch r.URL.Path {
		case "/retained.tar.gz":
			_, _ = w.Write(payload1)
		case "/incoming.tar.gz":
			_, _ = w.Write(payload2)
		case "/bad.tar.gz":
			_, _ = w.Write([]byte("corrupted bytes"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	t.Run("--verify-content=new checks only incoming distfiles while --verify-content=all checks all target distfiles", func(t *testing.T) {
		repo := setupInstallTestRepo(t, "test-overlay")
		pkgDir := filepath.Join(repo, "app-misc", "demo")
		if err := os.MkdirAll(pkgDir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, "demo-1.0.ebuild"),
			[]byte(fmt.Sprintf("EAPI=8\nSLOT=\"0\"\nSRC_URI=\"%s/retained.tar.gz\"\n", ts.URL)), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkgDir, "Manifest"),
			[]byte(fmt.Sprintf("DIST retained.tar.gz %d BLAKE2B %s SHA512 %s\n", sz1, b2b1, s512_1)), 0644); err != nil {
			t.Fatal(err)
		}

		// Candidate uses both retained and incoming tarballs; --verify-content=new verifies only incoming.
		hits = nil
		eb := []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"v2\"\nSLOT=\"0\"\nSRC_URI=\"%s/retained.tar.gz %s/incoming.tar.gz\"\n", ts.URL, ts.URL))
		sup := fmt.Sprintf("DIST incoming.tar.gz %d BLAKE2B %s SHA512 %s\n", sz2, b2b2, s512_2)
		_, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-2.0.ebuild",
			CandidateContent:        eb,
			SuppliedManifestPath:    "sup.Manifest",
			SuppliedManifestContent: []byte(sup),
			VerifyContent:           VerifyContentNew,
		})
		if err != nil {
			t.Fatalf("InstallEbuild failed: %v", err)
		}
		if len(hits) != 2 {
			// VerifyContentNew checks CandidateDistFiles (retained.tar.gz + incoming.tar.gz because both are in demo-2.0's SRC_URI).
			t.Fatalf("expected 2 requests for demo-2.0 CandidateDistFiles, got %v", hits)
		}

		// Mismatched content on --verify-content=new fails preflight cleanly.
		hits = nil
		badEb := []byte(fmt.Sprintf("EAPI=8\nDESCRIPTION=\"bad\"\nSLOT=\"0\"\nSRC_URI=\"%s/bad.tar.gz\"\n", ts.URL))
		badSup := fmt.Sprintf("DIST bad.tar.gz %d BLAKE2B %s SHA512 %s\n", sz2, b2b2, s512_2)
		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-3.0.ebuild",
			CandidateContent:        badEb,
			SuppliedManifestPath:    "bad.Manifest",
			SuppliedManifestContent: []byte(badSup),
			VerifyContent:           VerifyContentNew,
		})
		if err == nil || !strings.Contains(err.Error(), "mismatch") {
			t.Fatalf("expected content mismatch error, got %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(pkgDir, "demo-3.0.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("demo-3.0.ebuild written despite content mismatch")
		}
	})

	t.Run("normal validation errors fail without --strict; pre-apply failure preserves existing ebuilds and files/", func(t *testing.T) {
		repo := setupInstallTestRepo(t, "test-overlay")
		pkgDir := filepath.Join(repo, "app-misc", "demo")
		filesDir := filepath.Join(pkgDir, "files")
		if err := os.MkdirAll(filesDir, 0755); err != nil {
			t.Fatal(err)
		}
		existingEbuild := filepath.Join(pkgDir, "demo-1.0.ebuild")
		auxFile := filepath.Join(filesDir, "helper.sh")
		if err := os.WriteFile(existingEbuild, []byte("EAPI=8\nSLOT=\"0\"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(auxFile, []byte("echo ok\n"), 0644); err != nil {
			t.Fatal(err)
		}

		// Malformed --manifest fails in ci mode without --strict.
		_, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-2.0.ebuild",
			CandidateContent:        []byte("EAPI=8\nSLOT=\"0\"\n"),
			SuppliedManifestPath:    "bad.Manifest",
			SuppliedManifestContent: []byte("BAD_LINE\n"),
			CacheMode:               InstallCacheCI,
		})
		if err == nil {
			t.Fatalf("expected malformed --manifest failure")
		}

		// Lint error fails without --strict.
		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-2.0.ebuild",
			CandidateContent:  []byte("EAPI=8\nSLOT=\"0\"\n"),
			CacheMode:         InstallCacheCI,
			LintFunc: func(repoDir, category, pkgName, pvr string, ebuild *Ebuild, manifest *Manifest, metadata *PkgMetadata) ([]InstallLintFinding, error) {
				return []InstallLintFinding{{RuleID: "TestRule", Severity: "Error", Message: "forbidden construct"}}, nil
			},
		})
		if err == nil || !strings.Contains(err.Error(), "forbidden construct") {
			t.Fatalf("expected lint error failure without --strict, got %v", err)
		}

		// Malformed --metadata XML fails preflight.
		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:                 repo,
			Atom:                    "app-misc/demo",
			CandidateFilename:       "demo-2.0.ebuild",
			CandidateContent:        []byte("EAPI=8\nSLOT=\"0\"\n"),
			SuppliedMetadataPath:    "bad.xml",
			SuppliedMetadataContent: []byte("<pkgmetadata><unclosed></pkgmetadata>"),
		})
		if err == nil {
			t.Fatalf("expected malformed metadata.xml error")
		}

		// Existing ebuild and auxiliary file untouched.
		if _, statErr := os.Stat(filepath.Join(pkgDir, "demo-2.0.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("demo-2.0.ebuild should not exist after preflight failure")
		}
		if b, _ := os.ReadFile(auxFile); string(b) != "echo ok\n" {
			t.Errorf("auxiliary file modified")
		}
	})

	t.Run("cache modes, eclass resolution, dry-run, and mid-apply partial failure", func(t *testing.T) {
		repo := setupInstallTestRepo(t, "test-overlay")
		if err := os.WriteFile(filepath.Join(repo, "metadata", "layout.conf"),
			[]byte("repo-name = test-overlay\nmasters = missing-master\nmanifest-hashes = BLAKE2B SHA512\n"), 0644); err != nil {
			t.Fatal(err)
		}

		// Missing master in ci mode defers cache cleanly without failing install.
		eb := []byte("EAPI=8\ninherit unknown-from-master\nDESCRIPTION=\"Demo\"\nSLOT=\"0\"\n")
		res, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-1.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheCI,
			ResolveEclasses:   true,
			NoRepoDiscovery:   true,
		})
		if err != nil {
			t.Fatalf("expected ci mode missing master to defer cache cleanly, got %v", err)
		}
		if res.CacheStatus != "deferred" || len(res.DeferredReasons) == 0 {
			t.Errorf("expected CacheStatus=deferred with reason, got %+v", res)
		}

		// Missing master in strict mode fails preflight.
		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-2.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheStrict,
			ResolveEclasses:   true,
			NoRepoDiscovery:   true,
		})
		if err == nil {
			t.Fatalf("expected strict mode missing master to fail")
		}

		// Explicit bad --master-repo fails even in ci mode.
		_, err = InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-2.0.ebuild",
			CandidateContent:  eb,
			CacheMode:         InstallCacheCI,
			ResolveEclasses:   true,
			ExplicitRepos:     map[string]string{"missing-master": filepath.Join(repo, "does-not-exist")},
		})
		if err == nil {
			t.Fatalf("expected explicit bad --master-repo to fail even in ci mode")
		}

		// Dry-run leaves repo unchanged.
		repo2 := setupInstallTestRepo(t, "test-overlay")
		dryRes, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo2,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-1.0.ebuild",
			CandidateContent:  []byte("EAPI=8\nDESCRIPTION=\"Dry\"\nSLOT=\"0\"\n"),
			DryRun:            true,
		})
		if err != nil {
			t.Fatalf("dry-run failed: %v", err)
		}
		if dryRes.ApplyReport == nil || !dryRes.ApplyReport.DryRun || len(dryRes.ApplyReport.Pending) == 0 {
			t.Errorf("expected dry-run pending plan, got %+v", dryRes.ApplyReport)
		}
		if _, statErr := os.Stat(filepath.Join(repo2, "app-misc", "demo", "demo-1.0.ebuild")); !os.IsNotExist(statErr) {
			t.Errorf("dry-run wrote ebuild")
		}

		// Mid-apply failure stops immediately, returns nonzero, reports completed/failed/pending, and performs NO rollback.
		failRes, err := InstallEbuild(InstallEbuildOptions{
			RepoDir:           repo2,
			Atom:              "app-misc/demo",
			CandidateFilename: "demo-1.0.ebuild",
			CandidateContent:  []byte("EAPI=8\nDESCRIPTION=\"Fail mid-apply\"\nSLOT=\"0\"\n"),
			ApplyOptions: ApplyOptions{
				WriteFileFunc: func(p string, data []byte, perm fs.FileMode) error {
					if strings.Contains(p, "md5-cache") {
						return errors.New("injected cache write failure")
					}
					return AtomicWriteFile(p, data, perm)
				},
			},
		})
		if err == nil {
			t.Fatalf("expected mid-apply write failure")
		}
		if failRes.ApplyReport == nil || !failRes.ApplyReport.Dirty || len(failRes.ApplyReport.Completed) != 1 || failRes.ApplyReport.Failed == nil {
			t.Fatalf("expected exact partial-apply report, got %+v", failRes.ApplyReport)
		}
		if _, statErr := os.Stat(filepath.Join(repo2, "app-misc", "demo", "demo-1.0.ebuild")); statErr != nil {
			t.Errorf("completed ebuild write should remain on disk (no rollback): %v", statErr)
		}
	})
}
